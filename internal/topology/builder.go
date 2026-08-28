// Package topology turns correlated services into the runtime graph and
// answers questions about it.
//
// The graph is the product's data model: every renderer, from the terminal
// table to a Mermaid export, reads the same graph rather than re-deriving the
// architecture in its own way.
package topology

import (
	"fmt"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Build constructs the runtime graph from a snapshot's services.
func Build(snap *model.Snapshot) *model.Graph {
	g := model.NewGraph()
	if snap == nil {
		return g
	}

	for i := range snap.Services {
		svc := &snap.Services[i]
		addServiceNode(g, svc)
		addApplicationNode(g, svc)
		addPortNodes(g, svc)
		addContainerNodes(g, svc)
	}

	for i := range snap.Services {
		svc := &snap.Services[i]
		for _, dep := range svc.Dependencies {
			if _, ok := g.Node(dep.Target); !ok {
				continue
			}
			g.AddEdge(model.Edge{
				From:       svc.ID,
				To:         dep.Target,
				Kind:       model.EdgeDependsOn,
				Label:      dep.Protocol,
				Confidence: dep.Confidence,
				Evidence:   dep.Evidence,
			})
		}
	}

	snap.Graph = g
	return g
}

func addServiceNode(g *model.Graph, svc *model.Service) {
	attrs := map[string]any{
		"type":       string(svc.Type),
		"confidence": svc.Confidence,
		"source":     string(svc.Source),
	}
	if port := svc.PrimaryPort(); port > 0 {
		attrs["port"] = port
	}
	if svc.Framework != "" {
		attrs["framework"] = svc.Framework
	}
	if svc.Runtime != "" {
		attrs["runtime"] = string(svc.Runtime)
	}
	if pid := svc.PID(); pid > 0 {
		attrs["pid"] = pid
	}
	if svc.Container != nil {
		attrs["image"] = svc.Container.Image
		attrs["container"] = svc.Container.Name
	}
	g.AddNode(model.Node{ID: svc.ID, Kind: model.NodeService, Label: svc.Name, Attrs: attrs})
}

func addApplicationNode(g *model.Graph, svc *model.Service) {
	if svc.Application == "" {
		return
	}
	id := "app:" + svc.Application
	g.AddNode(model.Node{ID: id, Kind: model.NodeApplication, Label: svc.Application})
	g.AddEdge(model.Edge{
		From: svc.ID,
		To:   id,
		Kind: model.EdgeBelongsTo,
		Evidence: []model.Evidence{
			model.Inferred("project", "service belongs to application "+svc.Application, 0.85),
		},
	})
}

func addPortNodes(g *model.Graph, svc *model.Service) {
	for _, ep := range svc.Endpoints {
		if ep.Port == 0 {
			continue
		}
		id := fmt.Sprintf("port:%d", ep.Port)
		g.AddNode(model.Node{
			ID:    id,
			Kind:  model.NodePort,
			Label: fmt.Sprintf(":%d", ep.Port),
			Attrs: map[string]any{"protocol": string(ep.Protocol.Base()), "address": ep.Address},
		})
		g.AddEdge(model.Edge{
			From: svc.ID,
			To:   id,
			Kind: model.EdgeListensOn,
			Evidence: []model.Evidence{
				model.Observed("socket", "listening on "+ep.String(), 0.99),
			},
		})
	}
}

func addContainerNodes(g *model.Graph, svc *model.Service) {
	container := svc.Container
	if container == nil {
		return
	}
	id := "container:" + container.Name
	g.AddNode(model.Node{
		ID:    id,
		Kind:  model.NodeContainer,
		Label: container.Name,
		Attrs: map[string]any{"image": container.Image, "state": container.State, "pid": container.PID},
	})
	g.AddEdge(model.Edge{
		From: id,
		To:   svc.ID,
		Kind: model.EdgeContains,
		Evidence: []model.Evidence{
			model.Observed("docker", "container runs this service", 0.99),
		},
	})
	for _, network := range container.Networks {
		netID := "network:" + network
		g.AddNode(model.Node{ID: netID, Kind: model.NodeNetwork, Label: network})
		// Membership of a container network is recorded, but it is not a
		// dependency: containers on one network can reach each other and
		// mostly do not. Only observed traffic or configuration promotes a
		// relationship to depends_on.
		g.AddEdge(model.Edge{
			From: id,
			To:   netID,
			Kind: model.EdgeBelongsTo,
			Evidence: []model.Evidence{
				model.Observed("docker", "attached to network "+network, 0.99),
			},
		})
	}
	for _, p := range container.Ports {
		if p.HostPort == 0 {
			continue
		}
		g.AddEdge(model.Edge{
			From:  id,
			To:    fmt.Sprintf("port:%d", p.HostPort),
			Kind:  model.EdgeExposes,
			Label: fmt.Sprintf("%d->%d", p.HostPort, p.ContainerPort),
			Evidence: []model.Evidence{
				model.Observed("docker", fmt.Sprintf("publishes container port %d on host port %d", p.ContainerPort, p.HostPort), 0.99),
			},
		})
	}
}
