package model

import "testing"

// Discovering the same relationship twice must strengthen it rather than
// duplicate it: that merging is what lets independent providers agree.
func TestGraphAddEdgeMergesEvidence(t *testing.T) {
	g := NewGraph()
	g.AddNode(Node{ID: "a", Kind: NodeService})
	g.AddNode(Node{ID: "b", Kind: NodeService})
	g.AddEdge(Edge{From: "a", To: "b", Kind: EdgeDependsOn, Evidence: []Evidence{Observed("socket", "", 0.6)}})
	g.AddEdge(Edge{From: "a", To: "b", Kind: EdgeDependsOn, Evidence: []Evidence{Configured("env", "", 0.6)}})

	if len(g.Edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(g.Edges))
	}
	edge := g.Edges[0]
	if len(edge.Evidence) != 2 {
		t.Fatalf("got %d evidence entries, want 2", len(edge.Evidence))
	}
	if edge.Confidence != 0.84 {
		t.Errorf("Confidence = %v, want 0.84", edge.Confidence)
	}
}

func TestGraphAddNodeMergesAttributes(t *testing.T) {
	g := NewGraph()
	g.AddNode(Node{ID: "a", Kind: NodeService, Label: "first", Attrs: map[string]any{"port": 8080}})
	g.AddNode(Node{ID: "a", Kind: NodeService, Label: "second", Attrs: map[string]any{"pid": 42}})

	node, ok := g.Node("a")
	if !ok {
		t.Fatal("node a is missing")
	}
	if node.Label != "second" {
		t.Errorf("Label = %q, want %q", node.Label, "second")
	}
	if node.Attrs["port"] != 8080 || node.Attrs["pid"] != 42 {
		t.Errorf("Attrs = %v, want both attributes preserved", node.Attrs)
	}
}

func TestGraphEdgeQueries(t *testing.T) {
	g := NewGraph()
	g.AddEdge(Edge{From: "a", To: "b", Kind: EdgeDependsOn})
	g.AddEdge(Edge{From: "a", To: "p", Kind: EdgeListensOn})
	g.AddEdge(Edge{From: "c", To: "b", Kind: EdgeDependsOn})

	if got := g.EdgesFrom("a", EdgeDependsOn); len(got) != 1 || got[0].To != "b" {
		t.Errorf("EdgesFrom(a, depends_on) = %v", got)
	}
	if got := g.EdgesFrom("a"); len(got) != 2 {
		t.Errorf("EdgesFrom(a) returned %d edges, want 2", len(got))
	}
	if got := g.EdgesTo("b"); len(got) != 2 {
		t.Errorf("EdgesTo(b) returned %d edges, want 2", len(got))
	}
}
