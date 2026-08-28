package topology

import (
	"fmt"
	"sort"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// EventKind is the sort of change observed between two snapshots.
type EventKind string

const (
	// EventServiceStarted marks a service that appeared.
	EventServiceStarted EventKind = "service_started"
	// EventServiceStopped marks a service that disappeared.
	EventServiceStopped EventKind = "service_stopped"
	// EventPortOpened marks a new listening port on an existing service.
	EventPortOpened EventKind = "port_opened"
	// EventPortClosed marks a port an existing service stopped listening on.
	EventPortClosed EventKind = "port_closed"
	// EventDependencyAdded marks a newly detected relationship.
	EventDependencyAdded EventKind = "dependency_added"
	// EventDependencyLost marks a relationship that is no longer visible.
	EventDependencyLost EventKind = "dependency_lost"
	// EventReclassified marks a service whose type changed as evidence grew.
	EventReclassified EventKind = "reclassified"
)

// Added reports whether an event represents something appearing.
func (k EventKind) Added() bool {
	switch k {
	case EventServiceStarted, EventPortOpened, EventDependencyAdded:
		return true
	}
	return false
}

// Event is one change between two snapshots.
type Event struct {
	Kind    EventKind `json:"kind"`
	Service string    `json:"service"`
	Detail  string    `json:"detail"`
}

// Diff returns the changes from one snapshot to the next.
//
// Services are matched by id, which is derived from the pid or container name.
// A restarted process therefore reads as a stop followed by a start — which is
// what happened, and hiding it behind a rename would lose the fact that the
// port was briefly free.
func Diff(before, after *model.Snapshot) []Event {
	if before == nil || after == nil {
		return nil
	}
	oldByID := indexServices(before)
	newByID := indexServices(after)

	var events []Event
	for _, id := range sortedKeys(newByID) {
		svc := newByID[id]
		prev, existed := oldByID[id]
		if !existed {
			events = append(events, Event{
				Kind:    EventServiceStarted,
				Service: svc.Name,
				Detail:  describeService(svc),
			})
			for _, dep := range svc.Dependencies {
				events = append(events, dependencyEvent(EventDependencyAdded, svc, dep))
			}
			continue
		}
		events = append(events, portEvents(prev, svc)...)
		events = append(events, dependencyEvents(prev, svc)...)
		if prev.Type != svc.Type {
			events = append(events, Event{
				Kind:    EventReclassified,
				Service: svc.Name,
				Detail:  fmt.Sprintf("%s -> %s", prev.Type.Display(), svc.Type.Display()),
			})
		}
	}
	for _, id := range sortedKeys(oldByID) {
		if _, still := newByID[id]; !still {
			svc := oldByID[id]
			events = append(events, Event{
				Kind:    EventServiceStopped,
				Service: svc.Name,
				Detail:  describeService(svc),
			})
		}
	}
	return events
}

func portEvents(prev, next *model.Service) []Event {
	var events []Event
	before := portSet(prev)
	after := portSet(next)
	for _, port := range sortedInts(after) {
		if !before[port] {
			events = append(events, Event{
				Kind:    EventPortOpened,
				Service: next.Name,
				Detail:  fmt.Sprintf(":%d", port),
			})
		}
	}
	for _, port := range sortedInts(before) {
		if !after[port] {
			events = append(events, Event{
				Kind:    EventPortClosed,
				Service: next.Name,
				Detail:  fmt.Sprintf(":%d", port),
			})
		}
	}
	return events
}

func dependencyEvents(prev, next *model.Service) []Event {
	var events []Event
	before := dependencySet(prev)
	after := dependencySet(next)
	for _, dep := range next.Dependencies {
		if _, existed := before[dep.Target]; !existed {
			events = append(events, dependencyEvent(EventDependencyAdded, next, dep))
		}
	}
	for _, dep := range prev.Dependencies {
		if _, still := after[dep.Target]; !still {
			events = append(events, dependencyEvent(EventDependencyLost, next, dep))
		}
	}
	return events
}

func dependencyEvent(kind EventKind, svc *model.Service, dep model.Dependency) Event {
	name := dep.TargetName
	if name == "" {
		name = dep.Target
	}
	return Event{Kind: kind, Service: svc.Name, Detail: name}
}

func indexServices(snap *model.Snapshot) map[string]*model.Service {
	out := make(map[string]*model.Service, len(snap.Services))
	for i := range snap.Services {
		out[snap.Services[i].ID] = &snap.Services[i]
	}
	return out
}

func portSet(svc *model.Service) map[int]bool {
	out := map[int]bool{}
	for _, port := range svc.Ports() {
		out[port] = true
	}
	return out
}

func dependencySet(svc *model.Service) map[string]model.Dependency {
	out := map[string]model.Dependency{}
	for _, dep := range svc.Dependencies {
		out[dep.Target] = dep
	}
	return out
}

func describeService(svc *model.Service) string {
	detail := svc.Type.Display()
	if port := svc.PrimaryPort(); port > 0 {
		detail = fmt.Sprintf("%s on :%d", detail, port)
	}
	if svc.Source == model.SourceContainer {
		detail += " (docker)"
	}
	return detail
}

func sortedKeys(m map[string]*model.Service) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}
