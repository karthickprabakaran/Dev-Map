package project

import (
	"os"
	"path/filepath"
	"testing"
)

func fixtureDir(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "projects", name))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDetectNodeFrontend(t *testing.T) {
	info := NewDetector().Detect(fixtureDir(t, "node-frontend"))
	if info == nil {
		t.Fatal("no project detected")
	}
	// A scoped package name is reduced to the part a developer says out loud.
	if info.Name != "web" {
		t.Errorf("Name = %q, want %q", info.Name, "web")
	}
	if info.Ecosystem != EcosystemNode {
		t.Errorf("Ecosystem = %q", info.Ecosystem)
	}
	if !info.HasDependency("next") {
		t.Error("next was not read from dependencies")
	}
	// Dev dependencies are equally good evidence of what a project is.
	if !info.HasDependency("typescript") {
		t.Error("devDependencies were not merged")
	}
	if info.Scripts["dev"] != "next dev" {
		t.Errorf("Scripts = %v", info.Scripts)
	}
}

func TestDetectNodeBackend(t *testing.T) {
	info := NewDetector().Detect(fixtureDir(t, "node-backend"))
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Name != "shop-api" {
		t.Errorf("Name = %q", info.Name)
	}
	if got := info.AnyDependency("fastify", "express", "koa"); got != "express" {
		t.Errorf("AnyDependency() = %q, want express", got)
	}
}

func TestDetectGoModule(t *testing.T) {
	info := NewDetector().Detect(fixtureDir(t, "go-service"))
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Name != "checkout-service" {
		t.Errorf("Name = %q", info.Name)
	}
	if !info.HasDependency("github.com/gin-gonic/gin") {
		t.Errorf("dependencies = %v", info.Dependencies)
	}
}

func TestDetectPythonRequirements(t *testing.T) {
	info := NewDetector().Detect(fixtureDir(t, "python-flask"))
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Ecosystem != EcosystemPython {
		t.Errorf("Ecosystem = %q", info.Ecosystem)
	}
	// Version specifiers, comments and -r includes must not become packages.
	if !info.HasDependency("flask") || !info.HasDependency("gunicorn") {
		t.Errorf("dependencies = %v", info.Dependencies)
	}
	for name := range info.Dependencies {
		if name == "" || name[0] == '-' || name[0] == '#' {
			t.Errorf("dependency %q was parsed from a non-package line", name)
		}
	}
}

func TestDetectRustCargo(t *testing.T) {
	info := NewDetector().Detect(fixtureDir(t, "rust-service"))
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Name != "billing-worker" {
		t.Errorf("Name = %q", info.Name)
	}
	if !info.HasDependency("axum") {
		t.Errorf("dependencies = %v", info.Dependencies)
	}
}

// A package inside a repository belongs to the application the repository
// names, which is what groups api/ and web/ under one heading.
func TestDetectFindsRepositoryAboveManifest(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "ecommerce")
	pkg := filepath.Join(repo, "services", "api")
	mkdir(t, filepath.Join(repo, ".git"))
	mkdir(t, pkg)
	writeFile(t, filepath.Join(pkg, "package.json"), `{"name":"ecommerce-api","dependencies":{"express":"4"}}`)

	info := NewDetector().Detect(pkg)
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Name != "ecommerce-api" {
		t.Errorf("Name = %q", info.Name)
	}
	if info.Repo != "ecommerce" || info.Application() != "ecommerce" {
		t.Errorf("Repo = %q, Application() = %q", info.Repo, info.Application())
	}
}

// Detection must walk up from a subdirectory a process happens to run in, but
// it must never climb out to the home directory and claim that.
func TestDetectWalksUpButStopsAtHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	deep := filepath.Join(home, "code", "dist", "build")
	mkdir(t, deep)
	writeFile(t, filepath.Join(home, "code", "package.json"), `{"name":"tool"}`)
	writeFile(t, filepath.Join(home, "package.json"), `{"name":"should-not-be-found"}`)

	info := NewDetector().Detect(deep)
	if info == nil {
		t.Fatal("no project detected")
	}
	if info.Name != "tool" {
		t.Errorf("Name = %q, want the nearest project", info.Name)
	}

	if got := NewDetector().Detect(home); got != nil {
		t.Errorf("Detect(home) = %+v, want nil", got)
	}
}

func TestDetectReturnsNilForUnknownDirectory(t *testing.T) {
	if got := NewDetector().Detect(t.TempDir()); got != nil {
		t.Errorf("Detect() = %+v, want nil", got)
	}
	if got := NewDetector().Detect(""); got != nil {
		t.Errorf("Detect(\"\") = %+v, want nil", got)
	}
}

func TestNilInfoIsSafe(t *testing.T) {
	var info *Info
	if info.HasDependency("express") || info.AnyDependency("express") != "" || info.Application() != "" {
		t.Error("nil *Info must behave as an empty project")
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
