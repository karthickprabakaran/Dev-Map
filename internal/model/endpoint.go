package model

import (
	"net"
	"strconv"
)

// Protocol is a transport protocol observed on a socket.
type Protocol string

// The transport protocols a socket can use. The v6 variants are kept
// distinct so that output can report the address family faithfully.
const (
	ProtocolTCP  Protocol = "tcp"
	ProtocolUDP  Protocol = "udp"
	ProtocolTCP6 Protocol = "tcp6"
	ProtocolUDP6 Protocol = "udp6"
)

// Base collapses the IPv6 variants onto their IPv4 name so that rules can
// match on "tcp" regardless of address family.
func (p Protocol) Base() Protocol {
	switch p {
	case ProtocolTCP6:
		return ProtocolTCP
	case ProtocolUDP6:
		return ProtocolUDP
	}
	return p
}

// Endpoint is one side of a socket.
type Endpoint struct {
	Protocol Protocol `json:"protocol"`
	Address  string   `json:"address"`
	Port     int      `json:"port"`
}

func (e Endpoint) String() string {
	return net.JoinHostPort(e.Address, strconv.Itoa(e.Port))
}

// IsLoopback reports whether the endpoint address is a loopback address.
func (e Endpoint) IsLoopback() bool {
	ip := net.ParseIP(e.Address)
	return ip != nil && ip.IsLoopback()
}

// IsWildcard reports whether the endpoint is bound to all interfaces.
func (e Endpoint) IsWildcard() bool {
	if e.Address == "*" || e.Address == "" {
		return true
	}
	ip := net.ParseIP(e.Address)
	return ip != nil && ip.IsUnspecified()
}

// IsLocal reports whether the address refers to this machine, which is what
// makes a remote endpoint interesting for local dependency detection.
func (e Endpoint) IsLocal() bool {
	return e.IsLoopback() || e.IsWildcard()
}

// Listener is a socket in the LISTEN state, attributed to a process where the
// platform allowed it (PID is 0 when ownership could not be determined).
type Listener struct {
	PID      int      `json:"pid,omitempty"`
	Endpoint Endpoint `json:"endpoint"`
	Process  string   `json:"process,omitempty"`
}

// Connection is an established socket between two endpoints.
type Connection struct {
	PID    int      `json:"pid,omitempty"`
	Local  Endpoint `json:"local"`
	Remote Endpoint `json:"remote"`
	State  string   `json:"state,omitempty"`
}
