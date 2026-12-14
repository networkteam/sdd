package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/networkteam/sdd/internal/styles"
)

type shortcut struct{ key, action string }

func shortcuts(width int, keys []shortcut) string {
	var hints []string
	for _, k := range keys {
		hints = append(hints, styles.Key.Bold(true).Render(k.key)+" "+styles.Body.Render(k.action))
	}
	for _, gap := range []string{"   ", "  "} {
		if line := strings.Join(hints, gap); ansi.StringWidth(line) <= width {
			return line
		}
	}
	var lines []string
	for len(hints) > 0 {
		n := len(hints)
		for n > 1 && ansi.StringWidth(strings.Join(hints[:n], "  ")) > width {
			n--
		}
		if n > 2 && n+1 == len(hints) {
			n--
		}
		lines = append(lines, strings.Join(hints[:n], "  "))
		hints = hints[n:]
	}
	return strings.Join(lines, "\n")
}

func cursor(active bool) string {
	if active {
		return styles.Key.Bold(true).Render("› ")
	}
	return "  "
}

func checkmark(checked bool) string {
	if checked {
		return styles.Key.Render("[x] ")
	}
	return styles.Inactive.Render("[ ] ")
}

func cell(s string, width int) string {
	s = ansi.Truncate(s, max(1, width), "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func label(s string, active bool) string {
	if active {
		return styles.Heading.Render(s)
	}
	return styles.Body.Render(s)
}

// Each item occupies exactly one line. The selected item's full values
// belong in the detail area so moving the cursor cannot resize the list.
type reviewScreen struct {
	width, height                     int
	title, meta, header, detail, help string
	index, count                      int
	row                               func(i int, focused bool) string
}

func (s reviewScreen) pageSize() int {
	lines := 3 + strings.Count(s.help, "\n") + 1
	if s.header != "" {
		lines += 2
	}
	if s.detail != "" {
		lines += 2 + strings.Count(s.detail, "\n")
	}
	return max(1, s.height-lines)
}

func (s reviewScreen) render() string {
	n := s.pageSize()
	meta := s.meta
	if n < s.count {
		if meta != "" {
			meta += "  ·  "
		}
		meta += fmt.Sprintf("%d/%d", s.index+1, s.count)
	}
	gap := s.width - ansi.StringWidth(meta) - ansi.StringWidth(s.title)
	var b strings.Builder
	if gap < 2 {
		b.WriteString(ansi.Truncate(styles.Heading.Render(s.title)+"  "+styles.Body.Render(meta), s.width, "…"))
	} else {
		b.WriteString(styles.Heading.Render(s.title))
		if meta != "" {
			b.WriteString(strings.Repeat(" ", gap) + styles.Body.Render(meta))
		}
	}
	b.WriteString("\n\n")
	if s.header != "" {
		b.WriteString(styles.Key.Render(ansi.Truncate(s.header, s.width, "…")) + "\n")
		b.WriteString(styles.Faint.Render(strings.Repeat("─", s.width)) + "\n")
	}
	start := max(0, min(s.index-n/2, s.count-n))
	for i := start; i < min(start+n, s.count); i++ {
		line := s.row(i, i == s.index)
		b.WriteString(ansi.Truncate(line, s.width, "…") + "\n")
	}
	if s.detail != "" {
		b.WriteString("\n" + s.detail + "\n")
	}
	b.WriteString("\n" + s.help)
	return b.String()
}
