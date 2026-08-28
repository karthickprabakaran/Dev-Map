// Package classify decides what a service is.
//
// Classification never rests on a single signal. A port number alone is a
// guess — anything can listen on 5432 — while a postgres image, a postgres
// binary and a client speaking the postgres wire protocol on that port are
// three independent observations that agree. The classifier collects whatever
// signals apply, combines their confidence, and reports the evidence so the
// user can judge the answer instead of trusting it.
package classify

import (
	"fmt"
	"sort"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/project"
)

// MinConfidence is the score a type must reach before it is asserted. It sits
// just above what any single guessed signal can contribute, so a conventional
// port number alone never decides what something is.
const MinConfidence = 0.5

// Signal is one rule's opinion about a service.
type Signal struct {
	// Type is the service type the rule argues for. It may be empty when the
	// rule only contributes a name or framework.
	Type model.ServiceType
	// Name is a better display name, when the rule found one.
	Name string
	// Framework is the framework the rule recognized.
	Framework string
	// Runtime is the language runtime the rule recognized.
	Runtime model.Runtime
	// Evidence justifies the signal and carries its confidence.
	Evidence model.Evidence
}

// Context gives rules the surrounding facts a service alone does not carry.
type Context struct {
	// Project is the detected project owning the service, if any.
	Project *project.Info
	// Snapshot is the whole discovery pass, for rules that need to look at
	// other services.
	Snapshot *model.Snapshot
}

// Rule examines a service and returns whatever signals it can support.
type Rule interface {
	// Name identifies the rule in evidence output.
	Name() string
	// Classify returns the rule's signals, or nil when it has no opinion.
	Classify(svc *model.Service, ctx *Context) []Signal
}

// Classifier applies a set of rules to every service.
type Classifier struct {
	rules    []Rule
	projects *project.Detector
}

// New returns a classifier with the default rule set, ordered from strongest
// evidence to weakest for readability of the evidence list.
func New() *Classifier {
	return &Classifier{
		projects: project.NewDetector(),
		rules: []Rule{
			ImageRule{},
			ExecutableRule{},
			ManifestRule{},
			CommandRule{},
			ConnectionRule{},
			PortRule{},
		},
	}
}

// Classify assigns a type, name, framework and confidence to every service in
// the snapshot.
func (c *Classifier) Classify(snap *model.Snapshot) {
	for i := range snap.Services {
		svc := &snap.Services[i]
		ctx := &Context{Snapshot: snap}
		if svc.WorkingDir != "" {
			ctx.Project = c.projects.Detect(svc.WorkingDir)
		}
		c.classifyOne(svc, ctx)
	}
	disambiguate(snap.Services)
}

// disambiguate makes service names unique.
//
// Several processes of the same runtime routinely share a name — three node
// servers are all called "node" — and a map where three rows read the same is
// no map at all. The port is what the developer already uses to tell them
// apart, so that is what gets appended.
func disambiguate(services []model.Service) {
	counts := map[string]int{}
	for i := range services {
		counts[services[i].Name]++
	}
	for i := range services {
		if counts[services[i].Name] < 2 {
			continue
		}
		if port := services[i].PrimaryPort(); port > 0 {
			services[i].Name = fmt.Sprintf("%s:%d", services[i].Name, port)
		}
	}
}

func (c *Classifier) classifyOne(svc *model.Service, ctx *Context) {
	var signals []Signal
	for _, rule := range c.rules {
		signals = append(signals, rule.Classify(svc, ctx)...)
	}

	// Evidence for each candidate type is combined independently, so several
	// weak agreeing signals can outrank one moderate signal, and disagreeing
	// rules compete rather than the last one winning.
	byType := map[model.ServiceType][]model.Evidence{}
	for _, s := range signals {
		if s.Type == "" {
			continue
		}
		byType[s.Type] = append(byType[s.Type], s.Evidence)
	}

	best, bestScore := model.ServiceUnknown, 0.0
	for _, t := range sortedTypes(byType) {
		score := model.CombineConfidence(byType[t])
		if score > bestScore {
			best, bestScore = t, score
		}
	}

	// A single weak signal is not a classification. Calling a process a
	// backend because it happens to hold port 5000 is exactly the guesswork
	// this tool exists to replace, so below the threshold the honest answer
	// is "unknown" with the evidence still attached.
	if bestScore < MinConfidence {
		best = model.ServiceUnknown
	}

	svc.Type = best
	svc.Confidence = bestScore
	if best == model.ServiceUnknown {
		// The score belongs to a type that was rejected; reporting it next to
		// "unknown" would be meaningless.
		svc.Confidence = 0
	}
	for _, s := range signals {
		if s.Framework != "" && svc.Framework == "" {
			svc.Framework = s.Framework
		}
		if s.Runtime != "" && svc.Runtime == "" {
			svc.Runtime = s.Runtime
		}
		// Only the winning type's naming opinion is applied, so a losing rule
		// cannot rename a service it failed to classify.
		if s.Name != "" && (s.Type == best || s.Type == "") {
			svc.Name = s.Name
		}
		svc.Evidence = append(svc.Evidence, s.Evidence)
	}

	if svc.Type == model.ServiceUnknown && svc.Name == "" {
		svc.Name = svc.ProcessName()
	}
	if ctx.Project != nil && svc.Application == "" {
		svc.Application = ctx.Project.Application()
	}
	model.SortEvidence(svc.Evidence)
}

// sortedTypes returns candidate types in a deterministic order so that a tie
// between two types always resolves the same way.
func sortedTypes(byType map[model.ServiceType][]model.Evidence) []model.ServiceType {
	out := make([]model.ServiceType, 0, len(byType))
	for t := range byType {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
