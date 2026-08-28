package topology_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/discovery"
	"github.com/karthickprabakaran/devmap/internal/discovery/docker"
	"github.com/karthickprabakaran/devmap/internal/discovery/network"
	"github.com/karthickprabakaran/devmap/internal/discovery/process"
	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/sysexec"
	"github.com/karthickprabakaran/devmap/internal/topology"
)

// This is the test the product rests on. It drives the real providers over
// recorded output from a mixed stack — a Next.js frontend and an Express API
// on the host, PostgreSQL and Redis in containers — and asserts that what
// comes out the far end is the architecture a developer would draw.
func TestPipelineOnMixedStack(t *testing.T) {
	projects := writeProjects(t)
	snap := discoverFixture(t, projects)

	pipeline := topology.NewPipeline()
	pipeline.Analyze(snap)

	services := byName(snap)
	for _, name := range []string{"web", "shop-api", "postgres", "redis"} {
		if _, ok := services[name]; !ok {
			t.Fatalf("service %q was not discovered; found %v", name, names(snap))
		}
	}

	t.Run("host services are classified from their projects", func(t *testing.T) {
		web := services["web"]
		if web.Type != model.ServiceFrontend || web.Framework != "next.js" {
			t.Errorf("web = %s (%s), want frontend (next.js)", web.Type, web.Framework)
		}
		if web.PrimaryPort() != 3000 || web.PID() != 18450 {
			t.Errorf("web port %d pid %d, want 3000 / 18450", web.PrimaryPort(), web.PID())
		}
		api := services["shop-api"]
		if api.Type != model.ServiceBackend || api.Framework != "express" {
			t.Errorf("shop-api = %s (%s), want backend (express)", api.Type, api.Framework)
		}
		if api.Confidence < 0.9 {
			t.Errorf("shop-api confidence = %v, want a strong classification", api.Confidence)
		}
	})

	t.Run("containers own the ports they publish", func(t *testing.T) {
		pg := services["postgres"]
		if pg.Source != model.SourceContainer || pg.Type != model.ServiceDatabase {
			t.Errorf("postgres = %s/%s", pg.Source, pg.Type)
		}
		if pg.PrimaryPort() != 5432 {
			t.Errorf("postgres port = %d", pg.PrimaryPort())
		}
		if pg.Container == nil || pg.Container.Image != "postgres:16" {
			t.Errorf("postgres container = %+v", pg.Container)
		}
		// The container's host pid links it to the real process.
		if pg.Process == nil || pg.Process.PID != 28391 {
			t.Errorf("postgres process = %+v", pg.Process)
		}
	})

	t.Run("the port forwarder is not mistaken for a service", func(t *testing.T) {
		for _, svc := range snap.Services {
			if strings.Contains(svc.ProcessName(), "docker-proxy") {
				t.Errorf("docker-proxy was reported as service %q on port %d", svc.Name, svc.PrimaryPort())
			}
		}
	})

	t.Run("a stopped container is not reported as running", func(t *testing.T) {
		if _, ok := services["old-mysql"]; ok {
			t.Error("the exited mysql container was reported as a service")
		}
	})

	t.Run("observed connections and configuration agree", func(t *testing.T) {
		api := services["shop-api"]
		dep := dependencyTo(api, services["postgres"].ID)
		if dep == nil {
			t.Fatalf("shop-api has no dependency on postgres: %+v", api.Dependencies)
		}
		if dep.Confidence < 0.95 {
			t.Errorf("confidence = %v, want a strong dependency", dep.Confidence)
		}
		if dep.Protocol != "postgresql" {
			t.Errorf("protocol = %q", dep.Protocol)
		}
		var observed, configured bool
		for _, e := range dep.Evidence {
			switch e.Type {
			case model.EvidenceObserved:
				observed = true
			case model.EvidenceConfigured:
				configured = true
			}
		}
		if !observed || !configured {
			t.Errorf("evidence = %+v, want both an observed socket and configuration", dep.Evidence)
		}
		// The password from DATABASE_URL must never survive into evidence.
		for _, e := range dep.Evidence {
			if strings.Contains(e.Detail, "hunter2") {
				t.Fatalf("a credential leaked into evidence: %q", e.Detail)
			}
		}
	})

	t.Run("configuration alone is a weaker dependency", func(t *testing.T) {
		web := services["web"]
		dep := dependencyTo(web, services["shop-api"].ID)
		if dep == nil {
			t.Fatalf("web has no dependency on shop-api: %+v", web.Dependencies)
		}
		for _, e := range dep.Evidence {
			if e.Type == model.EvidenceObserved {
				return
			}
		}
		// Nothing was observed, so it must not claim the confidence of the
		// relationships that were.
		if dep.Confidence >= 0.9 {
			t.Errorf("confidence = %v, want a weaker score than an observed dependency", dep.Confidence)
		}
	})

	t.Run("connections leaving the machine are not local dependencies", func(t *testing.T) {
		for _, svc := range snap.Services {
			for _, dep := range svc.Dependencies {
				if dep.Target == "" {
					t.Errorf("%s has a dependency with no target", svc.Name)
				}
			}
		}
		api := services["shop-api"]
		if len(api.Dependencies) != 2 {
			t.Errorf("shop-api has %d dependencies, want 2 (postgres and redis)", len(api.Dependencies))
		}
	})

	t.Run("the graph reflects the services", func(t *testing.T) {
		g := snap.Graph
		if g == nil {
			t.Fatal("no graph was built")
		}
		api := services["shop-api"]
		if _, ok := g.Node(api.ID); !ok {
			t.Fatalf("service node %q is missing", api.ID)
		}
		if edges := g.EdgesFrom(api.ID, model.EdgeDependsOn); len(edges) != 2 {
			t.Errorf("got %d depends_on edges from shop-api, want 2", len(edges))
		}
		if edges := g.EdgesFrom(api.ID, model.EdgeListensOn); len(edges) != 1 {
			t.Errorf("got %d listens_on edges from shop-api, want 1", len(edges))
		}
		// Container network membership is recorded but must never be promoted
		// to a dependency on its own.
		if _, ok := g.Node("network:shop_default"); !ok {
			t.Error("the container network is missing from the graph")
		}
		for _, e := range g.EdgesFrom("container:shop-postgres") {
			if e.Kind == model.EdgeDependsOn {
				t.Errorf("network membership produced a dependency edge: %+v", e)
			}
		}
	})

	t.Run("unattributed ports are still reported", func(t *testing.T) {
		// 5000, 7000 and 9999 are visible to netstat only: other users' ports.
		for _, port := range []int{5000, 7000} {
			if len(snap.ServicesOnPort(port)) == 0 {
				t.Errorf("port %d was dropped instead of being reported as unowned", port)
			}
		}
		if status := snap.Provider("ports"); status == nil || status.Degraded == "" {
			t.Error("the incomplete port attribution was not reported")
		}
	})
}

