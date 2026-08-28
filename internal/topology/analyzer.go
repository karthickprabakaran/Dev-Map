package topology

import (
	"fmt"
	"sort"
	"strings"

	"github.com/karthickprabakaran/devmap/internal/model"
)

// Severity ranks a finding.
type Severity string

const (
	// SeverityError marks something that is broken now.
	SeverityError Severity = "error"
	// SeverityWarning marks something likely to be a mistake.
	SeverityWarning Severity = "warning"
	// SeverityInfo marks something worth knowing.
	SeverityInfo Severity = "info"
)

// Rank orders severities for display.
func (s Severity) Rank() int {
	switch s {
	case SeverityError:
		return 0
	case SeverityWarning:
		return 1
	}
	return 2
}

// Finding is one diagnosis of the local development environment.
type Finding struct {
	Severity Severity `json:"severity"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
	Service  string   `json:"service,omitempty"`
	// Suggestion is the next thing to try, when there is an obvious one.
	Suggestion string `json:"suggestion,omitempty"`
}

// Analyze inspects a snapshot for problems.
//
// Every check answers a question a developer has actually asked out loud:
// why is this port taken twice, why can my app not reach its database, what is
// this container still doing running.
func Analyze(snap *model.Snapshot) []Finding {
	if snap == nil {
		return nil
	}
	var findings []Finding
	findings = append(findings, portConflicts(snap)...)
	findings = append(findings, brokenDependencies(snap)...)
	findings = append(findings, idleInfrastructure(snap)...)
	findings = append(findings, duplicateProjects(snap)...)
	findings = append(findings, providerGaps(snap)...)

	sort.SliceStable(findings, func(i, j int) bool {
		return findings[i].Severity.Rank() < findings[j].Severity.Rank()
	})
	return findings
}

// portConflicts reports ports claimed by more than one service.
func portConflicts(snap *model.Snapshot) []Finding {
	owners := map[int][]string{}
	for i := range snap.Services {
		for _, port := range snap.Services[i].Ports() {
			owners[port] = append(owners[port], snap.Services[i].Name)
		}
	}
	var findings []Finding
	for _, port := range sortedIntKeys(owners) {
		names := owners[port]
		if len(names) < 2 {
			continue
		}
		findings = append(findings, Finding{
			Severity:   SeverityWarning,
			Title:      fmt.Sprintf("Port %d is claimed by %d services", port, len(names)),
			Detail:     strings.Join(names, ", "),
			Suggestion: fmt.Sprintf("devmap why %d", port),
		})
	}
	return findings
}

// brokenDependencies reports configuration that points at nothing.
func brokenDependencies(snap *model.Snapshot) []Finding {
	var findings []Finding
	for i := range snap.Services {
		svc := &snap.Services[i]
		for _, missing := range svc.Missing {
			findings = append(findings, Finding{
				Severity: SeverityError,
				Service:  svc.Name,
				Title:    fmt.Sprintf("%s expects a service on port %d", svc.Name, missing.Port),
				Detail: fmt.Sprintf("%s points at %s but nothing is listening there",
					missing.Key, missing.Address),
				Suggestion: "start the missing service, or correct " + missing.Key,
			})
		}
	}
	return findings
}

// idleInfrastructure reports databases and caches nothing appears to use.
//
// It is scoped to observed traffic on purpose: a database with no current
// connections is a strong hint that a container was left running, but it is a
// hint and not a fact, so the finding is informational.
func idleInfrastructure(snap *model.Snapshot) []Finding {
	used := map[string]bool{}
	for i := range snap.Services {
		for _, dep := range snap.Services[i].Dependencies {
			used[dep.Target] = true
		}
	}
	var findings []Finding
	for i := range snap.Services {
		svc := &snap.Services[i]
		if !svc.Type.Infrastructure() || used[svc.ID] {
			continue
		}
		detail := "no discovered service connects to it"
		suggestion := ""
		if svc.Container != nil {
			suggestion = "docker stop " + svc.Container.Name
		}
		findings = append(findings, Finding{
			Severity:   SeverityInfo,
			Service:    svc.Name,
			Title:      fmt.Sprintf("%s is running but unused", svc.Name),
			Detail:     detail,
			Suggestion: suggestion,
		})
	}
	return findings
}

// duplicateProjects reports one project served by several processes, which
// usually means a dev server was started twice and one of them is stale.
func duplicateProjects(snap *model.Snapshot) []Finding {
	byProject := map[string][]*model.Service{}
	for i := range snap.Services {
		svc := &snap.Services[i]
		if svc.Project == "" || svc.Type.Infrastructure() {
			continue
		}
		byProject[svc.Project] = append(byProject[svc.Project], svc)
	}
	var findings []Finding
	for _, name := range sortedStringKeys(byProject) {
		services := byProject[name]
		if len(services) < 2 {
			continue
		}
		var descriptions []string
		for _, svc := range services {
			descriptions = append(descriptions, fmt.Sprintf("%s (pid %d, :%d)", svc.Name, svc.PID(), svc.PrimaryPort()))
		}
		findings = append(findings, Finding{
			Severity: SeverityWarning,
			Service:  name,
			Title:    fmt.Sprintf("%d processes are serving project %s", len(services), name),
			Detail:   strings.Join(descriptions, ", "),
		})
	}
	return findings
}

// providerGaps reports what discovery could not see, so that an incomplete map
// is never mistaken for a complete one.
func providerGaps(snap *model.Snapshot) []Finding {
	var findings []Finding
	for _, p := range snap.Providers {
		if !p.Available && p.Reason != "" {
			findings = append(findings, Finding{
				Severity: SeverityInfo,
				Title:    fmt.Sprintf("%s discovery is unavailable", p.Name),
				Detail:   p.Reason,
			})
		}
		if p.Degraded != "" {
			findings = append(findings, Finding{
				Severity:   SeverityWarning,
				Title:      fmt.Sprintf("%s discovery is incomplete", p.Name),
				Detail:     p.Degraded,
				Suggestion: "sudo devmap",
			})
		}
	}
	return findings
}

func sortedIntKeys(m map[int][]string) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func sortedStringKeys(m map[string][]*model.Service) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
