package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Graph renders the dependency graph as a tree, laid out from the services
// nothing depends on down to the ones everything does. That ordering is what
// makes the picture read like an architecture diagram rather than a list.
func (t *Terminal) Graph(snap *model.Snapshot) error {
	s := t.Style
	t.println(s.Bold("DEPENDENCY GRAPH"))
	t.println()

	deps := dependencyIndex(snap)
	roots := rootServices(snap, deps)

	if len(roots) == 0 {
		t.println(s.Gray("No services were discovered."))
		return t.err
	}

	for _, root := range roots {
		t.graphNode(snap, deps, root, "", true, map[string]bool{}, true)
		t.println()
	}

	isolated := isolatedServices(snap, deps)
	if len(isolated) > 0 {
		t.println(s.Bold("NO OBSERVED RELATIONSHIPS"))
		t.println()
		named, anonymous := splitIdentified(isolated)
		for _, svc := range named {
			t.printf("  %s\n", t.graphLabel(svc))
		}
		if t.ShowAll {
			for _, svc := range anonymous {
				t.printf("  %s\n", t.graphLabel(svc))
			}
		} else if len(anonymous) > 0 {
			t.printf("  %s\n", s.Gray(fmt.Sprintf(
				"and %s with no identifiable project — --all to list them",
				plural(len(anonymous), "service", "services"))))
		}
		t.println()
	}

	t.renderSummary(snap)
	t.renderProviderNotes(snap)
	return t.err
}

// graphNode prints one service and recurses into its dependencies.
func (t *Terminal) graphNode(snap *model.Snapshot, deps map[string][]model.Dependency, svc *model.Service, prefix string, last bool, visited map[string]bool, root bool) {
	s := t.Style
	if root {
		t.printf("%s\n", t.graphLabel(svc))
	}
	if visited[svc.ID] {
		return
	}
	visited[svc.ID] = true

	children := deps[svc.ID]
	for i, dep := range children {
		target := snap.Service(dep.Target)
		if target == nil {
			continue
		}
		isLast := i == len(children)-1
		connector := s.Branch(isLast)
		edge := s.Arrow()
		if dep.Protocol != "" {
			edge = s.Gray(dep.Protocol) + " " + s.Arrow()
		}
		t.printf("%s%s %s %s  %s\n", prefix, connector, edge, t.graphLabel(target), s.Confidence(dep.Confidence))

		childPrefix := prefix + "   "
		if !isLast {
			childPrefix = prefix + s.Pipe() + "  "
		}
		t.graphNode(snap, deps, target, childPrefix, isLast, visited, false)
	}
}

func (t *Terminal) graphLabel(svc *model.Service) string {
	s := t.Style
	label := s.Bold(svc.Name)
	if port := svc.PrimaryPort(); port > 0 {
		label += " " + s.Cyan(fmt.Sprintf(":%d", port))
	}
	detail := svc.Type.Display()
	if svc.Framework != "" {
		detail = svc.Framework
	}
	if detail != "" && detail != "unknown" {
		label += s.Gray("  " + detail)
	}
	if svc.Source == model.SourceContainer {
		label += s.Gray(" [docker]")
	}
	return label
}

func dependencyIndex(snap *model.Snapshot) map[string][]model.Dependency {
	deps := map[string][]model.Dependency{}
	for i := range snap.Services {
		if len(snap.Services[i].Dependencies) > 0 {
			deps[snap.Services[i].ID] = snap.Services[i].Dependencies
		}
	}
	return deps
}

// rootServices returns the services to start drawing from: those that depend
// on something but that nothing depends on. A frontend is a root; the database
// under it is not.
func rootServices(snap *model.Snapshot, deps map[string][]model.Dependency) []*model.Service {
	depended := map[string]bool{}
	for _, list := range deps {
		for _, dep := range list {
			depended[dep.Target] = true
		}
	}
	var roots []*model.Service
	for i := range snap.Services {
		svc := &snap.Services[i]
		if len(deps[svc.ID]) > 0 && !depended[svc.ID] {
			roots = append(roots, svc)
		}
	}
	// A cycle would leave every member depended-on and produce no roots; fall
	// back to whatever has outgoing edges so the graph is never empty.
	if len(roots) == 0 {
		for i := range snap.Services {
			if len(deps[snap.Services[i].ID]) > 0 {
				roots = append(roots, &snap.Services[i])
			}
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].Name < roots[j].Name })
	return roots
}

// isolatedServices returns services with no relationships in either direction.
func isolatedServices(snap *model.Snapshot, deps map[string][]model.Dependency) []*model.Service {
	depended := map[string]bool{}
	for _, list := range deps {
		for _, dep := range list {
			depended[dep.Target] = true
		}
	}
	var out []*model.Service
	for i := range snap.Services {
		svc := &snap.Services[i]
		if len(deps[svc.ID]) == 0 && !depended[svc.ID] {
			out = append(out, svc)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i].PrimaryPort(), out[j].PrimaryPort()
		if pi != pj {
			return pi < pj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// splitIdentified separates services DevMap could say something about from the
// unidentified tail, so the diagram is not buried under system daemons.
func splitIdentified(services []*model.Service) (named, anonymous []*model.Service) {
	for _, svc := range services {
		if svc.Type != model.ServiceUnknown || svc.Project != "" || svc.Container != nil {
			named = append(named, svc)
			continue
		}
		anonymous = append(anonymous, svc)
	}
	return named, anonymous
}

// sanitizeID turns a service id into an identifier that diagram formats accept.
func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}
