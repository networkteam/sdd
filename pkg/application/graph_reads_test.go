package application_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
)

const (
	revGap  = "20260101-100000-s-tac-gap"
	revPlan = "20260102-100000-d-tac-pln"
	revFact = "20260103-100000-s-cpt-fct"
	revDone = "20260104-100000-s-tac-don"
)

func revisionDoc(id, kind, layer, summary string, extra map[string]any) sdd.EntryDocument {
	fm := map[string]any{"kind": kind, "layer": layer, "summary": summary, "participants": []any{"Ada"}}
	if id[16] == 'd' {
		fm["type"] = "decision"
	} else {
		fm["type"] = "signal"
	}
	for k, v := range extra {
		fm[k] = v
	}
	return sdd.EntryDocument{LogicalPath: "2026/01/" + id[6:8] + "-" + id[9:] + ".md", Frontmatter: fm, Body: "Body of " + summary}
}

// revisionStore serves r1 (gap, plan) and r2 (r1 plus a fact and a done that
// closes the gap and changes the plan's summary); its head is r2.
func revisionStore(t *testing.T) (sdd.GraphStore, *[]sdd.SnapshotReadQuery) {
	t.Helper()
	plan := map[string]any{"intent": "pending", "refs": []any{map[string]any{"id": revGap, "kind": "addresses", "desc": "why"}}}
	r1 := []sdd.EntryDocument{
		revisionDoc(revGap, "gap", "tactical", "Gap alpha", nil),
		revisionDoc(revPlan, "plan", "tactical", "Plan beta", plan),
	}
	r2 := []sdd.EntryDocument{
		r1[0],
		revisionDoc(revPlan, "plan", "tactical", "Plan beta regenerated", plan),
		revisionDoc(revFact, "fact", "conceptual", "Fact alpha", map[string]any{"refs": []any{map[string]any{"id": revGap, "kind": "related"}}}),
		revisionDoc(revDone, "done", "tactical", "Done gamma", map[string]any{"refs": []any{map[string]any{"id": revPlan, "kind": "addresses"}}, "closes": []any{revGap}}),
	}
	big := slices.Clone(r2)
	for i := range sdd.MaxChanges + 1 {
		big = append(big, revisionDoc(fmt.Sprintf("20260102-1%d%02d%02d-s-tac-b%02d", i/3600, i/60%60, i%60, i%100), "gap", "tactical", "Gap", nil))
	}
	var wideRefs []any
	for i := range sdd.MaxChanges {
		wideRefs = append(wideRefs, map[string]any{"id": fmt.Sprintf("20260103-1%d%02d%02d-s-tac-w%02d", i/3600, i/60%60, i%60, i%100), "kind": "related"})
	}
	wide := append(slices.Clone(r2), revisionDoc("20260104-100000-s-tac-wid", "gap", "tactical", "Gap citing many", map[string]any{"refs": wideRefs}))
	snapshots := map[string]*sdd.Snapshot{}
	for rev, docs := range map[string][]sdd.EntryDocument{"r1": r1, "r2": r2, "big": big, "wide": wide} {
		s, err := sdd.BuildSnapshot(t.Context(), sdd.SnapshotData{Project: "base", Revision: rev, Entries: docs})
		if err != nil {
			t.Fatal(err)
		}
		snapshots[rev] = s
	}
	var queries []sdd.SnapshotReadQuery
	return acquiredReadStore{acquire: func(_ context.Context, q sdd.SnapshotReadQuery) (*sdd.AcquiredSnapshot, error) {
		queries = append(queries, q)
		rev := q.ExactRevision
		if rev == "" {
			rev = "r2"
		}
		s, ok := snapshots[rev]
		if rev == "cancelled" {
			return nil, fmt.Errorf("reading history: %w", context.Canceled)
		}
		if q.Branch == "typo" {
			return nil, fmt.Errorf("branch %s not found", q.Branch)
		}
		if !ok {
			return nil, fmt.Errorf("revision %s not in history: %w", rev, sdd.ErrRevisionUnavailable)
		}
		return &sdd.AcquiredSnapshot{Snapshot: s, Attachments: staticGraphStore{}, Release: func() error { return nil }}, nil
	}}, &queries
}

