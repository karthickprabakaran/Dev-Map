//go:build darwin

package process

// New returns the process provider for this platform.
func New() Provider { return NewPS() }
