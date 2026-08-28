// Package discovery coordinates the individual providers into a single
// normalized snapshot of the machine.
//
// Providers run concurrently and fail independently: an unavailable Docker
// daemon costs the user their container view and nothing else.
package discovery

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/karthickprabakaran/devmap/internal/discovery/docker"
	"github.com/karthickprabakaran/devmap/internal/discovery/network"
	"github.com/karthickprabakaran/devmap/internal/discovery/process"
	"github.com/karthickprabakaran/devmap/internal/model"
)

// Options controls what a discovery pass collects.
type Options struct {
	// Docker enables container discovery.
	Docker bool
	// Connections enables active-connection discovery, which is what turns
	// observed traffic into dependency edges.
	Connections bool
	// WorkingDirs enables per-process working directory lookup.
	WorkingDirs bool
	// Environment enables environment variable collection for configuration
	// evidence. Values may contain secrets and are redacted before display.
	Environment bool
	// Timeout bounds the whole pass.
	Timeout time.Duration
}

// DefaultOptions returns the options used by the default command: everything
// that is cheap and safe, which on a normal machine is everything.
func DefaultOptions() Options {
	return Options{
		Docker:      true,
		Connections: true,
		WorkingDirs: true,
		Environment: true,
		Timeout:     10 * time.Second,
	}
}

// Coordinator runs the discovery providers.
type Coordinator struct {
	Process process.Provider
	Network network.Provider
	// Docker is resolved lazily on first use because connecting to the daemon
	// socket is itself a discovery step that can fail.
	Docker docker.Provider
}

// New returns a coordinator wired to this platform's providers.
func New() *Coordinator {
	return &Coordinator{
		Process: process.New(),
		Network: network.New(),
	}
}

// Discover runs one full pass and returns a snapshot holding the normalized
// findings together with the status of every provider.
func (c *Coordinator) Discover(ctx context.Context, opts Options) (*model.Snapshot, error) {
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	host, _ := os.Hostname()
	snap := &model.Snapshot{
		Version:     model.SchemaVersion,
		GeneratedAt: time.Now(),
		Host:        host,
		Platform:    runtime.GOOS + "/" + runtime.GOARCH,
		Graph:       model.NewGraph(),
	}

	var mu sync.Mutex
	addStatus := func(s model.ProviderStatus) {
		mu.Lock()
		snap.Providers = append(snap.Providers, s)
		mu.Unlock()
	}

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		start := time.Now()
		procs, err := c.Process.ListProcesses(ctx)
		status := model.ProviderStatus{Name: "processes", Available: err == nil, Count: len(procs), Duration: time.Since(start)}
		if err != nil {
			status.Reason = err.Error()
		}
		mu.Lock()
		snap.Processes = procs
		mu.Unlock()
		addStatus(status)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		start := time.Now()
		listeners, err := c.Network.ListListeners(ctx)
		status := model.ProviderStatus{Name: "ports", Available: err == nil, Count: len(listeners), Duration: time.Since(start)}
		if err != nil {
			status.Reason = err.Error()
		}
		status.Degraded = c.Network.Degraded()

		var conns []model.Connection
		if opts.Connections && err == nil {
			conns, _ = c.Network.ListConnections(ctx)
		}
		mu.Lock()
		snap.Listeners = listeners
		snap.Connections = conns
		mu.Unlock()
		addStatus(status)
	}()

	if opts.Docker {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			containers, status := c.discoverContainers(ctx, opts)
			status.Duration = time.Since(start)
			mu.Lock()
			snap.Containers = containers
			mu.Unlock()
			addStatus(status)
		}()
	}

	wg.Wait()

	// Working directories are looked up after the fact and only for the
	// processes that actually hold a port: on a machine with 800 processes,
	// resolving every cwd would dominate the runtime for no benefit.
	if opts.WorkingDirs {
		c.enrichListeningProcesses(ctx, snap, opts)
	}

	// The process provider only learns what it cannot read while enriching, so
	// its degraded note is collected after that step rather than with its
	// initial status.
	if note := c.Process.Degraded(); note != "" {
		if status := snap.Provider("processes"); status != nil {
			status.Degraded = note
		}
	}

	sortProviders(snap.Providers)
	return snap, ctx.Err()
}

func (c *Coordinator) discoverContainers(ctx context.Context, opts Options) ([]model.Container, model.ProviderStatus) {
	status := model.ProviderStatus{Name: "docker"}
	provider := c.Docker
	if provider == nil {
		engine, err := docker.NewEngine(ctx)
		if err != nil {
			status.Reason = dockerReason(err)
			return nil, status
		}
		provider = engine
		c.Docker = engine
	}
	containers, err := provider.ListContainers(ctx, docker.Options{
		Inspect:     true,
		Environment: opts.Environment,
	})
	if err != nil {
		status.Reason = err.Error()
		return nil, status
	}
	status.Available = true
	status.Count = len(containers)
	if unattributed := countMissingPIDs(containers); unattributed > 0 {
		status.Degraded = "container host PIDs are unavailable, so container processes cannot be matched to host processes"
	}
	return containers, status
}

func dockerReason(err error) string {
	if errors.Is(err, docker.ErrUnavailable) {
		return "no container runtime socket found"
	}
	return err.Error()
}

func countMissingPIDs(containers []model.Container) int {
	n := 0
	for _, c := range containers {
		if c.State == "running" && c.PID == 0 {
			n++
		}
	}
	return n
}

// enrichListeningProcesses fills in working directories for the processes that
// own a listening socket or an outbound connection.
func (c *Coordinator) enrichListeningProcesses(ctx context.Context, snap *model.Snapshot, opts Options) {
	enricher, ok := c.Process.(process.Enricher)
	if !ok {
		return
	}
	pids := map[int]bool{}
	for _, l := range snap.Listeners {
		if l.PID > 0 {
			pids[l.PID] = true
		}
	}
	for _, conn := range snap.Connections {
		if conn.PID > 0 {
			pids[conn.PID] = true
		}
	}
	for _, container := range snap.Containers {
		if container.PID > 0 {
			pids[container.PID] = true
		}
	}
	if len(pids) == 0 {
		return
	}
	list := make([]int, 0, len(pids))
	for pid := range pids {
		list = append(list, pid)
	}
	enriched, err := enricher.Enrich(ctx, snap.Processes, process.Options{
		WorkingDirs: opts.WorkingDirs,
		Environment: opts.Environment,
		PIDs:        list,
	})
	if err == nil {
		snap.Processes = enriched
	}
}

func sortProviders(statuses []model.ProviderStatus) {
	order := map[string]int{"processes": 0, "ports": 1, "docker": 2}
	for i := 1; i < len(statuses); i++ {
		for j := i; j > 0 && order[statuses[j].Name] < order[statuses[j-1].Name]; j-- {
			statuses[j], statuses[j-1] = statuses[j-1], statuses[j]
		}
	}
}
