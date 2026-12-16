package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/networkteam/sdd/internal/finders"
	sddmodel "github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/styles"
	"github.com/networkteam/sdd/pkg/application/types"
)

// The terminal runner emits deltas. Only the model exposes complete frames.
func reviewFixture(width int) *pinReview {
	actor := func(suffix, name, alias string) *sddmodel.Entry {
		return &sddmodel.Entry{ID: "20261201-100000-s-prc-" + suffix, Type: sddmodel.TypeSignal, Kind: sddmodel.KindActor, Canonical: name, Aliases: []string{alias}}
	}
	entries := []*sddmodel.Entry{actor("one", "Benno", "Benno Weinzierl"), actor("two", "Alex Chen", "Alex"), actor("tri", "Alex Silva", "Alex")}
	for i, name := range []string{"Benno", "Benno Weinzierl", "Alex", "Alex", "Alex", "Alex", "Kate"} {
		entries = append(entries, &sddmodel.Entry{ID: fmt.Sprintf("20261202-10000%d-s-tac-row", i), Participants: []string{name}, Content: fmt.Sprintf("Decision %d.\n\nSecond paragraph.", i)})
	}
	g := sddmodel.NewGraph(entries)
	m := newPinReview(g.ReviewPins(), testShow(g))
	m.plain = true
	m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
	return m
}

func TestActorReviewSeparatesRecordedNamesAndActor(t *testing.T) {
	m := reviewFixture(80)
	screen := m.screen()
	if !strings.HasPrefix(m.View().Content, "Pin actors to names\n") || strings.Join(strings.Fields(screen.columns), " ") != "RECORDED NAMES ACTOR ENTRIES" {
		t.Fatal(m.View().Content)
	}
	check := func(want string) {
		t.Helper()
		s := m.screen()
		lines := strings.Split(ansi.Strip(s.row(0)), "\n")
		row := []rune(lines[len(lines)-1])
		names, actor := strings.Index(s.columns, "RECORDED NAMES"), strings.Index(s.columns, "ACTOR")
		if strings.TrimSpace(string(row[names:actor])) != want || strings.Join(strings.Fields(string(row[actor:])), " ") != "Benno 2" {
			t.Fatal(m.View().Content)
		}
	}
	check("Benno, Benno Weinzierl")
	m.plain = false
	if !strings.Contains(m.screen().row(0), styles.Heading.Render("Benno")+", "+styles.Heading.Render("Benno Weinzierl")) {
		t.Fatal(m.View().Content)
	}
	m.groups[0].Names = []string{"Benno Weinzierl"}
	check("Benno Weinzierl")
}

func TestActorReviewRecordedNameAndEntryColumns(t *testing.T) {
	m := reviewFixture(80)
	m.Update(key(tea.KeyDown))
	m.Update(key(tea.KeyEnter))
	m.plain = false
	if !strings.HasPrefix(m.View().Content, styles.Inactive.Render("Recorded name: ")+styles.Heading.Render("Alex")) {
		t.Fatal(m.View().Content)
	}
	before := m.screen().columns
	m.Update(key('a'))
	m.Update(key(tea.KeyEnter))
	if m.screen().columns != before {
		t.Fatal("assigning an actor moved the columns")
	}
	for _, width := range []int{32, 40, 80} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		s := m.screen()
		row := []rune(ansi.Strip(s.row(0)))
		for column, value := range map[string]string{"DATE": "01 Jan", "ENTRY": "Decis", "ACTOR": "Alex"} {
			pos := strings.Index(s.columns, column)
			if pos < 0 || !strings.HasPrefix(string(row[pos:]), value) {
				t.Fatal(m.View().Content)
			}
		}
	}
}

func TestActorActionsFollowLastRow(t *testing.T) {
	m := reviewFixture(80)
	for range len(m.groups) {
		m.Update(key(tea.KeyDown))
	}
	if m.focus != commitFocus || !strings.Contains(m.View().Content, "› [ Commit 2 pins ]") {
		t.Fatal(m.View().Content)
	}
	m.Update(key(tea.KeyRight))
	m.Update(key(tea.KeyUp))
	if m.focus != listFocus || m.index != len(m.groups)-1 {
		t.Fatal(m.View().Content)
	}
	m.Update(key(tea.KeyHome))
	m.Update(key(tea.KeySpace))
	m.Update(key(tea.KeyEnd))
	m.Update(key(tea.KeyDown))
	if m.focus != cancelFocus {
		t.Fatal("down must skip disabled Commit")
	}
	m.Update(key(tea.KeyUp))
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyDown))
	if m.focus != listFocus || m.page != entries {
		t.Fatal("entry navigation must stay in the list")
	}
}

