package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// dotShapes gives each service type a shape, following the usual conventions
// so the diagram is readable without a legend.
var dotShapes = map[model.ServiceType]string{
	model.ServiceDatabase: "cylinder",
	model.ServiceCache:    "cylinder",
	model.ServiceStorage:  "cylinder",
	model.ServiceQueue:    "cds",
	model.ServiceProxy:    "diamond",
	model.ServiceFrontend: "box",
	model.ServiceBackend:  "box",
}

// Dot writes the topology in Graphviz DOT format.
func Dot(w io.Writer, snap *model.Snapshot, opts DiagramOptions) error {
	var b strings.Builder
	b.WriteString("digraph devmap {\n")
	b.WriteString("    rankdir=LR;\n")
	b.WriteString("    node [fontname=\"Helvetica\", style=rounded];\n")
	b.WriteString("    edge [fontname=\"Helvetica\", fontsize=10];\n\n")

	scope := scopeFor(snap, opts)
	for _, svc := range scope.services {
		shape := dotShapes[svc.Type]
		if shape == "" {
			shape = "box"
		}
		fmt.Fprintf(&b, "    %q [label=%q, shape=%s];\n", svc.ID, dotLabel(svc), shape)
	}
	b.WriteString("\n")

	for _, svc := range scope.services {
		for _, dep := range svc.Dependencies {
			if !scope.included[dep.Target] {
				continue
			}
			style := "solid"
			if !hasObservedEvidence(dep.Evidence) {
				style = "dashed"
			}
			fmt.Fprintf(&b, "    %q -> %q [label=%q, style=%s];\n", svc.ID, dep.Target, edgeLabel(dep), style)
		}
	}
	b.WriteString("}\n")

	_, err := io.WriteString(w, b.String())
	return err
}

func dotLabel(svc *model.Service) string {
	// The label is built with real newlines; %q renders them as the \n escape
	// that DOT expects, whereas embedding a literal backslash here would be
	// escaped again into an inert \\n.
	label := svc.Name
	if port := svc.PrimaryPort(); port > 0 {
		label += fmt.Sprintf("\n:%d", port)
	}
	detail := svc.Framework
	if detail == "" {
		detail = svc.Type.Display()
	}
	if detail != "" && detail != "unknown" {
		label += "\n" + detail
	}
	return label
}
