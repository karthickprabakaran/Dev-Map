package process

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/sysexec"
)

// PS discovers processes through ps(1) and lsof(1). It is the macOS
// implementation and the portable fallback for BSD-like systems.
//
// The native route on Darwin is proc_pidinfo, which needs cgo; ps gives the
// same fields today behind the same Provider interface, so swapping in a
// native source later is a change confined to this file.
type PS struct {
	Runner     sysexec.Runner
	lookupUser func(uid string) string

	// envSupported records whether this system exposes process environments.
	// Recent macOS releases do not, and re-asking every pass would cost a
	// subprocess for an answer that will not change.
	envSupported *bool
	degraded     string
}

// NewPS returns a ps-backed process provider.
func NewPS() *PS {
	return &PS{Runner: sysexec.System, lookupUser: defaultLookupUser}
}

// Name implements Provider.
func (p *PS) Name() string { return "process/ps" }

// Degraded implements Provider.
func (p *PS) Degraded() string { return p.degraded }

func (p *PS) runner() sysexec.Runner {
	if p.Runner == nil {
		return sysexec.System
	}
	return p.Runner
}

// ListProcesses implements Provider.
//
// Two ps invocations are used rather than one: both comm and args can contain
// spaces, and only a trailing field can be parsed unambiguously, so each gets
// to be last in its own call and the results are joined on pid.
func (p *PS) ListProcesses(ctx context.Context) ([]model.Process, error) {
	meta, err := p.runner().Run(ctx, "ps", "-axo", "pid=,ppid=,uid=,lstart=,comm=")
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	procs, err := parsePSMeta(bytes.NewReader(meta), p.userName)
	if err != nil {
		return nil, err
	}
	if args, err := p.runner().Run(ctx, "ps", "-axo", "pid=,args="); err == nil {
		applyPSArgs(procs, parsePSArgs(bytes.NewReader(args)))
	}
	out := make([]model.Process, 0, len(procs))
	for _, proc := range procs {
		proc.Runtime, proc.RuntimeVersion = DetectRuntime(*proc)
		out = append(out, *proc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

// GetProcess implements Provider.
func (p *PS) GetProcess(ctx context.Context, pid int) (*model.Process, error) {
	all, err := p.ListProcesses(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].PID != pid {
			continue
		}
		found := all[i]
		enriched, err := p.Enrich(ctx, []model.Process{found}, Options{WorkingDirs: true})
		if err == nil && len(enriched) == 1 {
			return &enriched[0], nil
		}
		return &found, nil
	}
	return nil, ErrNotFound
}

// Enrich implements Enricher. Working directories come from lsof and
// environments from ps, each queried once for the whole requested set rather
// than once per process.
func (p *PS) Enrich(ctx context.Context, procs []model.Process, opts Options) ([]model.Process, error) {
	if opts.Environment {
		p.enrichEnvironment(ctx, procs, opts)
	}
	if !opts.WorkingDirs {
		return procs, nil
	}
	var pids []string
	for _, proc := range procs {
		if opts.wantsPID(proc.PID) && proc.WorkingDir == "" {
			pids = append(pids, strconv.Itoa(proc.PID))
		}
	}
	if len(pids) == 0 {
		return procs, nil
	}
	// lsof reports only processes the current user owns; missing entries are a
	// permission fact and leave WorkingDir empty.
	out, err := p.runner().Run(ctx, "lsof", "-a", "-d", "cwd", "-F", "pn", "-p", strings.Join(pids, ","))
	if err != nil {
		// Losing working directories costs project detection, not the run.
		return procs, nil //nolint:nilerr // degrading is the intended behaviour
	}
	cwds := parseLsofCwd(bytes.NewReader(out))
	for i := range procs {
		if cwd, ok := cwds[procs[i].PID]; ok && procs[i].WorkingDir == "" {
			procs[i].WorkingDir = cwd
		}
	}
	return procs, nil
}

// enrichEnvironment reads process environments via `ps -E`.
//
// macOS has progressively restricted this: on a hardened system the command
// succeeds and simply returns no environment at all. That case is detected
// once and reported, because silently returning no configuration evidence
// would look identical to a service that has none.
func (p *PS) enrichEnvironment(ctx context.Context, procs []model.Process, opts Options) {
	if p.envSupported != nil && !*p.envSupported {
		return
	}
	var pids []string
	index := map[int]int{}
	for i := range procs {
		if opts.wantsPID(procs[i].PID) && procs[i].Env == nil {
			pids = append(pids, strconv.Itoa(procs[i].PID))
			index[procs[i].PID] = i
		}
	}
	if len(pids) == 0 {
		return
	}
	out, err := p.runner().Run(ctx, "ps", "-Eww", "-o", "pid=,command=", "-p", strings.Join(pids, ","))
	if err != nil {
		p.markEnvUnsupported()
		return
	}
	found := 0
	for pid, line := range parsePSArgs(bytes.NewReader(out)) {
		i, ok := index[pid]
		if !ok {
			continue
		}
		env := parsePSEnv(line, procs[i].Command)
		if len(env) == 0 {
			continue
		}
		procs[i].Env = env
		found++
	}
	supported := found > 0
	p.envSupported = &supported
	if !supported {
		p.markEnvUnsupported()
	}
}

func (p *PS) markEnvUnsupported() {
	no := false
	p.envSupported = &no
	p.degraded = "this system does not expose process environments; configuration evidence is limited to containers"
}

// parsePSEnv separates the environment from the command line in `ps -E`
// output. The command is already known exactly from the plain listing, so the
// environment is whatever follows it — no guessing at where args end.
func parsePSEnv(line, command string) map[string]string {
	var rest string
	switch {
	case command != "" && strings.HasPrefix(line, command):
		rest = strings.TrimSpace(line[len(command):])
	default:
		// Without a known command, fall back to the conventional heuristic:
		// the environment begins at the first NAME=value token.
		idx := envStart(line)
		if idx < 0 {
			return nil
		}
		rest = line[idx:]
	}
	if rest == "" {
		return nil
	}
	env := map[string]string{}
	// Values may contain spaces, so each field either starts a new variable or
	// continues the previous one.
	var lastKey string
	for _, field := range strings.Split(rest, " ") {
		if k, v, ok := strings.Cut(field, "="); ok && isEnvName(k) {
			env[k] = v
			lastKey = k
			continue
		}
		if lastKey != "" {
			env[lastKey] += " " + field
		}
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

func envStart(line string) int {
	offset := 0
	for _, field := range strings.Split(line, " ") {
		if k, _, ok := strings.Cut(field, "="); ok && isEnvName(k) {
			return offset
		}
		offset += len(field) + 1
	}
	return -1
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func (p *PS) userName(uid string) string {
	if p.lookupUser == nil {
		return defaultLookupUser(uid)
	}
	return p.lookupUser(uid)
}

// parsePSMeta parses "pid ppid uid lstart comm" rows. lstart is always five
// whitespace-separated tokens ("Wed Aug 27 21:14:32 2026"), which anchors the
// executable path that follows it however many spaces the path contains.
func parsePSMeta(r io.Reader, lookupUser func(string) string) (map[int]*model.Process, error) {
	procs := map[int]*model.Process{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	users := map[string]string{}
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), " \t")
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		uid := fields[2]
		name, ok := users[uid]
		if !ok {
			name = lookupUser(uid)
			users[uid] = name
		}
		proc := &model.Process{PID: pid, PPID: ppid, User: name}
		proc.StartTime = parsePSTime(strings.Join(fields[3:8], " "))
		// The executable is the remainder of the line after the timestamp.
		if idx := indexAfterFields(line, 8); idx >= 0 {
			proc.Executable = strings.TrimSpace(line[idx:])
			proc.Name = baseName(proc.Executable)
		}
		procs[pid] = proc
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse ps output: %w", err)
	}
	return procs, nil
}

// parsePSArgs parses "pid args" rows, where args is everything after the pid.
func parsePSArgs(r io.Reader) map[int]string {
	out := map[int]string{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		pidStr, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil {
			continue
		}
		out[pid] = strings.TrimSpace(rest)
	}
	return out
}

func applyPSArgs(procs map[int]*model.Process, args map[int]string) {
	for pid, cmd := range args {
		if proc, ok := procs[pid]; ok {
			proc.Command = cmd
			if proc.Name == "" {
				proc.Name = baseName(firstField(cmd))
			}
		}
	}
}

// parseLsofCwd parses `lsof -F pn` output into pid -> working directory.
func parseLsofCwd(r io.Reader) map[int]string {
	out := map[int]string{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	pid := 0
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			if pid != 0 {
				out[pid] = line[1:]
			}
		}
	}
	return out
}

// psTimeLayouts covers the ps lstart formats seen across BSD variants, which
// differ in whether the day of month is space-padded.
var psTimeLayouts = []string{
	"Mon Jan _2 15:04:05 2006",
	"Mon Jan 2 15:04:05 2006",
}

func parsePSTime(s string) time.Time {
	for _, layout := range psTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// indexAfterFields returns the byte offset of the start of field n (0-based).
func indexAfterFields(line string, n int) int {
	field, i := 0, 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			return -1
		}
		if field == n {
			return i
		}
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		field++
	}
	return -1
}

func firstField(s string) string {
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return s
}
