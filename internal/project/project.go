// Package project identifies the software project a process belongs to by
// looking at its working directory and the manifests around it.
//
// Detection is deliberately shallow: it walks up from the working directory
// looking for well-known markers and reads only the manifest it finds. It
// never scans the filesystem broadly, because a developer machine holds far
// too much of it for that to be fast or appropriate.
package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// maxWalkUp bounds how far above a working directory detection looks. A
// process started deep inside a build output directory should still find its
// project, but the walk must never reach the user's home directory and claim
// it as a project.
const maxWalkUp = 6

// Ecosystem is the package ecosystem a project belongs to.
type Ecosystem string

// The package ecosystems whose manifests identify a project.
const (
	EcosystemUnknown Ecosystem = ""
	EcosystemNode    Ecosystem = "node"
	EcosystemGo      Ecosystem = "go"
	EcosystemPython  Ecosystem = "python"
	EcosystemJava    Ecosystem = "java"
	EcosystemRust    Ecosystem = "rust"
	EcosystemRuby    Ecosystem = "ruby"
	EcosystemPHP     Ecosystem = "php"
	EcosystemDotNet  Ecosystem = "dotnet"
)

// Info describes a detected project.
type Info struct {
	// Root is the directory holding the manifest.
	Root string
	// Name is the project name from its manifest, falling back to the
	// directory name.
	Name string
	// Ecosystem is the package ecosystem the manifest belongs to.
	Ecosystem Ecosystem
	// Manifest is the path of the file that identified the project.
	Manifest string
	// Dependencies are the declared direct dependencies, when the manifest
	// format makes them cheap to read.
	Dependencies map[string]string
	// Scripts are the declared run scripts, when available.
	Scripts map[string]string
	// Repo is the name of the enclosing git repository, which usually names
	// the application a project is part of.
	Repo string
	// RepoRoot is the directory holding the .git entry.
	RepoRoot string
}

// HasDependency reports whether the project declares the named dependency.
func (i *Info) HasDependency(name string) bool {
	if i == nil {
		return false
	}
	_, ok := i.Dependencies[name]
	return ok
}

// AnyDependency returns the first of the named dependencies the project
// declares, or an empty string.
func (i *Info) AnyDependency(names ...string) string {
	if i == nil {
		return ""
	}
	for _, n := range names {
		if _, ok := i.Dependencies[n]; ok {
			return n
		}
	}
	return ""
}

// Application returns the name of the wider application a project belongs to:
// the git repository when there is one, otherwise the project itself. A
// monorepo with api/ and web/ packages resolves both to one application.
func (i *Info) Application() string {
	if i == nil {
		return ""
	}
	if i.Repo != "" {
		return i.Repo
	}
	return i.Name
}

// marker is a manifest file that identifies a project root.
type marker struct {
	file      string
	ecosystem Ecosystem
	parse     func(path string, info *Info)
}

var markers = []marker{
	{"package.json", EcosystemNode, parsePackageJSON},
	{"go.mod", EcosystemGo, parseGoMod},
	{"pyproject.toml", EcosystemPython, parsePyProject},
	{"requirements.txt", EcosystemPython, parseRequirements},
	{"Pipfile", EcosystemPython, nil},
	{"Cargo.toml", EcosystemRust, parseCargo},
	{"pom.xml", EcosystemJava, nil},
	{"build.gradle", EcosystemJava, nil},
	{"build.gradle.kts", EcosystemJava, nil},
	{"Gemfile", EcosystemRuby, parseGemfile},
	{"composer.json", EcosystemPHP, parseComposerJSON},
}

// Detector resolves working directories to projects, caching results because
// many processes of one application share a directory tree.
type Detector struct {
	mu    sync.Mutex
	cache map[string]*Info
}

// NewDetector returns a ready detector.
func NewDetector() *Detector {
	return &Detector{cache: map[string]*Info{}}
}

// Detect returns the project owning dir, or nil when none was found.
func (d *Detector) Detect(dir string) *Info {
	if dir == "" || dir == "/" {
		return nil
	}
	d.mu.Lock()
	if info, ok := d.cache[dir]; ok {
		d.mu.Unlock()
		return info
	}
	d.mu.Unlock()

	info := detect(dir)

	d.mu.Lock()
	d.cache[dir] = info
	d.mu.Unlock()
	return info
}

