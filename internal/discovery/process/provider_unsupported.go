//go:build !linux && !darwin

package process

import (
	"context"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// New returns the process provider for this platform. Windows and other
// systems have no implementation yet, so discovery reports itself unavailable
// instead of failing the run.
func New() Provider { return unsupported{} }

type unsupported struct{}

func (unsupported) Name() string { return "process/unsupported" }

func (unsupported) Degraded() string { return "" }

func (unsupported) ListProcesses(context.Context) ([]model.Process, error) {
	return nil, ErrUnsupported
}

func (unsupported) GetProcess(context.Context, int) (*model.Process, error) {
	return nil, ErrUnsupported
}
