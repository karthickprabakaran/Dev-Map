package network

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/sysexec"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "lsof", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestParseLsofSockets(t *testing.T) {
	sockets, err := parseLsofSockets(strings.NewReader(string(fixture(t, "sockets.txt"))))
	if err != nil {
		t.Fatal(err)
	}

	var listening, established int
	for _, s := range sockets {
		switch s.State {
		case stateListen:
			listening++
		case stateEstablished:
			established++
		}
	}
	// Six TCP listeners plus the bound UDP socket, which has no state of its
	// own and is treated as listening so a local resolver still owns its port.
	if listening != 7 {
		t.Errorf("got %d listening sockets, want 7", listening)
	}
	var udp bool
	for _, s := range sockets {
		if s.Local.Port == 53 && s.Local.Protocol.Base() == model.ProtocolUDP && s.State == stateListen {
			udp = true
		}
	}
	if !udp {
		t.Error("the bound UDP socket was not reported as listening")
	}
	if established != 5 {
		t.Errorf("got %d established sockets, want 5", established)
	}

	// A process line applies to every file descriptor that follows it.
	for _, s := range sockets {
		if s.Local.Port == 8080 && (s.PID != 18292 || s.Command != "node") {
			t.Errorf("port 8080 socket = pid %d, command %q", s.PID, s.Command)
		}
	}
}

func TestParseLsofName(t *testing.T) {
	cases := []struct {
		in         string
		localAddr  string
		localPort  int
		remoteAddr string
		remotePort int
	}{
		{"127.0.0.1:8080", "127.0.0.1", 8080, "", 0},
		{"*:3722", "*", 3722, "", 0},
		{"127.0.0.1:41232->127.0.0.1:5432", "127.0.0.1", 41232, "127.0.0.1", 5432},
		{"[fe80:e::cb2:dab0:aa6f:1aa3]:50477", "fe80:e::cb2:dab0:aa6f:1aa3", 50477, "", 0},
		{"[::1]:6379->[::1]:52000", "::1", 6379, "::1", 52000},
	}
	for _, c := range cases {
		local, remote := parseLsofName(c.in, model.ProtocolTCP)
		if local.Address != c.localAddr || local.Port != c.localPort {
			t.Errorf("parseLsofName(%q) local = %s:%d, want %s:%d", c.in, local.Address, local.Port, c.localAddr, c.localPort)
		}
		if remote.Address != c.remoteAddr || remote.Port != c.remotePort {
			t.Errorf("parseLsofName(%q) remote = %s:%d, want %s:%d", c.in, remote.Address, remote.Port, c.remoteAddr, c.remotePort)
		}
	}
}

func TestParseNetstat(t *testing.T) {
	entries := parseNetstat(strings.NewReader(string(fixture(t, "netstat.txt"))))

	ports := map[int]string{}
	for _, e := range entries {
		if e.State == stateListen {
			ports[e.Local.Port] = e.Local.Address
		}
	}
	for _, want := range []int{8080, 3000, 5432, 6379, 3722, 7000, 5000, 9999} {
		if _, ok := ports[want]; !ok {
			t.Errorf("netstat listener on port %d was not parsed", want)
		}
	}
	if ports[5432] != "*" {
		t.Errorf("wildcard address parsed as %q, want *", ports[5432])
	}
	// The zone suffix on a link-local IPv6 address must not leak into the
	// address, or the same socket would fail to merge with lsof's view.
	if ports[9999] != "fe80::1" {
		t.Errorf("link-local address parsed as %q, want fe80::1", ports[9999])
	}
}

// Merging is the point of this provider: lsof knows the owner, netstat knows
// the port exists, and the union is what the user needs to see.
func TestLsofMergesUnattributedPorts(t *testing.T) {
	provider := &Lsof{Runner: sysexec.RunnerFunc(func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "netstat" {
			return fixture(t, "netstat.txt"), nil
		}
		return fixture(t, "sockets.txt"), nil
	})}

	listeners, err := provider.ListListeners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byPort := map[int]model.Listener{}
	for _, l := range listeners {
		byPort[l.Endpoint.Port] = l
	}

	if l := byPort[8080]; l.PID != 18292 {
		t.Errorf("port 8080 owner = %d, want 18292", l.PID)
	}
	// 7000 and 5000 appear only in netstat: another user's processes.
	for _, port := range []int{7000, 5000} {
		l, ok := byPort[port]
		if !ok {
			t.Fatalf("port %d from netstat was dropped", port)
		}
		if l.PID != 0 {
			t.Errorf("port %d was attributed to pid %d, want unattributed", port, l.PID)
		}
	}
	if !strings.Contains(provider.Degraded(), "could not be attributed") {
		t.Errorf("Degraded() = %q", provider.Degraded())
	}

	// A port seen by both sources must appear once, not twice.
	count := 0
	for _, l := range listeners {
		if l.Endpoint.Port == 3000 {
			count++
		}
	}
	if count != 1 {
		t.Errorf("port 3000 appears %d times, want 1", count)
	}
}

func TestLsofListConnectionsIgnoresListeners(t *testing.T) {
	provider := &Lsof{Runner: sysexec.RunnerFunc(func(_ context.Context, name string, _ ...string) ([]byte, error) {
		return fixture(t, "sockets.txt"), nil
	})}
	conns, err := provider.ListConnections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conns {
		if c.State != stateEstablished {
			t.Errorf("connection %+v is not established", c)
		}
		if c.Remote.Port == 0 {
			t.Errorf("connection %+v has no remote peer", c)
		}
	}
	if len(conns) != 5 {
		t.Errorf("got %d connections, want 5", len(conns))
	}
}

func TestNormalizeAddress(t *testing.T) {
	for _, in := range []string{"", "*", "0.0.0.0", "::", "[::]"} {
		if got := normalizeAddress(in); got != "*" {
			t.Errorf("normalizeAddress(%q) = %q, want *", in, got)
		}
	}
	if got := normalizeAddress("::ffff:127.0.0.1"); got != "127.0.0.1" {
		t.Errorf("normalizeAddress() = %q, want the mapped v4 form", got)
	}
}
