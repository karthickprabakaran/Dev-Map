package process

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

var versionSuffix = regexp.MustCompile(`^([a-zA-Z]+?)(\d+(?:\.\d+)*)$`)

// runtimeNames maps a normalized executable base name to a language runtime.
var runtimeNames = map[string]model.Runtime{
	"node":     model.RuntimeNode,
	"nodejs":   model.RuntimeNode,
	"bun":      model.RuntimeNode,
	"deno":     model.RuntimeNode,
	"python":   model.RuntimePython,
	"python3":  model.RuntimePython,
	"pypy":     model.RuntimePython,
	"uvicorn":  model.RuntimePython,
	"gunicorn": model.RuntimePython,
	"java":     model.RuntimeJava,
	"ruby":     model.RuntimeRuby,
	"puma":     model.RuntimeRuby,
	"php":      model.RuntimePHP,
	"php-fpm":  model.RuntimePHP,
	"dotnet":   model.RuntimeDotNet,
	"mono":     model.RuntimeDotNet,
	"beam":     model.RuntimeErlang,
	"beam.smp": model.RuntimeErlang,
}

// DetectRuntime infers the language runtime of a process from its executable
// and command line. It reports the runtime and, when the interpreter encodes
// one in its name (python3.12), the version.
//
// It deliberately does not execute anything: asking `node --version` would be
// slow, and would run untrusted binaries.
func DetectRuntime(p model.Process) (runtime model.Runtime, version string) {
	candidates := []string{p.Executable, p.Name}
	if args := p.Args(); len(args) > 0 {
		candidates = append(candidates, args[0])
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(c))
		base = strings.TrimSuffix(base, ".exe")
		if rt, ok := runtimeNames[base]; ok {
			return rt, ""
		}
		if m := versionSuffix.FindStringSubmatch(base); m != nil {
			if rt, ok := runtimeNames[m[1]]; ok {
				return rt, m[2]
			}
		}
	}
	// A Go binary is its own runtime: there is no interpreter in the command
	// line to key off, so this is left to the classifier's project evidence.
	return model.RuntimeUnknown, ""
}

// baseName normalizes an executable path into a process name.
func baseName(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}
