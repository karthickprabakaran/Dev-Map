package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Mermaid writes the topology as a Mermaid flowchart.
//
// Only services and their dependencies are drawn. The full graph also holds
// port, container and network nodes, but a diagram that shows every one of
// them stops being a picture of the architecture and becomes a picture of the
// data model.
func Mermaid(w io.Writer, snap *model.Snapshot, opts DiagramOptions) error {
	var b strings.Builder
	b.WriteString("flowchart LR\n")

	scope := scopeFor(snap, opts)
	byApp := map[string][]*model.Service{}
	var order []string
	for _, svc := range scope.services {
		app := svc.Application
		if svc.Type.Infrastructure() {
			app = ""
		}
		if _, seen := byApp[app]; !seen {
			order = append(order, app)
		}
		byApp[app] = append(byApp[app], svc)
	}

	for _, app := range order {
		services := byApp[app]
		indent := "    "
		if app != "" {
			fmt.Fprintf(&b, "    subgraph %s[\"%s\"]\n", sanitizeID("app_"+app), escapeMermaid(app))
			indent = "        "
		}
		for _, svc := range services {
			fmt.Fprintf(&b, "%s%s[\"%s\"]\n", indent, sanitizeID(svc.ID), mermaidLabel(svc))
		}
		if app != "" {
			b.WriteString("    end\n")
		}
	}

	for _, svc := range scope.services {
		for _, dep := range svc.Dependencies {
			if !scope.included[dep.Target] {
				continue
			}
			// A dashed line marks a relationship that was configured but never
			// observed, so the diagram keeps the distinction the model makes.
			arrow := "-->"
			if !hasObservedEvidence(dep.Evidence) {
				arrow = "-.->"
			}
			fmt.Fprintf(&b, "    %s %s|%s| %s\n",
				sanitizeID(svc.ID), arrow, escapeMermaid(edgeLabel(dep)), sanitizeID(dep.Target))
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func mermaidLabel(svc *model.Service) string {
	label := escapeMermaid(svc.Name)
	if port := svc.PrimaryPort(); port > 0 {
		label += fmt.Sprintf("<br/>:%d", port)
	}
	detail := svc.Framework
	if detail == "" {
		detail = svc.Type.Display()
	}
	if detail != "" && detail != "unknown" {
		label += "<br/>" + escapeMermaid(detail)
	}
	return label
}

func hasObservedEvidence(evidence []model.Evidence) bool {
	for _, e := range evidence {
		if e.Type == model.EvidenceObserved {
			return true
		}
	}
	return false
}

// escapeMermaid removes the characters that would break out of a node label.
func escapeMermaid(s string) string {
	replacer := strings.NewReplacer(`"`, "'", "[", "(", "]", ")", "{", "(", "}", ")", "|", "/")
	return replacer.Replace(s)
}
