package tui

import (
	"cmp"
	"io"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/networkteam/sdd/internal/cliout"
	"github.com/networkteam/sdd/pkg/application/types"
)

type pinPage int

const (
	overview pinPage = iota
	correction
	entries
	choose
	inspect
)

type pinFocus int

const (
	listFocus pinFocus = iota
	commitFocus
	cancelFocus
)

type position struct {
	page       pinPage
	index, top int
}

type pinReview struct {
	show                  ShowEntries
	err                   error
	review                types.PinReview
	groups                []types.PinGroup
	nameLimit, actorLimit int
	labels                map[string]string
	targets               []string
	marked                map[int]bool
	stack                 []position
	position
	rows          []int
	choices       []string
	current       map[string]int
	reader        entryReader
	changes       []types.PinChange
	focus         pinFocus
	width, height int
	plain         bool
}

func HasPinCandidates(review types.PinReview) bool {
	return slices.ContainsFunc(review.Rows, func(r types.PinRow) bool { return len(r.Matches) > 0 })
}

func RunActorReview(r io.Reader, w io.Writer, review types.PinReview, show ShowEntries) ([]types.PinChange, error) {
	if !HasPinCandidates(review) {
		return nil, nil
	}
	m := newPinReview(review, show)
	m.plain = !cliout.IsInteractive(w)
	if _, err := runProgram(m, promptSurface, r, w); err != nil {
		return nil, err
	}
	if m.err != nil {
		return nil, m.err
	}
	if len(m.changes) == 0 {
		return nil, ErrPromptCancelled
	}
	return m.changes, nil
}

func newPinReview(review types.PinReview, show ShowEntries) *pinReview {
	m := &pinReview{review: review, show: show, width: 80, height: 24, marked: map[int]bool{}, labels: actorLabels(review.Actors)}
	if review.Entry != nil {
		m.page = correction
		m.review.Rows = slices.DeleteFunc(slices.Clone(review.Rows), func(r types.PinRow) bool { return len(r.Matches) == 0 })
	} else {
		for _, group := range review.Groups {
			if len(group.Matches) > 0 {
				m.groups = append(m.groups, group)
			}
		}
		m.measureGroups()
	}
	for _, r := range m.review.Rows {
		m.targets = append(m.targets, cmp.Or(r.Pin, r.Suggested))
	}
	return m
}

func (m *pinReview) Init() tea.Cmd { return nil }

func (m *pinReview) open(page pinPage) {
	m.stack = append(m.stack, m.position)
	m.position = position{page: page}
}

func (m *pinReview) back() tea.Cmd {
	if len(m.stack) == 0 {
		return tea.Quit
	}
	if m.page == entries {
		clear(m.marked)
	}
	n := len(m.stack) - 1
	m.position = m.stack[n]
	m.stack = m.stack[:n]
	return nil
}

func (m *pinReview) group() types.PinGroup {
	if len(m.stack) == 0 {
		return m.groups[m.index]
	}
	return m.groups[m.stack[0].index]
}

func (m *pinReview) changed(i int) bool { return m.targets[i] != m.review.Rows[i].Pin }

func (m *pinReview) changeCount() int {
	n := 0
	for i := range m.targets {
		if m.changed(i) {
			n++
		}
	}
	return n
}

func (m *pinReview) commit() tea.Cmd {
	m.changes = nil
	for i, r := range m.review.Rows {
		if !m.changed(i) {
			continue
		}
		target := m.targets[i]
		m.changes = append(m.changes, types.PinChange{EntryID: r.Entry.ID, Name: r.Name, Role: r.Role, Before: r.Pin, After: target})
	}
	if len(m.changes) == 0 {
		return nil
	}
	return tea.Quit
}

func (m *pinReview) buttons(k string) tea.Cmd {
	switch k {
	case "esc":
		return tea.Quit
	case "tab", "shift+tab", "up", "k":
		m.focus = listFocus
	case "left", "right":
		if m.focus == commitFocus {
			m.focus = cancelFocus
		} else if m.changeCount() > 0 {
			m.focus = commitFocus
		}
	case "enter":
		if m.focus == cancelFocus {
			return tea.Quit
		}
		return m.commit()
	}
	return nil
}

func (m *pinReview) focusActions(reverse bool) {
	if m.page != overview && m.page != correction {
		return
	}
	m.focus = cancelFocus
	if !reverse && m.changeCount() > 0 {
		m.focus = commitFocus
	}
}

func (m *pinReview) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	if m.page != inspect && m.width >= 32 && m.height >= 10 {
		m.top = m.activeScreen().window().first
	}
	return model, cmd
}

