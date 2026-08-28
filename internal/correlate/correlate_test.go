package correlate

import (
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func snapshot(procs []model.Process, listeners []model.Listener, conns []model.Connection, containers []model.Container) *model.Snapshot {
	return &model.Snapshot{
		Processes:   procs,
		Listeners:   listeners,
		Connections: conns,
		Containers:  containers,
	}
}

func TestServicesGroupListenersByProcess(t *testing.T) {
	// One server bound to both loopback families is one service, not two.
	snap := snapshot(
		[]model.Process{{PID: 100, Name: "node", Command: "node server.js"}},
		[]model.Listener{
			{PID: 100, Endpoint: model.Endpoint{Protocol: model.ProtocolTCP, Address: "127.0.0.1", Port: 8080}},
			{PID: 100, Endpoint: model.Endpoint{Protocol: model.ProtocolTCP6, Address: "::1", Port: 8080}},
			{PID: 100, Endpoint: model.Endpoint{Protocol: model.ProtocolTCP, Address: "127.0.0.1", Port: 9229}},
		}, nil, nil)

	New().Services(snap)

	if len(snap.Services) != 1 {
		t.Fatalf("got %d services, want 1", len(snap.Services))
	}
	svc := snap.Services[0]
	if len(svc.Endpoints) != 3 {
		t.Errorf("got %d endpoints, want 3", len(svc.Endpoints))
	}
	if ports := svc.Ports(); len(ports) != 2 || ports[0] != 8080 || ports[1] != 9229 {
		t.Errorf("Ports() = %v", ports)
	}
	if svc.PrimaryPort() != 8080 {
		t.Errorf("PrimaryPort() = %d, want the lowest port", svc.PrimaryPort())
	}
}

// A published container port is held on the host by a forwarding helper. The
// service is the container, not the helper.
func TestServicesAttributePublishedPortsToContainers(t *testing.T) {
	snap := snapshot(
		[]model.Process{{PID: 901, Name: "docker-proxy"}},
		[]model.Listener{{PID: 901, Process: "docker-proxy", Endpoint: model.Endpoint{Address: "*", Port: 5432}}},
		nil,
		[]model.Container{{
			ID: "abc123456789def", Name: "shop-postgres", Image: "postgres:16", State: "running", PID: 2000,
			Ports: []model.PortMapping{{HostPort: 5432, ContainerPort: 5432, Protocol: model.ProtocolTCP}},
		}},
	)

	New().Services(snap)

	if len(snap.Services) != 1 {
		t.Fatalf("services = %v", names(snap))
	}
	svc := snap.Services[0]
	if svc.Source != model.SourceContainer || svc.Name != "shop-postgres" {
		t.Errorf("service = %+v", svc)
	}
	if svc.PrimaryPort() != 5432 {
		t.Errorf("PrimaryPort() = %d", svc.PrimaryPort())
	}
}

// A port nobody can be attributed to is still a port that is taken.
func TestServicesReportUnownedPorts(t *testing.T) {
	snap := snapshot(nil, []model.Listener{
		{Endpoint: model.Endpoint{Address: "*", Port: 7000}},
	}, nil, nil)

	New().Services(snap)

	if len(snap.Services) != 1 {
		t.Fatalf("got %d services, want 1", len(snap.Services))
	}
	if snap.Services[0].PID() != 0 {
		t.Errorf("PID() = %d, want 0", snap.Services[0].PID())
	}
	if len(snap.Services[0].Evidence) == 0 {
		t.Error("no evidence explains why the owner is unknown")
	}
}

func TestDependenciesFromObservedConnections(t *testing.T) {
	snap := snapshot(
		[]model.Process{{PID: 100, Name: "node"}, {PID: 200, Name: "postgres"}},
		[]model.Listener{
			{PID: 100, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 8080}},
			{PID: 200, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 5432}},
		},
		[]model.Connection{
			{PID: 100, Local: model.Endpoint{Address: "127.0.0.1", Port: 41000}, Remote: model.Endpoint{Address: "127.0.0.1", Port: 5432}},
			{PID: 100, Local: model.Endpoint{Address: "127.0.0.1", Port: 41001}, Remote: model.Endpoint{Address: "127.0.0.1", Port: 5432}},
			// A connection out to the internet is not part of the local map.
			{PID: 100, Local: model.Endpoint{Address: "192.168.1.5", Port: 41002}, Remote: model.Endpoint{Address: "140.82.112.26", Port: 443}},
		}, nil)

	c := New()
	c.Services(snap)
	c.Dependencies(snap)

	api := serviceOnPort(t, snap, 8080)
	if len(api.Dependencies) != 1 {
		t.Fatalf("got %d dependencies, want 1: %+v", len(api.Dependencies), api.Dependencies)
	}
	dep := api.Dependencies[0]
	if dep.Protocol != "postgresql" {
		t.Errorf("Protocol = %q", dep.Protocol)
	}
	// Two sockets to the same peer are one relationship, with the pool size
	// recorded as extra evidence.
	if len(dep.Evidence) != 2 {
		t.Errorf("evidence = %+v", dep.Evidence)
	}
	if dep.Confidence < 0.95 {
		t.Errorf("Confidence = %v", dep.Confidence)
	}

	// Nothing should depend on itself, and the database has no dependencies.
	db := serviceOnPort(t, snap, 5432)
	if len(db.Dependencies) != 0 {
		t.Errorf("database dependencies = %+v", db.Dependencies)
	}
}

