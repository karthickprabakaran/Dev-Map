// Package network discovers listening sockets and active connections and
// attributes them to processes.
//
// Socket discovery is the load-bearing part of DevMap: everything the tool
// says about a port ultimately rests on getting this layer right.
package network

import (
	"context"
	"errors"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// ErrUnsupported is returned on platforms without an implementation.
var ErrUnsupported = errors.New("network discovery is not supported on this platform")

// Provider lists sockets on the local machine.
type Provider interface {
	// Name identifies the provider in status output.
	Name() string
	// ListListeners returns sockets in the LISTEN state.
	ListListeners(ctx context.Context) ([]model.Listener, error)
	// ListConnections returns established connections.
	ListConnections(ctx context.Context) ([]model.Connection, error)
	// Degraded returns a human-readable note when the provider could see the
	// sockets but not everything about them, typically because attributing a
	// socket to another user's process requires elevated privileges. It
	// returns an empty string when discovery was complete.
	Degraded() string
}

// stateListen is the normalized name for a listening socket.
const stateListen = "LISTEN"

// stateEstablished is the normalized name for an established connection.
const stateEstablished = "ESTABLISHED"
