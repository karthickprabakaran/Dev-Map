package topology

import (
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func snap(services ...model.Service) *model.Snapshot {
	return &model.Snapshot{Services: services}
}

func kinds(events []Event) map[EventKind][]string {
	out := map[EventKind][]string{}
	for _, e := range events {
		out[e.Kind] = append(out[e.Kind], e.Service+"|"+e.Detail)
	}
	return out
}

func TestDiffDetectsStartAndStop(t *testing.T) {
	before := snap(model.Service{ID: "a", Name: "api", Type: model.ServiceBackend, Endpoints: []model.Endpoint{{Port: 8080}}})
	after := snap(model.Service{ID: "b", Name: "web", Type: model.ServiceFrontend, Endpoints: []model.Endpoint{{Port: 3000}}})

	events := kinds(Diff(before, after))
	if len(events[EventServiceStarted]) != 1 || events[EventServiceStarted][0] != "web|frontend on :3000" {
		t.Errorf("started = %v", events[EventServiceStarted])
	}
	if len(events[EventServiceStopped]) != 1 {
		t.Errorf("stopped = %v", events[EventServiceStopped])
	}
}

func TestDiffDetectsPortChanges(t *testing.T) {
	before := snap(model.Service{ID: "a", Name: "api", Endpoints: []model.Endpoint{{Port: 8080}}})
	after := snap(model.Service{ID: "a", Name: "api", Endpoints: []model.Endpoint{{Port: 8080}, {Port: 9229}}})

	events := kinds(Diff(before, after))
	if len(events[EventPortOpened]) != 1 || events[EventPortOpened][0] != "api|:9229" {
		t.Errorf("opened = %v", events[EventPortOpened])
	}
	if len(events[EventPortClosed]) != 0 {
		t.Errorf("closed = %v", events[EventPortClosed])
	}

	events = kinds(Diff(after, before))
	if len(events[EventPortClosed]) != 1 {
		t.Errorf("closed = %v", events[EventPortClosed])
	}
}

func TestDiffDetectsDependencyChanges(t *testing.T) {
	before := snap(
		model.Service{ID: "a", Name: "api"},
		model.Service{ID: "db", Name: "postgres"},
	)
	after := snap(
		model.Service{ID: "a", Name: "api", Dependencies: []model.Dependency{{Target: "db", TargetName: "postgres"}}},
		model.Service{ID: "db", Name: "postgres"},
	)

	events := kinds(Diff(before, after))
	if len(events[EventDependencyAdded]) != 1 || events[EventDependencyAdded][0] != "api|postgres" {
		t.Errorf("added = %v", events[EventDependencyAdded])
	}
	events = kinds(Diff(after, before))
	if len(events[EventDependencyLost]) != 1 {
		t.Errorf("lost = %v", events[EventDependencyLost])
	}
}

// Evidence accumulates while a service is starting, so a type that firms up
// between passes is a change worth reporting.
func TestDiffDetectsReclassification(t *testing.T) {
	before := snap(model.Service{ID: "a", Name: "api", Type: model.ServiceUnknown})
	after := snap(model.Service{ID: "a", Name: "api", Type: model.ServiceBackend})

	events := kinds(Diff(before, after))
	if len(events[EventReclassified]) != 1 || events[EventReclassified][0] != "api|unknown -> backend" {
		t.Errorf("reclassified = %v", events[EventReclassified])
	}
}

func TestDiffIsQuietWhenNothingChanged(t *testing.T) {
	s := snap(model.Service{ID: "a", Name: "api", Type: model.ServiceBackend, Endpoints: []model.Endpoint{{Port: 8080}}})
	if events := Diff(s, s); len(events) != 0 {
		t.Errorf("Diff() = %v, want no events", events)
	}
	if events := Diff(nil, s); events != nil {
		t.Errorf("Diff(nil, s) = %v", events)
	}
}

// A new service arrives with its relationships already discovered; reporting
// them is what makes "frontend -> backend detected" appear on startup.
func TestDiffReportsDependenciesOfNewServices(t *testing.T) {
	after := snap(
		model.Service{ID: "a", Name: "api", Dependencies: []model.Dependency{{Target: "db", TargetName: "postgres"}}},
		model.Service{ID: "db", Name: "postgres"},
	)
	events := kinds(Diff(snap(), after))
	if len(events[EventDependencyAdded]) != 1 {
		t.Errorf("added = %v", events[EventDependencyAdded])
	}
}
