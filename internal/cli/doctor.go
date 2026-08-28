package cli

import (
	"github.com/spf13/cobra"

	"github.com/karthickprabakaran/devmap/internal/render"
	"github.com/karthickprabakaran/devmap/internal/topology"
)

func newDoctorCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose problems in the local development environment",
		Long: `Doctor looks for the failures that waste an afternoon: a port claimed
twice, a service configured to reach a database that is not running, a
container left behind from last week, and anything discovery could not see.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			snap, err := g.run(cmd.Context())
			if err != nil {
				return err
			}
			findings := topology.Analyze(snap)
			if g.json {
				if findings == nil {
					findings = []topology.Finding{}
				}
				return render.JSONValue(g.out, map[string]any{
					"findings": findings,
					"count":    len(findings),
				}, g.jsonOptions())
			}
			return g.terminal().Doctor(findings)
		},
	}
}