func TestDependenciesFromConfiguration(t *testing.T) {
	snap := snapshot(
		[]model.Process{
			{PID: 100, Name: "node", Env: map[string]string{
				"DATABASE_URL":   "postgres://app:secret@localhost:5432/app",
				"REDIS_URL":      "redis://127.0.0.1:6379",
				"SENTRY_DSN":     "https://key@sentry.io/1234",
				"UNRELATED_FLAG": "true",
			}},
			{PID: 200, Name: "postgres"},
			{PID: 300, Name: "redis-server"},
		},
		[]model.Listener{
			{PID: 100, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 8080}},
			{PID: 200, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 5432}},
			{PID: 300, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 6379}},
		}, nil, nil)

	c := New()
	c.Services(snap)
	c.Dependencies(snap)

	api := serviceOnPort(t, snap, 8080)
	if len(api.Dependencies) != 2 {
		t.Fatalf("got %d dependencies, want 2: %+v", len(api.Dependencies), api.Dependencies)
	}
	for _, dep := range api.Dependencies {
		if dep.Confidence >= 0.9 {
			t.Errorf("configuration alone gave confidence %v, want a hedged score", dep.Confidence)
		}
		for _, e := range dep.Evidence {
			if e.Type != model.EvidenceConfigured {
				t.Errorf("evidence type = %q, want configured", e.Type)
			}
			if contains(e.Detail, "secret") {
				t.Errorf("a credential leaked into evidence: %q", e.Detail)
			}
		}
	}
}

// Configuration that points at nothing is a broken dependency, and saying so
// is more useful than staying silent.
func TestMissingDependenciesAreRecorded(t *testing.T) {
	snap := snapshot(
		[]model.Process{{PID: 100, Name: "node", Env: map[string]string{
			"DATABASE_URL": "postgres://app@localhost:5599/app",
			"API_URL":      "https://api.example.com",
		}}},
		[]model.Listener{{PID: 100, Endpoint: model.Endpoint{Address: "127.0.0.1", Port: 8080}}},
		nil, nil)

	c := New()
	c.Services(snap)
	c.Dependencies(snap)

	svc := serviceOnPort(t, snap, 8080)
	if len(svc.Missing) != 1 {
		t.Fatalf("missing = %+v, want only the unreachable local address", svc.Missing)
	}
	if svc.Missing[0].Port != 5599 || svc.Missing[0].Key != "DATABASE_URL" {
		t.Errorf("missing = %+v", svc.Missing[0])
	}
}

