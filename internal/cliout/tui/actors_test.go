package tui_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/model"
)

func TestActorReview(t *testing.T) {
	a := &model.Entry{ID: "20261201-100000-s-prc-abc", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "An", Aliases: []string{"Sam"}}
	b := &model.Entry{ID: "20261201-110000-s-prc-def", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "Bo", Aliases: []string{"Sam"}}
	one := &model.Entry{ID: "20261202-100000-s-tac-xyz", Participants: []string{"Sam"}, Content: "First meeting"}
	two := &model.Entry{ID: "20261202-110000-s-tac-uvw", Participants: []string{"Sam"}, Content: "Second meeting"}
	g := model.NewGraph([]*model.Entry{a, b, one, two})
	for _, tc := range []struct {
		name, input string
		cancel      bool
	}{
		{"cancel", "q", true},
		{"decline", "\r \rj\rp\r\r", true},
		{"first only", "\ri\r \rj\rp\ry\r", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			changes, err := tui.RunActorReview(strings.NewReader(tc.input), &buf, g.ReviewPins())
			if tc.cancel {
				if !errors.Is(err, tui.ErrPromptCancelled) || len(changes) != 0 {
					t.Fatalf("cancel returned %v %v", changes, err)
				}
				return
			}
			if err != nil || len(changes) != 1 || changes[0].EntryID != one.ID || changes[0].After != a.ID {
				t.Fatalf("changes %v, err %v", changes, err)
			}
		})
	}
}

func TestActorReviewSplitAndCorrect(t *testing.T) {
	a := &model.Entry{ID: "20261201-100000-s-prc-abc", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "An", Aliases: []string{"Sam"}}
	b := &model.Entry{ID: "20261201-110000-s-prc-def", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "Bo", Aliases: []string{"Sam"}}
	one := &model.Entry{ID: "20261202-100000-s-tac-xyz", Participants: []string{"Sam"}}
	two := &model.Entry{ID: "20261202-110000-s-tac-uvw", Participants: []string{"Sam"}, ActorIDs: map[string]string{"Sam": a.ID}}
	g := model.NewGraph([]*model.Entry{a, b, one, two})
	review := g.ReviewPins()
	for _, row := range review.Rows {
		if row.Suggested != "" {
			t.Fatalf("unexpected bulk suggestion for %s", row.Entry.ID)
		}
	}
	var buf bytes.Buffer
	input := "\r\rj\rj\rjj\rp\ry\r"
	changes, err := tui.RunActorReview(strings.NewReader(input), &buf, review)
	if err != nil || len(changes) != 2 || changes[0].EntryID != one.ID || changes[0].After != a.ID ||
		changes[1].EntryID != two.ID || changes[1].Before != a.ID || changes[1].After != b.ID {
		t.Fatalf("changes %v, err %v", changes, err)
	}
}
