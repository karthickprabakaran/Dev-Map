package render

import "github.com/karthickprabakaran/devmap/internal/model"

// DiagramOptions controls what an exported diagram contains.
type DiagramOptions struct {
	// All keeps every discovered service. By default the unidentified tail of
	// system daemons is left out: they are real, but a diagram of the local
	// architecture that contains ten of the operating system's own listeners
	// communicates less than one that does not.
	All bool
}

// diagramScope is the set of services a diagram draws.
type diagramScope struct {
	services []*model.Service
	included map[string]bool
}

// scopeFor selects the services worth drawing. A service is kept when DevMap
// could say something about it, or when it takes part in a relationship —
// dropping the far end of an edge would misrepresent the topology.
func scopeFor(snap *model.Snapshot, opts DiagramOptions) diagramScope {
	related := map[string]bool{}
	for i := range snap.Services {
		for _, dep := range snap.Services[i].Dependencies {
			related[snap.Services[i].ID] = true
			related[dep.Target] = true
		}
	}
	scope := diagramScope{included: map[string]bool{}}
	for i := range snap.Services {
		svc := &snap.Services[i]
		identified := svc.Type != model.ServiceUnknown || svc.Project != "" || svc.Container != nil
		if !opts.All && !identified && !related[svc.ID] {
			continue
		}
		scope.services = append(scope.services, svc)
		scope.included[svc.ID] = true
	}
	return scope
}

// edgeLabel describes a dependency on a diagram edge.
func edgeLabel(dep model.Dependency) string {
	if dep.Protocol == "" {
		return formatConfidence(dep.Confidence)
	}
	return dep.Protocol + " " + formatConfidence(dep.Confidence)
}