func TestPipelineSurvivesUnavailableDocker(t *testing.T) {
	projects := writeProjects(t)
	coordinator := &discovery.Coordinator{
		Process: fixtureProcessProvider(t, projects),
		Network: fixtureNetworkProvider(t),
		Docker:  failingDocker{},
	}
	snap, err := coordinator.Discover(context.Background(), discovery.Options{
		Docker: true, Connections: true, WorkingDirs: true, Environment: true,
	})
	if err != nil {
		t.Fatalf("discovery failed because one provider did: %v", err)
	}
	if len(snap.Processes) == 0 || len(snap.Listeners) == 0 {
		t.Fatal("process and port discovery were lost along with docker")
	}
	status := snap.Provider("docker")
	if status == nil || status.Available {
		t.Fatalf("docker status = %+v, want unavailable", status)
	}
	if status.Reason == "" {
		t.Error("the reason docker was unavailable was not recorded")
	}
}

type failingDocker struct{}

func (failingDocker) Name() string { return "docker" }

func (failingDocker) ListContainers(context.Context, docker.Options) ([]model.Container, error) {
	return nil, docker.ErrUnavailable
}

func (failingDocker) InspectContainer(context.Context, string) (*model.Container, error) {
	return nil, docker.ErrUnavailable
}

// writeProjects lays down the two host projects the fixture processes run in.
func writeProjects(t *testing.T) map[int]string {
	t.Helper()
	root := t.TempDir()
	shop := filepath.Join(root, "shop")
	mkdirAll(t, filepath.Join(shop, ".git"))
	api := filepath.Join(shop, "api")
	web := filepath.Join(shop, "web")
	mkdirAll(t, api)
	mkdirAll(t, web)
	copyFile(t, testdata("projects", "node-backend", "package.json"), filepath.Join(api, "package.json"))
	copyFile(t, testdata("projects", "node-frontend", "package.json"), filepath.Join(web, "package.json"))
	return map[int]string{18292: api, 18450: web}
}

