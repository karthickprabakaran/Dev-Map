package render

import (
	"fmt"
	"time"

	"github.com/karthickprabakaran/devmap/internal/topology"
)

// WatchHeader announces the start of a watch session.
func (t *Terminal) WatchHeader(interval time.Duration) {
	s := t.Style
	t.printf("%s %s\n\n", s.Bold("Watching local topology"),
		s.Gray(fmt.Sprintf("(every %s, ctrl-c to stop)", interval)))
}

// Event renders one topology change.
func (t *Terminal) Event(event topology.Event) {
	s := t.Style
	marker := s.Red("-")
	if event.Kind.Added() {
		marker = s.Green("+")
	}
	// A dependency event is about a relationship, so it is drawn as one; a
	// bare "- shop-api  redis" would not say which of the two went away.
	switch event.Kind {
	case topology.EventDependencyAdded, topology.EventDependencyLost:
		t.printf("%s %s %s %s %s\n", t.timestamp(), marker, event.Service, s.Gray(s.Arrow()), event.Detail)
		return
	}
	detail := event.Detail
	if detail != "" {
		detail = "  " + s.Gray(detail)
	}
	t.printf("%s %s %s%s\n", t.timestamp(), marker, event.Service, detail)
}

// WatchNotice reports something that interrupted a watch pass without ending
// the session.
func (t *Terminal) WatchNotice(message string) {
	t.printf("%s %s\n", t.timestamp(), t.Style.Yellow(message))
}

func (t *Terminal) timestamp() string {
	return t.Style.Gray(time.Now().Format("15:04:05"))
}
