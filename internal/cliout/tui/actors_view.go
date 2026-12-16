package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	sddmodel "github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/styles"
	"github.com/networkteam/sdd/pkg/application/types"
)

func singleLine(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), " ") }

func actorLabels(actors []types.ActorMatch) map[string]string {
	labels := map[string]string{}
	counts := map[string]int{}
	for _, a := range actors {
		name := singleLine(a.Canonical)
		if repo, _, cross := sddmodel.SplitCrossRepoID(a.ID); cross {
			name += " (" + singleLine(string(repo)) + ")"
		}
		if a.Retired {
			name += " (retired)"
		}
		labels[a.ID] = name
		counts[name]++
	}
	for id, name := range labels {
		if counts[name] > 1 {
			_, local, cross := sddmodel.SplitCrossRepoID(id)
			if !cross {
				local = id
			}
			labels[id] += " " + sddmodel.ShortID(local)
		}
	}
	return labels
}

func (m *pinReview) actor(id string) string {
	if id == "" {
		return "Unpinned"
	}
	if name := m.labels[m.review.ActorHeadID(id)]; name != "" {
		return name
	}
	return "Missing actor"
}

func quantity(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func (m *pinReview) View() tea.View {
	var content string
	if m.width < 32 || m.height < 10 {
		content = ansi.Truncate("Enlarge terminal", max(1, m.width-1), "…")
	} else if m.page == inspect {
		content = m.reader.view()
	} else {
		content = m.screen().render()
	}
	if m.plain {
		content = ansi.Strip(content)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

func (m *pinReview) activeScreen() reviewScreen {
	if m.page == choose {
		return m.picker()
	}
	return m.screen()
}

func (m *pinReview) screen() reviewScreen {
	s := reviewScreen{width: min(100, m.width-1), height: m.height, index: m.index, top: m.top, count: m.count()}
	page := m.page
	if page == choose {
		parent := m.stack[len(m.stack)-1]
		page, s.index, s.top = parent.page, parent.index, parent.top
	}
	switch page {
	case overview:
		m.overviewView(&s)
	case correction:
		m.correctionView(&s)
	case entries:
		m.entriesView(&s)
	}
	if m.page == choose {
		s.footer = m.picker().render()
	}
	return s
}

func category(g types.PinGroup) string {
	switch len(g.Matches) {
	case 1:
		return "One matching actor"
	default:
		return "Several matching actors"
	}
}

func nameLines(names []string, width int) []string {
	text := strings.Join(names, ", ")
	if ansi.StringWidth(text) > width {
		text = strings.Join(names, "\n")
	}
	return strings.Split(ansi.Wrap(text, width, ""), "\n")
}

func recordedNames(g types.PinGroup, focused bool) []string {
	names := make([]string, len(g.Names))
	for i, name := range g.Names {
		names[i] = label(singleLine(name), focused)
	}
	return names
}

func (m *pinReview) measureGroups() {
	m.nameLimit, m.actorLimit = 24, 15
	for _, group := range m.groups {
		m.nameLimit = max(m.nameLimit, ansi.StringWidth(strings.Join(group.Names, ", ")))
		for _, match := range group.Matches {
			m.actorLimit = max(m.actorLimit, ansi.StringWidth(m.actor(match.ID)))
		}
	}
}

func (m *pinReview) overviewView(s *reviewScreen) {
	s.title = styles.Heading.Render("Pin actors to names")
	gap := "  "
	if s.width < 45 {
		gap = " "
	}
	indent := "  "
	if len(m.groups[0].Matches) == 1 {
		indent = "      "
	}
	countWidth := len("ENTRIES")
	if s.width >= 50 {
		countWidth = max(countWidth, 2*len(fmt.Sprint(len(m.review.Rows)))+len(" of "))
	}
	space := s.width - len(indent) - countWidth - 2*len(gap)
	namesWidth := min(m.nameLimit, space-5, max(15, space/2, space-m.actorLimit))
	actorWidth := min(space-namesWidth, m.actorLimit)
	header := "RECORDED NAMES"
	if namesWidth < len(header) {
		header = "NAMES"
	}
	s.columns = indent + cell(header, namesWidth) + gap + cell("ACTOR", actorWidth) + gap + fmt.Sprintf("%*s", countWidth, "ENTRIES")
	s.section = func(i int) string { return category(m.groups[i]) }
	keys := moveKeys(s.count)
	if len(m.group().Matches) == 1 {
		keys = append(keys, shortcut{"Space", "Toggle"})
	}
	keys = append(keys, shortcut{"Enter", "Open"})
	s.footer = m.actions(s.width, keys)
	s.row = func(i int) string {
		g := m.groups[i]
		selected, entries := 0, 0
		assigned := make(map[string]int)
		for j, row := range g.Rows {
			if j == 0 || m.review.Rows[g.Rows[j-1]].Entry.ID != m.review.Rows[row].Entry.ID {
				entries++
			}
			if m.changed(row) {
				selected++
				assigned[m.targets[row]]++
			}
		}
		focused := i == s.index && m.focus == listFocus
		prefix := cursor(focused)
		count := fmt.Sprint(entries)
		if selected > 0 && selected < entries && entries == len(g.Rows) {
			count = fmt.Sprintf("%d of %d", selected, entries)
			if len(count) > countWidth {
				count = fmt.Sprintf("%d/%d", selected, entries)
			}
		}
		var actors []string
		if len(g.Matches) == 1 {
			if selected > 0 && selected < len(g.Rows) {
				prefix += styles.Key.Render("[-] ")
			} else {
				prefix += checkmark(selected != 0)
			}
			actors = append(actors, m.actor(g.Matches[0].ID))
		} else {
			prefix += indent[2:]
			for _, a := range g.Matches {
				if n := assigned[a.ID]; n > 0 {
					text := m.actor(a.ID)
					if len(assigned) > 1 {
						text += fmt.Sprintf(" (%d)", n)
					}
					actors = append(actors, text)
				}
			}
		}
		names := nameLines(recordedNames(g, focused), namesWidth)
		targets := nameLines(actors, actorWidth)
		var lines []string
		for j := range max(len(names), len(targets)) {
			var name, actor string
			if j < len(names) {
				name = names[j]
			}
			if j < len(targets) {
				actor = label(targets[j], focused)
			}
			if j == 0 && len(actors) == 0 {
				actor = styles.Inactive.Render("—")
			}
			line := prefix + cell(name, namesWidth) + gap + cell(actor, actorWidth)
			if j == 0 {
				line += gap + label(fmt.Sprintf("%*s", countWidth, count), focused)
			}
			lines = append(lines, strings.TrimRight(line, " "))
			prefix = indent
		}
		return strings.Join(lines, "\n")
	}
}

func (m *pinReview) actions(width int, keys []shortcut) string {
	n := m.changeCount()
	commitText := "Commit " + quantity(n, "pin", "pins")
	pad := " "
	if ansi.StringWidth("› [ "+commitText+" ]  [ Cancel ]") > width {
		pad = ""
	}
	button := func(focus pinFocus, text string) string {
		text = "[" + pad + text + pad + "]"
		if m.focus == focus {
			return cursor(true) + styles.Key.Bold(true).Reverse(true).Render(text)
		}
		if focus == commitFocus && n == 0 {
			return cursor(false) + styles.Inactive.Render(text)
		}
		return cursor(false) + styles.Body.Render(text)
	}
	commit := button(commitFocus, commitText)
	cancel := button(cancelFocus, "Cancel")
	gap := "  "
	if ansi.StringWidth(commit+gap+cancel) > width {
		gap = ""
	}
	if ansi.StringWidth(commit+cancel) > width {
		gap = "\n"
	}
	if m.focus == listFocus {
		keys = append(keys, shortcut{"Tab", "Actions"})
	} else {
		keys = nil
		if n > 0 {
			keys = append(keys, shortcut{"←→", "Move"})
		}
		keys = append(keys, shortcut{"Enter", "Activate"}, shortcut{"↑", "List"})
	}
	keys = append(keys, shortcut{"Esc", "Cancel"})
	help := shortcuts(width, keys)
	if !strings.Contains(help, "\n") {
		help = "\n" + help
	}
	return commit + gap + cancel + "\n" + help
}

func fieldName(r types.PinRow) string {
	name := singleLine(r.Name)
	if r.Role {
		return name + " (role holder)"
	}
	if r.Assignment {
		return name + " (focus)"
	}
	return name
}

func (m *pinReview) correctionView(s *reviewScreen) {
	e := m.review.Entry
	s.count = len(m.review.Rows)
	s.title = styles.Heading.Render(singleLine(e.Lead))
	s.subtitle = styles.Body.Render(e.Time.Format("2 Jan 2006"))
	keys := moveKeys(s.count)
	if len(m.options(s.index)) > 1 || m.review.Rows[s.index].Pin == "" {
		keys = append(keys, shortcut{"Enter", "Change"})
	}
	s.footer = m.actions(s.width, append(keys, shortcut{"i", "Read"}))
	s.row = func(i int) string {
		r := m.review.Rows[i]
		focused := i == s.index && m.focus == listFocus && m.page != choose
		name := label(fieldName(r), focused)
		value := m.actor(r.Pin)
		if m.changed(i) {
			value += " → " + m.actor(m.targets[i])
		}
		prefix := cursor(focused)
		if m.page == choose && i == s.index {
			prefix = "→ "
		}
		return s.item(prefix, name+"   "+styles.Identity.Render(value), "")
	}
}

func (m *pinReview) entriesView(s *reviewScreen) {
	g := m.group()
	s.count = len(m.rows)
	keys := moveKeys(s.count)
	shared := len(g.Matches) > 1
	indent := "      "
	last := ""
	if shared {
		title := "Recorded name: "
		if len(g.Names) > 1 {
			title = "Recorded names: "
		}
		s.title = styles.Inactive.Render(title) + styles.Heading.Render(singleLine(strings.Join(g.Names, ", ")))
		last = "Actor"
		if len(m.rows) > 1 {
			keys = append(keys, shortcut{"Space", "Select"}, shortcut{"Ctrl+A", "All"})
		} else {
			indent = "  "
		}
		keys = append(keys, shortcut{"a", "Assign"})
	} else {
		s.title = styles.Heading.Render("Pin " + m.actor(g.Matches[0].ID))
		if len(g.Names) > 1 || g.Names[0] != g.Matches[0].Canonical {
			last = "Recorded name"
		}
		keys = append(keys, shortcut{"Space", "Toggle"})
	}
	date, gap := "02 Jan 2006", "  "
	if s.width < 50 {
		date, gap = "02 Jan 06", " "
	}
	entryWidth := s.width - len(indent) - len(date) - len(gap)
	lastWidth := 0
	if last != "" {
		lastWidth = min(entryWidth-len(gap)-6, max(10, s.width/4))
		if last == "Recorded name" && lastWidth < len(last) {
			last = "Name"
		}
		entryWidth -= lastWidth + len(gap)
	}
	s.columns = indent + cell("DATE", len(date)) + gap + cell("ENTRY", entryWidth)
	if lastWidth > 0 {
		s.columns += gap + cell(strings.ToUpper(last), lastWidth)
	}
	keys = append(keys, shortcut{"Enter", "Read"}, shortcut{"Esc", "Back"})
	s.footer = shortcuts(s.width, keys)
	s.row = func(i int) string {
		j := m.rows[i]
		r := m.review.Rows[j]
		focused := i == s.index
		prefix := cursor(focused && m.page != choose)
		if m.page == choose && len(m.marked) == 0 && focused {
			prefix = "→ "
		}
		value := ""
		if shared {
			if len(m.rows) > 1 {
				prefix += checkmark(m.marked[j])
			}
			if m.targets[j] != "" {
				value = m.actor(m.targets[j])
			}
		} else {
			prefix += checkmark(m.changed(j))
			if last != "" {
				value = singleLine(r.Name)
			}
		}
		summary := singleLine(r.Entry.Lead)
		if r.Role || r.Assignment || (shared && len(g.Names) > 1) {
			summary = fieldName(r) + "  " + summary
		}
		dateText := r.Entry.Time.Format(date)
		dateCell := styles.Inactive.Render(dateText)
		if focused {
			dateCell = styles.Heading.Render(dateText)
		}
		line := prefix + dateCell + gap + label(cell(summary, entryWidth), focused)
		if value == "" {
			if shared {
				return line + gap + styles.Inactive.Render("—")
			}
			return line
		}
		column := strings.Repeat(" ", s.width-lastWidth)
		wrapped := strings.Split(ansi.Wrap(value, lastWidth, ""), "\n")
		for i, part := range wrapped {
			wrapped[i] = label(part, focused)
		}
		return line + gap + strings.Join(wrapped, "\n"+column)
	}
}

func moveKeys(count int) []shortcut {
	if count < 2 {
		return nil
	}
	return []shortcut{{"↑↓", "Move"}}
}

func (m *pinReview) picker() reviewScreen {
	title := "Pin actor"
	if len(m.marked) > 0 {
		title = "Pin actor for " + quantity(len(m.marked), "entry", "entries")
	}
	keys := append(moveKeys(len(m.choices)), shortcut{"Enter", "Choose"}, shortcut{"Esc", "Back"})
	width := min(100, m.width-1)
	choices := reviewScreen{width: width, height: max(5, (m.height+1)/2), index: m.index, top: m.top, count: len(m.choices), title: styles.Heading.Render(title),
		footer: shortcuts(width, keys)}
	choices.row = func(i int) string {
		id := m.choices[i]
		name := m.actor(id)
		if id == "" {
			name = "Leave unpinned"
		}
		mark := styles.Inactive.Render("○ ")
		count := ""
		if n := m.current[id]; n > 0 {
			if len(m.current) == 1 {
				mark = styles.Key.Render("● ")
			} else {
				count = styles.Body.Render(fmt.Sprintf("%d of %d", n, len(m.marked)))
			}
		}
		return choices.item(cursor(i == m.index)+mark, label(name, i == m.index), count)
	}
	return choices
}
