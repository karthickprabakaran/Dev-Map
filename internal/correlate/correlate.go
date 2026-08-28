// Package correlate joins the independent discovery sources into services.
//
// This is the centre of the product. Each provider sees one facet — a pid, a
// socket, a container — and none of them sees a service. Correlation walks the
// chain port -> socket -> pid -> process -> project and container -> pid, and
// what comes out the other end is the unit a developer actually thinks in.
package correlate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/project"
)

// Correlator turns a raw snapshot into services.
type Correlator struct {
	projects *project.Detector
}

// New returns a ready correlator.
func New() *Correlator {
	return &Correlator{projects: project.NewDetector()}
}

// index holds the lookups shared by every correlation step.
type index struct {
	processByPID   map[int]*model.Process
	containerByPID map[int]*model.Container
	// containerByHostPort maps a published host port to the container that
	// published it. This is what lets a port held by a forwarding helper be
	// attributed to the container it actually belongs to.
	containerByHostPort map[int]*model.Container
	// serviceByPort maps a listening port to the service that owns it, which
	// is how an observed connection becomes a dependency between services.
	serviceByPort map[int]string
}

// Services correlates the snapshot's raw findings into services and writes
// them back into the snapshot.
func (c *Correlator) Services(snap *model.Snapshot) {
	idx := buildIndex(snap)

	var services []model.Service
	claimedPorts := map[int]bool{}

	// Containers come first: a published port belongs to its container even
	// though the host socket is held by a forwarding process.
	for i := range snap.Containers {
		container := &snap.Containers[i]
		if container.State != "" && container.State != "running" {
			continue
		}
		svc := c.serviceFromContainer(container, snap, idx)
		for _, port := range container.HostPorts() {
			claimedPorts[port] = true
		}
		services = append(services, svc)
	}

	// Remaining listeners are host processes, grouped by owning pid so that a
	// server bound to both 127.0.0.1 and ::1 is one service, not two.
	byPID := map[int][]model.Listener{}
	var unowned []model.Listener
	for _, l := range snap.Listeners {
		if claimedPorts[l.Endpoint.Port] && isForwarder(processName(idx, l)) {
			continue
		}
		if l.PID == 0 {
			unowned = append(unowned, l)
			continue
		}
		byPID[l.PID] = append(byPID[l.PID], l)
	}

	pids := make([]int, 0, len(byPID))
	for pid := range byPID {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		// A process inside a container that is also visible on the host would
		// otherwise be reported twice.
		if _, inContainer := idx.containerByPID[pid]; inContainer {
			continue
		}
		services = append(services, c.serviceFromProcess(pid, byPID[pid], idx))
	}

	for _, l := range unowned {
		if claimedPorts[l.Endpoint.Port] {
			continue
		}
		services = append(services, serviceFromUnownedPort(l))
	}

	attachConnections(services, snap.Connections, idx)
	sortServices(services)
	snap.Services = services
}

func buildIndex(snap *model.Snapshot) *index {
	idx := &index{
		processByPID:        make(map[int]*model.Process, len(snap.Processes)),
		containerByPID:      map[int]*model.Container{},
		containerByHostPort: map[int]*model.Container{},
		serviceByPort:       map[int]string{},
	}
	for i := range snap.Processes {
		idx.processByPID[snap.Processes[i].PID] = &snap.Processes[i]
	}
	for i := range snap.Containers {
		container := &snap.Containers[i]
		if container.PID > 0 {
			idx.containerByPID[container.PID] = container
		}
		for _, port := range container.HostPorts() {
			idx.containerByHostPort[port] = container
		}
	}
	return idx
}

func (c *Correlator) serviceFromContainer(container *model.Container, snap *model.Snapshot, idx *index) model.Service {
	svc := model.Service{
		ID:        containerServiceID(container),
		Name:      container.Name,
		Source:    model.SourceContainer,
		Container: container,
		Evidence: []model.Evidence{
			model.Observed("docker", fmt.Sprintf("container %s from image %s", container.Name, container.Image), 0.99),
		},
	}
	if proc, ok := idx.processByPID[container.PID]; ok {
		svc.Process = proc
		svc.Evidence = append(svc.Evidence,
			model.Observed("pid", fmt.Sprintf("container pid %d matches host process %s", container.PID, proc.Name), 0.95))
	}
	for _, p := range container.Ports {
		if p.HostPort == 0 {
			continue
		}
		address := p.HostAddress
		if address == "" {
			address = "*"
		}
		svc.Endpoints = append(svc.Endpoints, model.Endpoint{
			Protocol: p.Protocol,
			Address:  address,
			Port:     p.HostPort,
		})
		svc.Evidence = append(svc.Evidence,
			model.Observed("docker", fmt.Sprintf("publishes %d/%s to host port %d", p.ContainerPort, p.Protocol, p.HostPort), 0.99))
	}
	if compose := container.ComposeProject(); compose != "" {
		svc.Application = compose
		svc.Evidence = append(svc.Evidence,
			model.Observed("docker", "compose project "+compose, 0.95))
		if service := container.ComposeService(); service != "" {
			svc.Name = service
		}
	}
	if dir, ok := container.Labels["com.docker.compose.project.working_dir"]; ok && dir != "" {
		svc.WorkingDir = dir
		if info := c.projects.Detect(dir); info != nil {
			svc.Project = info.Name
		}
	}
	return svc
}

