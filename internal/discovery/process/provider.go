// Package process discovers operating system processes and normalizes them
// into model.Process values.
//
// Every platform implementation sits behind Provider so that correlation,
// classification and rendering never learn what an OS looks like.
package process

import (
	"context"
	"errors"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// ErrUnsupported is returned by providers on platforms that have no
// implementation yet. Callers degrade rather than fail.
var ErrUnsupported = errors.New("process discovery is not supported on this platform")

// ErrNotFound is returned when a specific PID no longer exists.
var ErrNotFound = errors.New("process not found")

// Provider lists processes on the local machine.
type Provider interface {
	// Name identifies the provider in status output.
	Name() string
	// Degraded returns a note when the provider could not collect everything
	// it was asked for, typically because the platform withholds it. It
	// returns an empty string when discovery was complete.
	Degraded() string
	// ListProcesses returns every process the current user is permitted to see.
	ListProcesses(ctx context.Context) ([]model.Process, error)
	// GetProcess returns a single process by id.
	GetProcess(ctx context.Context, pid int) (*model.Process, error)
}

// Options controls how much a provider is asked to collect. Reading working
// directories and environments costs extra syscalls or subprocesses, so both
// are opt-in per command.
type Options struct {
	// WorkingDirs requests process working directories.
	WorkingDirs bool
	// Environment requests environment variables, which are only readable for
	// the current user's own processes and may contain secrets.
	Environment bool
	// PIDs limits expensive per-process lookups to this set when non-empty.
	PIDs []int
}

func (o Options) wantsPID(pid int) bool {
	if len(o.PIDs) == 0 {
		return true
	}
	for _, p := range o.PIDs {
		if p == pid {
			return true
		}
	}
	return false
}

// Enricher is implemented by providers that can fill in expensive fields for a
// known subset of processes after the cheap listing pass. Correlation uses it
// to look up working directories only for processes that actually hold a port.
type Enricher interface {
	Enrich(ctx context.Context, procs []model.Process, opts Options) ([]model.Process, error)
}
