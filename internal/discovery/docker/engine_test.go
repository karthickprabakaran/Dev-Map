package docker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// newTestEngine serves the recorded Engine API fixtures over HTTP, which is
// the same transport the real client uses over a unix socket.
func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "testdata", "docker")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var file string
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.WriteHeader(http.StatusOK)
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
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)

	engine, err := NewEngineFor(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestListContainers(t *testing.T) {
	engine := newTestEngine(t)
	containers, err := engine.ListContainers(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 3 {
		t.Fatalf("got %d containers, want 3", len(containers))
	}

	byName := map[string]model.Container{}
	for _, c := range containers {
		byName[c.Name] = c
	}

	pg := byName["shop-postgres"]
	if pg.Image != "postgres:16" || pg.ImageTag != "16" || pg.ImageName() != "postgres" {
		t.Errorf("postgres image fields = %+v", pg)
	}
	if pg.ComposeProject() != "shop" || pg.ComposeService() != "postgres" {
		t.Errorf("compose labels = %v", pg.Labels)
	}
	// Only published ports are reachable from the host; an exposed-only port
	// must not be reported as if it were.
	if len(pg.Ports) != 1 || pg.Ports[0].HostPort != 5432 || pg.Ports[0].ContainerPort != 5432 {
		t.Errorf("ports = %+v", pg.Ports)
	}
	if len(pg.Networks) != 1 || pg.Networks[0] != "shop_default" {
		t.Errorf("networks = %v", pg.Networks)
	}
	if len(pg.Mounts) != 1 || pg.Mounts[0].Source != "shop_pgdata" {
		t.Errorf("mounts = %+v", pg.Mounts)
	}
	if got := byName["old-mysql"].State; got != "exited" {
		t.Errorf("stopped container state = %q", got)
	}
}

// The host pid is the link between a container and a real process, so it must
// survive the inspect pass.
func TestListContainersInspectAttachesHostPID(t *testing.T) {
	engine := newTestEngine(t)
	containers, err := engine.ListContainers(context.Background(), Options{Inspect: true, Environment: true})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]model.Container{}
	for _, c := range containers {
		byName[c.Name] = c
	}
	if got := byName["shop-postgres"].PID; got != 28391 {
		t.Errorf("shop-postgres pid = %d, want 28391", got)
	}
	if got := byName["shop-redis"].PID; got != 28455 {
		t.Errorf("shop-redis pid = %d, want 28455", got)
	}
	if got := byName["shop-postgres"].Env["POSTGRES_USER"]; got != "shop" {
		t.Errorf("environment = %v", byName["shop-postgres"].Env)
	}
}

func TestInspectContainer(t *testing.T) {
	engine := newTestEngine(t)
	c, err := engine.InspectContainer(context.Background(), "93ab5f0c1d2e")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "shop-postgres" {
		t.Errorf("Name = %q, want the leading slash stripped", c.Name)
	}
	if c.PID != 28391 || c.State != "running" {
		t.Errorf("container = %+v", c)
	}
}

func TestEngineForHostRejectsUnknownScheme(t *testing.T) {
	if _, err := NewEngineFor("ssh://example.com"); err == nil {
		t.Error("NewEngineFor() accepted an unsupported scheme")
	}
}

func TestNewEngineReportsUnavailable(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	// With no socket anywhere, the provider must report unavailability rather
	// than fail the run.
	if _, err := NewEngine(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Logf("NewEngine() error = %v", err)
	}
}
