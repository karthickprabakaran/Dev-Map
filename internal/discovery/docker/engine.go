package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// apiVersion is pinned low enough that older daemons accept it; the daemon
// negotiates upward on its own and the fields DevMap reads are ancient.
const apiVersion = "v1.41"

// socketCandidates lists where a Docker-compatible daemon commonly listens.
// They are probed in order, which is what lets DevMap work under Docker
// Desktop, Colima, Rancher Desktop, OrbStack and Podman without configuration.
func socketCandidates() []string {
	home, _ := os.UserHomeDir()
	paths := []string{
		"/var/run/docker.sock",
	}
	if home != "" {
		paths = append(paths,
			filepath.Join(home, ".docker", "run", "docker.sock"),
			filepath.Join(home, ".orbstack", "run", "docker.sock"),
			filepath.Join(home, ".colima", "default", "docker.sock"),
			filepath.Join(home, ".rd", "docker.sock"),
			filepath.Join(home, ".local", "share", "containers", "podman", "machine", "podman.sock"),
		)
	}
	if runDir := os.Getenv("XDG_RUNTIME_DIR"); runDir != "" {
		paths = append(paths, filepath.Join(runDir, "docker.sock"), filepath.Join(runDir, "podman", "podman.sock"))
	}
	return paths
}

// Engine is a Docker Engine API client.
type Engine struct {
	client *http.Client
	host   string
	label  string
}

// NewEngine connects to the first reachable container runtime socket.
//
// DOCKER_HOST wins when set, so a user pointing at a remote or non-standard
// daemon gets what they asked for.
func NewEngine(ctx context.Context) (*Engine, error) {
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		e, err := NewEngineFor(host)
		if err != nil {
			return nil, err
		}
		if err := e.ping(ctx); err != nil {
			return nil, fmt.Errorf("DOCKER_HOST=%s: %w", host, err)
		}
		return e, nil
	}
	for _, path := range socketCandidates() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		e := unixEngine(path)
		if err := e.ping(ctx); err != nil {
			continue
		}
		return e, nil
	}
	return nil, ErrUnavailable
}

func unixEngine(path string) *Engine {
	return &Engine{
		host:  "http://docker",
		label: path,
		client: &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", path)
				},
			},
		},
	}
}

// NewEngineFor connects to a specific daemon address, in the same forms
// DOCKER_HOST accepts: a unix socket path or a tcp/http endpoint.
func NewEngineFor(host string) (*Engine, error) {
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("parse DOCKER_HOST: %w", err)
	}
	switch u.Scheme {
	case "unix", "":
		return unixEngine(u.Path), nil
	case "tcp", "http", "https":
		scheme := "http"
		if u.Scheme == "https" {
			scheme = "https"
		}
		return &Engine{
			host:   scheme + "://" + u.Host,
			label:  host,
			client: &http.Client{Timeout: 5 * time.Second},
		}, nil
	}
	return nil, fmt.Errorf("unsupported DOCKER_HOST scheme %q", u.Scheme)
}

// Name implements Provider.
func (e *Engine) Name() string { return "docker" }

// Endpoint returns the socket or address the client is connected to.
func (e *Engine) Endpoint() string { return e.label }

func (e *Engine) ping(ctx context.Context) error {
	return e.get(ctx, "/_ping", nil)
}

func (e *Engine) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.host+"/"+apiVersion+path, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("docker api %s: %s", path, resp.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode docker api %s: %w", path, err)
	}
	return nil
}

// ListContainers implements Provider.
func (e *Engine) ListContainers(ctx context.Context, opts Options) ([]model.Container, error) {
	path := "/containers/json"
	if opts.All {
		path += "?all=1"
	}
	var raw []apiContainer
	if err := e.get(ctx, path, &raw); err != nil {
		return nil, err
	}
	containers := make([]model.Container, len(raw))
	for i, c := range raw {
		containers[i] = c.toModel()
	}
	if opts.Inspect {
		e.inspectAll(ctx, containers, opts)
	}
	sort.Slice(containers, func(i, j int) bool { return containers[i].Name < containers[j].Name })
	return containers, nil
}

