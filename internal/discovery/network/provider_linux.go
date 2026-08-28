//go:build linux

package network

// New returns the network provider for this platform.
func New() Provider { return NewProcNet("/proc") }
