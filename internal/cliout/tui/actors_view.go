package tui

import (
	"cmp"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	sddmodel "github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/styles"
)

func (m *pinReview) View() tea.View {
	var content string
	if m.page == confirmPage {
		content = m.confirmation()
	} else {
		content = m.screen().render()
	}
	if m.plain {
		content = ansi.Strip(content)
	}
	return tea.NewView(content)
}

func (m *pinReview) screen() reviewScreen {
	s := reviewScreen{width: max(1, min(108, m.width-1)), height: m.height, index: m.cursor}
	switch m.page {
	case namesPage:
		m.namesView(&s)
	case entriesPage:
		m.entriesView(&s)
	case actorPage:
		m.actorsView(&s)
	case previewPage:
		m.previewView(&s)
	case detailPage:
		m.detailView(&s)
	}
	return s
}

func singleLine(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), " ") }

func (m *pinReview) actorLabel(id string) string {
	for _, a := range m.review.Actors {
		if a.ID == id {
			return singleLine(a.Canonical)
		}
	}
	return cmp.Or(singleLine(id), "Unpinned")
}

type groupStatus struct {
	actor              string
	pinned, changed    int
	toggle, unresolved bool
}

func (m *pinReview) status(g pinGroup) groupStatus {
	var status groupStatus
	var target string
	for j, i := range g.rows {
		row := m.review.Rows[i]
		if row.Pin != "" {
			status.pinned++
		}
		if m.targets[i] != row.Pin {
			status.changed++
		}
		status.toggle = status.toggle || row.Suggested != ""
		id := cmp.Or(m.targets[i], row.Suggested)
		if g.paused != nil {
			id = g.paused[j]
		}
		if id == "" {
			status.unresolved = true
		} else if target == "" {
			target = id
		} else if target != id {
			status.actor = "Multiple actors"
		}
	}
	if status.unresolved {
		status.actor = "Needs review"
	} else if status.actor == "" {
		status.actor = m.actorLabel(target)
	}
	status.toggle = status.toggle || status.changed > 0 || g.paused != nil
	return status
}

func (m *pinReview) namesView(s *reviewScreen) {
	s.title = "Resolve actors"
	s.index, s.count = m.group, len(m.groups)
	s.help = shortcuts(s.width, []shortcut{{"↑/↓", "Move"}, {"Space", "Toggle"}, {"Enter", "Review entries"}, {"p", "Preview"}, {"Esc", "Cancel"}})
	groups := make([]groupStatus, len(m.groups))
	selected := 0
	for i, g := range m.groups {
		groups[i] = m.status(g)
		selected += groups[i].changed
	}
	digits := len(fmt.Sprint(len(m.review.Rows)))
	s.meta = fmt.Sprintf("Pins selected  %*d", digits, selected)
	total, pick := "ENTRIES", "SELECTED"
	showPinned := s.width >= 70
	if !showPinned {
		total, pick = "TOTAL", "CHANGES"
	}
	if s.width < 46 {
		s.meta = fmt.Sprintf("Selected  %*d", digits, selected)
		pick = "PICK"
	}
	totalWidth, pickWidth := max(len(total), digits), max(len(pick), digits)
	counts := func(all, pinned, selected string) string {
		out := fmt.Sprintf("  %*s", totalWidth, all)
		if showPinned {
			out += fmt.Sprintf("  %*s", max(6, digits), pinned)
		}
		return out + fmt.Sprintf("  %*s", pickWidth, selected)
	}
	head := counts(total, "PINNED", pick)
	space := s.width - 9 - len(head)
	nameWidth := max(1, space/2+1)
	actorWidth := max(1, space-nameWidth)
	s.header = "      " + cell("NAME", nameWidth) + "   " + cell("ACTOR", actorWidth) + head
	s.row = func(i int, focused bool) string {
		g, st := m.groups[i], groups[i]
		box := "    "
		if st.toggle {
			box = checkmark(st.changed > 0)
		}
		name := label(cell(singleLine(g.name), nameWidth), focused)
		actor := cell(st.actor, actorWidth)
		switch {
		case st.unresolved:
			actor = styles.Warn.Render(actor)
		case st.changed == 0:
			actor = styles.Inactive.Render(actor)
		default:
			actor = styles.Identity.Render(actor)
		}
		numbers := counts(fmt.Sprint(len(g.rows)), fmt.Sprint(st.pinned), fmt.Sprint(st.changed))
		cut := len(numbers) - pickWidth
		return cursor(focused) + box + name + styles.Faint.Render(" → ") + actor +
			styles.Body.Render(numbers[:cut]) + label(numbers[cut:], focused)
	}
}

func (m *pinReview) entriesView(s *reviewScreen) {
	g := m.groups[m.group]
	s.title = singleLine(g.name)
	s.meta = fmt.Sprintf("%d selected", len(m.selected))
	s.index, s.count = m.entry, len(g.rows)
	s.help = shortcuts(s.width, []shortcut{{"↑/↓", "Move"}, {"Space", "Select"}, {"a", "All"}, {"i", "Inspect"}, {"Enter", "Assign"}, {"p", "Preview"}, {"Esc", "Back"}})
	idWidth := 25
	if s.width < 96 {
		idWidth = 9
	}
	actorWidth := min(18, max(8, s.width/4))
	s.header = "      " + cell("ENTRY", idWidth) + "  " + cell("ACTOR", actorWidth) + "  SUMMARY"
	s.row = func(i int, focused bool) string {
		j := g.rows[i]
		row := m.review.Rows[j]
		id := row.Entry.ID
		if idWidth == 9 {
			id = sddmodel.ShortID(id)
		}
		actor := cell(m.actorLabel(m.targets[j]), actorWidth)
		if row.Pin == m.targets[j] {
			actor = styles.Inactive.Render(actor)
		} else {
			actor = label(actor, focused)
		}
		summary := singleLine(cmp.Or(row.Entry.FirstSummarySentence(), row.Entry.Content))
		return cursor(focused) + checkmark(m.selected[j]) + styles.ID.Render(cell(id, idWidth)) + "  " + actor + "  " + label(summary, focused)
	}
	s.detail = m.pinDetail(g.rows[m.entry], s.width)
}

