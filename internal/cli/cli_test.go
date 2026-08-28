package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func testSnapshot() *model.Snapshot {
	return &model.Snapshot{
		Processes: []model.Process{{PID: 4242, Name: "sleep"}},
		Services: []model.Service{
			{ID: "svc:host:18292", Name: "shop-api", Type: model.ServiceBackend,
				Process:   &model.Process{PID: 18292, Name: "node"},
				Endpoints: []model.Endpoint{{Port: 8080}}},
			{ID: "svc:docker:shop-postgres", Name: "postgres", Type: model.ServiceDatabase,
				Container: &model.Container{Name: "shop-postgres", PID: 28391},
				Endpoints: []model.Endpoint{{Port: 5432}}},
		},
	}
}

// A number means the thing the developer is looking at: the port if something
// is serving it, otherwise the process.
func TestResolveTargetPrefersPortOverPID(t *testing.T) {
	snap := testSnapshot()
	svc, port, err := resolveTarget(snap, "8080")
	if err != nil {
		t.Fatal(err)
	}
	if svc.Name != "shop-api" || port != 8080 {
		t.Errorf("resolved to %q on port %d", svc.Name, port)
	}

	svc, port, err = resolveTarget(snap, "18292")
	if err != nil {
		t.Fatal(err)
	}
	if svc.Name != "shop-api" || port != 0 {
		t.Errorf("resolved to %q on port %d, want a pid match", svc.Name, port)
	}
}

func TestResolveTargetByName(t *testing.T) {
	snap := testSnapshot()
	for _, arg := range []string{"postgres", "POSTGRES", "postg"} {
		svc, _, err := resolveTarget(snap, arg)
		if err != nil {
			t.Fatalf("resolveTarget(%q): %v", arg, err)
		}
		if svc.Name != "postgres" {
			t.Errorf("resolveTarget(%q) = %q", arg, svc.Name)
		}
	}
}

// The errors are the interface too: they must say what was and was not found.
func TestResolveTargetErrors(t *testing.T) {
	snap := testSnapshot()
	cases := []struct{ arg, want string }{
		{"9999", "nothing is listening on port 9999"},
		{"4242", "holds no listening socket"},
		{"nosuchthing", `no service matches "nosuchthing"`},
	}
	for _, c := range cases {
		_, _, err := resolveTarget(snap, c.arg)
		if err == nil {
			t.Fatalf("resolveTarget(%q) succeeded", c.arg)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("resolveTarget(%q) error = %q, want it to mention %q", c.arg, err, c.want)
		}
	}
}

func TestExecuteVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	SetVersion("1.2.3")
	if code := Execute(context.Background(), []string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "devmap 1.2.3" {
		t.Errorf("output = %q", got)
	}
}

func TestExecuteReportsBadArguments(t *testing.T) {
	cases := [][]string{
		{"why", "not-a-port"},
		{"why", "70000"},
		{"graph", "--format", "hieroglyphs"},
		{"nosuchcommand"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), args, &stdout, &stderr)
		if code == 0 {
			t.Errorf("Execute(%v) succeeded, want a non-zero exit", args)
		}
		if stderr.Len() == 0 {
			t.Errorf("Execute(%v) failed without explaining why", args)
		}
	}
}

func TestExecuteHelpListsTheKillerCommands(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Execute(context.Background(), []string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	out := stdout.String()
	for _, want := range []string{"ports", "inspect", "why", "graph", "watch", "doctor", "--json"} {
		if !strings.Contains(out, want) {
			t.Errorf("help does not mention %q:\n%s", want, out)
		}
	}
}
