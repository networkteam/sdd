package model_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

const (
	firstActor  = "20261201-110000-s-prc-abc"
	secondActor = "20261202-110000-s-prc-def"
	thirdActor  = "20261203-110000-s-prc-ghi"
)

func TestPatchActorPinPreservesAllOtherBytes(t *testing.T) {
	header := "---\ntype: decision\nkind: role\nlayer: process\nactor: Jo\nparticipants: ['Jo'] # keep\nunknown: {x: 2, y: true}\n"
	tail := "\n---\n\nBody with --- and a trailing space. \n\n"
	for _, tc := range []struct {
		label, source, want, old string
		role                     bool
	}{
		{"insert", "extra: |\n  literal", "extra: |\n  literal\nactor_ids:\n    \"Jo\": \"" + secondActor + "\"", "", false},
		{"block", "actor_ids: # one\n  Élise: " + firstActor, "actor_ids: # one\n  \"Jo\": \"" + secondActor + "\"\n  Élise: " + firstActor, "", false},
		{"flow", "actor_ids: {} # pins", "actor_ids: {\"Jo\": \"" + secondActor + "\"} # pins", "", false},
		{"replace", "actor_ids: {Élise: a, Jo: '" + firstActor + "'} # pin", "actor_ids: {Élise: a, Jo: '" + secondActor + "'} # pin", firstActor, false},
		{"role", "refs:\n  - " + firstActor + " # legacy", "refs:\n  - " + secondActor + " # legacy", firstActor, true},
		{"role map", "refs: [{id: " + firstActor + ", kind: related, desc: 'why'}]", "refs: [{id: " + secondActor + ", kind: related, desc: 'why'}]", firstActor, true},
		{"add role", "refs:\n  - " + thirdActor, "refs:\n  - {id: \"" + secondActor + "\", kind: grounded-in}\n  - " + thirdActor, "", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			raw := header + tc.source + tail
			change := model.PinChange{Name: "Jo", Before: tc.old, After: secondActor, Role: tc.role}
			got, err := model.PatchActorPin(raw, change)
			if err != nil {
				t.Fatal(err)
			}
			if got != header+tc.want+tail {
				t.Fatalf("unexpected edit:\n%s", got)
			}
			crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
			if win, err := model.PatchActorPin(crlf(raw), change); err != nil || win != crlf(got) {
				t.Fatalf("CRLF edit: %q, err %v", win, err)
			}
			if _, err := model.ParseEntry("20261204-110000-d-prc-xyz", got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAttributionAfterRenameMergeAndReuse(t *testing.T) {
	a := chainEntry(t, firstActor, model.KindActor, "Jo")
	a.Aliases = []string{"Jo Smith"}
	b := chainEntry(t, secondActor, model.KindActor, "Robin")
	g := model.NewGraph([]*model.Entry{a, b})
	e := &model.Entry{ID: "20261201-120000-s-tac-xyz", Participants: []string{" jo SMITH ", "Robin"}}
	g.PinActors(e)
	if e.ActorIDs["Jo"] != firstActor || e.ActorIDs["Robin"] != secondActor {
		t.Fatal(e.ActorIDs)
	}
	merged := chainEntry(t, thirdActor, model.KindActor, "Sam", firstActor, secondActor)
	newcomer := chainEntry(t, "20261205-110000-s-prc-new", model.KindActor, "Jo")
	g = model.NewGraph([]*model.Entry{a, b, merged, newcomer, e})
	if names := g.StructuredEntry(e, "", false).Participants; !slices.Equal(names, []string{"Sam"}) {
		t.Fatal(names)
	}
	for _, name := range []string{"Sam", "Jo Smith", "Robin"} {
		if len(g.Filter(model.GraphFilter{Participants: []string{name}})) != 1 {
			t.Errorf("%q did not find original actor", name)
		}
	}
	if len(g.Filter(model.GraphFilter{Participants: []string{"Jo"}})) != 0 {
		t.Fatal("newcomer acquired pinned work")
	}
	if got := g.ReviewPins().ActorHeadID(firstActor); got != thirdActor {
		t.Fatalf("review uses historical actor %s instead of %s", got, thirdActor)
	}
	if rows := g.ReviewPins().Rows; len(rows) != 0 {
		t.Fatalf("repeated migration: %+v", rows)
	}
}

func TestActorLifecycleGuards(t *testing.T) {
	a := chainEntry(t, firstActor, model.KindActor, "Jo")
	b := chainEntry(t, secondActor, model.KindActor, "Robin")
	role := &model.Entry{ID: "20261201-130000-d-prc-rol", Type: model.TypeDecision, Kind: model.KindRole, Actor: "Jo", Layer: model.LayerProcess, Refs: []model.Ref{{ID: a.ID, Kind: model.RefKindGroundedIn}}}
	retire := &model.Entry{ID: "20261202-130000-d-prc-end", Type: model.TypeDecision, Kind: model.KindDirective, Closes: []string{a.ID}}
	g := model.NewGraph([]*model.Entry{a, b, role, retire})
	if g.DerivedStatus(role).Kind != model.StatusCascadeClosedBy {
		t.Fatal("retirement did not close role")
	}
	back := chainEntry(t, thirdActor, model.KindActor, "June", firstActor)
	g = model.NewGraph([]*model.Entry{a, b, role, retire, back})
	if g.DerivedStatus(role).Kind != model.StatusActive || g.RoleName(role) != "June" {
		t.Fatal("return did not restore role")
	}
	for _, e := range []*model.Entry{
		{Type: model.TypeSignal, Kind: model.KindFact, Supersedes: []string{back.ID}},
		{Type: model.TypeSignal, Kind: model.KindDone, Closes: []string{back.ID}},
		{Type: model.TypeDecision, Kind: model.KindRole, Layer: model.LayerProcess, Actor: "Robin", Supersedes: []string{role.ID}},
	} {
		c, _ := model.ConstructFromEntry(e)
		_, findings := c.ValidateForWrite(g)
		if !slices.ContainsFunc(findings, func(f model.Finding) bool { return strings.Contains(f.Message, "actor") }) {
			t.Errorf("invalid %s accepted: %v", e.Kind, findings)
		}
	}
}

func TestActorDependencyLookup(t *testing.T) {
	const near, far model.RepoID = "example.org/team", "example.org/people"
	a := chainEntry(t, firstActor, model.KindActor, "Jo")
	b := chainEntry(t, secondActor, model.KindActor, "Robin")
	b.Aliases = []string{"Jo"}
	c := chainEntry(t, thirdActor, model.KindActor, "Jo")
	retired := &model.Entry{ID: "20261202-120000-d-prc-xxx", Kind: model.KindDirective, Type: model.TypeDecision, Closes: []string{a.ID}}
	e := &model.Entry{ID: "20261202-130000-s-tac-zzz", Participants: []string{"Robin", "Jo"}}
	g := model.NewGraph([]*model.Entry{a, retired, e})
	multi := model.NewMultiGraph(g, []model.RepoID{near}, func(id model.RepoID) (*model.Graph, error) {
		if id == near {
			return model.NewGraph([]*model.Entry{b}), nil
		}
		return model.NewGraph([]*model.Entry{c}), nil
	})
	if err := multi.IncludeActors("example.org/home", func(id model.RepoID) ([]model.RepoID, error) {
		if id == near {
			return []model.RepoID{far}, nil
		}
		return nil, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	role := &model.Entry{Type: model.TypeDecision, Kind: model.KindRole, Actor: "Jo"}
	g.PinActors(role)
	if role.Actor != "Robin" || g.RolePin(role) != model.CrossRepoID(near, b.ID) {
		t.Fatalf("role: %+v", role)
	}
	if rows := g.ReviewPins().Rows; len(rows) != 2 || rows[0].Name != "Jo" || rows[0].Suggested != "" || len(rows[0].Matches) != 3 {
		t.Fatalf("review omitted a hidden or retired Jo: %+v", rows)
	}
	if slices.ContainsFunc(e.Warnings, func(w model.Warning) bool { return w.Field == "participants" }) {
		t.Fatal(e.Warnings)
	}
}

func TestReviewSeparatesHistoricalMatchesFromCurrentLookup(t *testing.T) {
	old := chainEntry(t, firstActor, model.KindActor, "Sam Green")
	old.Aliases = []string{"Sam"}
	active := chainEntry(t, secondActor, model.KindActor, "Sam Walker")
	active.Aliases = []string{"Sam"}
	retired := &model.Entry{ID: "20261204-110000-d-prc-ret", Kind: model.KindDirective, Type: model.TypeDecision, Closes: []string{old.ID}}
	work := &model.Entry{ID: "20261201-130000-s-tac-xyz", Participants: []string{"Sam"}}
	g := model.NewGraph([]*model.Entry{old, active, retired, work})
	if names := g.ActorNames(work, work.Participants); !slices.Equal(names, []string{"Sam Walker"}) {
		t.Fatal(names)
	}
	rows := g.ReviewPins().Rows
	if len(rows) != 1 || rows[0].Suggested != "" || len(rows[0].Matches) != 2 || !rows[0].Matches[1].Retired {
		t.Fatal(rows)
	}
	work.ActorIDs = map[string]string{"Sam": old.ID}
	if len(g.ReviewPins().Rows) != 0 {
		t.Fatal("retirement reopened a saved pin")
	}
	correction, err := g.ReviewEntryPins(work.ID)
	if err != nil || len(correction.Rows) != 1 || correction.Rows[0].Pin != old.ID {
		t.Fatal(correction, err)
	}
}

func TestReviewGroupsAliasesAcrossMergedDeclarations(t *testing.T) {
	a := chainEntry(t, firstActor, model.KindActor, "Jonas")
	b := chainEntry(t, secondActor, model.KindActor, "Jonas")
	c := chainEntry(t, thirdActor, model.KindActor, "Jonas Lee", firstActor, secondActor)
	old := &model.Entry{ID: "20261202-110000-s-tac-xyz", Participants: []string{"Jonas"}}
	recent := &model.Entry{ID: "20261204-110000-s-tac-abc", Participants: []string{"Jonas Lee"}}
	review := model.NewGraph([]*model.Entry{a, b, c, old, recent}).ReviewPins()
	groups := review.Groups
	if len(groups) != 1 || len(groups[0].Rows) != 2 || len(groups[0].Names) != 2 {
		t.Fatal(groups)
	}
	for _, r := range review.Rows {
		if review.ActorHeadID(r.Suggested) != thirdActor {
			t.Fatal(r)
		}
	}
}

func TestReviewIncludesUndeclaredNames(t *testing.T) {
	entry := &model.Entry{ID: "20261202-100000-s-tac-xyz", Participants: []string{"Kate"}}
	g := model.NewGraph([]*model.Entry{entry})
	if rows := g.ReviewPins().Rows; len(rows) != 1 || rows[0].Name != "Kate" || rows[0].Suggested != "" || len(rows[0].Matches) != 0 {
		t.Fatal(rows)
	}
	if review, err := g.ReviewEntryPins(entry.ID); err != nil || len(review.Rows) != 1 || len(review.Rows[0].Matches) != 0 {
		t.Fatalf("unexpected correction: %v, %v", review.Rows, err)
	}
	actor := chainEntry(t, firstActor, model.KindActor, "Katherine Lee")
	actor.Aliases = []string{"Kate"}
	g = model.NewGraph([]*model.Entry{entry, actor})
	if rows := g.ReviewPins().Rows; len(rows) != 1 || rows[0].Suggested != actor.ID {
		t.Fatal(rows)
	}
}

func TestPinActorsKeepsDistinctKeysForSharedCanonical(t *testing.T) {
	joseph := chainEntry(t, firstActor, model.KindActor, "Jo")
	joseph.Aliases = []string{"Joseph"}
	joanna := chainEntry(t, secondActor, model.KindActor, "Jo")
	joanna.Aliases = []string{"Joanna"}
	g := model.NewGraph([]*model.Entry{joseph, joanna})
	for _, tc := range []struct {
		label                            string
		participants, focus, involvement []string
		existing, want                   map[string]string
	}{
		{"participants", []string{"Joseph", "Joanna"}, nil, nil, nil, map[string]string{"Joseph": firstActor, "Joanna": secondActor}},
		{"across fields", []string{"Joanna"}, []string{"Joseph"}, []string{"Joanna"}, nil, map[string]string{"Joseph": firstActor, "Joanna": secondActor}},
		{"involvement only collision", nil, []string{"Joanna"}, []string{"Joseph"}, nil, map[string]string{"Joseph": firstActor, "Joanna": secondActor}},
		{"ambiguous stays unpinned", []string{"Jo", "Joseph"}, nil, nil, nil, map[string]string{"Joseph": firstActor}},
		{"explicit pin keeps its key", []string{"Joanna", "Jo"}, nil, nil, map[string]string{"Jo": firstActor}, map[string]string{"Joanna": secondActor, "Jo": firstActor}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			e := &model.Entry{Participants: tc.participants, FocusActors: tc.focus, ActorIDs: tc.existing, Involvement: []model.Involvement{{Actors: tc.involvement, ActorsSet: true}}}
			g.PinActors(e)
			if !slices.Equal(e.Participants, tc.participants) || !slices.Equal(e.FocusActors, tc.focus) || !slices.Equal(e.Involvement[0].Actors, tc.involvement) || !maps.Equal(e.ActorIDs, tc.want) {
				t.Fatalf("participants %v, focus %v, involvement %v, pins %v", e.Participants, e.FocusActors, e.Involvement[0].Actors, e.ActorIDs)
			}
		})
	}
}
