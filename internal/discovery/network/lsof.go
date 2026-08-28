package network

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/sysexec"
)

// Lsof discovers sockets on macOS and other BSD-like systems.
//
// It reads two sources and merges them, because neither is sufficient alone:
// lsof attributes sockets to processes but, without elevated privileges, only
// shows the current user's; netstat shows every socket on the machine but
// names no owner. Merging keeps a port that belongs to another user visible
// and honestly labelled as unattributed, rather than silently absent.
type Lsof struct {
	Runner sysexec.Runner

	degraded string
}

// NewLsof returns an lsof-backed network provider.
func NewLsof() *Lsof { return &Lsof{Runner: sysexec.System} }

// Name implements Provider.
func (l *Lsof) Name() string { return "network/lsof" }

// Degraded implements Provider.
func (l *Lsof) Degraded() string { return l.degraded }

func (l *Lsof) runner() sysexec.Runner {
	if l.Runner == nil {
		return sysexec.System
	}
	return l.Runner
}

// ListListeners implements Provider.
func (l *Lsof) ListListeners(ctx context.Context) ([]model.Listener, error) {
	sockets, err := l.lsofSockets(ctx)
	if err != nil {
		return nil, err
	}
	var out []model.Listener
	seen := map[string]bool{}
	for _, s := range sockets {
		if s.State != stateListen {
			continue
		}
		key := listenerKey(s.Local)
		seen[key] = true
		out = append(out, model.Listener{PID: s.PID, Endpoint: s.Local, Process: s.Command})
	}

	// Anything netstat can see that lsof could not attribute is still real.
	unattributed := 0
	for _, s := range l.netstatSockets(ctx) {
		if s.State != stateListen || seen[listenerKey(s.Local)] {
			continue
		}
		seen[listenerKey(s.Local)] = true
		unattributed++
		out = append(out, model.Listener{Endpoint: s.Local})
	}
	if unattributed > 0 {
		l.degraded = fmt.Sprintf("%d listening port(s) could not be attributed to a process; they belong to other users — re-run with sudo to identify them", unattributed)
	}
	sortListeners(out)
	return out, nil
}

// ListConnections implements Provider.
func (l *Lsof) ListConnections(ctx context.Context) ([]model.Connection, error) {
	sockets, err := l.lsofSockets(ctx)
	if err != nil {
		return nil, err
	}
	var out []model.Connection
	for _, s := range sockets {
		if s.State != stateEstablished {
			continue
		}
		out = append(out, model.Connection{
			PID:    s.PID,
			Local:  s.Local,
			Remote: s.Remote,
			State:  s.State,
		})
	}
	return out, nil
}

func (l *Lsof) lsofSockets(ctx context.Context) ([]lsofSocket, error) {
	// -n and -P suppress DNS and service-name lookups, which would otherwise
	// dominate the runtime and turn :8080 into ":http-alt".
	out, err := l.runner().Run(ctx, "lsof", "-nP", "-i", "-F", "pcftPnT")
	if err != nil {
		return nil, fmt.Errorf("list sockets: %w", err)
	}
	return parseLsofSockets(bytes.NewReader(out))
}

func (l *Lsof) netstatSockets(ctx context.Context) []socketEntry {
	out, err := l.runner().Run(ctx, "netstat", "-an", "-p", "tcp")
	if err != nil {
		return nil
	}
	return parseNetstat(bytes.NewReader(out))
}

// lsofSocket is one socket row from lsof.
type lsofSocket struct {
	PID     int
	Command string
	Local   model.Endpoint
	Remote  model.Endpoint
	State   string
}

// parseLsofSockets parses lsof field output (-F). Field output is a stream of
// one-letter-prefixed lines where p/c describe a process and everything after
// an f line describes one open file, until the next f or p.
func parseLsofSockets(r io.Reader) ([]lsofSocket, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var out []lsofSocket
	var pid int
	var command string
	var cur *lsofSocket
	flush := func() {
		if cur != nil && cur.Local.Port != 0 {
			out = append(out, *cur)
		}
		cur = nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 2 {
			continue
		}
		value := line[1:]
		switch line[0] {
		case 'p':
			flush()
			pid, _ = strconv.Atoi(value)
		case 'c':
			command = value
		case 'f':
			flush()
			cur = &lsofSocket{PID: pid, Command: command}
		case 't':
			if cur != nil {
				cur.Local.Protocol = protocolFor(cur.Local.Protocol, value)
			}
		case 'P':
			if cur != nil {
				cur.Local.Protocol = protocolFrom(value, cur.Local.Protocol)
			}
		case 'n':
			if cur != nil {
				cur.Local, cur.Remote = parseLsofName(value, cur.Local.Protocol)
			}
		case 'T':
			if cur != nil && strings.HasPrefix(value, "ST=") {
				cur.State = normalizeState(value[3:])
			}
		}
	}
	flush()
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse lsof output: %w", err)
	}
	// A UDP socket has no state; treat a bound one as listening so that, for
	// example, a local DNS resolver still shows up as owning its port.
	for i := range out {
		if out[i].State == "" && out[i].Local.Protocol.Base() == model.ProtocolUDP && out[i].Remote.Port == 0 {
			out[i].State = stateListen
		}
	}
	return out, nil
}

