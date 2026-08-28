package render

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Terminal renders a snapshot for a human reader.
type Terminal struct {
	Out   io.Writer
	Style *Style
	// Verbose adds evidence and confidence to views that omit them by
	// default. The default view stays compact; detail is available on request.
	Verbose bool
	// ShowAll expands the sections the overview summarizes, chiefly the long
	// tail of unidentified system daemons.
	ShowAll bool

	// err records the first write failure. Output is written a line at a time
	// and there is nothing useful to do mid-render when the far end of a pipe
	// closes, so the failure is carried to the end and returned there — which
	// is what lets `devmap | head` exit quietly instead of silently.
	err error
}

// NewTerminal returns a renderer writing to w with a style suited to it.
func NewTerminal(w io.Writer) *Terminal {
	return &Terminal{Out: w, Style: StyleFor(w)}
}

func (t *Terminal) printf(format string, args ...any) {
	if _, err := fmt.Fprintf(t.Out, format, args...); err != nil && t.err == nil {
		t.err = err
	}
}

func (t *Terminal) println(args ...any) {
	if _, err := fmt.Fprintln(t.Out, args...); err != nil && t.err == nil {
		t.err = err
	}
}

// Err returns the first write failure, if any.
func (t *Terminal) Err() error { return t.err }

// Overview renders the default view: what is running, grouped the way a
// developer thinks about it.
func (t *Terminal) Overview(snap *model.Snapshot) error {
	s := t.Style
	t.println(s.Bold("DEVMAP") + s.Gray("  local runtime topology"))
	t.println()

	apps, infra, other := groupServices(snap.Services)

	if len(apps) > 0 {
		t.println(s.Bold("APPLICATIONS"))
		t.println()
		t.renderApplications(snap, apps)
	}

	if len(infra) > 0 {
		t.println(s.Bold("INFRASTRUCTURE"))
		t.println()
		t.renderFlat(infra)
		t.println()
	}

	if len(other) > 0 {
		t.println(s.Bold("OTHER"))
		t.println()
		if t.ShowAll {
			t.renderFlat(other)
		} else {
			// The tail of a real machine is system daemons the tool cannot
			// classify. They are counted rather than listed, so the overview
			// stays readable without pretending they are not there.
			t.printf("  %s\n", s.Gray(fmt.Sprintf(
				"%s listening with no identifiable project — devmap ports, or --all, to list them",
				plural(len(other), "process", "processes"))))
		}
		t.println()
	}

	if len(snap.Services) == 0 {
		t.println(s.Gray("No listening services were discovered."))
		t.println()
	}

	t.renderSummary(snap)
	t.renderProviderNotes(snap)
	return t.err
}

// renderApplications prints application-grouped services with their
// dependencies nested underneath, which is the shape of the architecture.
func (t *Terminal) renderApplications(snap *model.Snapshot, groups []serviceGroup) {
	s := t.Style
	for _, group := range groups {
		if group.name == "" {
			// Services with no detectable project have nothing to nest under,
			// so a table reads better than a one-item tree.
			t.renderFlat(group.services)
			t.println()
			continue
		}
		t.println(s.Blue(group.name))
		for i, svc := range group.services {
			last := i == len(group.services)-1 && len(svc.Dependencies) == 0
			t.printf("  %s %s\n", s.Branch(last), t.serviceHeadline(svc))
			t.renderDependencies(snap, svc, "  "+continuation(s, i == len(group.services)-1))
		}
		t.println()
	}
}

// serviceHeadline is the one-line description of a service.
func (t *Terminal) serviceHeadline(svc model.Service) string {
	s := t.Style
	parts := []string{
		pad(s.Bold(svc.Name), 16),
		pad(t.typeLabel(svc), 22),
		pad(s.Cyan(portList(svc)), 8),
		pad(svc.ProcessName(), 12),
		s.Gray(string(svc.Source)),
	}
	return strings.TrimRight(strings.Join(parts, " "), " ")
}

// typeLabel combines the service type with the framework that identified it,
// since "backend" and "backend (express)" carry different amounts of insight.
func (t *Terminal) typeLabel(svc model.Service) string {
	label := svc.Type.Display()
	if svc.Framework != "" && svc.Framework != label {
		label += " · " + svc.Framework
	}
	if t.Style != nil && !t.Style.Unicode {
		label = strings.ReplaceAll(label, " · ", " / ")
	}
	if svc.Type == model.ServiceUnknown {
		return t.Style.Gray(label)
	}
	return label
}

