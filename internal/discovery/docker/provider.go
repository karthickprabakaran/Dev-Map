// Package docker discovers containers through the Docker Engine API.
//
// It speaks HTTP to the daemon socket directly rather than shelling out to
// `docker ps`: the CLI's output is a presentation format that changes between
// releases, while the Engine API is versioned and returns the container PID
// and network details that correlation depends on. Talking to the socket also
// means the Podman API, which is Docker-compatible, works unchanged.
package docker

import (
	"context"
	"errors"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// ErrUnavailable is returned when no container runtime socket could be
// reached. It is an expected outcome, not a failure of the run.
var ErrUnavailable = errors.New("no container runtime is available")

// Provider lists containers from a container runtime.
type Provider interface {
	// Name identifies the provider in status output.
	Name() string
	// ListContainers returns running containers.
	ListContainers(ctx context.Context, opts Options) ([]model.Container, error)
	// InspectContainer returns the full detail for one container.
	InspectContainer(ctx context.Context, id string) (*model.Container, error)
}

// Options controls how much detail the provider gathers.
type Options struct {
	// All includes stopped containers.
	All bool
	// Inspect fetches per-container detail: the host PID needed to correlate
	// a container with its process, and the environment used as configuration
	// evidence. It costs one API call per container.
	Inspect bool
	// Environment keeps container environment variables for evidence.
	Environment bool
}
