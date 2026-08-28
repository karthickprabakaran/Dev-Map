package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/render"
	"github.com/karthickprabakaran/devmap/internal/topology"
)

func newWatchCommand(g *globals) *cobra.Command {
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Follow topology changes as they happen",
		Long: `Watch re-runs discovery on an interval and prints what changed: services
starting and stopping, ports opening and closing, and dependencies appearing
as soon as the first connection is made.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return g.watch(cmd.Context(), interval)
		},
	}
	cmd.Flags().DurationVarP(&interval, "interval", "n", 2*time.Second, "how often to re-run discovery")
	return cmd
}

func (g *globals) watch(ctx context.Context, interval time.Duration) error {
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	// Discovery must finish inside its own interval or passes would pile up.
	if g.timeout > interval {
		g.timeout = interval
	}

	term := g.terminal()

	previous, err := g.run(ctx)
	if err != nil {
		return err
	}
	if !g.json {
		term.WatchHeader(interval)
	}
	// The opening frame is reported as a set of arrivals, so a session that
	// starts with a running stack still shows what is there.
	for _, svc := range previous.Services {
		g.emit(term, topology.Event{
			Kind:    topology.EventServiceStarted,
			Service: svc.Name,
			Detail:  describeService(svc),
		})
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return term.Err()
		case <-ticker.C:
		}
		current, err := g.run(ctx)
		if err != nil {
			// A single failed pass, typically a discovery timeout under load,
			// should not end the session; the next tick usually succeeds.
			term.WatchNotice("discovery failed: " + err.Error())
			continue
		}
		for _, event := range topology.Diff(previous, current) {
			g.emit(term, event)
		}
		previous = current
	}
}

func (g *globals) emit(term *render.Terminal, event topology.Event) {
	if g.json {
		_ = render.JSONValue(g.out, event, render.JSONOptions{})
		return
	}
	term.Event(event)
}

func describeService(svc model.Service) string {
	detail := svc.Type.Display()
	if port := svc.PrimaryPort(); port > 0 {
		detail = fmt.Sprintf("%s on :%d", detail, port)
	}
	if svc.Source == model.SourceContainer {
		detail += " (docker)"
	}
	return detail
}
