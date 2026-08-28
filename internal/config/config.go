// Package config loads optional user configuration.
//
// Configuration is deliberately small. DevMap must be useful with no config
// file at all; the file exists to silence the noise a particular machine
// happens to have, not to make the tool work.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Config is the on-disk configuration.
type Config struct {
	Discovery struct {
		// Docker enables container discovery.
		Docker bool `yaml:"docker"`
	} `yaml:"discovery"`

	Classification struct {
		// ConfidenceThreshold hides dependencies the tool is less sure of than
		// this. It defaults to 0, showing everything with its confidence
		// attached, because hiding a weak relationship silently is worse than
		// showing it honestly labelled.
		ConfidenceThreshold float64 `yaml:"confidence_threshold"`
	} `yaml:"classification"`

	Render struct {
		// Compact reserved for future use by the terminal renderer.
		Compact bool `yaml:"compact"`
	} `yaml:"render"`

	Ignore struct {
		// Processes are process names to hide.
		Processes []string `yaml:"processes"`
		// Ports are port numbers to hide.
		Ports []int `yaml:"ports"`
	} `yaml:"ignore"`
}

// Default returns the configuration used when no file exists.
func Default() *Config {
	cfg := &Config{}
	cfg.Discovery.Docker = true
	return cfg
}

// DefaultPath returns the standard configuration location.
func DefaultPath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "devmap", "config.yaml")
	}
	return ""
}

// Load reads configuration from path, or from the default location when path
// is empty. A missing file is not an error.
func Load(path string) (*Config, error) {
	cfg := Default()
	explicit := path != ""
	if path == "" {
		path = DefaultPath()
	}
	if path == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !explicit && errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	// Defaults are applied first, so a file that omits a key keeps the
	// default rather than getting the zero value.
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

// Filter removes the services the user asked not to see.
func (c *Config) Filter(snap *model.Snapshot) {
	if c == nil || snap == nil {
		return
	}
	ports := map[int]bool{}
	for _, p := range c.Ignore.Ports {
		ports[p] = true
	}
	names := map[string]bool{}
	for _, n := range c.Ignore.Processes {
		names[strings.ToLower(n)] = true
	}

	if len(ports) == 0 && len(names) == 0 && c.Classification.ConfidenceThreshold <= 0 {
		return
	}

	kept := snap.Services[:0]
	removed := map[string]bool{}
	for _, svc := range snap.Services {
		if names[strings.ToLower(svc.ProcessName())] || allPortsIgnored(svc, ports) {
			removed[svc.ID] = true
			continue
		}
		kept = append(kept, svc)
	}
	snap.Services = kept

	// Dependencies pointing at a filtered service would otherwise dangle.
	for i := range snap.Services {
		deps := snap.Services[i].Dependencies[:0]
		for _, dep := range snap.Services[i].Dependencies {
			if removed[dep.Target] || dep.Confidence < c.Classification.ConfidenceThreshold {
				continue
			}
			deps = append(deps, dep)
		}
		snap.Services[i].Dependencies = deps
	}
}

// allPortsIgnored reports whether every port a service listens on is ignored.
// A service is kept if any of its ports is still of interest.
func allPortsIgnored(svc model.Service, ignored map[int]bool) bool {
	ports := svc.Ports()
	if len(ports) == 0 || len(ignored) == 0 {
		return false
	}
	for _, p := range ports {
		if !ignored[p] {
			return false
		}
	}
	return true
}
