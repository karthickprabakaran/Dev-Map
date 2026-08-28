package topology

import (
	"context"

	"github.com/karthickprabakaran/devmap/internal/classify"
	"github.com/karthickprabakaran/devmap/internal/correlate"
	"github.com/karthickprabakaran/devmap/internal/discovery"
	"github.com/karthickprabakaran/devmap/internal/model"
)

// Pipeline runs the full discover -> correlate -> classify -> graph sequence.
//
// The stages are ordered by what each one needs from the last: correlation
// needs raw findings, classification needs correlated services, dependency
// resolution needs the service ids classification has named, and the graph
// needs all of it.
type Pipeline struct {
	Coordinator *discovery.Coordinator
	Correlator  *correlate.Correlator
	Classifier  *classify.Classifier
}

// NewPipeline returns a pipeline wired with the default components.
func NewPipeline() *Pipeline {
	return &Pipeline{
		Coordinator: discovery.New(),
		Correlator:  correlate.New(),
		Classifier:  classify.New(),
	}
}

// Run performs one full pass and returns the resulting snapshot.
//
// A non-nil error means discovery could not complete; a snapshot is still
// returned whenever there is anything worth showing, because partial results
// from a machine where one provider is unavailable are exactly what the user
// wants to see.
func (p *Pipeline) Run(ctx context.Context, opts discovery.Options) (*model.Snapshot, error) {
	snap, err := p.Coordinator.Discover(ctx, opts)
	if snap == nil {
		return nil, err
	}
	p.Analyze(snap)
	return snap, err
}

// Analyze runs everything after discovery. It is separated from Run so that a
// snapshot loaded from a fixture can go through the identical pipeline in
// tests.
func (p *Pipeline) Analyze(snap *model.Snapshot) {
	p.Correlator.Services(snap)
	p.Classifier.Classify(snap)
	p.Correlator.Dependencies(snap)
	Build(snap)
}