func (m *pinReview) actorsView(s *reviewScreen) {
	g := m.groups[m.group]
	s.title = "Assign " + singleLine(g.name)
	s.meta = fmt.Sprintf("%d selected", max(1, len(m.selected)))
	s.help = shortcuts(s.width, []shortcut{{"↑/↓", "Move"}, {"Enter", "Assign"}, {"Esc", "Back"}})
	s.count = len(m.review.Actors) + 1
	nameWidth := min(32, max(10, s.width-30))
	s.header = "  " + cell("ACTOR", nameWidth) + "  ACTOR ID"
	s.row = func(i int, focused bool) string {
		if i == 0 {
			return cursor(focused) + label("Keep unchanged", focused)
		}
		a := m.review.Actors[i-1]
		name := singleLine(a.Canonical)
		if a.Retired {
			return cursor(focused) + styles.Inactive.Render(cell("Retired · "+name, nameWidth)+"  "+a.ID)
		}
		return cursor(focused) + label(cell(name, nameWidth), focused) + "  " + styles.ID.Render(a.ID)
	}
	// A long name or qualified ID must stay readable without moving the choices.
	height := 0
	for _, a := range m.review.Actors {
		name := singleLine(a.Canonical)
		if a.Retired {
			name = "Retired · " + name
		}
		if ansi.StringWidth(a.ID)+nameWidth+4 > s.width || ansi.StringWidth(name) > nameWidth {
			height = max(height, 2+strings.Count(ansi.Wrap(name, s.width, ""), "\n")+strings.Count(ansi.Wrap(a.ID, s.width, ""), "\n"))
		}
	}
	if height > 0 {
		s.detail = styles.Body.Render("Keep existing pins")
		if m.cursor > 0 {
			choice := m.review.Actors[m.cursor-1]
			s.detail = ansi.Wrap(styles.Identity.Render(singleLine(choice.Canonical))+"\n"+styles.ID.Render(choice.ID), s.width, "")
		}
		s.detail += strings.Repeat("\n", max(0, height-1-strings.Count(s.detail, "\n")))
	}
}

func (m *pinReview) previewView(s *reviewScreen) {
	s.title = "Preview changes"
	s.count = len(m.changed)
	s.help = shortcuts(s.width, []shortcut{{"↑/↓", "Move"}, {"PgUp/PgDn", "Page"}, {"Enter", "Continue"}, {"Esc", "Back"}})
	idWidth := 25
	if s.width < 90 {
		idWidth = 9
	}
	fieldWidth := max(1, (s.width-idWidth-9)/3)
	s.header = "  " + cell("ENTRY", idWidth) + "  " + cell("NAME", fieldWidth) + "  " + cell("CURRENT", fieldWidth) + "   NEW ACTOR"
	s.row = func(i int, focused bool) string {
		j := m.changed[i]
		r := m.review.Rows[j]
		id := r.Entry.ID
		if idWidth == 9 {
			id = sddmodel.ShortID(id)
		}
		return cursor(focused) + styles.ID.Render(cell(id, idWidth)) + "  " + label(cell(singleLine(r.Name), fieldWidth), focused) + "  " +
			styles.Inactive.Render(cell(m.actorLabel(r.Pin), fieldWidth)) + styles.Faint.Render(" → ") + label(m.actorLabel(m.targets[j]), focused)
	}
	s.detail = m.pinDetail(m.changed[m.cursor], s.width)
}

func (m *pinReview) pinDetail(i, width int) string {
	row := m.review.Rows[i]
	field := "actor_ids[" + singleLine(row.Name) + "]"
	if row.Role {
		field = "role ref (" + singleLine(row.Name) + ")"
	}
	entry := styles.ID.Render(row.Entry.ID) + "  " + styles.Key.Render(field)
	pin := styles.Inactive.Render(cmp.Or(singleLine(row.Pin), "Unpinned"))
	if row.Pin != m.targets[i] {
		pin += styles.Faint.Render(" → ") + styles.ID.Render(m.targets[i])
	}
	return ansi.Wrap(entry+"\n"+pin, width, "")
}

func (m *pinReview) detail() []string {
	row := m.review.Rows[m.groups[m.group].rows[m.entry]]
	body := ansi.Strip(row.Entry.Content)
	return strings.Split(ansi.Wrap(body, max(1, min(m.width-1, 108)), ""), "\n")
}

func (m *pinReview) detailView(s *reviewScreen) {
	g := m.groups[m.group]
	s.title = "Inspect entry"
	s.help = shortcuts(s.width, []shortcut{{"↑/↓", "Scroll"}, {"PgUp/PgDn", "Page"}, {"Esc", "Back"}})
	lines := m.detail()
	s.count = len(lines)
	s.row = func(i int, focused bool) string { return styles.Body.Render(lines[i]) }
	s.detail = m.pinDetail(g.rows[m.entry], s.width)
}

func (m *pinReview) confirmation() string {
	entries := map[string]bool{}
	for _, i := range m.changed {
		entries[m.review.Rows[i].Entry.ID] = true
	}
	title := styles.Heading.Render("Confirm changes")
	summary := fmt.Sprintf("Pins  %d    Entries  %d", len(m.changed), len(entries))
	return title + "\n" + styles.Body.Render(summary) + "\n\n" + m.confirm.View().Content
}