func (t *Terminal) renderDependencies(snap *model.Snapshot, svc model.Service, indent string) {
	s := t.Style
	for i, dep := range svc.Dependencies {
		target := snap.Service(dep.Target)
		name := dep.TargetName
		port := 0
		if target != nil {
			name = target.Name
			port = target.PrimaryPort()
		}
		if name == "" {
			name = dep.Target
		}
		line := indent + "  " + s.DependencyBranch(i == len(svc.Dependencies)-1)
		detail := name
		// A disambiguated name already carries its port; repeating it would
		// render "node:5432 :5432".
		if port > 0 && !strings.HasSuffix(name, fmt.Sprintf(":%d", port)) {
			detail += s.Cyan(fmt.Sprintf(" :%d", port))
		}
		if dep.Protocol != "" {
			detail += s.Gray(" " + dep.Protocol)
		}
		t.printf("%s %s  %s\n", line, pad(detail, 28), s.Confidence(dep.Confidence))
		if t.Verbose {
			t.renderEvidence(dep.Evidence, indent+"       ")
		}
	}
}

func (t *Terminal) renderFlat(services []model.Service) {
	s := t.Style
	tbl := newTable(s, "SERVICE", "TYPE", "PORT", "PROCESS", "SOURCE", "DETAIL")
	tbl.indent = "  "
	for _, svc := range services {
		tbl.add(
			s.Bold(svc.Name),
			t.typeLabel(svc),
			s.Cyan(portList(svc)),
			svc.ProcessName(),
			s.Gray(string(svc.Source)),
			s.Gray(detailOf(svc)),
		)
	}
	_ = tbl.render(t.Out)
}

func (t *Terminal) renderSummary(snap *model.Snapshot) {
	s := t.Style
	containers := 0
	for _, svc := range snap.Services {
		if svc.Container != nil {
			containers++
		}
	}
	summary := fmt.Sprintf("%s, %s",
		plural(len(snap.Services), "service", "services"),
		plural(snap.DependencyCount(), "dependency", "dependencies"))
	if containers > 0 {
		summary += fmt.Sprintf(", %s", plural(containers, "container", "containers"))
	}
	t.println(s.Gray(summary))
}

// renderProviderNotes tells the user what DevMap could not see. Silence about
// a missing provider would let the map look complete when it is not.
func (t *Terminal) renderProviderNotes(snap *model.Snapshot) {
	s := t.Style
	for _, p := range snap.Providers {
		if !p.Available {
			reason := p.Reason
			if reason == "" {
				reason = "unavailable"
			}
			t.println(s.Yellow(fmt.Sprintf("%s: %s", p.Name, reason)))
		}
		if p.Degraded != "" {
			t.println(s.Yellow(p.Name + ": " + p.Degraded))
		}
	}
}

// Ports renders the port table.
func (t *Terminal) Ports(snap *model.Snapshot) error {
	s := t.Style
	tbl := newTable(s, "PORT", "PROTO", "ADDRESS", "PID", "PROCESS", "SERVICE", "TYPE", "SOURCE", "CONTAINER")
	type row struct {
		port int
		svc  model.Service
		ep   model.Endpoint
	}
	var rows []row
	for _, svc := range snap.Services {
		for _, ep := range svc.Endpoints {
			rows = append(rows, row{port: ep.Port, svc: svc, ep: ep})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].port < rows[j].port })
	for _, r := range rows {
		pid := ""
		if p := r.svc.PID(); p > 0 {
			pid = strconv.Itoa(p)
		}
		container := ""
		if r.svc.Container != nil {
			container = r.svc.Container.Name
		}
		tbl.add(
			s.Cyan(strconv.Itoa(r.ep.Port)),
			string(r.ep.Protocol.Base()),
			r.ep.Address,
			pid,
			r.svc.ProcessName(),
			s.Bold(r.svc.Name),
			t.typeLabel(r.svc),
			s.Gray(string(r.svc.Source)),
			s.Gray(container),
		)
	}
	if tbl.empty() {
		t.println(s.Gray("No listening ports were discovered."))
		return t.err
	}
	if err := tbl.render(t.Out); err != nil {
		return err
	}
	t.renderProviderNotes(snap)
	return t.err
}

