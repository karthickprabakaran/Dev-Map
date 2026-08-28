package model

import "sort"

// NodeKind enumerates what a graph node represents.
type NodeKind string

// The kinds of thing a graph node can represent.
const (
	NodeProcess     NodeKind = "process"
	NodeContainer   NodeKind = "container"
	NodeService     NodeKind = "service"
	NodePort        NodeKind = "port"
	NodeNetwork     NodeKind = "network"
	NodeApplication NodeKind = "application"
	NodeProject     NodeKind = "project"
	NodeExternal    NodeKind = "external"
)

// EdgeKind enumerates the relationships between nodes.
type EdgeKind string

// The relationships an edge can express.
const (
	EdgeListensOn        EdgeKind = "listens_on"
	EdgeContains         EdgeKind = "contains"
	EdgeExposes          EdgeKind = "exposes"
	EdgeConnectsTo       EdgeKind = "connects_to"
	EdgeDependsOn        EdgeKind = "depends_on"
	EdgeCommunicatesWith EdgeKind = "communicates_with"
	EdgeBelongsTo        EdgeKind = "belongs_to"
)

// Node is a vertex of the runtime graph.
type Node struct {
	ID     string         `json:"id"`
	Kind   NodeKind       `json:"kind"`
	Label  string         `json:"label"`
	Attrs  map[string]any `json:"attrs,omitempty"`
	Weight int            `json:"-"`
}

// Edge is a directed relationship carrying its own evidence and confidence.
type Edge struct {
	From       string     `json:"from"`
	To         string     `json:"to"`
	Kind       EdgeKind   `json:"kind"`
	Label      string     `json:"label,omitempty"`
	Confidence float64    `json:"confidence,omitempty"`
	Evidence   []Evidence `json:"evidence,omitempty"`
}

// Graph is the in-memory runtime graph. A developer machine holds a small
// topology, so a map plus a slice is the right amount of machinery.
type Graph struct {
	Nodes map[string]Node `json:"nodes"`
	Edges []Edge          `json:"edges"`
}

// NewGraph returns an empty graph ready for use.
func NewGraph() *Graph {
	return &Graph{Nodes: map[string]Node{}}
}

// AddNode inserts a node, merging attributes when the node already exists.
func (g *Graph) AddNode(n Node) {
	if existing, ok := g.Nodes[n.ID]; ok {
		if n.Label != "" {
			existing.Label = n.Label
		}
		for k, v := range n.Attrs {
			if existing.Attrs == nil {
				existing.Attrs = map[string]any{}
			}
			existing.Attrs[k] = v
		}
		g.Nodes[n.ID] = existing
		return
	}
	g.Nodes[n.ID] = n
}

// AddEdge inserts an edge, merging evidence when the same relationship is
// discovered twice from different sources. Merging rather than duplicating is
// what lets an edge accumulate confidence across providers.
func (g *Graph) AddEdge(e Edge) {
	for i, existing := range g.Edges {
		if existing.From != e.From || existing.To != e.To || existing.Kind != e.Kind {
			continue
		}
		merged := existing
		merged.Evidence = append(merged.Evidence, e.Evidence...)
		merged.Confidence = CombineConfidence(merged.Evidence)
		if merged.Label == "" {
			merged.Label = e.Label
		}
		g.Edges[i] = merged
		return
	}
	if len(e.Evidence) > 0 && e.Confidence == 0 {
		e.Confidence = CombineConfidence(e.Evidence)
	}
	g.Edges = append(g.Edges, e)
}

// Node returns a node by id.
func (g *Graph) Node(id string) (Node, bool) {
	n, ok := g.Nodes[id]
	return n, ok
}

// SortedNodes returns nodes in a deterministic order so that repeated runs and
// exported diagrams do not churn.
func (g *Graph) SortedNodes() []Node {
	out := make([]Node, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// SortedEdges returns edges in a deterministic order.
func (g *Graph) SortedEdges() []Edge {
	out := append([]Edge(nil), g.Edges...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// EdgesFrom returns outgoing edges of the given kinds (all kinds if none given).
func (g *Graph) EdgesFrom(id string, kinds ...EdgeKind) []Edge {
	return g.filterEdges(func(e Edge) bool { return e.From == id }, kinds)
}

// EdgesTo returns incoming edges of the given kinds (all kinds if none given).
func (g *Graph) EdgesTo(id string, kinds ...EdgeKind) []Edge {
	return g.filterEdges(func(e Edge) bool { return e.To == id }, kinds)
}

func (g *Graph) filterEdges(match func(Edge) bool, kinds []EdgeKind) []Edge {
	var out []Edge
	for _, e := range g.SortedEdges() {
		if !match(e) {
			continue
		}
		if len(kinds) > 0 && !containsKind(kinds, e.Kind) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func containsKind(kinds []EdgeKind, k EdgeKind) bool {
	for _, want := range kinds {
		if want == k {
			return true
		}
	}
	return false
}
