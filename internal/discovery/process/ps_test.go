package process

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/sysexec"
)

func psFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ps", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestParsePSMeta(t *testing.T) {
	procs, err := parsePSMeta(strings.NewReader(string(psFixture(t, "meta.txt"))), func(uid string) string {
		if uid == "501" {
			return "dev"
		}
		return "root"
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 6 {
		t.Fatalf("got %d processes, want 6", len(procs))
	}

	node := procs[18292]
	if node == nil {
		t.Fatal("pid 18292 is missing")
	}
	if node.PPID != 901 || node.User != "dev" || node.Name != "node" {
		t.Errorf("process = %+v", node)
	}
	if node.StartTime.IsZero() {
		t.Error("StartTime was not parsed")
	}
	if got, want := node.StartTime.Format("15:04:05"), "21:14:32"; got != want {
		t.Errorf("StartTime = %s, want %s", got, want)
	}

	// The executable path may contain spaces; the fixed-width timestamp is
	// what anchors the end of the columns before it.
	arc := procs[80226]
	if arc == nil || !strings.HasSuffix(arc.Executable, "MacOS/Arc Helper") {
		t.Errorf("executable with spaces = %q", arc.Executable)
	}
	if arc.Name != "Arc Helper" {
		t.Errorf("Name = %q, want %q", arc.Name, "Arc Helper")
	}
}

func TestParsePSArgs(t *testing.T) {
	args := parsePSArgs(strings.NewReader(string(psFixture(t, "args.txt"))))
	if got := args[18450]; got != "next dev" {
		t.Errorf("args[18450] = %q", got)
	}
	if got := args[28391]; got != "postgres -D /var/lib/postgresql/data" {
		t.Errorf("args[28391] = %q", got)
	}
}

func TestParsePSEnv(t *testing.T) {
	line := "18292 node server.js DATABASE_URL=postgres://shop:hunter2@localhost:5432/shop NODE_ENV=development"
	// The command is known exactly, so the split needs no guessing.
	env := parsePSEnv(strings.TrimPrefix(line, "18292 "), "node server.js")
	if got := env["DATABASE_URL"]; got != "postgres://shop:hunter2@localhost:5432/shop" {
		t.Errorf("DATABASE_URL = %q", got)
	}
	if got := env["NODE_ENV"]; got != "development" {
		t.Errorf("NODE_ENV = %q", got)
	}
	if _, leaked := env["server.js"]; leaked {
		t.Error("a command argument was parsed as an environment variable")
	}
}

func TestParsePSEnvHandlesValuesWithSpaces(t *testing.T) {
	env := parsePSEnv("MESSAGE=hello there friend PATH=/usr/bin", "")
	if got := env["MESSAGE"]; got != "hello there friend" {
		t.Errorf("MESSAGE = %q", got)
	}
	if got := env["PATH"]; got != "/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
}

func TestParseLsofCwd(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "lsof", "cwd.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cwds := parseLsofCwd(strings.NewReader(string(raw)))
	if got := cwds[18292]; got != "/Users/dev/projects/shop/api" {
		t.Errorf("cwd[18292] = %q", got)
	}
	if got := cwds[18450]; got != "/Users/dev/projects/shop/web" {
		t.Errorf("cwd[18450] = %q", got)
	}
}

func TestPSListProcesses(t *testing.T) {
	calls := 0
	provider := &PS{
		lookupUser: func(uid string) string { return "dev" },
		Runner: sysexec.RunnerFunc(func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls++
			for _, a := range args {
				if strings.Contains(a, "args=") {
					return psFixture(t, "args.txt"), nil
				}
			}
			return psFixture(t, "meta.txt"), nil
		}),
	}
	procs, err := provider.ListProcesses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 6 {
		t.Fatalf("got %d processes, want 6", len(procs))
	}
	// Results must be ordered by pid so that output is stable between runs.
	for i := 1; i < len(procs); i++ {
		if procs[i-1].PID > procs[i].PID {
			t.Fatalf("processes are not sorted by pid: %d before %d", procs[i-1].PID, procs[i].PID)
		}
	}
	for _, p := range procs {
		if p.PID == 18292 {
			if p.Command != "node server.js" {
				t.Errorf("Command = %q", p.Command)
			}
			if p.Runtime != model.RuntimeNode {
				t.Errorf("Runtime = %q, want nodejs", p.Runtime)
			}
		}
	}
}

// A system that withholds environments must say so, since an empty
// environment is otherwise indistinguishable from a service that has none.
func TestPSReportsMissingEnvironmentSupport(t *testing.T) {
	provider := &PS{
		lookupUser: func(string) string { return "dev" },
		Runner: sysexec.RunnerFunc(func(_ context.Context, name string, args ...string) ([]byte, error) {
			for _, a := range args {
				if strings.Contains(a, "command=") {
					// ps -E succeeds but returns the command line only.
					return []byte("18292 node server.js\n"), nil
				}
			}
			return nil, nil
		}),
	}
	procs := []model.Process{{PID: 18292, Command: "node server.js"}}
	if _, err := provider.Enrich(context.Background(), procs, Options{Environment: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(provider.Degraded(), "does not expose process environments") {
		t.Errorf("Degraded() = %q", provider.Degraded())
	}
}

func TestDetectRuntime(t *testing.T) {
	cases := []struct {
		process model.Process
		runtime model.Runtime
		version string
	}{
		{model.Process{Name: "node", Executable: "/usr/local/bin/node"}, model.RuntimeNode, ""},
		{model.Process{Name: "python3.12", Executable: "/usr/bin/python3.12"}, model.RuntimePython, "3.12"},
		{model.Process{Name: "java", Command: "java -jar app.jar"}, model.RuntimeJava, ""},
		{model.Process{Name: "postgres"}, model.RuntimeUnknown, ""},
		{model.Process{Command: "/usr/bin/uvicorn app:main"}, model.RuntimePython, ""},
	}
	for _, c := range cases {
		runtime, version := DetectRuntime(c.process)
		if runtime != c.runtime || version != c.version {
			t.Errorf("DetectRuntime(%q) = %q %q, want %q %q", c.process.Name, runtime, version, c.runtime, c.version)
		}
	}
}