func detect(dir string) *Info {
	home, _ := os.UserHomeDir()
	current := filepath.Clean(dir)
	var found *Info
	for i := 0; i < maxWalkUp; i++ {
		if current == "/" || current == "." || (home != "" && current == home) {
			break
		}
		if found == nil {
			found = detectAt(current)
		}
		// The git root is looked for even after a manifest is found, since it
		// names the application that a package inside a monorepo belongs to.
		if isGitRoot(current) {
			if found == nil {
				found = &Info{Root: current, Name: filepath.Base(current)}
			}
			found.Repo = filepath.Base(current)
			found.RepoRoot = current
			return found
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return found
}

func detectAt(dir string) *Info {
	for _, m := range markers {
		path := filepath.Join(dir, m.file)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		info := &Info{
			Root:      dir,
			Name:      filepath.Base(dir),
			Ecosystem: m.ecosystem,
			Manifest:  path,
		}
		if m.parse != nil {
			m.parse(path, info)
		}
		return info
	}
	return nil
}

func isGitRoot(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// maxManifestSize caps how much of a manifest is read. Manifests are small;
// anything larger is not one, and reading it would only waste time.
const maxManifestSize = 1 << 20

func readCapped(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, maxManifestSize)
	n, err := f.Read(buf)
	if n == 0 && err != nil {
		return nil, false
	}
	return buf[:n], true
}

func parsePackageJSON(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	var pkg struct {
		Name            string            `json:"name"`
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return
	}
	if pkg.Name != "" {
		info.Name = normalizeName(pkg.Name)
	}
	info.Scripts = pkg.Scripts
	info.Dependencies = map[string]string{}
	for k, v := range pkg.Dependencies {
		info.Dependencies[k] = v
	}
	for k, v := range pkg.DevDependencies {
		// Dev dependencies matter here: a Next.js app lists next as a runtime
		// dependency, but a Vite app lists vite as a dev dependency, and both
		// are equally strong evidence of what the process is.
		if _, exists := info.Dependencies[k]; !exists {
			info.Dependencies[k] = v
		}
	}
}

var goModuleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)
var goRequireLine = regexp.MustCompile(`(?m)^\s*([a-zA-Z0-9._~/-]+\.[a-zA-Z0-9._~/-]+)\s+(v\S+)`)

func parseGoMod(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	if m := goModuleLine.FindSubmatch(raw); m != nil {
		info.Name = normalizeName(lastSegment(string(m[1])))
	}
	info.Dependencies = map[string]string{}
	for _, m := range goRequireLine.FindAllSubmatch(raw, -1) {
		info.Dependencies[string(m[1])] = string(m[2])
	}
}

var tomlName = regexp.MustCompile(`(?m)^\s*name\s*=\s*["']([^"']+)["']`)

func parsePyProject(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	if m := tomlName.FindSubmatch(raw); m != nil {
		info.Name = normalizeName(string(m[1]))
	}
	info.Dependencies = parseLooseDeps(string(raw))
}

func parseCargo(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	if m := tomlName.FindSubmatch(raw); m != nil {
		info.Name = normalizeName(string(m[1]))
	}
	info.Dependencies = parseLooseDeps(string(raw))
}

func parseRequirements(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	deps := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(splitVersionSpec(line)))
		if name != "" {
			deps[name] = ""
		}
	}
	info.Dependencies = deps
}

func parseGemfile(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	deps := map[string]string{}
	re := regexp.MustCompile(`(?m)^\s*gem\s+["']([^"']+)["']`)
	for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
		deps[m[1]] = ""
	}
	info.Dependencies = deps
}

func parseComposerJSON(path string, info *Info) {
	raw, ok := readCapped(path)
	if !ok {
		return
	}
	var pkg struct {
		Name    string            `json:"name"`
		Require map[string]string `json:"require"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return
	}
	if pkg.Name != "" {
		info.Name = normalizeName(lastSegment(pkg.Name))
	}
	info.Dependencies = pkg.Require
}

// parseLooseDeps pulls quoted package names out of a TOML dependency block
// without pulling in a TOML parser. It is used only as classification
// evidence, so a missed entry costs a little confidence and nothing more.
func parseLooseDeps(s string) map[string]string {
	deps := map[string]string{}
	inDeps := false
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inDeps = strings.Contains(trimmed, "dependencies")
			continue
		}
		if !inDeps || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if name, _, ok := strings.Cut(trimmed, "="); ok {
			deps[strings.ToLower(strings.Trim(strings.TrimSpace(name), `"'`))] = ""
			continue
		}
		// PEP 621 dependency lists are plain quoted strings.
		if strings.HasPrefix(trimmed, `"`) || strings.HasPrefix(trimmed, `'`) {
			entry := strings.Trim(strings.TrimSuffix(strings.TrimSpace(trimmed), ","), `"'`)
			if name := splitVersionSpec(entry); name != "" {
				deps[strings.ToLower(name)] = ""
			}
		}
	}
	return deps
}

// splitVersionSpec strips a PEP 508 version specifier from a requirement.
func splitVersionSpec(s string) string {
	idx := strings.IndexAny(s, "=<>!~[; ")
	if idx < 0 {
		return s
	}
	return s[:idx]
}

func normalizeName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "@")
	if i := strings.Index(s, "/"); i > 0 {
		s = s[i+1:]
	}
	return s
}

func lastSegment(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}
