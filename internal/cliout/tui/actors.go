package tui

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	sddmodel "github.com/networkteam/sdd/internal/model"
)

type pinPage int

const (
	namesPage pinPage = iota
	entriesPage
	actorPage
	detailPage
	previewPage
	confirmPage
)

type pinGroup struct {
	name string
	rows []int
}

type pinReview struct {
	review               sddmodel.PinReview
	groups               []pinGroup
	targets              []string
	selected             map[int]bool
	page                 pinPage
	group, entry, cursor int
	width, height        int
	changed              []int
	confirm              confirmPromptModel
	done                 bool
}

func RunActorReview(r io.Reader, w io.Writer, review sddmodel.PinReview) ([]sddmodel.PinChange, error) {
	if len(review.Rows) == 0 {
		return nil, nil
	}
	m := &pinReview{review: review, width: 80, height: 24, selected: map[int]bool{}}
	for i, row := range review.Rows {
		n := len(m.groups)
		if n == 0 || m.groups[n-1].name != row.Name {
			m.groups = append(m.groups, pinGroup{name: row.Name})
			n++
		}
		g := &m.groups[n-1]
		g.rows = append(g.rows, i)
		m.targets = append(m.targets, cmp.Or(row.Pin, row.Suggested))
	}
	if _, err := runProgram(m, promptSurface, r, w); err != nil {
		return nil, err
	}
	if !m.done {
		return nil, ErrPromptCancelled
	}
	var changes []sddmodel.PinChange
	for _, i := range m.changed {
		row := review.Rows[i]
		changes = append(changes, sddmodel.PinChange{EntryID: row.Entry.ID, Name: row.Name, Role: row.Role, Before: row.Pin, After: m.targets[i]})
	}
	return changes, nil
}

func (m *pinReview) Init() tea.Cmd { return nil }

func (m *pinReview) changes() []int {
	var rows []int
	for i, row := range m.review.Rows {
		if m.targets[i] != row.Pin {
			rows = append(rows, i)
		}
	}
	return rows
}

func (m *pinReview) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
	}
	if m.page == confirmPage {
		next, cmd := m.confirm.Update(msg)
		m.confirm = next.(confirmPromptModel)
		m.done = m.confirm.result()
		return m, cmd
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	k := key.String()
	if k == "ctrl+c" || k == "q" {
		return m, tea.Quit
	}
	if k == "esc" {
		switch m.page {
		case namesPage:
			return m, tea.Quit
		case entriesPage, previewPage:
			m.page = namesPage
			clear(m.selected)
		case actorPage, detailPage:
			m.page = entriesPage
		}
		return m, nil
	}
	if k == "p" && (m.page == namesPage || m.page == entriesPage) {
		clear(m.selected)
		m.changed = m.changes()
		if len(m.changed) > 0 {
			m.page = previewPage
			m.cursor = 0
		}
		return m, nil
	}
	g := m.groups[m.group]
	limit, idx := len(m.groups), &m.group
	switch m.page {
	case entriesPage:
		idx, limit = &m.entry, len(g.rows)
	case actorPage:
		idx, limit = &m.cursor, len(m.review.Actors)+1
	case detailPage:
		idx, limit = &m.cursor, len(m.detail())
	case previewPage:
		idx, limit = &m.cursor, len(m.changed)
	}
	switch k {
	case "up", "k":
		*idx = max(0, *idx-1)
	case "down", "j":
		*idx = min(limit-1, *idx+1)
	case "pgup":
		*idx = max(0, *idx-m.pageSize())
	case "pgdown":
		*idx = min(limit-1, *idx+m.pageSize())
	case "home":
		*idx = 0
	case "end":
		*idx = limit - 1
	default:
		return m, m.action(k, g)
	}
	return m, nil
}

func (m *pinReview) action(k string, g pinGroup) tea.Cmd {
	switch m.page {
	case namesPage:
		switch k {
		case "enter":
			m.page = entriesPage
			m.entry = 0
		case "space", " ":
			enable := slices.ContainsFunc(g.rows, func(i int) bool { return m.targets[i] == "" && m.review.Rows[i].Suggested != "" })
			for _, i := range g.rows {
				row := m.review.Rows[i]
				if row.Suggested != "" {
					m.targets[i] = ""
					if enable {
						m.targets[i] = row.Suggested
					}
				}
			}
		}
	case entriesPage:
		i := g.rows[m.entry]
		switch k {
		case "space", " ":
			if m.selected[i] {
				delete(m.selected, i)
			} else {
				m.selected[i] = true
			}
		case "a":
			if len(m.selected) == len(g.rows) {
				clear(m.selected)
			} else {
				for _, j := range g.rows {
					m.selected[j] = true
				}
			}
		case "i":
			m.page = detailPage
			m.cursor = 0
		case "enter":
			if len(m.selected) == 0 {
				m.selected[i] = true
			}
			m.page = actorPage
			m.cursor = 0
		}
	case detailPage:
		if k == "enter" {
			m.page = entriesPage
		}
	case actorPage:
		if k == "enter" {
			for i := range m.selected {
				m.targets[i] = m.review.Rows[i].Pin
				if m.cursor > 0 {
					m.targets[i] = m.review.Actors[m.cursor-1].ID
				}
			}
			clear(m.selected)
			m.page = entriesPage
		}
	case previewPage:
		if k == "enter" {
			m.page = confirmPage
			m.confirm = newConfirmPromptModel(ConfirmPrompt{Prompt: fmt.Sprintf("Apply %d actor pin changes and commit them?", len(m.changed))})
			m.confirm.width = m.width
			return m.confirm.Init()
		}
	}
	return nil
}