// Processes renders the discovered processes that hold a socket.
func (t *Terminal) Processes(snap *model.Snapshot) error {
	s := t.Style
	tbl := newTable(s, "PID", "PROCESS", "RUNTIME", "PORTS", "SERVICE", "PROJECT", "COMMAND")
	for _, svc := range snap.Services {
		if svc.PID() == 0 {
			continue
		}
		runtime := string(svc.Runtime)
		if svc.RuntimeVersion != "" {
			runtime += " " + svc.RuntimeVersion
		}
		tbl.add(
			strconv.Itoa(svc.PID()),
			svc.ProcessName(),
			runtime,
			s.Cyan(portList(svc)),
			s.Bold(svc.Name),
			svc.Project,
			s.Gray(truncate(commandOf(svc), 48)),
		)
	}
	if tbl.empty() {
		t.println(s.Gray("No processes with listening sockets were discovered."))
		return t.err
	}
	if err := tbl.render(t.Out); err != nil {
		return err
	}
	return t.err
}

func (t *Terminal) renderEvidence(evidence []model.Evidence, indent string) {
	s := t.Style
	for _, e := range evidence {
		t.printf("%s%s %s %s\n",
			indent,
			s.Gray(pad(string(e.Type), 10)),
			e.Detail,
			s.Gray("("+e.Source+", "+formatPercent(e.Confidence)+")"))
	}
}

// serviceGroup is a set of services under one application name.
type serviceGroup struct {
	name     string
	services []model.Service
}

// groupServices splits services into application code, infrastructure and
// everything else. The split is what makes the default view readable: a
// developer wants their own services at the top and the databases they depend
// on listed separately.
func groupServices(services []model.Service) (apps []serviceGroup, infra, other []model.Service) {
	byApp := map[string][]model.Service{}
	var appOrder []string
	for _, svc := range services {
		switch {
		case svc.Type.Infrastructure():
			infra = append(infra, svc)
		case svc.Type == model.ServiceUnknown:
			other = append(other, svc)
		default:
			name := svc.Application
			if name == "" {
				name = svc.Project
			}
			if _, seen := byApp[name]; !seen {
				appOrder = append(appOrder, name)
			}
			byApp[name] = append(byApp[name], svc)
		}
	}
	sort.SliceStable(appOrder, func(i, j int) bool {
		// Unnamed services sort last so that identified applications lead.
		if (appOrder[i] == "") != (appOrder[j] == "") {
			return appOrder[j] == ""
		}
		return appOrder[i] < appOrder[j]
	})
	for _, name := range appOrder {
		apps = append(apps, serviceGroup{name: name, services: byApp[name]})
	}
	return apps, infra, other
}

func continuation(s *Style, last bool) string {
	if last {
		return " "
	}
	return s.Pipe()
}

func portList(svc model.Service) string { return portsOf(svc.Ports()) }

func portsOf(ports []int) string {
	if len(ports) == 0 {
		return ""
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = ":" + strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

func detailOf(svc model.Service) string {
	if svc.Container != nil {
		return svc.Container.Image + "  " + svc.Container.Name
	}
	return informativeDir(svc.WorkingDir)
}

// informativeDir drops working directories that say nothing about a service.
// Most system daemons run from / or from the user's home, and printing that
// only costs the reader a column.
func informativeDir(dir string) string {
	if dir == "" || dir == "/" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err == nil && dir == home {
		return ""
	}
	if err == nil && strings.HasPrefix(dir, home+"/") {
		dir = "~" + dir[len(home):]
	}
	return shortenPath(dir, 46)
}

// shortenPath elides leading directories from a long path, keeping the
// trailing ones, which are the part that identifies a project.
func shortenPath(path string, limit int) string {
	if len(path) <= limit {
		return path
	}
	prefix := ""
	trimmed := path
	if strings.HasPrefix(path, "/") {
		prefix, trimmed = "/", path[1:]
	}
	parts := strings.Split(trimmed, "/")
	for len(parts) > 2 {
		parts = parts[1:]
		if candidate := prefix + "…/" + strings.Join(parts, "/"); len(candidate) <= limit {
			return candidate
		}
	}
	return prefix + "…/" + strings.Join(parts, "/")
}

func commandOf(svc model.Service) string {
	if svc.Process != nil && svc.Process.Command != "" {
		return svc.Process.Command
	}
	if svc.Container != nil {
		return svc.Container.Command
	}
	return ""
}

func formatPercent(c float64) string {
	return strconv.Itoa(int(c*100+0.5)) + "%"
}

// formatConfidence renders a score for display. Anything short of certainty is
// capped at 99%: evidence combines towards 1.0 but never reaches it, and
// printing "100%" would claim a certainty the model does not have.
func formatConfidence(c float64) string {
	percent := int(c*100 + 0.5)
	if percent >= 100 && c < 1 {
		percent = 99
	}
	return strconv.Itoa(percent) + "%"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	if limit <= 1 {
		return s[:limit]
	}
	return s[:limit-1] + "…"
}