func discoverFixture(t *testing.T, projects map[int]string) *model.Snapshot {
	t.Helper()
	engine := fixtureDockerProvider(t)
	coordinator := &discovery.Coordinator{
		Process: fixtureProcessProvider(t, projects),
		Network: fixtureNetworkProvider(t),
		Docker:  engine,
	}
	snap, err := coordinator.Discover(context.Background(), discovery.Options{
		Docker: true, Connections: true, WorkingDirs: true, Environment: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func fixtureProcessProvider(t *testing.T, projects map[int]string) process.Provider {
	t.Helper()
	provider := process.NewPS()
	provider.Runner = sysexec.RunnerFunc(func(_ context.Context, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case name == "lsof":
			// Rewrite the recorded working directories onto the temporary
			// projects, so manifest detection has real files to read.
			out := ""
			for pid, dir := range projects {
				out += "p" + itoa(pid) + "\nfcwd\nn" + dir + "\n"
			}
			return []byte(out), nil
		case strings.Contains(joined, "-Eww"):
			return readFixture(t, "ps", "env.txt"), nil
		case strings.Contains(joined, "args="):
			return readFixture(t, "ps", "args.txt"), nil
		default:
			return readFixture(t, "ps", "meta.txt"), nil
		}
	})
	return provider
}

func fixtureNetworkProvider(t *testing.T) network.Provider {
	t.Helper()
	provider := network.NewLsof()
	provider.Runner = sysexec.RunnerFunc(func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name == "netstat" {
			return readFixture(t, "lsof", "netstat.txt"), nil
		}
		return readFixture(t, "lsof", "sockets.txt"), nil
	})
	return provider
}

func fixtureDockerProvider(t *testing.T) docker.Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var file string
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			return
		case strings.Contains(r.URL.Path, "/containers/json"):
			file = "containers.json"
		case strings.Contains(r.URL.Path, "93ab"):
			file = "inspect-postgres.json"
		case strings.Contains(r.URL.Path, "77cd"):
			file = "inspect-redis.json"
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(readFixture(t, "docker", file))
	}))
	t.Cleanup(server.Close)

	engine, err := docker.NewEngineFor(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func byName(snap *model.Snapshot) map[string]*model.Service {
	out := map[string]*model.Service{}
	for i := range snap.Services {
		out[snap.Services[i].Name] = &snap.Services[i]
	}
	return out
}

func names(snap *model.Snapshot) []string {
	var out []string
	for _, svc := range snap.Services {
		out = append(out, svc.Name)
	}
	return out
}

func dependencyTo(svc *model.Service, target string) *model.Dependency {
	for i := range svc.Dependencies {
		if svc.Dependencies[i].Target == target {
			return &svc.Dependencies[i]
		}
	}
	return nil
}

func testdata(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", "testdata"}, parts...)...)
}

func readFixture(t *testing.T, parts ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(testdata(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestPipelineFixtureShape prints the correlated stack, which doubles as
// documentation of what the fixtures represent.
func TestPipelineFixtureShape(t *testing.T) {
	snap := discoverFixture(t, writeProjects(t))
	topology.NewPipeline().Analyze(snap)

	if len(snap.Services) < 8 {
		t.Errorf("got %d services, want the full fixture stack", len(snap.Services))
	}
	for _, svc := range snap.Services {
		t.Logf("%-14s %-10s :%-6d %-8s pid=%d deps=%d conf=%.2f",
			svc.Name, svc.Type, svc.PrimaryPort(), svc.Source, svc.PID(), len(svc.Dependencies), svc.Confidence)
	}
}
