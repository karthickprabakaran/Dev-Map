package model

import "time"

// Runtime identifies the language runtime a process executes under.
type Runtime string

// The runtimes DevMap recognizes. A runtime is what a service is written
// in, which is a different question from what it does.
const (
	RuntimeUnknown Runtime = ""
	RuntimeNode    Runtime = "nodejs"
	RuntimePython  Runtime = "python"
	RuntimeGo      Runtime = "go"
	RuntimeJava    Runtime = "java"
	RuntimeRuby    Runtime = "ruby"
	RuntimeRust    Runtime = "rust"
	RuntimePHP     Runtime = "php"
	RuntimeDotNet  Runtime = "dotnet"
	RuntimeErlang  Runtime = "erlang"
	RuntimeNative  Runtime = "native"
)

// Process is a normalized OS process, independent of the platform it came from.
//
// Fields that a provider could not determine are left at their zero value; the
// tool must degrade gracefully rather than fail when, for example, the working
// directory of another user's process is unreadable.
type Process struct {
	PID            int       `json:"pid"`
	PPID           int       `json:"ppid,omitempty"`
	Name           string    `json:"name"`
	Executable     string    `json:"executable,omitempty"`
	Command        string    `json:"command,omitempty"`
	User           string    `json:"user,omitempty"`
	WorkingDir     string    `json:"working_dir,omitempty"`
	StartTime      time.Time `json:"start_time,omitzero"`
	Runtime        Runtime   `json:"runtime,omitempty"`
	RuntimeVersion string    `json:"runtime_version,omitempty"`

	// Env holds environment variables the provider was permitted to read.
	// It is populated only when environment discovery is enabled, and values
	// are redacted before rendering. It is never serialized directly.
	Env map[string]string `json:"-"`
}

// Args returns the command line split on spaces. It is a convenience for
// classification rules and deliberately does not attempt shell-accurate
// tokenization.
func (p Process) Args() []string {
	return splitFields(p.Command)
}

func splitFields(s string) []string {
	var out []string
	start := -1
	for i, r := range s {
		if r == ' ' || r == '\t' {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}
