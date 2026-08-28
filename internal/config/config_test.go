package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("a missing config file must not be an error: %v", err)
	}
	if !cfg.Discovery.Docker {
		t.Error("docker discovery should default to on")
	}
}

func TestLoadExplicitMissingFileIsAnError(t *testing.T) {
	// Asking for a specific file that is not there is a mistake worth
	// reporting, unlike the absence of the default one.
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Error("Load() accepted a missing explicit path")
	}
}

func TestLoadKeepsDefaultsForOmittedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write(t, path, "ignore:\n  ports: [3722]\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Discovery.Docker {
		t.Error("an omitted key overwrote its default")
	}
	if len(cfg.Ignore.Ports) != 1 || cfg.Ignore.Ports[0] != 3722 {
		t.Errorf("Ignore.Ports = %v", cfg.Ignore.Ports)
	}
}

func TestLoadRejectsInvalidYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write(t, path, "discovery: [not, a, mapping]\n")
	if _, err := Load(path); err == nil {
		t.Error("Load() accepted invalid configuration")
	}
}

func TestFilterRemovesIgnoredServices(t *testing.T) {
	cfg := Default()
	cfg.Ignore.Ports = []int{3722}
	cfg.Ignore.Processes = []string{"rapportd"}

	snap := &model.Snapshot{Services: []model.Service{
		{ID: "a", Name: "api", Process: &model.Process{Name: "node"}, Endpoints: []model.Endpoint{{Port: 8080}}},
		{ID: "b", Name: "rapportd", Process: &model.Process{Name: "rapportd"}, Endpoints: []model.Endpoint{{Port: 3722}}},
		{ID: "c", Name: "noise", Process: &model.Process{Name: "other"}, Endpoints: []model.Endpoint{{Port: 3722}}},
	}}
	cfg.Filter(snap)

	if len(snap.Services) != 1 || snap.Services[0].ID != "a" {
		t.Errorf("services = %+v", snap.Services)
	}
}

// A service listening on an ignored port and an interesting one is still
// interesting.
func TestFilterKeepsServiceWithAnyUnignoredPort(t *testing.T) {
	cfg := Default()
	cfg.Ignore.Ports = []int{3722}
	snap := &model.Snapshot{Services: []model.Service{
		{ID: "a", Name: "daemon", Endpoints: []model.Endpoint{{Port: 3722}, {Port: 8080}}},
	}}
	cfg.Filter(snap)
	if len(snap.Services) != 1 {
		t.Errorf("services = %+v", snap.Services)
	}
}

// Filtering a service must not leave other services pointing at a target that
// is no longer in the map.
func TestFilterDropsDanglingDependencies(t *testing.T) {
	cfg := Default()
	cfg.Ignore.Processes = []string{"redis-server"}
	snap := &model.Snapshot{Services: []model.Service{
		{ID: "a", Name: "api", Process: &model.Process{Name: "node"},
			Dependencies: []model.Dependency{{Target: "b", Confidence: 0.9}}},
		{ID: "b", Name: "redis", Process: &model.Process{Name: "redis-server"}},
	}}
	cfg.Filter(snap)
	if len(snap.Services) != 1 {
		t.Fatalf("services = %+v", snap.Services)
	}
	if len(snap.Services[0].Dependencies) != 0 {
		t.Errorf("a dependency on a filtered service survived: %+v", snap.Services[0].Dependencies)
	}
}

func TestFilterAppliesConfidenceThreshold(t *testing.T) {
	cfg := Default()
	cfg.Classification.ConfidenceThreshold = 0.8
	snap := &model.Snapshot{Services: []model.Service{
		{ID: "a", Name: "api", Dependencies: []model.Dependency{
			{Target: "b", Confidence: 0.95},
			{Target: "c", Confidence: 0.6},
		}},
		{ID: "b", Name: "db"},
		{ID: "c", Name: "maybe"},
	}}
	cfg.Filter(snap)
	if len(snap.Services[0].Dependencies) != 1 || snap.Services[0].Dependencies[0].Target != "b" {
		t.Errorf("dependencies = %+v", snap.Services[0].Dependencies)
	}
}

func TestFilterIsANoOpWithoutRules(t *testing.T) {
	snap := &model.Snapshot{Services: []model.Service{{ID: "a", Name: "api"}}}
	Default().Filter(snap)
	if len(snap.Services) != 1 {
		t.Errorf("an empty configuration removed services")
	}
	var nilConfig *Config
	nilConfig.Filter(snap)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
