package tui

import (
	"cmp"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/networkteam/sdd/internal/cliout"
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
	name   string
	rows   []int
	paused []string
}

type pinReview struct {
	review               sddmodel.PinReview
	groups               []pinGroup
	targets              []string
	selected             map[int]bool
	page, previewFrom    pinPage
	group, entry, cursor int
	width, height        int
	changed              []int
	confirm              confirmPromptModel
	done, plain          bool
}

func RunActorReview(r io.Reader, w io.Writer, review sddmodel.PinReview) ([]sddmodel.PinChange, error) {
	if len(review.Rows) == 0 {
		return nil, nil
	}
	m := newPinReview(review)
	m.plain = !cliout.IsInteractive(w)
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

func newPinReview(review sddmodel.PinReview) *pinReview {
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
	return m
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
		m.width, m.height = max(1, size.Width), max(1, size.Height)
		if m.page == detailPage {
			m.cursor = min(m.cursor, len(m.detail())-1)
		}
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
		case previewPage:
			m.page = m.previewFrom
		case entriesPage:
			m.page = namesPage
			clear(m.selected)
		case actorPage, detailPage:
			m.page = entriesPage
		}
		return m, nil
	}
	if k == "p" && (m.page == namesPage || m.page == entriesPage) {
		m.changed = m.changes()
		if len(m.changed) > 0 {
			m.previewFrom = m.page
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
		*idx = max(0, *idx-m.screen().pageSize())
	case "pgdown":
		*idx = min(limit-1, *idx+m.screen().pageSize())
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
			m.toggleGroup(&m.groups[m.group])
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
			m.page = actorPage
			m.cursor = 0
		}
	case detailPage:
		if k == "enter" {
			m.page = entriesPage
		}
	case actorPage:
		if k == "enter" {
			m.groups[m.group].paused = nil
			if len(m.selected) == 0 {
				m.selected[g.rows[m.entry]] = true
			}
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
			m.confirm = newConfirmPromptModel(ConfirmPrompt{Prompt: "Apply and commit these changes?"})
			m.confirm.width = m.width
			return m.confirm.Init()
		}
	}
	return nil
}

func (m *pinReview) toggleGroup(g *pinGroup) {
	if g.paused != nil {
		for j, i := range g.rows {
			m.targets[i] = g.paused[j]
		}
		g.paused = nil
		return
	}
	for _, i := range g.rows {
		if m.targets[i] != m.review.Rows[i].Pin {
			g.paused = make([]string, len(g.rows))
			for j, r := range g.rows {
				g.paused[j], m.targets[r] = m.targets[r], m.review.Rows[r].Pin
			}
			return
		}
	}
	for _, i := range g.rows {
		if id := m.review.Rows[i].Suggested; id != "" {
			m.targets[i] = id
		}
	}
}
