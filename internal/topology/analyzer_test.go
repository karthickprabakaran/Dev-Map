package topology

import (
	"strings"
	"testing"

	"github.com/karthickprabakaran/devmap/internal/model"
)

func titles(findings []Finding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, f.Title)
	}
	return out
}

func findBy(findings []Finding, substring string) *Finding {
	for i := range findings {
		if strings.Contains(findings[i].Title, substring) || strings.Contains(findings[i].Detail, substring) {
			return &findings[i]
		}
	}
	return nil
}

func TestAnalyzeFindsPortConflicts(t *testing.T) {
	findings := Analyze(snap(
		model.Service{ID: "a", Name: "api", Endpoints: []model.Endpoint{{Address: "127.0.0.1", Port: 8080}}},
		model.Service{ID: "b", Name: "other", Endpoints: []model.Endpoint{{Address: "*", Port: 8080}}},
	))
	f := findBy(findings, "Port 8080")
	if f == nil {
		t.Fatalf("findings = %v", titles(findings))
	}
	if f.Severity != SeverityWarning {
		t.Errorf("Severity = %q", f.Severity)
	}
	if f.Suggestion != "devmap why 8080" {
		t.Errorf("Suggestion = %q", f.Suggestion)
	}
}

func TestAnalyzeFindsBrokenDependencies(t *testing.T) {
	findings := Analyze(snap(model.Service{
		ID: "a", Name: "api",
		Missing: []model.MissingDependency{{Key: "DATABASE_URL", Address: "postgres://localhost:5599/app", Port: 5599}},
	}))
	f := findBy(findings, "DATABASE_URL")
	if f == nil {
		t.Fatalf("findings = %v", titles(findings))
	}
	if f.Severity != SeverityError {
		t.Errorf("Severity = %q, want error", f.Severity)
	}
}

func TestAnalyzeFindsUnusedInfrastructure(t *testing.T) {
	findings := Analyze(snap(
		model.Service{ID: "db", Name: "postgres", Type: model.ServiceDatabase,
			Container: &model.Container{Name: "shop-postgres"}},
	))
	f := findBy(findings, "unused")
	if f == nil {
		t.Fatalf("findings = %v", titles(findings))
	}
	// It is a hint, not a fact: nothing observed does not mean nothing uses it.
	if f.Severity != SeverityInfo {
		t.Errorf("Severity = %q, want info", f.Severity)
	}
	if f.Suggestion != "docker stop shop-postgres" {
		t.Errorf("Suggestion = %q", f.Suggestion)
	}
}

func TestAnalyzeIgnoresUsedInfrastructure(t *testing.T) {
	findings := Analyze(snap(
		model.Service{ID: "api", Name: "api", Dependencies: []model.Dependency{{Target: "db"}}},
		model.Service{ID: "db", Name: "postgres", Type: model.ServiceDatabase},
	))
	if f := findBy(findings, "unused"); f != nil {
		t.Errorf("a database with a dependent was reported as unused: %+v", f)
	}
}

func TestAnalyzeFindsDuplicateProjectServers(t *testing.T) {
	findings := Analyze(snap(
		model.Service{ID: "a", Name: "web", Project: "shop-web", Type: model.ServiceFrontend,
			Process: &model.Process{PID: 1}, Endpoints: []model.Endpoint{{Port: 3000}}},
		model.Service{ID: "b", Name: "web:3001", Project: "shop-web", Type: model.ServiceFrontend,
			Process: &model.Process{PID: 2}, Endpoints: []model.Endpoint{{Port: 3001}}},
	))
	if f := findBy(findings, "serving project shop-web"); f == nil {
		t.Fatalf("findings = %v", titles(findings))
	}
}

func TestAnalyzeReportsDiscoveryGaps(t *testing.T) {
	s := snap()
	s.Providers = []model.ProviderStatus{
		{Name: "docker", Available: false, Reason: "no container runtime socket found"},
		{Name: "ports", Available: true, Degraded: "2 listening port(s) could not be attributed"},
	}
	findings := Analyze(s)
	if f := findBy(findings, "docker"); f == nil {
		t.Errorf("the unavailable provider was not reported: %v", titles(findings))
	}
	if f := findBy(findings, "could not be attributed"); f == nil || f.Suggestion != "sudo devmap" {
		t.Errorf("the degraded provider was not reported: %v", titles(findings))
	}
}

func TestAnalyzeOrdersBySeverity(t *testing.T) {
	s := snap(
		model.Service{ID: "db", Name: "postgres", Type: model.ServiceDatabase},
		model.Service{ID: "a", Name: "api", Endpoints: []model.Endpoint{{Port: 8080}},
			Missing: []model.MissingDependency{{Key: "REDIS_URL", Port: 6379}}},
		model.Service{ID: "b", Name: "other", Endpoints: []model.Endpoint{{Port: 8080}}},
	)
	findings := Analyze(s)
	if len(findings) < 3 {
		t.Fatalf("findings = %v", titles(findings))
	}
	for i := 1; i < len(findings); i++ {
		if findings[i-1].Severity.Rank() > findings[i].Severity.Rank() {
			t.Fatalf("findings are not ordered by severity: %v", findings)
		}
	}
}

func TestAnalyzeHandlesEmptySnapshot(t *testing.T) {
	if got := Analyze(nil); got != nil {
		t.Errorf("Analyze(nil) = %v", got)
	}
	if got := Analyze(snap()); len(got) != 0 {
		t.Errorf("Analyze(empty) = %v", got)
	}
}
