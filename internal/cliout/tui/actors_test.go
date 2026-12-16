package tui_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/model"
)

func TestActorReview(t *testing.T) {
	a := &model.Entry{ID: "20261201-100000-s-prc-abc", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "An", Aliases: []string{"Sam"}}
	b := &model.Entry{ID: "20261201-110000-s-prc-def", Type: model.TypeSignal, Kind: model.KindActor, Canonical: "Bo", Aliases: []string{"Sam"}}
	one := &model.Entry{ID: "20261202-100000-s-tac-xyz", Type: model.TypeSignal, Layer: model.LayerTactical, Participants: []string{"Sam"}, Content: "First meeting"}
	two := &model.Entry{ID: "20261202-110000-s-tac-uvw", Type: model.TypeSignal, Layer: model.LayerTactical, Participants: []string{"Sam"}, ActorIDs: map[string]string{"Sam": a.ID}, Content: "Second meeting"}
	other := &model.Entry{ID: "20261202-120000-s-tac-aaa", Participants: []string{"An", "Kate"}}
	g := model.NewGraph([]*model.Entry{a, b, one, two, other})
	show := finders.New(finders.Options{}).OnGraph(g).Show
	review := g.ReviewPins()
	if len(review.Rows) != 2 {
		t.Fatalf("expected only unpinned names with candidates, got %v", review.Rows)
	}
	fix, err := g.ReviewEntryPins("s-tac-uvw")
	if err != nil {
		t.Fatal(err)
	}
	const right = "\x1b[C"
	const left = "\x1b[D"
	const down = "\x1b[B"
	for _, tc := range []struct {
		name  string
		plan  model.PinReview
		input string
		want  model.PinChange
	}{
		{"quit", review, "q", model.PinChange{}},
		{"open and read without commit", review, "\r\r\r" + left + "q", model.PinChange{}},
		{"cancel button", review, "\t" + right + "\r", model.PinChange{}},
		{"escape from commit", review, "\t\x1b", model.PinChange{}},
		{"escape from cancel", review, "\t" + right + "\x1b", model.PinChange{}},
		{"only single matches", review, "\t\r", model.PinChange{EntryID: other.ID, Name: "An", After: a.ID}},
		{"commit with arrows", review, down + down + "\r", model.PinChange{EntryID: other.ID, Name: "An", After: a.ID}},
		{"cancel with arrows", review, down + down + right + "\r", model.PinChange{}},
		{"only shared", review, " j\r\r" + left + "aj\r" + left + "\t\r", model.PinChange{EntryID: one.ID, Name: "Sam", After: b.ID}},
		{"correction", fix, "\rj\r\t\r", model.PinChange{EntryID: two.ID, Name: "Sam", Before: a.ID, After: b.ID}},
		{"correct with arrows", fix, "\r" + down + "\r" + down + "\r", model.PinChange{EntryID: two.ID, Name: "Sam", Before: a.ID, After: b.ID}},
		{"keep current", fix, "\r\r\t\r", model.PinChange{}},
		{"undo correction", fix, "\rj\r\rk\r\t\r", model.PinChange{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			changes, err := tui.RunActorReview(strings.NewReader(tc.input), &buf, tc.plan, show)
			if tc.want.EntryID == "" {
				if !errors.Is(err, tui.ErrPromptCancelled) || len(changes) != 0 {
					t.Fatalf("cancel returned %v %v", changes, err)
				}
			} else if err != nil || len(changes) != 1 || changes[0] != tc.want {
				t.Fatalf("changes %v, err %v", changes, err)
			}
		})
	}
}
