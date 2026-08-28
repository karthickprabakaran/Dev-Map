package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/render"
)

func newPortsCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "ports",
		Short: "List listening ports and what owns them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			if g.json {
				return render.JSON(g.out, snap, g.jsonOptions())
			}
			return g.terminal().Ports(snap)
		},
	}
}

func newPsCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "ps",
		Short: "List processes that hold a listening socket",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			if g.json {
				return render.JSON(g.out, snap, g.jsonOptions())
			}
			return g.terminal().Processes(snap)
		},
	}
}

func newInspectCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <port|pid|name>",
		Short: "Show everything known about one service",
		Long: `Inspect resolves its argument in the order a developer means it: a number
that something is listening on is a port, a number that matches a running
process is a pid, and anything else is matched against service names.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			svc, port, err := resolveTarget(snap, args[0])
			if err != nil {
				return err
			}
			if g.json {
				return render.JSONValue(g.out, svc, g.jsonOptions())
			}
			return g.terminal().Inspect(snap, svc, port)
		},
	}
}

func newWhyCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "why <port>",
		Short: "Explain why a port is occupied",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			port, err := strconv.Atoi(args[0])
			if err != nil || port <= 0 || port > 65535 {
				return fmt.Errorf("%q is not a valid port number", args[0])
			}
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			if g.json {
				owners := snap.ServicesOnPort(port)
				if owners == nil {
					owners = []*model.Service{}
				}
				return render.JSONValue(g.out, map[string]any{
					"port":     port,
					"occupied": len(owners) > 0,
					"services": owners,
				}, g.jsonOptions())
			}
			return g.terminal().Why(snap, port)
		},
	}
}

func newGraphCommand(g *globals) *cobra.Command {
	var format string
	var output string
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Render the local architecture",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			if output == "" {
				return g.renderGraph(g.out, snap, format)
			}
			f, err := os.Create(output)
			if err != nil {
				return fmt.Errorf("create %s: %w", output, err)
			}
			if err := g.renderGraph(f, snap, format); err != nil {
				_ = f.Close()
				return err
			}
			// The close error matters here: buffered output that never
			// reached the disk would otherwise be reported as success.
			if err := f.Close(); err != nil {
				return fmt.Errorf("write %s: %w", output, err)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&format, "format", "f", "terminal", "output format: terminal, mermaid, dot, json")
	cmd.Flags().StringVarP(&output, "output", "o", "", "write to a file instead of stdout")
	return cmd
}

// renderGraph writes the topology in the requested format.
func (g *globals) renderGraph(w io.Writer, snap *model.Snapshot, format string) error {
	switch strings.ToLower(format) {
	case "", "terminal", "text":
		if g.json {
			return render.JSON(w, snap, render.JSONOptions{Indent: true, Graph: true})
		}
		t := g.terminal()
		t.Out = w
		return t.Graph(snap)
	case "mermaid", "mmd":
		return render.Mermaid(w, snap, render.DiagramOptions{All: g.all})
	case "dot", "graphviz":
		return render.Dot(w, snap, render.DiagramOptions{All: g.all})
	case "json":
		return render.JSON(w, snap, render.JSONOptions{Indent: true, Graph: true})
	default:
		return fmt.Errorf("unknown format %q: expected terminal, mermaid, dot or json", format)
	}
}

func newVersionCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the devmap version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(g.out, "devmap %s\n", version)
			return err
		},
	}
}

// resolveTarget maps an inspect argument onto a service.
func resolveTarget(snap *model.Snapshot, arg string) (*model.Service, int, error) {
	if n, err := strconv.Atoi(arg); err == nil {
		if owners := snap.ServicesOnPort(n); len(owners) > 0 {
			return owners[0], n, nil
		}
		if owners := snap.ServicesForPID(n); len(owners) > 0 {
			return owners[0], 0, nil
		}
		if proc := snap.ProcessByPID(n); proc != nil {
			return nil, 0, fmt.Errorf("process %d (%s) is running but holds no listening socket", n, proc.Name)
		}
		return nil, 0, fmt.Errorf("nothing is listening on port %d and no process has pid %d", n, n)
	}

	lower := strings.ToLower(arg)
	var partial *model.Service
	for i := range snap.Services {
		svc := &snap.Services[i]
		name := strings.ToLower(svc.Name)
		if name == lower || svc.ID == arg {
			return svc, 0, nil
		}
		if partial == nil && strings.Contains(name, lower) {
			partial = svc
		}
	}
	if partial != nil {
		return partial, 0, nil
	}
	return nil, 0, fmt.Errorf("no service matches %q", arg)
}
