package model

import "strings"

// PortMapping is a container port published onto the host.
type PortMapping struct {
	HostAddress   string   `json:"host_address,omitempty"`
	HostPort      int      `json:"host_port"`
	ContainerPort int      `json:"container_port"`
	Protocol      Protocol `json:"protocol"`
}

// Mount is a bind or volume mount attached to a container.
type Mount struct {
	Type        string `json:"type"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
}

// Container is a normalized container from any container runtime. It is not
// Docker-specific: Podman and others populate the same shape.
type Container struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Image    string            `json:"image"`
	ImageTag string            `json:"image_tag,omitempty"`
	State    string            `json:"state,omitempty"`
	Status   string            `json:"status,omitempty"`
	PID      int               `json:"pid,omitempty"`
	Command  string            `json:"command,omitempty"`
	Ports    []PortMapping     `json:"ports,omitempty"`
	Networks []string          `json:"networks,omitempty"`
	Mounts   []Mount           `json:"mounts,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Runtime  string            `json:"runtime,omitempty"`

	// Env is read from the container inspect payload when available. Like
	// Process.Env it is redacted before display and never serialized directly.
	Env map[string]string `json:"-"`
}

// ShortID returns the conventional 12-character container id.
func (c Container) ShortID() string {
	if len(c.ID) > 12 {
		return c.ID[:12]
	}
	return c.ID
}

// ImageName returns the image without its tag or digest.
func (c Container) ImageName() string {
	img := c.Image
	if i := strings.LastIndex(img, "@"); i > 0 {
		img = img[:i]
	}
	if i := strings.LastIndex(img, ":"); i > 0 && !strings.Contains(img[i:], "/") {
		img = img[:i]
	}
	return img
}

// ComposeProject returns the Docker Compose project a container belongs to,
// which is the strongest available signal for grouping containers into one
// application.
func (c Container) ComposeProject() string {
	return c.Labels["com.docker.compose.project"]
}

// ComposeService returns the Compose service name of the container.
func (c Container) ComposeService() string {
	return c.Labels["com.docker.compose.service"]
}

// HostPorts returns every host port the container publishes.
func (c Container) HostPorts() []int {
	ports := make([]int, 0, len(c.Ports))
	for _, p := range c.Ports {
		if p.HostPort > 0 {
			ports = append(ports, p.HostPort)
		}
	}
	return ports
}
