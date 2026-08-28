package model

import "testing"

func TestCombineConfidence(t *testing.T) {
	cases := []struct {
		name     string
		evidence []Evidence
		want     float64
	}{
		{"no evidence proves nothing", nil, 0},
		{"a lone signal keeps its own confidence", []Evidence{Observed("a", "", 0.6)}, 0.6},
		{"agreeing signals reinforce", []Evidence{Observed("a", "", 0.6), Configured("b", "", 0.6)}, 0.84},
		{"weak signals stay weak", []Evidence{Guessed("a", "", 0.2), Guessed("b", "", 0.2)}, 0.36},
		{"zero-confidence evidence is inert", []Evidence{Observed("a", "", 0.9), Guessed("b", "", 0)}, 0.9},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CombineConfidence(c.evidence); got != c.want {
				t.Errorf("CombineConfidence() = %v, want %v", got, c.want)
			}
		})
	}
}

// Certainty must stay out of reach: combining observations should approach 1
// without ever asserting it, because the tool is always inferring.
func TestCombineConfidenceNeverReachesCertainty(t *testing.T) {
	evidence := []Evidence{
		Observed("a", "", 1),
		Observed("b", "", 1),
		Observed("c", "", 0.99),
	}
	if got := CombineConfidence(evidence); got >= 1 {
		t.Errorf("CombineConfidence() = %v, want < 1", got)
	}
}

func TestSortEvidenceRanksObservationsFirst(t *testing.T) {
	evidence := []Evidence{
		Guessed("port", "", 0.4),
		Configured("env", "", 0.8),
		Observed("socket", "", 0.5),
		Inferred("graph", "", 0.9),
	}
	SortEvidence(evidence)
	want := []EvidenceType{EvidenceObserved, EvidenceConfigured, EvidenceInferred, EvidenceGuessed}
	for i, e := range evidence {
		if e.Type != want[i] {
			t.Fatalf("evidence[%d].Type = %q, want %q", i, e.Type, want[i])
		}
	}
}

func TestEndpointClassification(t *testing.T) {
	cases := []struct {
		endpoint                  Endpoint
		loopback, wildcard, local bool
	}{
		{Endpoint{Address: "127.0.0.1", Port: 8080}, true, false, true},
		{Endpoint{Address: "::1", Port: 8080}, true, false, true},
		{Endpoint{Address: "0.0.0.0", Port: 8080}, false, true, true},
		{Endpoint{Address: "*", Port: 8080}, false, true, true},
		{Endpoint{Address: "10.0.0.5", Port: 8080}, false, false, false},
	}
	for _, c := range cases {
		if got := c.endpoint.IsLoopback(); got != c.loopback {
			t.Errorf("%s IsLoopback() = %v, want %v", c.endpoint.Address, got, c.loopback)
		}
		if got := c.endpoint.IsWildcard(); got != c.wildcard {
			t.Errorf("%s IsWildcard() = %v, want %v", c.endpoint.Address, got, c.wildcard)
		}
		if got := c.endpoint.IsLocal(); got != c.local {
			t.Errorf("%s IsLocal() = %v, want %v", c.endpoint.Address, got, c.local)
		}
	}
}

func TestContainerImageHelpers(t *testing.T) {
	c := Container{Image: "ghcr.io/acme/api:1.2.3", Labels: map[string]string{
		"com.docker.compose.project": "shop",
		"com.docker.compose.service": "api",
	}}
	if got := c.ImageName(); got != "ghcr.io/acme/api" {
		t.Errorf("ImageName() = %q", got)
	}
	if got := c.ComposeProject(); got != "shop" {
		t.Errorf("ComposeProject() = %q", got)
	}
	// A registry port must not be mistaken for an image tag.
	registry := Container{Image: "localhost:5000/api"}
	if got := registry.ImageName(); got != "localhost:5000/api" {
		t.Errorf("ImageName() = %q, want the tagless image", got)
	}
}
