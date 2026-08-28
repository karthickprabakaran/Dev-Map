package process

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// clockTicks is USER_HZ, the unit of the start-time field in /proc/[pid]/stat.
// It is 100 on every mainstream Linux build; reading it properly needs cgo.
const clockTicks = 100

// ProcFS reads processes from a Linux procfs mount. Root is configurable so
// the parser can be exercised against fixtures on any platform.
type ProcFS struct {
	Root string

	// lookupUser resolves a uid to a name. Overridable for tests.
	lookupUser func(uid string) string
	// bootTime caches the machine boot time used to absolutize start times.
	bootTime time.Time
	degraded string
}

// NewProcFS returns a procfs-backed provider rooted at path.
func NewProcFS(root string) *ProcFS {
	return &ProcFS{Root: root, lookupUser: defaultLookupUser}
}

func defaultLookupUser(uid string) string {
	if u, err := user.LookupId(uid); err == nil {
		return u.Username
	}
	return uid
}

// Name implements Provider.
func (p *ProcFS) Name() string { return "process/procfs" }

// Degraded implements Provider.
func (p *ProcFS) Degraded() string { return p.degraded }

func (p *ProcFS) root() string {
	if p.Root == "" {
		return "/proc"
	}
	return p.Root
}

// ListProcesses implements Provider.
func (p *ProcFS) ListProcesses(ctx context.Context) ([]model.Process, error) {
	entries, err := os.ReadDir(p.root())
	if err != nil {
		return nil, fmt.Errorf("read procfs: %w", err)
	}
	boot := p.readBootTime()
	out := make([]model.Process, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		proc, err := p.read(pid, boot)
		if err != nil {
			// Processes exit while we walk /proc; that is normal, not an error.
			continue
		}
		out = append(out, *proc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

// GetProcess implements Provider.
func (p *ProcFS) GetProcess(ctx context.Context, pid int) (*model.Process, error) {
	proc, err := p.read(pid, p.readBootTime())
	if err != nil {
		return nil, err
	}
	p.enrichOne(proc, Options{WorkingDirs: true, Environment: true})
	return proc, nil
}

// Enrich implements Enricher, filling in working directories and (when asked)
// environments for the requested subset of processes.
func (p *ProcFS) Enrich(ctx context.Context, procs []model.Process, opts Options) ([]model.Process, error) {
	wanted, withEnv := 0, 0
	for i := range procs {
		if err := ctx.Err(); err != nil {
			return procs, err
		}
		if !opts.wantsPID(procs[i].PID) {
			continue
		}
		wanted++
		p.enrichOne(&procs[i], opts)
		if len(procs[i].Env) > 0 {
			withEnv++
		}
	}
	// Environments of other users' processes are unreadable. Saying so is
	// what stops a missing DATABASE_URL from looking like an absent one.
	if opts.Environment && wanted > 0 && withEnv == 0 {
		p.degraded = "process environments are not readable; configuration evidence is limited to containers"
	}
	return procs, nil
}

func (p *ProcFS) enrichOne(proc *model.Process, opts Options) {
	dir := filepath.Join(p.root(), strconv.Itoa(proc.PID))
	if opts.WorkingDirs && proc.WorkingDir == "" {
		// /proc/[pid]/cwd is a symlink readable only for our own processes;
		// failure here is a permission fact, not an error worth surfacing.
		if cwd, err := os.Readlink(filepath.Join(dir, "cwd")); err == nil {
			proc.WorkingDir = cwd
		}
	}
	if opts.Environment && proc.Env == nil {
		if env, err := readNulFile(filepath.Join(dir, "environ")); err == nil {
			proc.Env = parseEnviron(env)
		}
	}
}

func (p *ProcFS) read(pid int, boot time.Time) (*model.Process, error) {
	dir := filepath.Join(p.root(), strconv.Itoa(pid))
	statRaw, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return nil, ErrNotFound
	}
	proc := &model.Process{PID: pid}
	comm, ppid, startTicks := parseProcStat(string(statRaw))
	proc.Name = comm
	proc.PPID = ppid
	if !boot.IsZero() && startTicks > 0 {
		proc.StartTime = boot.Add(time.Duration(startTicks) * time.Second / clockTicks)
	}

	if cmdline, err := readNulFile(filepath.Join(dir, "cmdline")); err == nil && len(cmdline) > 0 {
		proc.Command = strings.Join(cmdline, " ")
	}
	if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
		proc.Executable = exe
		if proc.Name == "" {
			proc.Name = baseName(exe)
		}
	}
	if uid, ok := parseProcStatusUID(filepath.Join(dir, "status")); ok {
		proc.User = p.userName(uid)
	}
	proc.Runtime, proc.RuntimeVersion = DetectRuntime(*proc)
	return proc, nil
}

func (p *ProcFS) userName(uid string) string {
	if p.lookupUser == nil {
		return defaultLookupUser(uid)
	}
	return p.lookupUser(uid)
}

func (p *ProcFS) readBootTime() time.Time {
	if !p.bootTime.IsZero() {
		return p.bootTime
	}
	f, err := os.Open(filepath.Join(p.root(), "stat"))
	if err != nil {
		return time.Time{}
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		secs, err := strconv.ParseInt(strings.TrimSpace(line[6:]), 10, 64)
		if err != nil {
			return time.Time{}
		}
		p.bootTime = time.Unix(secs, 0)
		return p.bootTime
	}
	return time.Time{}
}

// parseProcStat extracts the command name, parent pid and start time from a
// /proc/[pid]/stat line. The command sits in parentheses and may itself
// contain spaces and parentheses, so the fields after it are located from the
// last closing parenthesis rather than by splitting the whole line.
func parseProcStat(line string) (comm string, ppid int, startTicks int64) {
	nameStart := strings.IndexByte(line, '(')
	nameEnd := strings.LastIndexByte(line, ')')
	if nameStart < 0 || nameEnd < nameStart {
		return "", 0, 0
	}
	comm = line[nameStart+1 : nameEnd]
	fields := strings.Fields(line[nameEnd+1:])
	// fields[0] is state (field 3); ppid is field 4, starttime is field 22.
	if len(fields) > 1 {
		ppid, _ = strconv.Atoi(fields[1])
	}
	if len(fields) > 19 {
		startTicks, _ = strconv.ParseInt(fields[19], 10, 64)
	}
	return comm, ppid, startTicks
}

func parseProcStatusUID(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(line[4:])
		if len(fields) == 0 {
			return "", false
		}
		return fields[0], true
	}
	return "", false
}

// readNulFile reads a NUL-separated procfs file into its parts.
func readNulFile(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

func parseEnviron(entries []string) map[string]string {
	env := make(map[string]string, len(entries))
	for _, e := range entries {
		if k, v, ok := strings.Cut(e, "="); ok {
			env[k] = v
		}
	}
	return env
}
