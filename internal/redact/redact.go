// Package redact removes credentials from values before they are displayed.
//
// DevMap reads environment variables to learn what a service talks to, which
// means it routinely holds database passwords and API keys in memory. None of
// them should ever reach the terminal, a JSON file or an exported diagram.
package redact

import (
	"net/url"
	"regexp"
	"strings"
)

// Placeholder replaces a redacted value.
const Placeholder = "<redacted>"

// secretKeys matches variable names whose value is a secret by definition.
var secretKeys = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential|auth|session|cookie|salt|signature|encryption|cert)`)

// safeKeys are names that match secretKeys by accident but carry no secret.
var safeKeys = map[string]bool{
	"AUTH_URL":       true,
	"AUTH_HOST":      true,
	"AUTH_PORT":      true,
	"AUTH_ENDPOINT":  true,
	"AUTH_SERVICE":   true,
	"AUTH_ENABLED":   true,
	"SESSION_DRIVER": true,
}

// IsSecretKey reports whether a variable name denotes a secret.
func IsSecretKey(key string) bool {
	if safeKeys[strings.ToUpper(key)] {
		return false
	}
	return secretKeys.MatchString(key)
}

// Value returns a display-safe rendering of an environment variable.
//
// A secret-named variable is replaced entirely. A connection string keeps its
// scheme, host, port and database — the parts that describe the topology —
// and loses its password, which is the part that must not be printed.
func Value(key, value string) string {
	if value == "" {
		return ""
	}
	if IsSecretKey(key) {
		return Placeholder
	}
	return URL(value)
}

// URL strips credentials from a connection string, leaving the rest intact.
func URL(value string) string {
	if !strings.Contains(value, "://") {
		return value
	}
	u, err := url.Parse(value)
	if err != nil || u.User == nil {
		return value
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		u.User = url.UserPassword(u.User.Username(), Placeholder)
	}
	// url.UserPassword escapes the placeholder's angle brackets, so put the
	// readable form back for display.
	return strings.ReplaceAll(u.String(), url.QueryEscape(Placeholder), Placeholder)
}

// Env returns a copy of env with every value made display-safe.
func Env(env map[string]string) map[string]string {
	if env == nil {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = Value(k, v)
	}
	return out
}