// A container reached by name on a shared network resolves through its
// container and compose names.
func TestDependenciesResolveContainerHostnames(t *testing.T) {
	snap := snapshot(nil, nil, nil, []model.Container{
		{
			ID: "a", Name: "shop-api", Image: "shop/api", State: "running",
			Ports:  []model.PortMapping{{HostPort: 8080, ContainerPort: 8080}},
			Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "api"},
			Env:    map[string]string{"DATABASE_URL": "postgres://app@db:5432/app"},
		},
		{
			ID: "b", Name: "shop-db", Image: "postgres:16", State: "running",
			Ports:  []model.PortMapping{{HostPort: 5432, ContainerPort: 5432}},
			Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "db"},
		},
	})

	c := New()
	c.Services(snap)
	c.Dependencies(snap)

	api := serviceOnPort(t, snap, 8080)
	if len(api.Dependencies) != 1 {
		t.Fatalf("dependencies = %+v", api.Dependencies)
	}
	db := serviceOnPort(t, snap, 5432)
	if api.Dependencies[0].Target != db.ID {
		t.Errorf("target = %q, want %q", api.Dependencies[0].Target, db.ID)
	}
}

func TestParseAddressValue(t *testing.T) {
	cases := []struct {
		in     string
		host   string
		port   int
		scheme string
		ok     bool
	}{
		{"postgres://user:pw@localhost:5432/db", "localhost", 5432, "postgres", true},
		{"redis://localhost", "localhost", 6379, "redis", true},
		{"http://api:8080/v1", "api", 8080, "http", true},
		{"https://example.com", "example.com", 443, "https", true},
		{"localhost:5432", "localhost", 5432, "", true},
		{"kafka1:9092,kafka2:9092", "kafka1", 9092, "", true},
		{"true", "", 0, "", false},
		{"", "", 0, "", false},
		{"ftp://example.com", "", 0, "", false},
	}
	for _, c := range cases {
		ref, ok := parseAddressValue(c.in)
		if ok != c.ok {
			t.Errorf("parseAddressValue(%q) ok = %v, want %v", c.in, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if ref.host != c.host || ref.port != c.port || ref.scheme != c.scheme {
			t.Errorf("parseAddressValue(%q) = %+v, want %s:%d (%s)", c.in, ref, c.host, c.port, c.scheme)
		}
	}
}

func TestLooksLikeAddressKey(t *testing.T) {
	for _, key := range []string{"DATABASE_URL", "REDIS_URI", "PG_HOST", "KAFKA_BROKERS", "SERVICE_ENDPOINT", "DSN"} {
		if !looksLikeAddressKey(key) {
			t.Errorf("looksLikeAddressKey(%q) = false", key)
		}
	}
	for _, key := range []string{"NODE_ENV", "DEBUG", "HOME", "LOG_LEVEL"} {
		if looksLikeAddressKey(key) {
			t.Errorf("looksLikeAddressKey(%q) = true", key)
		}
	}
}

func TestIsForwarder(t *testing.T) {
	for _, name := range []string{"docker-proxy", "com.docker.backend", "vpnkit", "OrbStack Helper", ""} {
		if !isForwarder(name) {
			t.Errorf("isForwarder(%q) = false", name)
		}
	}
	for _, name := range []string{"node", "postgres", "nginx"} {
		if isForwarder(name) {
			t.Errorf("isForwarder(%q) = true", name)
		}
	}
}

func serviceOnPort(t *testing.T, snap *model.Snapshot, port int) *model.Service {
	t.Helper()
	services := snap.ServicesOnPort(port)
	if len(services) != 1 {
		t.Fatalf("got %d services on port %d, want 1", len(services), port)
	}
	return services[0]
}

func names(snap *model.Snapshot) []string {
	var out []string
	for _, svc := range snap.Services {
		out = append(out, svc.Name)
	}
	return out
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
