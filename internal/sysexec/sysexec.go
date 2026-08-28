// Package sysexec runs system utilities on behalf of discovery providers.
//
// Shelling out is a fallback, not the architecture: providers keep their
// parsing in pure functions over an io.Reader so a native implementation can
// replace the command without touching anything above the provider boundary.
package sysexec

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

// Runner executes a command and returns its standard output.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// RunnerFunc adapts a function to Runner.
type RunnerFunc func(ctx context.Context, name string, args ...string) ([]byte, error)

// Run implements Runner.
func (f RunnerFunc) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return f(ctx, name, args...)
}

// System is the default Runner, backed by os/exec.
var System Runner = RunnerFunc(func(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		// Tools such as lsof exit non-zero when some handles were not
		// readable, yet still print the results they did gather. Keep the
		// output and let the caller decide, but surface the error when there
		// is nothing usable at all.
		if stdout.Len() > 0 {
			return stdout.Bytes(), nil
		}
		if stderr.Len() > 0 {
			return nil, fmt.Errorf("%s: %w: %s", name, err, trimTo(stderr.String(), 200))
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return stdout.Bytes(), nil
})

// Static returns a Runner that replays canned output, for tests.
func Static(outputs map[string][]byte) Runner {
	return RunnerFunc(func(_ context.Context, name string, args ...string) ([]byte, error) {
		if out, ok := outputs[name]; ok {
			return out, nil
		}
		return nil, fmt.Errorf("sysexec: no canned output for %q", name)
	})
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
