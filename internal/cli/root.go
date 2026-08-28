// Package cli defines the devmap command line.
//
// Commands are thin: they parse flags, run the pipeline and hand the snapshot
// to a renderer. Nothing here knows how a port is discovered or what makes a
// service a backend.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/karthickprabakaran/devmap/internal/config"
	"github.com/karthickprabakaran/devmap/internal/discovery"
	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/render"
	"github.com/karthickprabakaran/devmap/internal/topology"
)

// version is set at build time by the release tooling.
var version = "dev"

// SetVersion overrides the reported version, used by main.
func SetVersion(v string) {
	if v != "" {
		version = v
	}
}

// globals holds the flags shared by every command.
type globals struct {
	json       bool
	noColor    bool
	noDocker   bool
	noEnv      bool
	verbose    bool
	all        bool
	timeout    time.Duration
	configPath string
	cfg        *config.Config
	out        io.Writer
	errOut     io.Writer
}

// Execute runs the devmap command line.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	g := &globals{out: stdout, errOut: stderr}
	root := newRootCommand(g)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.ExecuteContext(ctx); err != nil {
		// Nothing can be done if the error itself cannot be reported.
		_, _ = fmt.Fprintln(stderr, "devmap: "+err.Error())
		return 1
	}
	return 0
}

func newRootCommand(g *globals) *cobra.Command {
	root := &cobra.Command{
		Use:   "devmap",
		Short: "Local runtime topology for developers",
		Long: `DevMap discovers the processes, ports, containers and projects running on
this machine, correlates them into services, and explains how they fit
together.

Run without arguments for an overview of everything listening locally.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(g.configPath)
			if err != nil {
				return err
			}
			g.cfg = cfg
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			if g.json {
				return render.JSON(g.out, snap, g.jsonOptions())
			}
			return g.terminal().Overview(snap)
		},
	}

	flags := root.PersistentFlags()
	flags.BoolVar(&g.json, "json", false, "emit machine-readable JSON")
	flags.BoolVar(&g.noColor, "no-color", false, "disable colored output")
	flags.BoolVar(&g.noDocker, "no-docker", false, "skip container discovery")
	flags.BoolVar(&g.noEnv, "no-env", false, "skip reading process environments for configuration evidence")
	flags.BoolVarP(&g.verbose, "verbose", "v", false, "show evidence and confidence detail")
	flags.BoolVarP(&g.all, "all", "a", false, "include services filtered out by configuration")
	flags.DurationVar(&g.timeout, "timeout", 10*time.Second, "discovery timeout")
	flags.StringVar(&g.configPath, "config", "", "path to config file (default ~/.config/devmap/config.yaml)")

	root.AddCommand(
		newPortsCommand(g),
		newPsCommand(g),
		newInspectCommand(g),
		newWhyCommand(g),
		newGraphCommand(g),
		newWatchCommand(g),
		newDoctorCommand(g),
		newVersionCommand(g),
	)
	return root
}

// run performs one discovery pass with the effective options.
func (g *globals) run(ctx context.Context) (*model.Snapshot, error) {
	pipeline := topology.NewPipeline()
	snap, err := pipeline.Run(ctx, g.discoveryOptions())
	if snap == nil {
		return nil, err
	}
	// A timeout means the map is incomplete rather than wrong; report it as a
	// provider note and still show what was found.
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		snap.Providers = append(snap.Providers, model.ProviderStatus{
			Name:   "discovery",
			Reason: fmt.Sprintf("timed out after %s; results may be incomplete", g.timeout),
		})
	} else if err != nil {
		return snap, err
	}
	if !g.all {
		g.cfg.Filter(snap)
	}
	return snap, nil
}

func (g *globals) discoveryOptions() discovery.Options {
	opts := discovery.DefaultOptions()
	opts.Timeout = g.timeout
	if g.noDocker || !g.cfg.Discovery.Docker {
		opts.Docker = false
	}
	if g.noEnv {
		opts.Environment = false
	}
	return opts
}

func (g *globals) terminal() *render.Terminal {
	t := render.NewTerminal(g.out)
	if g.noColor {
		t.Style.Color = false
	}
	t.Verbose = g.verbose
	t.ShowAll = g.all
	return t
}

func (g *globals) jsonOptions() render.JSONOptions {
	return render.JSONOptions{Indent: true, Graph: g.verbose}
}
