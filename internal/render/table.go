package render

import (
	"fmt"
	"io"
	"strings"
)

// table lays out aligned columns. It measures visible width so that coloured
// cells do not skew alignment.
type table struct {
	headers []string
	rows    [][]string
	style   *Style
	indent  string
}

func newTable(style *Style, headers ...string) *table {
	return &table{headers: headers, style: style}
}

func (t *table) add(cells ...string) {
	t.rows = append(t.rows, cells)
}

func (t *table) empty() bool { return len(t.rows) == 0 }

func (t *table) render(w io.Writer) error {
	if len(t.rows) == 0 {
		return nil
	}
	widths := make([]int, len(t.headers))
	for i, h := range t.headers {
		widths[i] = visibleWidth(h)
	}
	for _, row := range t.rows {
		for i, cell := range row {
			if i < len(widths) && visibleWidth(cell) > widths[i] {
				widths[i] = visibleWidth(cell)
			}
		}
	}
	if len(t.headers) > 0 {
		line := make([]string, len(t.headers))
		for i, h := range t.headers {
			line[i] = pad(t.style.Gray(h), widths[i])
		}
		if _, err := fmt.Fprintln(w, t.indent+strings.TrimRight(strings.Join(line, "  "), " ")); err != nil {
			return err
		}
	}
	for _, row := range t.rows {
		line := make([]string, len(row))
		for i, cell := range row {
			width := 0
			if i < len(widths) {
				width = widths[i]
			}
			line[i] = pad(cell, width)
		}
		if _, err := fmt.Fprintln(w, t.indent+strings.TrimRight(strings.Join(line, "  "), " ")); err != nil {
			return err
		}
	}
	return nil
}