func TestActorActionsKeepPosition(t *testing.T) {
	m := reviewFixture(40)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 16})
	before := m.View().Content
	m.Update(key(tea.KeyTab))
	after := m.View().Content
	if !strings.Contains(before, "Alex") || strings.Index(before, "[ Commit") != strings.Index(after, "[ Commit") {
		t.Fatalf("buttons moved or names hidden:\n%s\n%s", before, after)
	}
}

func TestActorReviewScrollAcrossGroups(t *testing.T) {
	var docs []*sddmodel.Entry
	for i := range 40 {
		name := fmt.Sprintf("Name %02d", i)
		add := func(suffix string) {
			docs = append(docs, &sddmodel.Entry{
				ID:   fmt.Sprintf("20261201-100000-s-prc-%02d%s", i, suffix),
				Type: sddmodel.TypeSignal, Kind: sddmodel.KindActor, Canonical: name + " " + suffix, Aliases: []string{name},
			})
		}
		add("a")
		if i >= 20 {
			add("b")
		}
		docs = append(docs, &sddmodel.Entry{ID: fmt.Sprintf("20261202-100000-s-tac-%02dx", i), Participants: []string{name}})
	}
	g := sddmodel.NewGraph(docs)
	m := newPinReview(g.ReviewPins(), testShow(g))
	m.plain = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	first := m.View().Content
	start := m.screen().window()
	if start.first != 0 || start.end < 2 || !strings.Contains(first, "1/40") {
		t.Fatal(first)
	}
	m.Update(key(tea.KeyPgDown))
	if m.index != start.end || m.top != start.end {
		t.Fatal(m.View().Content)
	}
	m.Update(key(tea.KeyPgUp))
	if m.View().Content != first {
		t.Fatal(m.View().Content)
	}
	for i := range 40 {
		frame := m.View().Content
		lines := strings.Split(frame, "\n")
		if len(lines) != 20 || !strings.Contains(lines[17], "Commit 20 pins") || !strings.Contains(frame, fmt.Sprintf("Name %02d", i)) {
			t.Fatal(frame)
		}
		if i < start.end && m.top != 0 {
			t.Fatal("list moved before cursor reached edge")
		}
		for j, line := range lines {
			if line == "One matching actor" || line == "Several matching actors" {
				if j+3 >= len(lines) || !strings.Contains(lines[j+1], "RECORDED NAMES") || !strings.HasPrefix(lines[j+2], "──") || !strings.Contains(lines[j+3], "Name") {
					t.Fatal(frame)
				}
			}
		}
		if i == 20 {
			if strings.Count(frame, "RECORDED NAMES") != 2 || !strings.Contains(frame, "›     Name 20") {
				t.Fatal(frame)
			}
			m.Update(key(tea.KeyEnter))
			m.Update(key(tea.KeyEscape))
			if m.View().Content != frame {
				t.Fatal("return lost viewport")
			}
		}
		if i == 39 && (strings.Contains(frame, "One matching actor") || !strings.Contains(frame, "Several matching actors")) {
			t.Fatal(frame)
		}
		m.Update(key(tea.KeyDown))
	}
	if m.focus != commitFocus {
		t.Fatal(m.View().Content)
	}
	m.Update(key(tea.KeyUp))
	m.Update(key(tea.KeyHome))
	if m.View().Content != first {
		t.Fatal(m.View().Content)
	}
}

func TestActorReviewPagesCountWrappedRows(t *testing.T) {
	s := reviewScreen{width: 40, height: 10, count: 18, title: "Pick an actor", footer: "Esc Back", row: func(i int) string {
		return fmt.Sprintf("Candidate %d\n  detail", i)
	}}
	w := s.window()
	if w.end != 3 {
		t.Fatal(w)
	}
	s.top, s.index = s.page(true)
	if s.top != 3 || s.index != 3 {
		t.Fatal(s.window())
	}
	s.top, s.index = s.page(false)
	if s.top != 0 || s.index != 0 {
		t.Fatal(s.window())
	}
}

