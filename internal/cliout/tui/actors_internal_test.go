package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	sddmodel "github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/styles"
)

// The inline runner emits cursor deltas. Only the model exposes complete frames.
func reviewFixture(width int) *pinReview {
	const id = "20261201-100000-s-prc-abc"
	review := sddmodel.PinReview{Actors: []sddmodel.ActorMatch{{ID: id, Canonical: "Benno"}, {ID: "20261201-100000-s-prc-def", Canonical: "李 Christopher"}}}
	for i := range 15 {
		row := sddmodel.PinRow{Entry: &sddmodel.Entry{ID: fmt.Sprintf("20261201-10%04d-s-tac-xyz", i), Content: "Summary of the meeting.\n\nSecond paragraph."}, ActorField: sddmodel.ActorField{Name: "Benno Weinzierl"}, Suggested: id}
		if i < 2 {
			row.Name = "Benno"
		}
		if i == 2 {
			row.Pin = id
			row.Suggested = ""
		}
		review.Rows = append(review.Rows, row)
	}
	m := newPinReview(review)
	m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
	return m
}

func TestReviewSelectionPreservesLayout(t *testing.T) {
	for _, width := range []int{40, 60, 78, 80, 110} {
		m := reviewFixture(width)
		m.Update(key('j'))
		raw := m.View().Content
		if !strings.Contains(raw, styles.Heading.Render("Resolve actors")) || !strings.Contains(raw, styles.Key.Render("[x] ")) {
			t.Fatal("missing heading or selection style")
		}
		before := ansi.Strip(raw)
		m.Update(key(tea.KeySpace))
		after := ansi.Strip(m.View().Content)
		if strings.Count(before, "\n") != strings.Count(after, "\n") {
			t.Fatalf("height changed at %d", width)
		}
		lines := strings.Split(after, "\n")
		for i, line := range strings.Split(before, "\n") {
			if ansi.StringWidth(line) != ansi.StringWidth(lines[i]) || strings.Index(line, "→") != strings.Index(lines[i], "→") {
				t.Fatalf("width %d: %q moved to %q", width, line, lines[i])
			}
			if strings.Contains(line, "›") && (!strings.Contains(lines[i], "[ ]") || !strings.Contains(lines[i], "→ Benno") || !strings.HasSuffix(lines[i], " 0")) {
				t.Fatal(lines[i])
			}
		}
		m.Update(key(tea.KeySpace))
		if raw != m.View().Content {
			t.Fatalf("selection failed to round trip at %d", width)
		}
	}
}

func TestActorReviewFramesFitTerminal(t *testing.T) {
	for _, width := range []int{40, 60, 78, 80, 110} {
		m := reviewFixture(width)
		m.plain = true
		var pickerHeight int
		for _, k := range []rune{'j', tea.KeyEnter, tea.KeySpace, 'i', tea.KeyEscape, tea.KeyEnter, 'j', 'j', tea.KeyEnter, 'p', tea.KeyPgDown, tea.KeyEscape, 'p', tea.KeyEnter} {
			m.Update(key(k))
			view := m.View().Content
			if ansi.Strip(view) != view {
				t.Fatalf("style escaped into plain view: %q", view)
			}
			h := 1 + strings.Count(view, "\n")
			if h > m.height {
				t.Fatalf("screen %d exceeds %d lines at %d columns:\n%s", m.page, m.height, width, view)
			}
			for line := range strings.SplitSeq(view, "\n") {
				if ansi.StringWidth(line) >= width {
					t.Fatalf("screen %d exceeds %d columns: %q", m.page, width, line)
				}
			}
			if m.page == actorPage {
				if pickerHeight != 0 && pickerHeight != h {
					t.Fatalf("moving the picker changed height from %d to %d", pickerHeight, h)
				}
				pickerHeight = h
			}
			if k == tea.KeyPgDown && !strings.Contains(view, "actor_ids[Benno Weinzierl]") {
				t.Fatalf("missing pin detail: %s", view)
			}
		}
		if !strings.Contains(m.View().Content, "[y/N]") {
			t.Fatal("missing confirmation")
		}
	}
}

func TestReviewToggleRestoresManualAssignments(t *testing.T) {
	m := reviewFixture(80)
	for _, k := range []rune{tea.KeyEnter, tea.KeyEnter, 'j', 'j', tea.KeyEnter, 'p', tea.KeyEscape} {
		m.Update(key(k))
	}
	if m.page != entriesPage || m.targets[0] != m.review.Actors[1].ID {
		t.Fatalf("preview lost the assignment or its place: %v, %v", m.page, m.targets)
	}
	m.Update(key(tea.KeyEscape))
	before := m.View().Content
	m.Update(key(tea.KeySpace))
	if m.targets[0] != "" || m.targets[1] != "" {
		t.Fatalf("deselected group would still write %v", m.targets[:2])
	}
	m.Update(key(tea.KeySpace))
	if m.targets[0] != m.review.Actors[1].ID || m.targets[1] != m.review.Actors[0].ID || m.View().Content != before {
		t.Fatal("toggling the group replaced manual assignments")
	}
}
