// Package render turns a snapshot into output. Every renderer reads the same
// correlated snapshot and graph, so the terminal view, the JSON contract and
// the diagram exports can never disagree about the architecture.
package render

import (
	"io"
	"os"
	"strings"
)

// Style controls decoration. Colour and box-drawing characters are for humans
// at a terminal; a pipe gets plain text so that `devmap | grep` behaves.
type Style struct {
	Color   bool
	Unicode bool
}

// StyleFor returns the style appropriate for a writer.
func StyleFor(w io.Writer) *Style {
	tty := isTerminal(w)
	return &Style{
		Color:   tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb",
		Unicode: tty,
	}
}

// Plain returns an undecorated style, used for tests and machine output.
func Plain() *Style { return &Style{} }

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// ANSI escape sequences, applied only when Color is set.
const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiBlue   = "\033[34m"
	ansiCyan   = "\033[36m"
	ansiGray   = "\033[90m"
)

func (s *Style) wrap(code, text string) string {
	if s == nil || !s.Color || text == "" {
		return text
	}
	return code + text + ansiReset
}

// Bold emphasizes headings.
func (s *Style) Bold(text string) string { return s.wrap(ansiBold, text) }

// Dim de-emphasizes secondary detail.
func (s *Style) Dim(text string) string { return s.wrap(ansiDim, text) }

// Gray renders supporting text.
func (s *Style) Gray(text string) string { return s.wrap(ansiGray, text) }

// Cyan marks identifiers such as ports.
func (s *Style) Cyan(text string) string { return s.wrap(ansiCyan, text) }

// Green marks healthy or high-confidence values.
func (s *Style) Green(text string) string { return s.wrap(ansiGreen, text) }

// Yellow marks warnings and medium confidence.
func (s *Style) Yellow(text string) string { return s.wrap(ansiYellow, text) }

// Red marks problems.
func (s *Style) Red(text string) string { return s.wrap(ansiRed, text) }

// Blue marks structural labels.
func (s *Style) Blue(text string) string { return s.wrap(ansiBlue, text) }

// Arrow returns the dependency arrow for this style.
func (s *Style) Arrow() string {
	if s != nil && s.Unicode {
		return "→"
	}
	return "->"
}

// Branch returns the tree characters for a list item.
func (s *Style) Branch(last bool) string {
	if s != nil && s.Unicode {
		if last {
			return "└─"
		}
		return "├─"
	}
	if last {
		return "`-"
	}
	return "|-"
}

// DependencyBranch returns the tree connector used for a dependency line,
// which carries the arrowhead so the relationship reads as directed.
func (s *Style) DependencyBranch(last bool) string {
	if s != nil && s.Unicode {
		if last {
			return "└─→"
		}
		return "├─→"
	}
	if last {
		return "`->"
	}
	return "|->"
}

// Pipe returns the vertical continuation character.
func (s *Style) Pipe() string {
	if s != nil && s.Unicode {
		return "│"
	}
	return "|"
}

// Confidence renders a confidence score, coloured by how much it should be
// trusted. The number is always shown: a relationship the tool is unsure about
// must look different from one it observed directly.
func (s *Style) Confidence(c float64) string {
	text := formatConfidence(c)
	switch {
	case c >= 0.9:
		return s.Green(text)
	case c >= 0.7:
		return s.Yellow(text)
	default:
		return s.Red(text)
	}
}

// visibleWidth returns the display width of a string, ignoring ANSI escapes so
// that coloured cells still align.
func visibleWidth(s string) int {
	width, inEscape := 0, false
	for _, r := range s {
		switch {
		case inEscape:
			if r == 'm' {
				inEscape = false
			}
		case r == '\033':
			inEscape = true
		default:
			width++
		}
	}
	return width
}

func pad(s string, width int) string {
	if diff := width - visibleWidth(s); diff > 0 {
		return s + strings.Repeat(" ", diff)
	}
	return s
}