func TestActorReviewSmallWindowKeepsFocus(t *testing.T) {
	m := reviewFixture(80)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 10})
	if frame := m.View().Content; !strings.Contains(frame, "Weinzierl") || !strings.Contains(frame, "Esc Cancel") {
		t.Fatal(frame)
	}
	m.Update(key(tea.KeyDown))
	if frame := m.View().Content; !strings.Contains(frame, "›     Alex") || !strings.Contains(frame, "Esc Cancel") {
		t.Fatal(frame)
	}
	m.Update(key(tea.KeyEnter))
	m.Update(key('a'))
	m.Update(key(tea.KeyEnter))
	frame := m.View().Content
	if !strings.Contains(frame, "Recorded name: Alex") || strings.Contains(frame, "Alex   …") {
		t.Fatal(frame)
	}
}

func TestActorReviewFramesFitTerminal(t *testing.T) {
	for _, width := range []int{40, 60, 78, 80, 110} {
		m := reviewFixture(width)
		before := m.View().Content
		for _, want := range []string{"[x] Benno", "Benno Weinzierl", "One matching actor", "Several matching actors", "Alex", "Esc Cancel", "[ Commit 2 pins ]", "[ Cancel ]", "Enter Open"} {
			if !strings.Contains(before, want) {
				t.Fatalf("missing %s at %d: %s", want, width, before)
			}
		}
		if strings.Contains(before, "Kate") || strings.Contains(before, "No matching actor") {
			t.Fatal(before)
		}
		m.Update(key(tea.KeySpace))
		if !strings.Contains(m.View().Content, "[ ] Benno") {
			t.Fatal(m.View().Content)
		}
		m.Update(key(tea.KeySpace))
		if before != m.View().Content {
			t.Fatal("toggle lost selection")
		}
		for _, k := range []rune{'j', tea.KeyEnter, tea.KeySpace, 'j', tea.KeySpace, tea.KeyEnter, tea.KeyEscape, 'a', tea.KeyEnter, 'j', 'a', 'j', tea.KeyEnter, tea.KeyEscape, tea.KeyTab} {
			m.Update(key(k))
			view := m.View().Content
			if ansi.Strip(view) != view || strings.Count(view, "\n") >= m.height {
				t.Fatalf("invalid frame at %d:\n%s", width, view)
			}
			for line := range strings.SplitSeq(view, "\n") {
				if ansi.StringWidth(line) > width {
					t.Fatalf("overflow at %d: %q", width, line)
				}
			}
		}
		view := m.View().Content
		for _, want := range []string{"Benno", "3 of 4", "› [ Commit 5 pins ]", "[ Cancel ]"} {
			if !strings.Contains(view, want) {
				t.Fatalf("missing %q: %s", want, view)
			}
		}
		if len(m.changes) != 0 {
			t.Fatal("focus must not commit")
		}
		m.Update(key(tea.KeyRight))
		if !strings.Contains(m.View().Content, "› [ Cancel ]") {
			t.Fatal(m.View().Content)
		}
		m.Update(key(tea.KeyTab))
		if m.focus != listFocus || m.index != 1 {
			t.Fatal("lost place after backing out of actions")
		}
		m.Update(key(tea.KeyTab))
		m.Update(key(tea.KeyEnter))
		if len(m.changes) != 5 || m.changes[0].After != m.changes[1].After || m.changes[2].After == m.changes[0].After {
			t.Fatal(m.changes)
		}
	}
}

func TestActorPickerKeepsCurrentSelectionVisible(t *testing.T) {
	for _, width := range []int{32, 40, 80} {
		m := reviewFixture(width)
		for _, k := range []rune{'j', tea.KeyEnter, 'a', 'j', tea.KeyEnter} {
			m.Update(key(k))
		}
		before := m.View().Content
		m.Update(key('a'))
		first, second := m.group().Matches[0].Canonical, m.group().Matches[1].Canonical
		if !strings.Contains(m.View().Content, "› ● "+second) {
			t.Fatal(m.View().Content)
		}
		m.Update(key(tea.KeyUp))
		frame := m.View().Content
		for _, part := range []string{"› ○ " + first, "  ● " + second, "○ Leave unpinned", "Esc Back"} {
			if !strings.Contains(frame, part) {
				t.Fatal(frame)
			}
		}
		m.Update(key(tea.KeyEscape))
		if m.View().Content != before {
			t.Fatal("Esc changed the assignment")
		}
		m.Update(key('a'))
		m.Update(key(tea.KeyEnter))
		if m.View().Content != before {
			t.Fatal("choosing the current actor changed the assignment")
		}
		m.Update(key(tea.KeySpace))
		m.Update(key(tea.KeyDown))
		m.Update(key(tea.KeySpace))
		m.Update(key('a'))
		if frame := m.View().Content; strings.Contains(frame, "●") || strings.Count(frame, "1 of 2") != 2 {
			t.Fatal(frame)
		}
	}
}

