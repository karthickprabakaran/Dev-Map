// Package model holds the normalized types every other package speaks.
//
// Nothing here knows about an operating system, a container runtime or a
// terminal. Discovery translates the machine into these types; correlation,
// classification and rendering only ever see them. That boundary is what keeps
// the analysis honest and the platform code replaceable.
package model