// protocolFor records the address family reported by lsof's t field.
func protocolFor(current model.Protocol, family string) model.Protocol {
	six := family == "IPv6"
	switch current.Base() {
	case model.ProtocolUDP:
		if six {
			return model.ProtocolUDP6
		}
		return model.ProtocolUDP
	default:
		if six {
			return model.ProtocolTCP6
		}
		return model.ProtocolTCP
	}
}

// protocolFrom applies lsof's P field (TCP/UDP), preserving the family already
// learned from the t field.
func protocolFrom(proto string, current model.Protocol) model.Protocol {
	six := current == model.ProtocolTCP6 || current == model.ProtocolUDP6
	if strings.EqualFold(proto, "UDP") {
		if six {
			return model.ProtocolUDP6
		}
		return model.ProtocolUDP
	}
	if six {
		return model.ProtocolTCP6
	}
	return model.ProtocolTCP
}

// parseLsofName parses the address field of an lsof -i row, which is either
// "addr:port" for a listener or "addr:port->addr:port" for a connection.
func parseLsofName(name string, proto model.Protocol) (local, remote model.Endpoint) {
	localStr, remoteStr, hasRemote := strings.Cut(name, "->")
	local = parseHostPort(localStr, proto)
	if hasRemote {
		remote = parseHostPort(remoteStr, proto)
	}
	return local, remote
}

// parseHostPort splits an address written as host:port, where host may be a
// bracketed IPv6 literal or "*" for the wildcard address.
func parseHostPort(s string, proto model.Protocol) model.Endpoint {
	s = strings.TrimSpace(s)
	if s == "" {
		return model.Endpoint{Protocol: proto}
	}
	host, portStr := s, ""
	if strings.HasPrefix(s, "[") {
		if end := strings.Index(s, "]"); end > 0 {
			host = s[1:end]
			portStr = strings.TrimPrefix(s[end+1:], ":")
		}
	} else if i := strings.LastIndex(s, ":"); i >= 0 {
		host, portStr = s[:i], s[i+1:]
	}
	port, _ := strconv.Atoi(portStr)
	return model.Endpoint{Protocol: proto, Address: normalizeAddress(host), Port: port}
}

// parseNetstat parses BSD `netstat -an` output, which writes addresses with
// the port after a final dot rather than a colon.
func parseNetstat(r io.Reader) []socketEntry {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var out []socketEntry
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "tcp") && !strings.HasPrefix(fields[0], "udp") {
			continue
		}
		proto := model.ProtocolTCP
		switch {
		case strings.HasPrefix(fields[0], "udp"):
			proto = model.ProtocolUDP
			if strings.Contains(fields[0], "6") {
				proto = model.ProtocolUDP6
			}
		case strings.Contains(fields[0], "6"):
			proto = model.ProtocolTCP6
		}
		local, ok := parseNetstatAddress(fields[3], proto)
		if !ok {
			continue
		}
		remote, _ := parseNetstatAddress(fields[4], proto)
		state := ""
		if len(fields) >= 6 {
			state = normalizeState(fields[5])
		}
		if proto.Base() == model.ProtocolUDP && remote.Port == 0 {
			state = stateListen
		}
		out = append(out, socketEntry{Protocol: proto, Local: local, Remote: remote, State: state})
	}
	return out
}

// parseNetstatAddress decodes "192.168.0.1.8080", "*.5432" or "::1.5432".
func parseNetstatAddress(s string, proto model.Protocol) (model.Endpoint, bool) {
	i := strings.LastIndex(s, ".")
	if i < 0 {
		return model.Endpoint{}, false
	}
	host, portStr := s[:i], s[i+1:]
	port, err := strconv.Atoi(portStr)
	if err != nil {
		// A wildcard port is written "*", which is not a socket we can use.
		return model.Endpoint{}, false
	}
	// netstat appends the zone to link-local IPv6 addresses (fe80::1%lo0).
	if idx := strings.Index(host, "%"); idx > 0 {
		host = host[:idx]
	}
	return model.Endpoint{Protocol: proto, Address: normalizeAddress(host), Port: port}, true
}

// normalizeAddress collapses every spelling of "all interfaces" onto one, so
// that sources which disagree about notation still merge.
func normalizeAddress(host string) string {
	host = strings.TrimSpace(host)
	switch host {
	case "", "*", "0.0.0.0", "::", "[::]":
		return "*"
	}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ip.String()
	}
	return host
}

func normalizeState(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// listenerKey identifies a listening socket independently of address family
// notation, so the lsof and netstat views of the same port merge into one.
func listenerKey(e model.Endpoint) string {
	return string(e.Protocol.Base()) + "|" + e.Address + "|" + strconv.Itoa(e.Port)
}

func sortListeners(l []model.Listener) {
	sort.SliceStable(l, func(i, j int) bool {
		if l[i].Endpoint.Port != l[j].Endpoint.Port {
			return l[i].Endpoint.Port < l[j].Endpoint.Port
		}
		return l[i].Endpoint.Address < l[j].Endpoint.Address
	})
}