func revisionApp(t *testing.T) (*sdd.Application, *[]sdd.SnapshotReadQuery) {
	t.Helper()
	store, queries := revisionStore(t)
	return preparationApp(t, acquiredRuntime(t, "base", store), nil, nil), queries
}

var reader = sdd.RequestIdentity{Subject: "reader"}

func TestShowReturnsStructuredGroupsAtExactRevision(t *testing.T) {
	app, queries := revisionApp(t)
	result, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap}, Revision: "r2", UpDepth: 1, DownDepth: 1, Budget: types.ShowTreeBudget{MaxChildren: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if (*queries)[0].ExactRevision != "r2" || result.Revision != "r2" {
		t.Fatalf("queried %+v, result revision %q", *queries, result.Revision)
	}
	if len(result.Entries) != 1 {
		t.Fatalf("entries = %d", len(result.Entries))
	}
	shown := result.Entries[0]
	entry := shown.Entry
	if entry.ID != revGap || entry.ShortID != "s-tac-gap" || entry.Status.Kind != types.StatusClosedBy || entry.Status.By != revDone || entry.Body != "Body of Gap alpha" || entry.Kind != types.KindGap {
		t.Errorf("entry = %+v", entry)
	}
	if len(shown.Downstream) != 2 || shown.DownstreamTotal != 3 || len(shown.DownstreamTruncated) != 1 {
		t.Fatalf("downstream = %+v total %d truncated %+v", shown.Downstream, shown.DownstreamTotal, shown.DownstreamTruncated)
	}
	first := shown.Downstream[0]
	if first.TargetID != revPlan || first.Entry == nil || first.Entry.Status.Kind != types.StatusActive || first.Entry.Body != "" || first.Entry.Lead != "Plan beta regenerated" || first.RefKind != types.RefKindAddresses || first.LinkKind != types.LinkKind(types.RefKindAddresses) || first.RefDesc != "why" || !reflect.DeepEqual(first.Relations, []types.Relation{types.RelationRefdBy}) {
		t.Errorf("first downstream = %+v entry %+v", first, first.Entry)
	}
	if related := shown.Downstream[1]; related.LinkKind != types.LinkKind(types.RefKindRelated) {
		t.Errorf("related downstream = %+v", related)
	}
	if closing := shown.DownstreamTruncated[0]; closing.ID != revDone || closing.RefKind != "" || closing.LinkKind != types.LinkCloses {
		t.Errorf("closing downstream = %+v", closing)
	}
	if shown.UpstreamTotal != 0 {
		t.Errorf("upstream total = %d", shown.UpstreamTotal)
	}

	past, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap}, Revision: "r1", DownDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := past.Entries[0]; got.Entry.Status.Kind != types.StatusOpen || got.DownstreamTotal != 1 || past.Revision != "r1" {
		t.Errorf("r1 entry = %+v", got)
	}
}

func TestShowUnknownIDs(t *testing.T) {
	app, _ := revisionApp(t)
	_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap, "s-tac-nop"}})
	var appErr *sdd.ApplicationError
	if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorEntryNotFound || appErr.EntryID != "s-tac-nop" {
		t.Fatalf("unknown ID = %v", err)
	}

	result, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{"s-tac-nop", "s-tac-gap"}, OmitMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 1 || result.Entries[0].Entry.ID != revGap || !reflect.DeepEqual(result.Missing, []string{"s-tac-nop"}) {
		t.Errorf("omitted = %+v missing %v", result.Entries, result.Missing)
	}
}

