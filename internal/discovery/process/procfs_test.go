package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// fakeProc writes a minimal but faithful procfs tree so the Linux provider can
// be exercised anywhere.
type fakeProc struct {
	pid     int
	comm    string
	ppid    int
	starts  int64
	cmdline []string
	uid     string
	cwd     string
	environ []string
}

func writeProcFS(t *testing.T, procs []fakeProc) string {
	t.Helper()
	root := t.TempDir()
	// btime anchors the per-process start-time offsets.
	write(t, filepath.Join(root, "stat"), "cpu  1 2 3\nbtime 1700000000\nprocesses 12345\n")
	for _, p := range procs {
		dir := filepath.Join(root, fmt.Sprint(p.pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Fields after the parenthesised command: state, ppid, then the rest
		// up to starttime at field 22.
		fields := make([]string, 20)
		for i := range fields {
			fields[i] = "0"
		}
		fields[0] = "S"
		fields[1] = fmt.Sprint(p.ppid)
		fields[19] = fmt.Sprint(p.starts)
		line := fmt.Sprintf("%d (%s)", p.pid, p.comm)
		for _, f := range fields {
			line += " " + f
		}
		write(t, filepath.Join(dir, "stat"), line+"\n")
		write(t, filepath.Join(dir, "status"), "Name:\t"+p.comm+"\nUid:\t"+p.uid+"\t"+p.uid+"\t"+p.uid+"\t"+p.uid+"\n")
		write(t, filepath.Join(dir, "cmdline"), joinNul(p.cmdline))
		if p.environ != nil {
			write(t, filepath.Join(dir, "environ"), joinNul(p.environ))
		}
		if p.cwd != "" {
			if err := os.Symlink(p.cwd, filepath.Join(dir, "cwd")); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func joinNul(parts []string) string {
	out := ""
	for _, p := range parts {
		out += p + "\x00"
	}
	return out
}

func TestProcFSListProcesses(t *testing.T) {
	root := writeProcFS(t, []fakeProc{
		{pid: 1, comm: "systemd", ppid: 0, starts: 0, cmdline: []string{"/sbin/init"}, uid: "0"},
		{pid: 18292, comm: "node", ppid: 901, starts: 12000, cmdline: []string{"node", "server.js"}, uid: "1000",
			cwd: "/projects/api", environ: []string{"DATABASE_URL=postgres://localhost:5432/app", "PATH=/usr/bin"}},
	})
	provider := NewProcFS(root)
	provider.lookupUser = func(uid string) string {
		if uid == "1000" {
			return "dev"
		}
		return "root"
	}

	procs, err := provider.ListProcesses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 2 {
		t.Fatalf("got %d processes, want 2", len(procs))
	}

	node := procs[1]
	if node.PID != 18292 || node.PPID != 901 {
		t.Errorf("process = %+v", node)
	}
	if node.Command != "node server.js" {
		t.Errorf("Command = %q", node.Command)
	}
	if node.User != "dev" {
		t.Errorf("User = %q", node.User)
	}
	if node.Runtime != model.RuntimeNode {
		t.Errorf("Runtime = %q", node.Runtime)
	}
	// starttime is in USER_HZ ticks since boot: 12000 / 100 = 120 seconds.
	if got := node.StartTime.Unix(); got != 1700000120 {
		t.Errorf("StartTime = %d, want 1700000120", got)
	}
}

func TestProcFSEnrich(t *testing.T) {
	root := writeProcFS(t, []fakeProc{
		{pid: 18292, comm: "node", cmdline: []string{"node", "server.js"}, uid: "1000",
			cwd: "/projects/api", environ: []string{"DATABASE_URL=postgres://localhost:5432/app"}},
		{pid: 18450, comm: "node", cmdline: []string{"next", "dev"}, uid: "1000"},
	})
	provider := NewProcFS(root)
	provider.lookupUser = func(string) string { return "dev" }

	procs, err := provider.ListProcesses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Enrichment is scoped to the pids that matter, so the untouched process
	// must come back without a working directory.
	procs, err = provider.Enrich(context.Background(), procs, Options{
		WorkingDirs: true, Environment: true, PIDs: []int{18292},
	})
	if err != nil {
		t.Fatal(err)
	}
	if procs[0].WorkingDir != "/projects/api" {
		t.Errorf("WorkingDir = %q", procs[0].WorkingDir)
	}
	if procs[0].Env["DATABASE_URL"] == "" {
		t.Error("environment was not read")
	}
	if procs[1].WorkingDir != "" {
		t.Errorf("pid 18450 was enriched despite not being requested: %q", procs[1].WorkingDir)
	}
}

func TestParseProcStatHandlesCommandsWithSpacesAndParens(t *testing.T) {
	line := "1234 (my (weird) app) S 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 9876 0 0"
	comm, ppid, starts := parseProcStat(line)
	if comm != "my (weird) app" {
		t.Errorf("comm = %q", comm)
	}
	if ppid != 1 {
		t.Errorf("ppid = %d, want 1", ppid)
	}
	if starts != 9876 {
		t.Errorf("starttime = %d, want 9876", starts)
	}
}

func TestProcFSGetProcessMissing(t *testing.T) {
	provider := NewProcFS(writeProcFS(t, nil))
	if _, err := provider.GetProcess(context.Background(), 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProcess() error = %v, want ErrNotFound", err)
	}
}
