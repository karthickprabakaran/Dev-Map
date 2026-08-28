package render

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/redact"
)

// Inspect renders everything known about one service.
func (t *Terminal) Inspect(snap *model.Snapshot, svc *model.Service, matchedPort int) error {
	s := t.Style

	if matchedPort > 0 {
		t.section("PORT")
		proto := "tcp"
		for _, ep := range svc.Endpoints {
			if ep.Port == matchedPort {
				proto = string(ep.Protocol.Base())
				break
			}
		}
		t.field("", fmt.Sprintf("%s/%s", s.Cyan(strconv.Itoa(matchedPort)), proto))
	}

	t.section("SERVICE")
	t.field("Name", s.Bold(svc.Name))
	t.field("Ports", portsOf(svc.Ports()))
	if svc.Application != "" {
		t.field("Application", svc.Application)
	}
	if svc.Project != "" && svc.Project != svc.Application {
		t.field("Project", svc.Project)
	}
	if svc.WorkingDir != "" {
		t.field("Directory", svc.WorkingDir)
	}

	if proc := svc.Process; proc != nil {
		t.section("PROCESS")
		t.field("PID", strconv.Itoa(proc.PID))
		t.field("Name", proc.Name)
		if proc.PPID > 0 {
			t.field("Parent", parentDescription(snap, proc.PPID))
		}
		if proc.Runtime != "" {
			runtime := string(proc.Runtime)
			if proc.RuntimeVersion != "" {
				runtime += " " + proc.RuntimeVersion
			}
			t.field("Runtime", runtime)
		}
		if proc.User != "" {
			t.field("User", proc.User)
		}
		if !proc.StartTime.IsZero() {
			t.field("Started", proc.StartTime.Format("2006-01-02 15:04:05"))
		}
		if proc.Executable != "" {
			t.field("Executable", proc.Executable)
		}
		if proc.Command != "" {
			t.field("Command", proc.Command)
		}
	}

	t.section("CLASSIFICATION")
	label := svc.Type.Display()
	if svc.Framework != "" {
		label += " (" + svc.Framework + ")"
	}
	t.field("", fmt.Sprintf("%s  %s", s.Bold(label), s.Confidence(svc.Confidence)))
	if len(svc.Evidence) > 0 {
		t.println()
		t.renderEvidence(svc.Evidence, "  ")
	}

	t.section("DEPENDENCIES")
	if len(svc.Dependencies) == 0 {
		t.field("", s.Gray("none discovered"))
	}
	for _, dep := range svc.Dependencies {
		name := dep.TargetName
		port := 0
		if target := snap.Service(dep.Target); target != nil {
			name = target.Name
			port = target.PrimaryPort()
		}
		line := fmt.Sprintf("%s %s", s.Arrow(), name)
		if port > 0 {
			line += s.Cyan(fmt.Sprintf(" :%d", port))
		}
		if dep.Protocol != "" {
			line += s.Gray(" " + dep.Protocol)
		}
		t.printf("  %s  %s\n", pad(line, 34), s.Confidence(dep.Confidence))
		t.renderEvidence(dep.Evidence, "      ")
	}

	if dependents := dependentsOf(snap, svc.ID); len(dependents) > 0 {
		t.section("DEPENDED ON BY")
		for _, name := range dependents {
			t.field("", name)
		}
	}

	t.section("CONTAINER")
	if svc.Container == nil {
		t.field("", s.Gray("not containerized"))
	} else {
		c := svc.Container
		t.field("Name", c.Name)
		t.field("ID", c.ShortID())
		t.field("Image", c.Image)
		t.field("State", c.Status)
		if c.PID > 0 {
			t.field("Host PID", strconv.Itoa(c.PID))
		}
		if len(c.Networks) > 0 {
			t.field("Networks", strings.Join(c.Networks, ", "))
		}
		for _, p := range c.Ports {
			t.field("Publishes", fmt.Sprintf("host :%d -> container :%d/%s", p.HostPort, p.ContainerPort, p.Protocol))
		}
		for _, m := range c.Mounts {
			t.field("Mount", fmt.Sprintf("%s -> %s (%s)", m.Source, m.Destination, m.Type))
		}
		if compose := c.ComposeProject(); compose != "" {
			t.field("Compose", compose+"/"+c.ComposeService())
		}
	}

	if t.Verbose {
		t.renderEnvironment(svc)
	}
	t.println()
	return t.err
}

// renderEnvironment prints the configuration variables that describe the
// topology. Only address-shaped variables are shown and every value passes
// through redaction, because this is exactly where credentials live.
func (t *Terminal) renderEnvironment(svc *model.Service) {
	env := map[string]string{}
	if svc.Process != nil {
		for k, v := range svc.Process.Env {
			env[k] = v
		}
	}
	if svc.Container != nil {
		for k, v := range svc.Container.Env {
			env[k] = v
		}
	}
	if len(env) == 0 {
		return
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if isTopologyKey(k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	sort.Strings(keys)
	t.section("CONFIGURATION")
	for _, k := range keys {
		t.field(k, redact.Value(k, env[k]))
	}
}

// isTopologyKey reports whether a variable name is one that describes where
// other services live.
func isTopologyKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, suffix := range []string{"_URL", "_URI", "_HOST", "_PORT", "_ADDR", "_ADDRESS", "_ENDPOINT", "_DSN", "_BROKER", "_BROKERS"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	switch upper {
	case "PORT", "DATABASE_URL", "REDIS_URL", "DSN", "NODE_ENV":
		return true
	}
	return false
}

func (t *Terminal) section(name string) {
	t.println()
	t.println(t.Style.Bold(name))
}

func (t *Terminal) field(name, value string) {
	if name == "" {
		t.printf("  %s\n", value)
		return
	}
	t.printf("  %s  %s\n", pad(t.Style.Gray(name), 12), value)
}

func parentDescription(snap *model.Snapshot, ppid int) string {
	if parent := snap.ProcessByPID(ppid); parent != nil {
		return fmt.Sprintf("%d (%s)", ppid, parent.Name)
	}
	return strconv.Itoa(ppid)
}

// dependentsOf lists the services that depend on the given service, which
// answers "what breaks if I stop this".
func dependentsOf(snap *model.Snapshot, id string) []string {
	var out []string
	for i := range snap.Services {
		for _, dep := range snap.Services[i].Dependencies {
			if dep.Target == id {
				out = append(out, snap.Services[i].Name)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
