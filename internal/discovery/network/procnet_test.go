package network

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func TestParseProcNetAddress(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		proto   model.Protocol
		address string
		port    int
	}{
		// The kernel writes each 32-bit word in host byte order, so the bytes
		// of an IPv4 address come out reversed on a little-endian machine.
		{"ipv4 loopback", "0100007F:1F90", model.ProtocolTCP, "127.0.0.1", 8080},
		{"ipv4 wildcard", "00000000:15B3", model.ProtocolTCP, "0.0.0.0", 5555},
		{"ipv6 wildcard", "00000000000000000000000000000000:1F91", model.ProtocolTCP6, "::", 8081},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseProcNetAddress(c.in, c.proto)
			if !ok {
				t.Fatalf("parseProcNetAddress(%q) failed", c.in)
			}
			if got.Address != c.address || got.Port != c.port {
				t.Errorf("got %s:%d, want %s:%d", got.Address, got.Port, c.address, c.port)
			}
		})
	}
}

func TestParseProcNetAddressRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "nocolon", "ZZ:1F90", "0100007F:XXXX", "0100:1F90"} {
		if _, ok := parseProcNetAddress(in, model.ProtocolTCP); ok {
			t.Errorf("parseProcNetAddress(%q) accepted invalid input", in)
		}
	}
}

func TestParseProcNet(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "..", "testdata", "procnet", "tcp"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	entries, err := parseProcNet(f, model.ProtocolTCP)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(entries))
	}
	if entries[0].State != stateListen || entries[0].Local.Port != 8080 || entries[0].Inode != "918273" {
		t.Errorf("first entry = %+v", entries[0])
	}
	if entries[2].State != stateEstablished || entries[2].Remote.Port != 5432 {
		t.Errorf("third entry = %+v", entries[2])
	}
}

func TestSocketInode(t *testing.T) {
	if inode, ok := socketInode("socket:[918273]"); !ok || inode != "918273" {
		t.Errorf("socketInode() = %q, %v", inode, ok)
	}
	for _, in := range []string{"/dev/null", "pipe:[123]", "socket:[123", ""} {
		if _, ok := socketInode(in); ok {
			t.Errorf("socketInode(%q) accepted a non-socket link", in)
		}
	}
}

// The end-to-end procfs path is exercised against a synthesized /proc so that
// the pid attribution walk — the part that turns a port into a process — is
// covered on any platform.
func TestProcNetAttributesSocketsToProcesses(t *testing.T) {
	root := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "..", "testdata", "procnet", "tcp"), filepath.Join(root, "net", "tcp"))
	copyFixture(t, filepath.Join("..", "..", "..", "testdata", "procnet", "tcp6"), filepath.Join(root, "net", "tcp6"))
	// pid 18292 holds the socket listening on 8080 and the one connected to
	// 5432; the socket on 5555 is left unattributed, as another user's would be.
	writeSocketFD(t, root, 18292, 3, "918273")
	writeSocketFD(t, root, 18292, 4, "918300")
	writeSocketFD(t, root, 18450, 3, "918400")

	provider := NewProcNet(root)
	listeners, err := provider.ListListeners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	owners := map[int]int{}
	for _, l := range listeners {
		owners[l.Endpoint.Port] = l.PID
	}
	if owners[8080] != 18292 {
		t.Errorf("port 8080 attributed to pid %d, want 18292", owners[8080])
	}
	if owners[3000] != 18450 {
		t.Errorf("port 3000 attributed to pid %d, want 18450", owners[3000])
	}
	if owners[5555] != 0 {
		t.Errorf("port 5555 attributed to pid %d, want unattributed", owners[5555])
	}
	if !strings.Contains(provider.Degraded(), "other users") {
		t.Errorf("Degraded() = %q, want a note about unattributed sockets", provider.Degraded())
	}

	conns, err := provider.ListConnections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(conns) != 1 || conns[0].PID != 18292 || conns[0].Remote.Port != 5432 {
		t.Fatalf("connections = %+v", conns)
	}
}

func copyFixture(t *testing.T, src, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeSocketFD creates the dangling socket:[inode] symlink that procfs uses
// to associate an open file descriptor with a socket.
func writeSocketFD(t *testing.T, root string, pid, fd int, inode string) {
	t.Helper()
	dir := filepath.Join(root, itoa(pid), "fd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:["+inode+"]", filepath.Join(dir, itoa(fd))); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
