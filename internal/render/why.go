package render

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Why explains who holds a port and why DevMap believes what it says about
// them. It is the answer to the question a developer actually arrives with:
// something is already on this port and they need to know what, why, and what
// to do about it.
func (t *Terminal) Why(snap *model.Snapshot, port int) error {
	s := t.Style
	owners := snap.ServicesOnPort(port)

	if len(owners) == 0 {
		t.println(fmt.Sprintf("Port %s is free.", s.Cyan(strconv.Itoa(port))))
		t.println()
		t.println(s.Gray("Nothing on this machine is listening on it."))
		t.renderProviderNotes(snap)
		return t.err
	}

	if len(owners) > 1 {
		t.println(s.Yellow(fmt.Sprintf("Port %d is occupied by %d services.", port, len(owners))))
		t.println(s.Gray("Two listeners on one port usually means one is bound to a specific address and the other to the wildcard."))
	} else {
		t.println(fmt.Sprintf("Port %s is occupied.", s.Cyan(strconv.Itoa(port))))
	}

	for _, svc := range owners {
		t.whyService(snap, svc, port)
	}
	t.renderProviderNotes(snap)
	return t.err
}

func (t *Terminal) whyService(snap *model.Snapshot, svc *model.Service, port int) {
	s := t.Style

	t.section("PROCESS")
	switch {
	case svc.Process != nil:
		t.field("", s.Bold(svc.Process.Name))
		t.field("PID", strconv.Itoa(svc.Process.PID))
		if svc.Process.User != "" {
			t.field("User", svc.Process.User)
		}
		if !svc.Process.StartTime.IsZero() {
			t.field("Started", svc.Process.StartTime.Format("15:04:05"))
		}
		if svc.Process.Command != "" {
			t.field("Command", svc.Process.Command)
		}
		if svc.Process.WorkingDir != "" {
			t.field("Directory", svc.Process.WorkingDir)
		}
	case svc.Container != nil:
		t.field("", s.Bold(svc.Container.Name)+s.Gray(" (inside a container)"))
		if svc.Container.PID > 0 {
			t.field("Host PID", strconv.Itoa(svc.Container.PID))
		}
	default:
		t.field("", s.Yellow("not visible to this user"))
		t.field("", s.Gray("Re-run with sudo to see which process holds this port."))
	}

	if svc.Application != "" || svc.Project != "" {
		t.section("APPLICATION")
		if svc.Application != "" {
			t.field("", s.Bold(svc.Application))
		}
		if svc.Project != "" && svc.Project != svc.Application {
			t.field("Project", svc.Project)
		}
	}

	t.section("WHAT IT IS")
	label := svc.Type.Display()
	if svc.Framework != "" {
		label += " (" + svc.Framework + ")"
	}
	t.field("", fmt.Sprintf("%s  %s", s.Bold(label), s.Confidence(svc.Confidence)))
	t.println()
	t.renderEvidence(svc.Evidence, "  ")

	if len(svc.Dependencies) > 0 {
		t.section("IT TALKS TO")
		for _, dep := range svc.Dependencies {
			name := dep.TargetName
			targetPort := 0
			if target := snap.Service(dep.Target); target != nil {
				name = target.Name
				targetPort = target.PrimaryPort()
			}
			line := fmt.Sprintf("%s %s", s.Arrow(), name)
			if targetPort > 0 {
				line += s.Cyan(fmt.Sprintf(" :%d", targetPort))
			}
			t.printf("  %s  %s\n", pad(line, 30), s.Confidence(dep.Confidence))
		}
	}

	if dependents := dependentsOf(snap, svc.ID); len(dependents) > 0 {
		t.section("STOPPING IT AFFECTS")
		t.field("", strings.Join(dependents, ", "))
	}

	t.section("CONTAINER")
	if svc.Container == nil {
		t.field("", s.Gray("no"))
	} else {
		t.field("", fmt.Sprintf("%s  %s", svc.Container.Name, s.Gray(svc.Container.Image)))
	}

	t.section("TO FREE THE PORT")
	t.field("", s.Bold(freeCommand(svc)))
	t.println()
}

// freeCommand suggests how to release the port, matching the suggestion to how
// the service was started: killing the host process of a container would be
// wrong, and the container runtime would restart it anyway.
func freeCommand(svc *model.Service) string {
	if svc.Container != nil {
		return "docker stop " + svc.Container.Name
	}
	if svc.Process != nil {
		return "kill " + strconv.Itoa(svc.Process.PID)
	}
	return "sudo lsof -nP -iTCP -sTCP:LISTEN | grep " + strconv.Itoa(primaryPortOf(svc))
}

func primaryPortOf(svc *model.Service) int {
	if svc == nil {
		return 0
	}
	return svc.PrimaryPort()
}
