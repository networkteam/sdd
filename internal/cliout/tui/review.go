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

type reviewScreen struct {
	width, height, index, count      int
	title, subtitle, columns, footer string
	row                              func(int) string
}

func (s reviewScreen) render() string {
	lines := []string{s.title}
	if s.subtitle != "" {
		lines = append(lines, strings.Split(s.subtitle, "\n")...)
	}
	footer := strings.Split(s.footer, "\n")
	if s.columns != "" {
		if s.height-len(footer) >= 8 {
			lines = append(lines, "")
		}
		lines = append(lines, styles.Key.Render(s.columns))
	} else {
		lines = append(lines, "")
	}
	available := s.height - len(lines) - len(footer)
	rows := strings.Split(s.row(s.index), "\n")
	room := max(1, available-1)
	if len(rows) > room {
		room = max(1, available)
		if rows[0] == "" {
			rows = rows[1:]
		}
	}
	start, end := s.index, s.index+1
	for start > 0 && len(rows) < room/2 {
		prev := strings.Split(s.row(start-1), "\n")
		if len(prev)+len(rows) > room {
			break
		}
		rows = append(prev, rows...)
		start--
	}
	for end < s.count {
		next := strings.Split(s.row(end), "\n")
		if len(rows)+len(next) > room {
			break
		}
		rows = append(rows, next...)
		end++
	}
	for start > 0 {
		prev := strings.Split(s.row(start-1), "\n")
		if len(prev)+len(rows) > room {
			break
		}
		rows = append(prev, rows...)
		start--
	}
	if end < s.count || start > 0 {
		counter := fmt.Sprintf("%d/%d", s.index+1, s.count)
		lines[0] = s.pair(s.title, styles.Inactive.Render(counter))
	}
	if rows[0] == "" {
		rows = rows[1:]
	}
	lines = append(lines, rows[:min(room, len(rows))]...)
	if len(lines)+len(footer) < s.height {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, s.width, "…")
	}
	return strings.Join(lines[:min(s.height, len(lines))], "\n")
}

func (s reviewScreen) pair(left, right string) string {
	available := max(1, s.width-ansi.StringWidth(right)-2)
	return cell(left, available) + "  " + right
}

func (s reviewScreen) item(prefix, text, count string) string {
	indent := strings.Repeat(" ", ansi.StringWidth(prefix))
	w := max(1, s.width-len(indent))
	wrapped := strings.Split(ansi.Wrap(text, w, ""), "\n")
	if count != "" {
		if ansi.StringWidth(wrapped[0])+2+ansi.StringWidth(count) <= w {
			wrapped[0] = s.pair(prefix+wrapped[0], count)
		} else {
			wrapped[0] = prefix + wrapped[0]
			wrapped = append(wrapped, count)
		}
	} else {
		wrapped[0] = prefix + wrapped[0]
	}
	return strings.Join(wrapped, "\n"+indent)
}
