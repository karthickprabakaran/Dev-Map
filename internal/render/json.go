package render

import (
	"encoding/json"
	"io"
	"time"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Document is the machine-readable contract emitted by --json.
//
// It is a separate type from the internal models on purpose: the internals are
// free to change shape, while anything that has ever been piped into jq is a
// promise. Version is bumped whenever that promise changes.
type Document struct {
	Version     string                 `json:"version"`
	GeneratedAt time.Time              `json:"generated_at"`
	Host        string                 `json:"host,omitempty"`
	Platform    string                 `json:"platform,omitempty"`
	Providers   []model.ProviderStatus `json:"providers,omitempty"`
	Services    []model.Service        `json:"services"`
	Graph       *graphDocument         `json:"graph,omitempty"`
	Summary     summary                `json:"summary"`
}

type summary struct {
	Services     int `json:"services"`
	Dependencies int `json:"dependencies"`
	Containers   int `json:"containers"`
	Ports        int `json:"ports"`
}

type graphDocument struct {
	Nodes []model.Node `json:"nodes"`
	Edges []model.Edge `json:"edges"`
}

// JSONOptions controls what the document includes.
type JSONOptions struct {
	// Graph includes the full runtime graph, which is verbose and mostly
	// useful to other tools rather than to a person reading the output.
	Graph bool
	// Indent pretty-prints the document.
	Indent bool
}

// JSON writes the snapshot as the versioned JSON contract.
func JSON(w io.Writer, snap *model.Snapshot, opts JSONOptions) error {
	doc := Document{
		Version:     model.SchemaVersion,
		GeneratedAt: snap.GeneratedAt,
		Host:        snap.Host,
		Platform:    snap.Platform,
		Providers:   snap.Providers,
		Services:    snap.Services,
		Summary:     summarize(snap),
	}
	if doc.Services == nil {
		doc.Services = []model.Service{}
	}
	if opts.Graph && snap.Graph != nil {
		doc.Graph = &graphDocument{
			Nodes: snap.Graph.SortedNodes(),
			Edges: snap.Graph.SortedEdges(),
		}
	}
	enc := json.NewEncoder(w)
	if opts.Indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(doc)
}

// JSONValue writes any value using the same encoder settings, for commands
// whose output is a single service rather than a whole snapshot.
func JSONValue(w io.Writer, value any, opts JSONOptions) error {
	enc := json.NewEncoder(w)
	if opts.Indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(value)
}

func summarize(snap *model.Snapshot) summary {
	s := summary{Services: len(snap.Services)}
	ports := map[int]bool{}
	for _, svc := range snap.Services {
		s.Dependencies += len(svc.Dependencies)
		if svc.Container != nil {
			s.Containers++
		}
		for _, ep := range svc.Endpoints {
			ports[ep.Port] = true
		}
	}
	s.Ports = len(ports)
	return s
}
