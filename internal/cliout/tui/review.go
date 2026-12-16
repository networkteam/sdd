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
	gap := "  "
	if width < 33 {
		gap = " "
	}
	var lines []string
	for len(hints) > 0 {
		n := len(hints)
		for n > 1 && ansi.StringWidth(strings.Join(hints[:n], gap)) > width {
			n--
		}
		if n > 2 && n+1 == len(hints) {
			n--
		}
		lines = append(lines, strings.Join(hints[:n], gap))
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
	width, height, index, top, count int
	title, subtitle, columns, footer string
	section                          func(int) string
	row                              func(int) string
}

type reviewWindow struct {
	first, end int
	lines      []string
}

// A group heading and its column labels always travel with the first visible row.
func (s reviewScreen) window() reviewWindow {
	var header []string
	if s.columns != "" {
		header = []string{styles.Key.Render(s.columns), styles.Faint.Render(strings.Repeat("─", ansi.StringWidth(s.columns)))}
	}
	section := func(i int) string {
		if s.section == nil {
			return ""
		}
		return s.section(i)
	}
	lines := []string{s.title}
	if s.subtitle != "" {
		lines = append(lines, s.subtitle)
	}
	footer := strings.Split(s.footer, "\n")
	room := s.height - len(lines) - len(footer) - len(header)
	if s.section != nil {
		room--
	}
	if room >= 5 {
		lines = append(lines, "")
		room--
	}
	reserve := 0
	if room >= 4 {
		reserve = 1
	}
	rows := map[int][]string{}
	row := func(i int) []string {
		if rows[i] == nil {
			rows[i] = strings.Split(s.row(i), "\n")
		}
		return rows[i]
	}
	remaining := max(0, room-reserve-len(row(s.index)))
	// Crossing a section costs a blank line, the heading and a new header.
	fit := func(i, neighbour int) bool {
		cost := len(row(i))
		if section(i) != section(neighbour) {
			cost += 2 + len(header)
		}
		if cost > remaining {
			return false
		}
		remaining -= cost
		return true
	}
	first, end := s.index, s.index+1
	for first > s.top && fit(first-1, first) {
		first--
	}
	for end < s.count && fit(end, end-1) {
		end++
	}
	if end == s.count {
		for first > 0 && fit(first-1, first) {
			first--
		}
	}

	scroll := first > 0 || end < s.count
	if scroll {
		counter := fmt.Sprintf("%d/%d", s.index+1, s.count)
		width := s.width
		if s.columns != "" {
			width = ansi.StringWidth(s.columns)
		}
		lines[0] = pair(width, s.title, styles.Inactive.Render(counter))
	}
	for i := first; i < end; i++ {
		if i == first || section(i) != section(i-1) {
			if i != first {
				lines = append(lines, "")
			}
			if name := section(i); name != "" {
				lines = append(lines, styles.Heading.Render(name))
			}
			lines = append(lines, header...)
		}
		lines = append(lines, row(i)...)
	}
	bodyHeight := s.height - len(footer)
	if len(lines) > bodyHeight {
		lines = lines[:bodyHeight]
		lines[bodyHeight-1] = ansi.Truncate(lines[bodyHeight-1], s.width-1, "") + "…"
	} else if scroll {
		for len(lines) < bodyHeight {
			lines = append(lines, "")
		}
	} else if len(lines) < bodyHeight {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, s.width, "…")
	}
	return reviewWindow{first: first, end: end, lines: lines}
}

func (s reviewScreen) render() string {
	return strings.Join(s.window().lines, "\n")
}

func (s reviewScreen) page(down bool) (top, index int) {
	w := s.window()
	offset := s.index - w.first
	if down {
		if w.end == s.count {
			return w.first, s.count - 1
		}
		s.top, s.index = w.end, w.end
		next := s.window()
		return next.first, min(w.end+offset, next.end-1)
	}
	if w.first == 0 {
		return 0, 0
	}
	origin := s.index
	s.top, s.index = 0, w.first-1
	prev := s.window()
	return prev.first, max(prev.first, min(origin-(prev.end-prev.first), w.first-1))
}

func pair(width int, left, right string) string {
	available := max(1, width-ansi.StringWidth(right)-2)
	return cell(left, available) + "  " + right
}

func (s reviewScreen) item(prefix, text, count string) string {
	indent := strings.Repeat(" ", ansi.StringWidth(prefix))
	w := max(1, s.width-len(indent))
	wrapped := strings.Split(ansi.Wrap(text, w, ""), "\n")
	if count != "" {
		if ansi.StringWidth(wrapped[0])+2+ansi.StringWidth(count) <= w {
			wrapped[0] = pair(s.width, prefix+wrapped[0], count)
		} else {
			wrapped[0] = prefix + wrapped[0]
			wrapped = append(wrapped, count)
		}
	} else {
		wrapped[0] = prefix + wrapped[0]
	}
	return strings.Join(wrapped, "\n"+indent)
}
