package render

import "github.com/karthickprabakaran/devmap/internal/topology"

// Doctor renders diagnostic findings, most severe first.
func (t *Terminal) Doctor(findings []topology.Finding) error {
	s := t.Style
	if len(findings) == 0 {
		t.println(s.Green("No issues detected."))
		return t.err
	}
	t.println(s.Bold(plural(len(findings), "issue detected", "issues detected")))
	for i, f := range findings {
		t.println()
		t.printf("[%d] %s %s\n", i+1, t.severityLabel(f.Severity), s.Bold(f.Title))
		if f.Detail != "" {
			t.printf("    %s\n", f.Detail)
		}
		if f.Suggestion != "" {
			t.printf("    %s %s\n", s.Gray("try:"), f.Suggestion)
		}
	}
	t.println()
	return t.err
}

func (t *Terminal) severityLabel(severity topology.Severity) string {
	switch severity {
	case topology.SeverityError:
		return t.Style.Red("error  ")
	case topology.SeverityWarning:
		return t.Style.Yellow("warning")
	default:
		return t.Style.Gray("info   ")
	}
}
