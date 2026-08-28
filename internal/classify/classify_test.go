package classify

import (
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/project"
)

func classifyOne(t *testing.T, svc model.Service, ctx *Context) model.Service {
	t.Helper()
	snap := &model.Snapshot{Services: []model.Service{svc}}
	if ctx != nil {
		ctx.Snapshot = snap
	}
	New().classifyOne(&snap.Services[0], orEmpty(ctx, snap))
	return snap.Services[0]
}

func orEmpty(ctx *Context, snap *model.Snapshot) *Context {
	if ctx != nil {
		return ctx
	}
	return &Context{Snapshot: snap}
}

func TestImageBeatsPort(t *testing.T) {
	// The image says postgres; the port says frontend. The observation must
	// win over the convention.
	svc := classifyOne(t, model.Service{
		Container: &model.Container{Name: "db", Image: "postgres:16"},
		Endpoints: []model.Endpoint{{Port: 3000}},
	}, nil)
	if svc.Type != model.ServiceDatabase {
		t.Errorf("Type = %q, want database", svc.Type)
	}
	if svc.Framework != "postgresql" {
		t.Errorf("Framework = %q", svc.Framework)
	}
	if svc.Confidence < 0.9 {
		t.Errorf("Confidence = %v", svc.Confidence)
	}
}

// A port number is a convention, not evidence. On its own it must never be
// enough to assert what something is.
func TestPortAloneDoesNotClassifyApplications(t *testing.T) {
	svc := classifyOne(t, model.Service{
		Name:      "ControlCenter",
		Process:   &model.Process{PID: 595, Name: "ControlCenter"},
		Endpoints: []model.Endpoint{{Port: 5000}},
	}, nil)
	if svc.Type != model.ServiceUnknown {
		t.Errorf("Type = %q, want unknown", svc.Type)
	}
	if svc.Confidence != 0 {
		t.Errorf("Confidence = %v, want 0 for an unknown service", svc.Confidence)
	}
	// The evidence is still recorded, so the user can see what was considered.
	if len(svc.Evidence) == 0 {
		t.Error("the rejected evidence was discarded")
	}
}

// An infrastructure port is conventional enough to stand on its own, because
// almost nothing else binds 5432.
func TestInfrastructurePortClassifiesWeakly(t *testing.T) {
	svc := classifyOne(t, model.Service{
		Process:   &model.Process{PID: 100, Name: "node"},
		Endpoints: []model.Endpoint{{Port: 5432}},
	}, nil)
	if svc.Type != model.ServiceDatabase {
		t.Errorf("Type = %q, want database", svc.Type)
	}
	if svc.Confidence > 0.7 {
		t.Errorf("Confidence = %v, want a hedged score", svc.Confidence)
	}
}

func TestManifestClassifiesHostService(t *testing.T) {
	svc := classifyOne(t, model.Service{
		Process:   &model.Process{PID: 1, Name: "node", Command: "node server.js"},
		Endpoints: []model.Endpoint{{Port: 8080}},
	}, &Context{Project: &project.Info{
		Name:         "shop-api",
		Manifest:     "/projects/api/package.json",
		Dependencies: map[string]string{"express": "4.19.2"},
	}})
	if svc.Type != model.ServiceBackend || svc.Framework != "express" {
		t.Errorf("Type = %q Framework = %q", svc.Type, svc.Framework)
	}
	if svc.Name != "shop-api" {
		t.Errorf("Name = %q, want the project name", svc.Name)
	}
}

func TestCommandClassifiesDevServer(t *testing.T) {
	svc := classifyOne(t, model.Service{
		Process:   &model.Process{PID: 1, Name: "node", Command: "next dev"},
		Endpoints: []model.Endpoint{{Port: 3000}},
	}, nil)
	if svc.Type != model.ServiceFrontend || svc.Framework != "next.js" {
		t.Errorf("Type = %q Framework = %q", svc.Type, svc.Framework)
	}
}

func TestExecutableClassifiesHostDatabase(t *testing.T) {
	svc := classifyOne(t, model.Service{
		Process:   &model.Process{PID: 1, Name: "redis-server"},
		Endpoints: []model.Endpoint{{Port: 6379}},
	}, nil)
	if svc.Type != model.ServiceCache {
		t.Errorf("Type = %q, want cache", svc.Type)
	}
	if svc.Name != "redis" {
		t.Errorf("Name = %q, want redis", svc.Name)
	}
}

// Several processes of one runtime share a name; the port is what tells them
// apart in every developer's head, so that is the suffix used.
func TestDisambiguateNames(t *testing.T) {
	services := []model.Service{
		{Name: "node", Endpoints: []model.Endpoint{{Port: 5432}}},
		{Name: "node", Endpoints: []model.Endpoint{{Port: 6379}}},
		{Name: "postgres", Endpoints: []model.Endpoint{{Port: 5433}}},
	}
	disambiguate(services)
	if services[0].Name != "node:5432" || services[1].Name != "node:6379" {
		t.Errorf("names = %q, %q", services[0].Name, services[1].Name)
	}
	if services[2].Name != "postgres" {
		t.Errorf("a unique name was renamed to %q", services[2].Name)
	}
}

func TestConnectionRuleInfersBackend(t *testing.T) {
	snap := &model.Snapshot{Services: []model.Service{
		{ID: "svc:db", Name: "postgres", Type: model.ServiceDatabase, Endpoints: []model.Endpoint{{Port: 5432}}},
	}}
	svc := &model.Service{
		ID:          "svc:app",
		Process:     &model.Process{PID: 1, Name: "myapp"},
		Endpoints:   []model.Endpoint{{Port: 9999}},
		Connections: []model.Connection{{Remote: model.Endpoint{Address: "127.0.0.1", Port: 5432}}},
	}
	signals := ConnectionRule{}.Classify(svc, &Context{Snapshot: snap})
	if len(signals) != 1 || signals[0].Type != model.ServiceBackend {
		t.Fatalf("signals = %+v", signals)
	}
	if signals[0].Evidence.Type != model.EvidenceInferred {
		t.Errorf("evidence type = %q, want inferred", signals[0].Evidence.Type)
	}
}