func TestChangesDiffsTwoRevisions(t *testing.T) {
	app, _ := revisionApp(t)
	result, err := app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{From: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	want := sdd.ChangesResult{
		From: "r1", To: "r2",
		Added:          []types.AddedEntry{{ID: revFact, RefIDs: []string{revGap}}, {ID: revDone, RefIDs: []string{revPlan, revGap}}},
		StatusChanged:  []string{revGap},
		SummaryChanged: []string{revPlan},
	}
	result.Project = sdd.ProjectRef{}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("changes = %+v, want %+v", result, want)
	}

	var appErr *sdd.ApplicationError
	_, err = app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{From: "r1", To: "cancelled"})
	if !errors.Is(err, context.Canceled) || errors.As(err, &appErr) {
		t.Errorf("cancelled to = %v", err)
	}
	_, err = app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{To: "r2"})
	if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorInvalidArgument {
		t.Errorf("empty from = %v", err)
	}
}

func TestExactRevisionReadsReportUnknownRevisionUnavailable(t *testing.T) {
	app, _ := revisionApp(t)
	reads := map[string]func() error{
		"show": func() error {
			_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap}, Revision: "gone"})
			return err
		},
		"list": func() error {
			_, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Revision: "gone"})
			return err
		},
		"changes from": func() error {
			_, err := app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{From: "gone", To: "r2"})
			return err
		},
		"changes to": func() error {
			_, err := app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{From: "r1", To: "gone"})
			return err
		},
	}
	for name, read := range reads {
		var appErr *sdd.ApplicationError
		if err := read(); !errors.As(err, &appErr) || appErr.Code != sdd.ErrorRevisionUnavailable || appErr.Revision != "gone" {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestListEntriesFiltersPagesAndFacets(t *testing.T) {
	app, queries := revisionApp(t)
	result, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{
		Revision: "r2", Filter: sdd.EntryFilter{Types: []types.EntryType{types.TypeSignal}}, NewestFirst: true, Offset: 1, Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if (*queries)[0].ExactRevision != "r2" || result.Revision != "r2" || result.Total != 3 {
		t.Fatalf("revision %q total %d", result.Revision, result.Total)
	}
	if len(result.Entries) != 1 || result.Entries[0].ID != revFact || result.Entries[0].Body == "" {
		t.Errorf("page = %+v", result.Entries)
	}
	wantStatuses := map[types.StatusKind]int{types.StatusClosedBy: 1, types.StatusOpen: 1, types.StatusNone: 1}
	if !reflect.DeepEqual(result.Facets.Statuses, wantStatuses) || result.Facets.Types[types.TypeSignal] != 3 || result.Facets.Layers[types.LayerConceptual] != 1 {
		t.Errorf("facets = %+v", result.Facets)
	}

	result, err = app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Filter: sdd.EntryFilter{Statuses: []types.StatusKind{types.StatusOpen, types.StatusActive}}, Terms: []string{"alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || result.Entries[0].ID != revFact {
		t.Errorf("status+term listing = %+v", result)
	}

	for name, tc := range map[string]struct {
		ids  []string
		want []string
	}{
		"selected": {ids: []string{revDone, revGap, "unknown"}, want: []string{revGap, revDone}},
		"empty":    {ids: []string{}},
	} {
		result, err = app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Filter: sdd.EntryFilter{IDs: tc.ids, Statuses: []types.StatusKind{types.StatusClosedBy, types.StatusNone}}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, entry := range result.Entries {
			got = append(got, entry.ID)
		}
		if !slices.Equal(got, tc.want) || result.Total != len(tc.want) {
			t.Errorf("%s: listed %v, total %d", name, got, result.Total)
		}
	}

	for name, request := range map[string]sdd.ListEntriesRequest{
		"unknown status":  {Filter: sdd.EntryFilter{Statuses: []types.StatusKind{"bogus"}}},
		"unknown type":    {Filter: sdd.EntryFilter{Types: []types.EntryType{"x"}}},
		"unknown layer":   {Filter: sdd.EntryFilter{Layers: []types.Layer{"x"}}},
		"negative offset": {Offset: -1},
		"negative limit":  {Limit: -1},
		"invalid term":    {Terms: []string{"("}},
	} {
		_, err = app.ListEntries(t.Context(), reader, "base", request)
		var appErr *sdd.ApplicationError
		if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorInvalidArgument {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestSearchReturnsStructuredHitsFilteredByStatus(t *testing.T) {
	app, _ := revisionApp(t)
	result, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Terms: []string{"alpha"}, MaxCitations: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision != "r2" || len(result.Hits) != 2 || len(result.Hits) != len(result.EntryIDs) {
		t.Fatalf("revision %q hits %+v", result.Revision, result.Hits)
	}
	for i, hit := range result.Hits {
		if hit.Entry.DisplayID != result.EntryIDs[i] || hit.Score <= 0 || len(hit.Citations) == 0 {
			t.Errorf("hit %d = %+v", i, hit)
		}
	}

	result, err = app.Search(t.Context(), reader, "base", sdd.SearchRequest{Filter: sdd.EntryFilter{Statuses: []types.StatusKind{types.StatusClosedBy}}, SyncMode: sdd.SearchSyncNone, Terms: []string{"alpha"}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) != 1 || result.Hits[0].Entry.ID != revGap || result.Hits[0].Entry.Status.Kind != types.StatusClosedBy {
		t.Errorf("closed-by hits = %+v", result.Hits)
	}
}

func TestSearchStatusFilterSupersededByIncludesSupersededEntries(t *testing.T) {
	old := revisionDoc("20260101-100000-d-tac-old", "directive", "tactical", "Directive alpha", map[string]any{"intent": "guiding"})
	successor := revisionDoc("20260102-100000-d-tac-new", "directive", "tactical", "Directive alpha revised", map[string]any{"intent": "guiding", "supersedes": []any{"20260101-100000-d-tac-old"}})
	snapshot, err := sdd.BuildSnapshot(t.Context(), sdd.SnapshotData{Project: "base", Revision: "r1", Entries: []sdd.EntryDocument{old, successor}})
	if err != nil {
		t.Fatal(err)
	}
	app := preparationApp(t, acquiredRuntime(t, "base", staticGraphStore{snapshot: snapshot}), nil, nil)

	result, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Terms: []string{"alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) != 1 || result.Hits[0].Entry.ID != "20260102-100000-d-tac-new" {
		t.Errorf("default hits = %+v", result.Hits)
	}
	result, err = app.Search(t.Context(), reader, "base", sdd.SearchRequest{Filter: sdd.EntryFilter{Statuses: []types.StatusKind{types.StatusSupersededBy}}, SyncMode: sdd.SearchSyncNone, Terms: []string{"alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) != 1 || result.Hits[0].Entry.ID != "20260101-100000-d-tac-old" || result.Hits[0].Entry.Status.Kind != types.StatusSupersededBy {
		t.Errorf("superseded-by hits = %+v", result.Hits)
	}
}

func TestShowPagesThroughDirectLinks(t *testing.T) {
	app, _ := revisionApp(t)
	full, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap}, DownDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	all := full.Entries[0].Downstream
	if len(all) != 3 {
		t.Fatalf("downstream = %+v, want the fact, the plan and the done", all)
	}
	var paged []string
	for offset := range 3 {
		result, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{revGap}, DownDepth: 1, DownstreamPage: types.LinkPage{Offset: offset, Limit: 1}})
		if err != nil {
			t.Fatal(err)
		}
		shown := result.Entries[0]
		if len(shown.Downstream) != 1 || shown.DownstreamTotal != 3 || len(shown.DownstreamTruncated) != 0 {
			t.Fatalf("page %d = %+v, total %d, truncated %+v", offset, shown.Downstream, shown.DownstreamTotal, shown.DownstreamTruncated)
		}
		paged = append(paged, shown.Downstream[0].TargetID)
	}
	for i, item := range all {
		if paged[i] != item.TargetID {
			t.Errorf("pages = %v, want the unpaged order %+v", paged, all)
			break
		}
	}
}

func TestReadsRejectRequestsAboveTheirBounds(t *testing.T) {
	app, _ := revisionApp(t)
	tooMany := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "alpha"
		}
		return out
	}
	reads := map[string]func() error{
		"show ids": func() error {
			_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: tooMany(sdd.MaxShowIDs + 1)})
			return err
		},
		"show depth": func() error {
			_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{"x"}, UpDepth: sdd.MaxShowDepth + 1})
			return err
		},
		"show link page limit": func() error {
			_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{"x"}, DownstreamPage: types.LinkPage{Limit: sdd.MaxShowLinkPage + 1}})
			return err
		},
		"show negative link page": func() error {
			_, err := app.Show(t.Context(), reader, "base", sdd.ShowRequest{IDs: []string{"x"}, UpstreamPage: types.LinkPage{Offset: -1}})
			return err
		},
		"list limit": func() error {
			_, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Limit: sdd.MaxListLimit + 1})
			return err
		},
		"list ids": func() error {
			_, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Filter: sdd.EntryFilter{IDs: tooMany(sdd.MaxFilterIDs + 1)}})
			return err
		},
		"search limit": func() error {
			_, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Terms: []string{"alpha"}, Limit: sdd.MaxSearchLimit + 1})
			return err
		},
		"search terms": func() error {
			_, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Terms: tooMany(sdd.MaxSearchTerms + 1)})
			return err
		},
		"search term bytes": func() error {
			_, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Terms: []string{strings.Repeat("a", sdd.MaxSearchTermBytes+1)}})
			return err
		},
	}
	for name, read := range reads {
		var appErr *sdd.ApplicationError
		if err := read(); !errors.As(err, &appErr) || appErr.Code != sdd.ErrorInvalidArgument {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestSearchAndListEntriesShareTheirFilter(t *testing.T) {
	app, _ := revisionApp(t)
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	for name, tc := range map[string]struct {
		filter sdd.EntryFilter
		want   []string
	}{
		"ids":          {sdd.EntryFilter{IDs: []string{revFact, revDone}}, []string{revFact, revDone}},
		"kinds":        {sdd.EntryFilter{Kinds: []types.Kind{types.KindGap, types.KindPlan}}, []string{revGap, revPlan}},
		"layers":       {sdd.EntryFilter{Layers: []types.Layer{types.LayerConceptual}}, []string{revFact}},
		"participants": {sdd.EntryFilter{Participants: []string{"Bea"}}, nil},
		"created":      {sdd.EntryFilter{Types: []types.EntryType{types.TypeSignal}, CreatedBefore: day(2)}, []string{revGap}},
	} {
		listed, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Filter: tc.filter})
		if err != nil {
			t.Fatal(err)
		}
		found, err := app.Search(t.Context(), reader, "base", sdd.SearchRequest{Filter: tc.filter, SyncMode: sdd.SearchSyncNone, Terms: []string{"."}, Limit: sdd.MaxSearchLimit})
		if err != nil {
			t.Fatal(err)
		}
		var listedIDs []string
		for _, e := range listed.Entries {
			listedIDs = append(listedIDs, e.ID)
		}
		foundIDs := slices.Clone(found.EntryIDs)
		slices.Sort(listedIDs)
		slices.Sort(foundIDs)
		if !slices.Equal(listedIDs, tc.want) || !slices.Equal(foundIDs, tc.want) {
			t.Errorf("%s: listed %v, found %v, want %v", name, listedIDs, foundIDs, tc.want)
		}
	}
}

func TestChangesRefusesDiffsAboveTheirBound(t *testing.T) {
	app, _ := revisionApp(t)
	for _, to := range []string{"big", "wide"} {
		_, err := app.Changes(t.Context(), reader, "base", sdd.ChangesRequest{From: "r2", To: to})
		var appErr *sdd.ApplicationError
		if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorTooManyChanges {
			t.Errorf("changes to %s above the bound = %v", to, err)
		}
	}
}

func TestExactRevisionReadsKeepOtherAcquisitionFailures(t *testing.T) {
	app, _ := revisionApp(t)
	_, err := app.ListEntries(t.Context(), reader, "base", sdd.ListEntriesRequest{Branch: "typo", Revision: "r1"})
	var appErr *sdd.ApplicationError
	if err == nil || (errors.As(err, &appErr) && appErr.Code == sdd.ErrorRevisionUnavailable) {
		t.Errorf("unknown branch = %v, want its own failure", err)
	}
}
