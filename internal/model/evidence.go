package model

import "sort"

// EvidenceType ranks how a fact was established. The tool's core promise is
// that observed facts are never presented as though they were guesses, and
// guesses are never presented as though they were facts.
type EvidenceType string

const (
	// EvidenceObserved is a fact read directly from the operating system,
	// the container runtime, or an open socket.
	EvidenceObserved EvidenceType = "observed"
	// EvidenceConfigured comes from configuration the user wrote: an
	// environment variable, a manifest, a compose file.
	EvidenceConfigured EvidenceType = "configured"
	// EvidenceInferred is derived by combining other evidence.
	EvidenceInferred EvidenceType = "inferred"
	// EvidenceGuessed is a heuristic with no supporting observation, such as
	// a well-known port number on its own.
	EvidenceGuessed EvidenceType = "guessed"
)

// Rank orders evidence types from strongest to weakest.
func (t EvidenceType) Rank() int {
	switch t {
	case EvidenceObserved:
		return 0
	case EvidenceConfigured:
		return 1
	case EvidenceInferred:
		return 2
	case EvidenceGuessed:
		return 3
	}
	return 4
}

// Evidence is a single reason to believe something. Every classification and
// every relationship carries the evidence that produced it.
type Evidence struct {
	Type       EvidenceType `json:"type"`
	Source     string       `json:"source"`
	Detail     string       `json:"detail,omitempty"`
	Confidence float64      `json:"confidence"`
}

// Observed builds an observed-fact evidence entry.
func Observed(source, detail string, confidence float64) Evidence {
	return Evidence{Type: EvidenceObserved, Source: source, Detail: detail, Confidence: confidence}
}

// Configured builds evidence sourced from user configuration.
func Configured(source, detail string, confidence float64) Evidence {
	return Evidence{Type: EvidenceConfigured, Source: source, Detail: detail, Confidence: confidence}
}

// Inferred builds evidence derived from other evidence.
func Inferred(source, detail string, confidence float64) Evidence {
	return Evidence{Type: EvidenceInferred, Source: source, Detail: detail, Confidence: confidence}
}

// Guessed builds weak heuristic evidence.
func Guessed(source, detail string, confidence float64) Evidence {
	return Evidence{Type: EvidenceGuessed, Source: source, Detail: detail, Confidence: confidence}
}

// CombineConfidence merges independent evidence using a noisy-OR: several weak
// signals reinforce each other without any single one reaching certainty, and
// the result is monotonic in every input.
//
// A lone 0.6 stays 0.6; 0.6 and 0.6 together become 0.84.
func CombineConfidence(ev []Evidence) float64 {
	if len(ev) == 0 {
		return 0
	}
	inverse := 1.0
	for _, e := range ev {
		c := e.Confidence
		if c <= 0 {
			continue
		}
		if c > 0.999 {
			c = 0.999
		}
		inverse *= 1 - c
	}
	// Rounding could otherwise carry a very strong result up to exactly 1.
	// Nothing here is ever certain, so the ceiling stays below it.
	return min(round4(1-inverse), maxConfidence)
}

// maxConfidence is the highest score any amount of evidence can produce.
const maxConfidence = 0.9999

// SortEvidence orders evidence strongest-first for stable rendering.
func SortEvidence(ev []Evidence) {
	sort.SliceStable(ev, func(i, j int) bool {
		if ev[i].Type.Rank() != ev[j].Type.Rank() {
			return ev[i].Type.Rank() < ev[j].Type.Rank()
		}
		if ev[i].Confidence != ev[j].Confidence {
			return ev[i].Confidence > ev[j].Confidence
		}
		return ev[i].Source < ev[j].Source
	})
}

func round4(f float64) float64 {
	return float64(int64(f*10000+0.5)) / 10000
}