func TestActorReviewReturnsToSelection(t *testing.T) {
	m := reviewFixture(80)
	for _, k := range []rune{'j', tea.KeyEnter, 'j', tea.KeySpace} {
		m.Update(key(k))
	}
	before := m.View().Content
	m.Update(key(tea.KeyEnter))
	if !strings.Contains(m.View().Content, "Second paragraph.") {
		t.Fatal(m.View().Content)
	}
	for _, width := range []int{40, 96, 80} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
	}
	m.Update(key(tea.KeyEscape))
	if before != m.View().Content {
		t.Fatal(m.View().Content)
	}
}

func TestActorReadUsesShow(t *testing.T) {
	up := &sddmodel.Entry{ID: "20261201-100000-s-tac-aaa", Type: sddmodel.TypeSignal, Kind: sddmodel.KindGap, Layer: sddmodel.LayerTactical}
	entry := &sddmodel.Entry{
		ID: "20261202-100000-d-tac-bbb", Type: sddmodel.TypeDecision, Kind: sddmodel.KindDirective, Layer: sddmodel.LayerTactical,
		Participants: []string{"Alex"}, Attachments: []string{"notes.txt"},
		Content: "# Heading\n\n" + strings.Repeat("Long paragraph. ", 12),
		Refs:    []sddmodel.Ref{{ID: up.ID, Kind: sddmodel.RefKindGroundedIn}},
	}
	down := &sddmodel.Entry{ID: "20261203-100000-d-tac-ccc", Type: sddmodel.TypeDecision, Kind: sddmodel.KindDirective, Layer: sddmodel.LayerTactical,
		Refs: []sddmodel.Ref{{ID: entry.ID, Kind: sddmodel.RefKindBuildsOn}}}
	actor := &sddmodel.Entry{ID: "20261201-100000-s-prc-one", Type: sddmodel.TypeSignal, Kind: sddmodel.KindActor, Canonical: "Alex"}
	g := sddmodel.NewGraph([]*sddmodel.Entry{up, entry, down, actor})
	show := finders.New(finders.Options{}).OnGraph(g).Show
	result, err := show(query.ShowQuery{IDs: []string{entry.ID}, UpDepth: query.DefaultUpDepth, DownDepth: query.DefaultDownDepth})
	if err != nil {
		t.Fatal(err)
	}
	review, err := g.ReviewEntryPins(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []bool{true, false} {
		m := newPinReview(review, testShow(g))
		m.plain = plain
		m.Update(key('i'))
		for _, width := range []int{80, 40, 100} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
			var want strings.Builder
			opts := presenters.ShowOptions{Width: width, AttachmentPaths: true}
			if plain {
				presenters.RenderShow(&want, result.Structured(), opts)
			} else {
				presenters.RenderShowStyled(&want, result.Structured(), opts)
			}
			got := m.reader.body.GetContent()
			if (got == ansi.Strip(got)) != plain || ansi.Strip(got) != strings.TrimSuffix(ansi.Strip(want.String()), "\n") {
				t.Fatalf("Read differs from show at %d columns (plain=%v):\n%s\nwant:\n%s", width, plain, got, want.String())
			}
			for _, part := range []string{entry.ID, "notes.txt", "# body", "# upstream", up.ID, "# downstream", down.ID} {
				if !strings.Contains(ansi.Strip(got), part) {
					t.Fatalf("missing %q:\n%s", part, got)
				}
			}
			m.Update(key(tea.KeyEnd))
			if !strings.Contains(ansi.Strip(m.View().Content), down.ID) {
				t.Fatal(m.View().Content)
			}
			m.Update(key(tea.KeyHome))
		}
	}
}

func testShow(g *sddmodel.Graph) ShowEntries {
	return func(q query.ShowQuery) ([]types.ShownEntry, error) {
		result, err := finders.New(finders.Options{}).OnGraph(g).Show(q)
		if err != nil {
			return nil, err
		}
		return result.Structured(), nil
	}
}
