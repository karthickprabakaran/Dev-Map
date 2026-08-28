package model

import "time"

// SchemaVersion is the version of the JSON contract emitted by --json.
// It is bumped whenever the shape changes incompatibly.
const SchemaVersion = "1"

// ProviderStatus records how one discovery provider fared. Providers fail
// independently: an unavailable Docker daemon must never cost the user their
// process and port discovery.
type ProviderStatus struct {
	Name      string        `json:"name"`
	Available bool          `json:"available"`
	Reason    string        `json:"reason,omitempty"`
	Count     int           `json:"count"`
	Duration  time.Duration `json:"-"`
	Degraded  string        `json:"degraded,omitempty"`
}

// Snapshot is one complete discovery pass: the raw normalized findings, the
// correlated services, and the graph built from them.
type Snapshot struct {
	Version     string           `json:"version"`
	GeneratedAt time.Time        `json:"generated_at"`
	Host        string           `json:"host,omitempty"`
	Platform    string           `json:"platform,omitempty"`
	Providers   []ProviderStatus `json:"providers,omitempty"`

	Processes   []Process    `json:"-"`
	Listeners   []Listener   `json:"-"`
	Connections []Connection `json:"-"`
	Containers  []Container  `json:"-"`

	Services []Service `json:"services"`
	Graph    *Graph    `json:"-"`
}

// Service returns a service by id.
func (s *Snapshot) Service(id string) *Service {
	for i := range s.Services {
		if s.Services[i].ID == id {
			return &s.Services[i]
		}
	}
	return nil
}

// ServicesOnPort returns every service listening on the given port. More than
// one result means a genuine port conflict worth reporting.
func (s *Snapshot) ServicesOnPort(port int) []*Service {
	var out []*Service
	for i := range s.Services {
		for _, e := range s.Services[i].Endpoints {
			if e.Port == port {
				out = append(out, &s.Services[i])
				break
			}
		}
	}
	return out
}

// ServicesForPID returns services owned by the given process id.
func (s *Snapshot) ServicesForPID(pid int) []*Service {
	var out []*Service
	for i := range s.Services {
		if s.Services[i].PID() == pid {
			out = append(out, &s.Services[i])
		}
	}
	return out
}

// ProcessByPID returns a discovered process by id.
func (s *Snapshot) ProcessByPID(pid int) *Process {
	for i := range s.Processes {
		if s.Processes[i].PID == pid {
			return &s.Processes[i]
		}
	}
	return nil
}

// Provider returns the status of one discovery provider.
func (s *Snapshot) Provider(name string) *ProviderStatus {
	for i := range s.Providers {
		if s.Providers[i].Name == name {
			return &s.Providers[i]
		}
	}
	return nil
}

// DependencyCount totals the dependencies across all services.
func (s *Snapshot) DependencyCount() int {
	n := 0
	for _, svc := range s.Services {
		n += len(svc.Dependencies)
	}
	return n
}
