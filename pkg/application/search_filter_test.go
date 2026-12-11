package application_test

import (
	"errors"
	"strings"
	"testing"

	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
)

// The seeded graph holds gap signals on the tactical layer (see
// writeCounterEntry). Search takes full filter names; the MCP adapter
// resolves the abbreviations agents pass.

func searchFiltered(t *testing.T, app *sdd.Application, req sdd.SearchRequest) (sdd.SearchResult, error) {
	t.Helper()
	return app.Search(t.Context(), sdd.RequestIdentity{Subject: "christopher"}, counterProject, req)
}

func TestSearchFilterByTypeLayerAndKind(t *testing.T) {
	graphDir, cacheRoot := seedCounterGraph(t)
	app := newCounterApp(t, graphDir, cacheRoot, &countingEmbeddings{})

	cases := []struct {
		name string
		req  sdd.SearchRequest
	}{
		{"type + kind", sdd.SearchRequest{Filter: sdd.EntryFilter{Types: []types.EntryType{types.TypeSignal}, Kinds: []types.Kind{types.KindGap}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha", Limit: 8, MaxCitations: 1}},
		{"layer", sdd.SearchRequest{Filter: sdd.EntryFilter{Layers: []types.Layer{types.LayerTactical}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha", Limit: 8, MaxCitations: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := searchFiltered(t, app, tc.req)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if !strings.Contains(searchText(res), "s-tac-aaa") {
				t.Fatalf("filtered search returned no matching signal: %q", searchText(res))
			}
		})
	}
}

func TestSearchFilterTextModeFiltersByType(t *testing.T) {
	graphDir, cacheRoot := seedCounterGraph(t)
	app := newCounterApp(t, graphDir, cacheRoot, &countingEmbeddings{})

	// Terms-mode (no phrase) runs through the same normalized GraphFilter.
	res, err := searchFiltered(t, app, sdd.SearchRequest{Filter: sdd.EntryFilter{Types: []types.EntryType{types.TypeSignal}}, SyncMode: sdd.SearchSyncAll, Terms: []string{"alpha"}, Limit: 8})
	if err != nil {
		t.Fatalf("text Search: %v", err)
	}
	if !strings.Contains(searchText(res), "s-tac-aaa") {
		t.Fatalf("text-mode type filter returned no matching signal: %q", searchText(res))
	}
	if strings.Contains(searchText(res), "s-tac-bbb") {
		t.Errorf("text-mode search leaked the non-matching beta entry: %q", searchText(res))
	}
}

func TestHybridSearchHonorsMaxCitations(t *testing.T) {
	graphDir, cacheRoot := seedCounterGraph(t)
	app := newCounterApp(t, graphDir, cacheRoot, &countingEmbeddings{})

	// Term and phrase match the same entry, so its citations come from both
	// modes.
	res, err := searchFiltered(t, app, sdd.SearchRequest{SyncMode: sdd.SearchSyncAll, Terms: []string{"alpha"}, Phrase: "alpha", Limit: 1, MaxCitations: 1})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(res.Hits))
	}
	if got := len(res.Hits[0].Citations); got != 1 {
		t.Errorf("citations = %d, want 1: %+v", got, res.Hits[0].Citations)
	}
}

func TestSearchFilterUnknownValuesFailLoud(t *testing.T) {
	graphDir, cacheRoot := seedCounterGraph(t)
	app := newCounterApp(t, graphDir, cacheRoot, &countingEmbeddings{})

	cases := []struct {
		name string
		req  sdd.SearchRequest
	}{
		{"unknown type", sdd.SearchRequest{Filter: sdd.EntryFilter{Types: []types.EntryType{"x"}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha"}},
		{"abbreviated type", sdd.SearchRequest{Filter: sdd.EntryFilter{Types: []types.EntryType{"s"}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha"}},
		{"abbreviated layer", sdd.SearchRequest{Filter: sdd.EntryFilter{Layers: []types.Layer{"tac"}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha"}},
		{"unknown kind", sdd.SearchRequest{Filter: sdd.EntryFilter{Kinds: []types.Kind{"gaps"}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha"}},
		{"unknown layer", sdd.SearchRequest{Filter: sdd.EntryFilter{Layers: []types.Layer{"zzz"}}, SyncMode: sdd.SearchSyncAll, Phrase: "alpha"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := searchFiltered(t, app, tc.req)
			if err == nil {
				t.Fatal("expected a loud error for an unrecognized filter value, got nil (would silently match nothing)")
			}
			var appErr *sdd.ApplicationError
			if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorInvalidArgument {
				t.Fatalf("error = %v, want ApplicationError{Code: invalid_argument}", err)
			}
		})
	}
}
