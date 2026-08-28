//go:build !linux && !darwin

package network

import (
	"context"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// New returns the network provider for this platform. Windows has no
// implementation yet, so discovery reports itself unavailable rather than
// failing the run.
func New() Provider { return unsupported{} }

type unsupported struct{}

func (unsupported) Name() string { return "network/unsupported" }

func (unsupported) ListListeners(context.Context) ([]model.Listener, error) {
	return nil, ErrUnsupported
}

func (unsupported) ListConnections(context.Context) ([]model.Connection, error) {
	return nil, ErrUnsupported
}

func (unsupported) Degraded() string { return "" }
