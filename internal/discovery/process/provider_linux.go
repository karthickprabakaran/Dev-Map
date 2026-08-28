//go:build linux

package process

// New returns the process provider for this platform.
func New() Provider { return NewProcFS("/proc") }