func (c *Correlator) serviceFromProcess(pid int, listeners []model.Listener, idx *index) model.Service {
	svc := model.Service{
		ID:     fmt.Sprintf("svc:host:%d", pid),
		Source: model.SourceHost,
	}
	proc, ok := idx.processByPID[pid]
	if ok {
		svc.Process = proc
		svc.Name = proc.Name
		svc.Runtime = proc.Runtime
		svc.RuntimeVersion = proc.RuntimeVersion
		svc.WorkingDir = proc.WorkingDir
		svc.Evidence = append(svc.Evidence,
			model.Observed("process", fmt.Sprintf("pid %d is %s", pid, proc.Name), 0.99))
	} else {
		// The socket layer named the process even though the process listing
		// did not include it, which happens when a process exits mid-scan.
		svc.Name = listeners[0].Process
		if svc.Name == "" {
			svc.Name = fmt.Sprintf("pid-%d", pid)
		}
		svc.Evidence = append(svc.Evidence,
			model.Observed("socket", fmt.Sprintf("pid %d holds a listening socket", pid), 0.8))
	}

	seen := map[string]bool{}
	for _, l := range listeners {
		key := string(l.Endpoint.Protocol.Base()) + l.Endpoint.Address + fmt.Sprint(l.Endpoint.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		svc.Endpoints = append(svc.Endpoints, l.Endpoint)
		svc.Evidence = append(svc.Evidence,
			model.Observed("socket", fmt.Sprintf("listening on %s/%s", l.Endpoint, l.Endpoint.Protocol.Base()), 0.99))
	}
	sortEndpoints(svc.Endpoints)

	if proc != nil && proc.WorkingDir != "" {
		if info := c.projects.Detect(proc.WorkingDir); info != nil {
			svc.Project = info.Name
			svc.Application = info.Application()
			svc.Evidence = append(svc.Evidence,
				model.Observed("project", fmt.Sprintf("working directory belongs to %s (%s)", info.Name, relativeManifest(info)), 0.9))
		}
	}
	return svc
}

// serviceFromUnownedPort represents a port whose owner could not be
// determined. Reporting it as unknown is more useful than hiding it: the user
// learns the port is taken and that seeing by what requires more privilege.
func serviceFromUnownedPort(l model.Listener) model.Service {
	return model.Service{
		ID:        fmt.Sprintf("svc:port:%d", l.Endpoint.Port),
		Name:      fmt.Sprintf("unknown:%d", l.Endpoint.Port),
		Source:    model.SourceHost,
		Endpoints: []model.Endpoint{l.Endpoint},
		Evidence: []model.Evidence{
			model.Observed("socket", fmt.Sprintf("port %d is listening but its owner is not visible to this user", l.Endpoint.Port), 0.99),
		},
	}
}

// attachConnections gives each service the connections its process opened, so
// dependency detection and inspect output can use them.
func attachConnections(services []model.Service, conns []model.Connection, idx *index) {
	byPID := map[int][]model.Connection{}
	for _, conn := range conns {
		if conn.PID > 0 {
			byPID[conn.PID] = append(byPID[conn.PID], conn)
		}
	}
	for i := range services {
		pid := services[i].PID()
		if pid == 0 {
			continue
		}
		services[i].Connections = byPID[pid]
	}
}

// forwarders are the helper processes that hold a host socket on behalf of a
// container. Attributing their ports to them would report "com.docker.backend
// is listening on 5432", which is true and useless.
var forwarders = map[string]bool{
	"docker-proxy":        true,
	"com.docker.backend":  true,
	"vpnkit":              true,
	"vpnkit-bridge":       true,
	"rootlesskit":         true,
	"orbstack-helper":     true,
	"OrbStack Helper":     true,
	"qemu-system-aarch64": true,
	"containerd":          true,
	"podman":              true,
	"gvproxy":             true,
}

func isForwarder(name string) bool {
	if name == "" {
		// An unattributed socket on a published container port is almost
		// certainly the runtime's forwarder, held by a root-owned process.
		return true
	}
	if forwarders[name] {
		return true
	}
	lower := strings.ToLower(name)
	return strings.Contains(lower, "docker") || strings.Contains(lower, "orbstack") || strings.Contains(lower, "colima")
}

func processName(idx *index, l model.Listener) string {
	if proc, ok := idx.processByPID[l.PID]; ok {
		return proc.Name
	}
	return l.Process
}

func containerServiceID(c *model.Container) string {
	name := c.Name
	if name == "" {
		name = c.ShortID()
	}
	return "svc:docker:" + name
}

func relativeManifest(info *project.Info) string {
	if info.Manifest == "" {
		return "git repository"
	}
	if i := strings.LastIndex(info.Manifest, "/"); i >= 0 {
		return info.Manifest[i+1:]
	}
	return info.Manifest
}

func sortEndpoints(eps []model.Endpoint) {
	sort.SliceStable(eps, func(i, j int) bool {
		if eps[i].Port != eps[j].Port {
			return eps[i].Port < eps[j].Port
		}
		return eps[i].Address < eps[j].Address
	})
}

// sortServices orders services by their primary port so that output is stable
// between runs and reads like a port list.
func sortServices(services []model.Service) {
	sort.SliceStable(services, func(i, j int) bool {
		pi, pj := services[i].PrimaryPort(), services[j].PrimaryPort()
		if pi != pj {
			if pi == 0 {
				return false
			}
			if pj == 0 {
				return true
			}
			return pi < pj
		}
		return services[i].ID < services[j].ID
	})
}
