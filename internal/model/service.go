package model

// ServiceType is what a service does in an architecture, which is a different
// question from what runtime it happens to use.
type ServiceType string

// The roles a service can play in an architecture.
const (
	ServiceUnknown   ServiceType = "unknown"
	ServiceFrontend  ServiceType = "frontend"
	ServiceBackend   ServiceType = "backend"
	ServiceDatabase  ServiceType = "database"
	ServiceCache     ServiceType = "cache"
	ServiceQueue     ServiceType = "queue"
	ServiceProxy     ServiceType = "proxy"
	ServiceWorker    ServiceType = "worker"
	ServiceScheduler ServiceType = "scheduler"
	ServiceDevServer ServiceType = "dev-server"
	ServiceSearch    ServiceType = "search"
	ServiceStorage   ServiceType = "storage"
	ServiceMonitor   ServiceType = "monitoring"
	ServiceMail      ServiceType = "mail"
	ServiceTool      ServiceType = "tool"
)

// Display returns the human label for a service type.
func (t ServiceType) Display() string {
	switch t {
	case "":
		return "unknown"
	case ServiceDevServer:
		return "dev-server"
	}
	return string(t)
}

// Infrastructure reports whether a service is supporting infrastructure rather
// than application code the developer is working on. It drives grouping in the
// default view.
func (t ServiceType) Infrastructure() bool {
	switch t {
	case ServiceDatabase, ServiceCache, ServiceQueue, ServiceProxy,
		ServiceSearch, ServiceStorage, ServiceMonitor, ServiceMail:
		return true
	}
	return false
}

// Source records where a service runs.
type Source string

// Where a service runs.
const (
	SourceHost      Source = "host"
	SourceContainer Source = "docker"
)

// Dependency is a directed relationship from one service to another, together
// with the evidence that established it.
type Dependency struct {
	Target     string     `json:"target"`
	TargetName string     `json:"target_name,omitempty"`
	Protocol   string     `json:"protocol,omitempty"`
	Confidence float64    `json:"confidence"`
	Evidence   []Evidence `json:"evidence,omitempty"`
}

// MissingDependency is a peer a service is configured to reach but which was
// not found listening. It is what turns a working topology map into a
// diagnostic: the configuration says a database should be on this port and
// nothing is there.
type MissingDependency struct {
	// Key is the configuration variable that named the address.
	Key string `json:"key"`
	// Address is the referenced address, with credentials removed.
	Address string `json:"address"`
	// Host and Port are the parsed target.
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

// Service is the central correlated unit: a process and/or container, the
// ports it listens on, what it appears to be, and what it talks to.
type Service struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Type       ServiceType `json:"type"`
	Confidence float64     `json:"confidence"`
	Source     Source      `json:"source"`

	Process   *Process   `json:"process,omitempty"`
	Container *Container `json:"container,omitempty"`

	Endpoints   []Endpoint   `json:"endpoints,omitempty"`
	Connections []Connection `json:"-"`

	Runtime        Runtime `json:"runtime,omitempty"`
	RuntimeVersion string  `json:"runtime_version,omitempty"`
	Framework      string  `json:"framework,omitempty"`

	Application string `json:"application,omitempty"`
	Project     string `json:"project,omitempty"`
	WorkingDir  string `json:"working_dir,omitempty"`

	Dependencies []Dependency        `json:"dependencies,omitempty"`
	Missing      []MissingDependency `json:"missing_dependencies,omitempty"`
	Evidence     []Evidence          `json:"evidence,omitempty"`
}

// PrimaryPort returns the port a service should be identified by: the lowest
// listening port, which is stable across runs and usually the one the
// developer thinks of as "the" port.
func (s Service) PrimaryPort() int {
	best := 0
	for _, e := range s.Endpoints {
		if e.Port == 0 {
			continue
		}
		if best == 0 || e.Port < best {
			best = e.Port
		}
	}
	return best
}

// Ports returns every distinct listening port, ascending.
func (s Service) Ports() []int {
	seen := map[int]bool{}
	var out []int
	for _, e := range s.Endpoints {
		if e.Port == 0 || seen[e.Port] {
			continue
		}
		seen[e.Port] = true
		out = append(out, e.Port)
	}
	sortInts(out)
	return out
}

// PID returns the owning process id, preferring the process over the container.
func (s Service) PID() int {
	if s.Process != nil {
		return s.Process.PID
	}
	if s.Container != nil {
		return s.Container.PID
	}
	return 0
}

// ProcessName returns the best available name for what is running.
func (s Service) ProcessName() string {
	if s.Process != nil && s.Process.Name != "" {
		return s.Process.Name
	}
	if s.Container != nil {
		return s.Container.ImageName()
	}
	return "unknown"
}

func sortInts(v []int) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
