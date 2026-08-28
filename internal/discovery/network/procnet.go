package network

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// tcpStates maps the hex state column of /proc/net/tcp to a name.
var tcpStates = map[string]string{
	"01": stateEstablished,
	"02": "SYN_SENT",
	"03": "SYN_RECV",
	"04": "FIN_WAIT1",
	"05": "FIN_WAIT2",
	"06": "TIME_WAIT",
	"07": "CLOSE",
	"08": "CLOSE_WAIT",
	"09": "LAST_ACK",
	"0A": stateListen,
	"0B": "CLOSING",
}

// socketEntry is one row of /proc/net/{tcp,udp}, before PID attribution.
type socketEntry struct {
	Protocol model.Protocol
	Local    model.Endpoint
	Remote   model.Endpoint
	State    string
	Inode    string
}

// ProcNet reads sockets from a Linux procfs mount.
//
// The kernel exposes sockets keyed by inode and processes keyed by pid, with
// no direct link between them; the link is recovered by walking every
// /proc/[pid]/fd and reading the socket:[inode] symlinks. That walk is the
// only reliable unprivileged way to answer "which process owns this port".
type ProcNet struct {
	Root string

	degraded string
}

// NewProcNet returns a procfs-backed network provider rooted at path.
func NewProcNet(root string) *ProcNet { return &ProcNet{Root: root} }

// Name implements Provider.
func (p *ProcNet) Name() string { return "network/procfs" }

// Degraded implements Provider.
func (p *ProcNet) Degraded() string { return p.degraded }

func (p *ProcNet) root() string {
	if p.Root == "" {
		return "/proc"
	}
	return p.Root
}

// ListListeners implements Provider.
func (p *ProcNet) ListListeners(ctx context.Context) ([]model.Listener, error) {
	entries, err := p.readAll()
	if err != nil {
		return nil, err
	}
	owners := p.socketOwners()
	var out []model.Listener
	for _, e := range entries {
		if e.State != stateListen {
			continue
		}
		out = append(out, model.Listener{PID: owners[e.Inode], Endpoint: e.Local})
	}
	p.noteDegraded(out)
	return out, nil
}

// ListConnections implements Provider.
func (p *ProcNet) ListConnections(ctx context.Context) ([]model.Connection, error) {
	entries, err := p.readAll()
	if err != nil {
		return nil, err
	}
	owners := p.socketOwners()
	var out []model.Connection
	for _, e := range entries {
		if e.State != stateEstablished {
			continue
		}
		out = append(out, model.Connection{
			PID:    owners[e.Inode],
			Local:  e.Local,
			Remote: e.Remote,
			State:  e.State,
		})
	}
	return out, nil
}

func (p *ProcNet) noteDegraded(listeners []model.Listener) {
	unattributed := 0
	for _, l := range listeners {
		if l.PID == 0 {
			unattributed++
		}
	}
	if unattributed > 0 {
		p.degraded = fmt.Sprintf("%d listening socket(s) belong to other users; re-run with sudo to attribute them", unattributed)
	}
}

func (p *ProcNet) readAll() ([]socketEntry, error) {
	files := []struct {
		name  string
		proto model.Protocol
	}{
		{"net/tcp", model.ProtocolTCP},
		{"net/tcp6", model.ProtocolTCP6},
		{"net/udp", model.ProtocolUDP},
		{"net/udp6", model.ProtocolUDP6},
	}
	var out []socketEntry
	var firstErr error
	for _, f := range files {
		fh, err := os.Open(filepath.Join(p.root(), f.name))
		if err != nil {
			// tcp6 is absent on kernels built without IPv6; only a total
			// failure to read any table is worth reporting.
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		entries, err := parseProcNet(fh, f.proto)
		_ = fh.Close()
		if err != nil {
			continue
		}
		out = append(out, entries...)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, fmt.Errorf("read /proc/net: %w", firstErr)
	}
	return out, nil
}

// socketOwners maps socket inodes to the pid holding them open by walking
// /proc/[pid]/fd. Unreadable directories belong to other users and are
// skipped, which is what makes some sockets unattributed for a normal user.
func (p *ProcNet) socketOwners() map[string]int {
	owners := map[string]int{}
	pids, err := os.ReadDir(p.root())
	if err != nil {
		return owners
	}
	for _, entry := range pids {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join(p.root(), entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if inode, ok := socketInode(target); ok {
				owners[inode] = pid
			}
		}
	}
	return owners
}

// socketInode extracts 12345 from a "socket:[12345]" symlink target.
func socketInode(target string) (string, bool) {
	const prefix = "socket:["
	if !strings.HasPrefix(target, prefix) || !strings.HasSuffix(target, "]") {
		return "", false
	}
	return target[len(prefix) : len(target)-1], true
}

// parseProcNet parses one /proc/net socket table.
func parseProcNet(r io.Reader, proto model.Protocol) ([]socketEntry, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var out []socketEntry
	first := true
	for scanner.Scan() {
		if first {
			first = false // header row
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		local, ok := parseProcNetAddress(fields[1], proto)
		if !ok {
			continue
		}
		remote, _ := parseProcNetAddress(fields[2], proto)
		state := tcpStates[strings.ToUpper(fields[3])]
		if proto.Base() == model.ProtocolUDP {
			// UDP has no connection state; a bound socket with no peer is the
			// closest equivalent to listening.
			if remote.Port == 0 {
				state = stateListen
			} else {
				state = stateEstablished
			}
		}
		out = append(out, socketEntry{
			Protocol: proto,
			Local:    local,
			Remote:   remote,
			State:    state,
			Inode:    fields[9],
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse socket table: %w", err)
	}
	return out, nil
}

// parseProcNetAddress decodes "0100007F:1F90" into 127.0.0.1:8080.
//
// The kernel prints each 32-bit word of the address in host byte order, so on
// a little-endian machine the bytes of every word come out reversed.
func parseProcNetAddress(s string, proto model.Protocol) (model.Endpoint, bool) {
	hexAddr, hexPort, ok := strings.Cut(s, ":")
	if !ok {
		return model.Endpoint{}, false
	}
	port, err := strconv.ParseUint(hexPort, 16, 32)
	if err != nil {
		return model.Endpoint{}, false
	}
	raw, err := hex.DecodeString(hexAddr)
	if err != nil || len(raw)%4 != 0 || len(raw) == 0 {
		return model.Endpoint{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	ip := net.IP(raw)
	if len(raw) == 16 {
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
	}
	return model.Endpoint{Protocol: proto, Address: ip.String(), Port: int(port)}, true
}