// inspectAll fills in the host PID and environment for every container. The
// calls are independent, so they run concurrently with a small bound: a
// developer machine has few containers and the daemon should not be flooded.
func (e *Engine) inspectAll(ctx context.Context, containers []model.Container, opts Options) {
	const workers = 4
	var wg sync.WaitGroup
	work := make(chan int)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				detail, err := e.InspectContainer(ctx, containers[idx].ID)
				if err != nil {
					continue
				}
				containers[idx].PID = detail.PID
				if len(detail.Networks) > 0 {
					containers[idx].Networks = detail.Networks
				}
				if opts.Environment {
					containers[idx].Env = detail.Env
				}
			}
		}()
	}
	for i := range containers {
		select {
		case work <- i:
		case <-ctx.Done():
			close(work)
			wg.Wait()
			return
		}
	}
	close(work)
	wg.Wait()
}

// InspectContainer implements Provider.
func (e *Engine) InspectContainer(ctx context.Context, id string) (*model.Container, error) {
	var raw apiContainerInspect
	if err := e.get(ctx, "/containers/"+id+"/json", &raw); err != nil {
		return nil, err
	}
	c := raw.toModel()
	return &c, nil
}

// apiContainer is the subset of GET /containers/json that DevMap uses.
type apiContainer struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	Command string   `json:"Command"`
	State   string   `json:"State"`
	Status  string   `json:"Status"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	Labels          map[string]string `json:"Labels"`
	NetworkSettings struct {
		Networks map[string]struct{} `json:"Networks"`
	} `json:"NetworkSettings"`
	Mounts []struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Name        string `json:"Name"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
}

func (a apiContainer) toModel() model.Container {
	c := model.Container{
		ID:      a.ID,
		Name:    containerName(a.Names),
		Image:   a.Image,
		State:   a.State,
		Status:  a.Status,
		Command: a.Command,
		Labels:  a.Labels,
		Runtime: "docker",
	}
	if _, tag, ok := strings.Cut(lastPathSegment(a.Image), ":"); ok {
		c.ImageTag = tag
	}
	for _, p := range a.Ports {
		// An entry without a public port is exposed inside the container
		// network only and is not reachable from the host.
		if p.PublicPort == 0 {
			continue
		}
		c.Ports = append(c.Ports, model.PortMapping{
			HostAddress:   p.IP,
			HostPort:      p.PublicPort,
			ContainerPort: p.PrivatePort,
			Protocol:      model.Protocol(strings.ToLower(p.Type)),
		})
	}
	sort.Slice(c.Ports, func(i, j int) bool { return c.Ports[i].HostPort < c.Ports[j].HostPort })
	for name := range a.NetworkSettings.Networks {
		c.Networks = append(c.Networks, name)
	}
	sort.Strings(c.Networks)
	for _, m := range a.Mounts {
		src := m.Source
		if src == "" {
			src = m.Name
		}
		c.Mounts = append(c.Mounts, model.Mount{Type: m.Type, Source: src, Destination: m.Destination})
	}
	return c
}

// apiContainerInspect is the subset of GET /containers/{id}/json that DevMap
// uses. The host PID it carries is what links a container to a real process.
type apiContainerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Pid     int    `json:"Pid"`
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
		Cmd    []string          `json:"Cmd"`
	} `json:"Config"`
	NetworkSettings struct {
		Networks map[string]struct{} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (a apiContainerInspect) toModel() model.Container {
	c := model.Container{
		ID:      a.ID,
		Name:    strings.TrimPrefix(a.Name, "/"),
		Image:   a.Config.Image,
		State:   a.State.Status,
		PID:     a.State.Pid,
		Labels:  a.Config.Labels,
		Command: strings.Join(a.Config.Cmd, " "),
		Runtime: "docker",
		Env:     parseEnvList(a.Config.Env),
	}
	for name := range a.NetworkSettings.Networks {
		c.Networks = append(c.Networks, name)
	}
	sort.Strings(c.Networks)
	return c
}

func parseEnvList(entries []string) map[string]string {
	if len(entries) == 0 {
		return nil
	}
	env := make(map[string]string, len(entries))
	for _, e := range entries {
		if k, v, ok := strings.Cut(e, "="); ok {
			env[k] = v
		}
	}
	return env
}

func containerName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return strings.TrimPrefix(names[0], "/")
}

func lastPathSegment(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}