func (m *pinReview) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		if size.Width <= 0 || size.Height <= 0 {
			return m, nil
		}
		m.width, m.height = size.Width, size.Height
		if m.page == inspect {
			m.reader.resize(m.width, m.height)
		}
		return m, tea.ClearScreen
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	k := key.String()
	if k == "ctrl+c" || k == "q" {
		return m, tea.Quit
	}
	if m.width < 32 || m.height < 10 {
		if k == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}
	if m.focus != listFocus {
		return m, m.buttons(k)
	}
	switch k {
	case "esc":
		return m, m.back()
	case "left":
		if len(m.stack) > 0 {
			return m, m.back()
		}
		return m, nil
	case "tab", "shift+tab":
		m.focusActions(k == "shift+tab")
		return m, nil
	}
	if m.page == inspect {
		if k == "enter" {
			return m, m.back()
		}
		return m, m.reader.update(key)
	}
	switch k {
	case "up", "k", "down", "j", "pgup", "pgdown", "home", "end":
		n := m.count()
		switch k {
		case "up", "k":
			m.index--
		case "down", "j":
			if m.index == n-1 {
				m.focusActions(false)
			} else {
				m.index++
			}
		case "pgup", "pgdown":
			m.top, m.index = m.activeScreen().page(k == "pgdown")
		case "home":
			m.index = 0
		case "end":
			m.index = n - 1
		}
		m.index = min(n-1, max(0, m.index))
	default:
		return m, m.action(k)
	}
	return m, nil
}

func (m *pinReview) count() int {
	switch m.page {
	case overview:
		return len(m.groups)
	case correction:
		return len(m.review.Rows)
	case entries:
		return len(m.rows)
	case choose:
		return len(m.choices)
	default:
		return 0
	}
}

func (m *pinReview) action(k string) tea.Cmd {
	space := k == "space" || k == " "
	switch m.page {
	case overview:
		g := m.group()
		switch {
		case k == "enter":
			m.rows = g.Rows
			m.open(entries)
			return tea.ClearScreen
		case space && len(g.Matches) == 1:
			enable := !slices.ContainsFunc(g.Rows, m.changed)
			for _, i := range g.Rows {
				m.toggle(i, enable)
			}
		}
	case correction:
		switch k {
		case "i":
			return m.read(m.index)
		case "enter":
			m.choose(m.index)
		}
	case entries:
		i := m.rows[m.index]
		if k == "enter" {
			return m.read(i)
		}
		g := m.group()
		switch {
		case space && len(g.Matches) == 1:
			m.toggle(i, !m.changed(i))
		case space && len(g.Matches) > 1 && len(m.rows) > 1:
			if m.marked[i] {
				delete(m.marked, i)
			} else {
				m.marked[i] = true
			}
		case k == "ctrl+a" && len(g.Matches) > 1 && len(m.rows) > 1:
			if len(m.marked) == len(m.rows) {
				clear(m.marked)
			} else {
				for _, j := range m.rows {
					m.marked[j] = true
				}
			}
		case k == "a" && len(g.Matches) > 1:
			m.choose(i)
		}
	case choose:
		if k != "enter" {
			return nil
		}
		choice := m.choices[m.index]
		m.back()
		if m.page == correction {
			m.targets[m.index] = choice
		} else if len(m.marked) == 0 {
			m.targets[m.rows[m.index]] = choice
		} else {
			for i := range m.marked {
				m.targets[i] = choice
			}
			clear(m.marked)
		}
	}
	return nil
}

func (m *pinReview) read(i int) tea.Cmd {
	reader, err := newEntryReader(m.show, m.review.Rows[i].Entry.ID, m.width, m.height, m.plain)
	if err != nil {
		m.err = err
		return tea.Quit
	}
	m.reader = reader
	m.open(inspect)
	return nil
}

func (m *pinReview) toggle(i int, enable bool) {
	m.targets[i] = ""
	if enable {
		m.targets[i] = m.review.Rows[i].Suggested
	}
}

func (m *pinReview) options(i int) []string {
	r := m.review.Rows[i]
	var options []string
	for _, a := range r.Matches {
		target := a.ID
		if a.HeadID == m.review.ActorHeadID(r.Pin) {
			target = r.Pin
		}
		options = append(options, target)
	}
	if r.Pin != "" && !slices.Contains(options, r.Pin) {
		options = append(options, r.Pin)
	}
	return options
}

func (m *pinReview) choose(i int) {
	m.choices = m.options(i)
	m.current = make(map[string]int)
	if len(m.marked) == 0 {
		m.current[m.targets[i]] = 1
	} else {
		for j := range m.marked {
			m.current[m.targets[j]]++
		}
	}
	if m.review.Rows[i].Pin == "" && m.current[""] < max(1, len(m.marked)) {
		m.choices = append(m.choices, "")
	}
	if len(m.choices) == 1 {
		m.targets[i] = m.choices[0]
		return
	}
	m.open(choose)
	if len(m.current) == 1 {
		for j, id := range m.choices {
			if m.current[id] > 0 {
				m.index = j
				break
			}
		}
	}
}