func (m *pinReview) detail() []string {
	row := m.review.Rows[m.groups[m.group].rows[m.entry]]
	return strings.Split(wrapPromptText(row.Entry.Content, m.width-3), "\n")
}

func (m *pinReview) pageSize() int { return max(1, m.height-8) }

func (m *pinReview) View() tea.View {
	if m.page == confirmPage {
		return m.confirm.View()
	}
	g := m.groups[m.group]
	var title, hint string
	var count, index int
	var line func(int) string
	switch m.page {
	case namesPage:
		changes := len(m.changes())
		title = fmt.Sprintf("Resolve actors   %d changes ready", changes)
		if changes == 0 {
			title = "Resolve actors   No changes selected"
		}
		hint = "Space toggle matches   Enter review entries   p preview   Esc cancel"
		count, index = len(m.groups), m.group
		line = func(i int) string {
			group := m.groups[i]
			changed, missing := 0, 0
			var target string
			for _, j := range group.rows {
				if m.targets[j] == "" {
					missing++
				}
				if m.targets[j] != m.review.Rows[j].Pin {
					changed++
				}
				if target == "" {
					target = m.targets[j]
				} else if target != m.targets[j] {
					target = "multiple actors"
				}
			}
			mark := " "
			if changed > 0 {
				mark = "x"
			}
			label := fmt.Sprintf("[%s] %s   %d of %d to update", mark, group.name, changed, len(group.rows))
			if missing > 0 {
				return label + fmt.Sprintf("   %d unpinned", missing)
			}
			return label + "   → " + m.actorLabel(target)
		}
	case entriesPage:
		title = fmt.Sprintf("%s   %d selected", g.name, len(m.selected))
		hint = "Space select   a all   i inspect   Enter assign   p preview   Esc back"
		count, index = len(g.rows), m.entry
		line = func(i int) string {
			j := g.rows[i]
			row := m.review.Rows[j]
			mark := " "
			if m.selected[j] {
				mark = "x"
			}
			return fmt.Sprintf("[%s] %s  %s  %s", mark, row.Entry.ID, m.targetLabel(j), row.Entry.FirstSummarySentence())
		}
	case detailPage:
		row := m.review.Rows[g.rows[m.entry]]
		title = row.Entry.ID + "   " + fieldLabel(row) + "   " + m.targetLabel(g.rows[m.entry])
		hint = "↑/↓ scroll   Esc back"
		lines := m.detail()
		count, index = len(lines), min(m.cursor, len(lines)-1)
		line = func(i int) string { return lines[i] }
	case actorPage:
		title = fmt.Sprintf("Assign %q on %d occurrences", g.name, len(m.selected))
		hint = "Enter choose   Esc back"
		count, index = len(m.review.Actors)+1, m.cursor
		line = func(i int) string {
			if i == 0 {
				return "Keep current pins and skip unpinned entries"
			}
			a := m.review.Actors[i-1]
			label := a.Canonical + "   " + a.ID
			if a.Retired {
				label += "   retired"
			}
			return label
		}
	case previewPage:
		title = fmt.Sprintf("Preview   %d pin changes", len(m.changed))
		hint = "Enter continue to confirmation   Esc back"
		count, index = len(m.changed), m.cursor
		line = func(i int) string {
			j := m.changed[i]
			row := m.review.Rows[j]
			return fmt.Sprintf("%s  %s  %s → %s", row.Entry.ID, fieldLabel(row), m.pinLabel(row.Pin), m.pinLabel(m.targets[j]))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s   %d/%d\n\n", ansi.Strip(title), index+1, count)
	start := max(0, min(index-m.pageSize()/2, count-m.pageSize()))
	for i := start; i < min(start+m.pageSize(), count); i++ {
		label := ansi.Strip(line(i))
		marker := "  "
		if i == index {
			marker = "› "
			if m.page == entriesPage {
				label = ansi.Truncate(label, max(1, m.width-3), "…")
			} else if ansi.StringWidth(label) > m.width-3 {
				label = ansi.Hardwrap(label, max(1, m.width-3), false)
			}
		} else {
			label = ansi.Truncate(label, max(1, m.width-3), "…")
		}
		fmt.Fprintln(&b, marker+label)
	}
	b.WriteString("\n" + wrapPromptText("↑/↓ move   "+hint, m.width))
	return tea.NewView(b.String())
}

func fieldLabel(row sddmodel.PinRow) string {
	if row.Role {
		return "role ref (" + row.Name + ")"
	}
	return "actor_ids[" + row.Name + "]"
}

func (m *pinReview) actorLabel(id string) string {
	for _, a := range m.review.Actors {
		if a.ID == id {
			return a.Canonical
		}
	}
	return cmp.Or(id, "unpinned")
}

func (m *pinReview) pinLabel(id string) string {
	name := m.actorLabel(id)
	if id == "" || name == id {
		return name
	}
	return name + " (" + id + ")"
}

func (m *pinReview) targetLabel(i int) string {
	label := m.actorLabel(m.targets[i])
	if m.review.Rows[i].Role {
		return "role → " + label
	}
	return label
}
