package application_test

import (
	"context"
	"maps"
	"testing"

	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

type countingAttachmentStore struct {
	staticGraphStore
	reads map[string]int
}

func (s *countingAttachmentStore) ReadAttachmentPage(ctx context.Context, id, name string, offset int64, limit int) (sdd.AttachmentPage, error) {
	s.reads[id]++
	return s.staticGraphStore.ReadAttachmentPage(ctx, id, name, offset, limit)
}

// candidateIndex serves hits as a nearest-first index does: at most the
// asked number, from the top.
type candidateIndex struct {
	sdd.SearchIndexStore
	hits []sdd.ScoredChunkHit
}

func (s *candidateIndex) Nearest(_ context.Context, _ []sdd.IndexNamespace, _ []float32, limit int) ([]sdd.ScoredChunkHit, error) {
	return s.hits[:min(limit, len(s.hits))], nil
}

func TestNoSyncHashesOnlyReturnedEligibleEntries(t *testing.T) {
	const selected = "20260101-100000-s-tac-aaa"
	var entries []sdd.EntryDocument
	for _, item := range []struct{ suffix, kind string }{{"aaa", "gap"}, {"bbb", "fact"}, {"ccc", "gap"}} {
		entries = append(entries, sdd.EntryDocument{
			LogicalPath: "2026/01/01-100000-s-tac-" + item.suffix + ".md",
			Frontmatter: map[string]any{"type": "signal", "kind": item.kind, "layer": "tactical", "summary": "Alpha " + item.suffix},
			Body:        "Alpha body.", Attachments: []string{"note.md"},
		})
	}
	snapshot, err := sdd.BuildSnapshot(t.Context(), sdd.SnapshotData{Project: "base", Revision: "r1", Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	graph := &countingAttachmentStore{staticGraphStore: staticGraphStore{snapshot: snapshot, attachment: "Alpha attachment."}, reads: map[string]int{}}
	memory := localadapter.NewMemorySearchIndexStore()
	index := &candidateIndex{SearchIndexStore: memory}
	embeddings := &countingEmbeddings{}
	runtime, err := sdd.NewProjectRuntime(sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: "base"}, Graph: graph, Embedder: embeddings, SearchIndex: index, ExcludeEmbeddedFromIndex: true,
		LLM: pkgllm.RunnerFunc(func(context.Context, pkgllm.Request) (pkgllm.Result, error) { return pkgllm.Result{}, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.ReconcileSearchIndex(t.Context(), sdd.ReconcileSearchIndexCmd{}); err != nil {
		t.Fatal(err)
	}
	namespace := sdd.IndexNamespace{Project: "base", Fingerprint: embeddings.Fingerprint(), Metric: "cosine"}
	hits, err := memory.Nearest(t.Context(), []sdd.IndexNamespace{namespace}, keywordVec("alpha"), 100)
	if err != nil {
		t.Fatal(err)
	}
	var current, filtered sdd.ScoredChunkHit
	for _, hit := range hits {
		if hit.EntryID == selected {
			current = hit
		}
		if hit.EntryID == "20260101-100000-s-tac-bbb" {
			filtered = hit
		}
	}
	if current.EntryHash == "" || filtered.EntryHash == "" {
		t.Fatal("fixture lacks versioned hits")
	}
	stale := current
	stale.EntryHash = "another-branch-version"
	absent := current
	absent.EntryID = "20260101-100000-s-tac-absent"
	// More filtered-out chunks rank first than the first index request asks for.
	var crowded []sdd.ScoredChunkHit
	for range 500 {
		crowded = append(crowded, filtered)
	}
	crowded = append(crowded, current)
	app, err := sdd.NewApplication(sdd.ApplicationOptions{Access: &multiAccessResolver{base: runtime}, Sessions: noSessionStore{}, StagedBlobs: noBlobStore{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                   string
		hits                   []sdd.ScoredChunkHit
		wantReads, wantResults int
	}{
		{"current and duplicate candidates", []sdd.ScoredChunkHit{current, current, stale, filtered, absent}, 1, 1},
		{"other version only", []sdd.ScoredChunkHit{stale, filtered, absent}, 1, 0},
		{"no eligible hits", []sdd.ScoredChunkHit{filtered, absent}, 0, 0},
		{"empty index", nil, 0, 0},
		{"eligible hit below the first cut", crowded, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index.hits = tc.hits
			graph.reads = map[string]int{}
			embeddings.reset()
			result, err := app.Search(t.Context(), sdd.RequestIdentity{Subject: "reader"}, "base", sdd.SearchRequest{Filter: sdd.EntryFilter{Kinds: []types.Kind{"gap"}}, SyncMode: sdd.SearchSyncNone, Phrase: "alpha"})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.EntryIDs) != tc.wantResults {
				t.Fatalf("results = %v", result.EntryIDs)
			}
			if graph.reads[selected] != tc.wantReads {
				t.Fatalf("candidate reads = %v", graph.reads)
			}
			for id, count := range graph.reads {
				if id != selected && count != 0 {
					t.Fatalf("read unrelated attachment: %s (%d)", id, count)
				}
			}
			if embeddings.docEmbeds != 0 {
				t.Fatal("no-sync embedded documents")
			}
		})
	}
}

const closedEntry, openEntry = "20260101-100000-s-tac-cls", "20260101-100001-s-tac-opn"

// closedOpenSearch is an application over a closed gap, an open gap and the
// done closing the first, with an index that serves the hits a test sets and
// one real hit per gap to build them from.
func closedOpenSearch(t *testing.T) (*sdd.Application, *candidateIndex, sdd.ScoredChunkHit, sdd.ScoredChunkHit) {
	t.Helper()
	doc := func(path, kind string, extra map[string]any) sdd.EntryDocument {
		frontmatter := map[string]any{"type": "signal", "kind": kind, "layer": "tactical", "summary": "Alpha " + kind}
		maps.Copy(frontmatter, extra)
		return sdd.EntryDocument{LogicalPath: path, Frontmatter: frontmatter, Body: "Alpha body."}
	}
	snapshot, err := sdd.BuildSnapshot(t.Context(), sdd.SnapshotData{Project: "base", Revision: "r1", Entries: []sdd.EntryDocument{
		doc("2026/01/01-100000-s-tac-cls.md", "gap", nil),
		doc("2026/01/01-100001-s-tac-opn.md", "gap", nil),
		doc("2026/01/01-100002-s-tac-don.md", "done", map[string]any{"closes": []any{closedEntry}}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	memory := localadapter.NewMemorySearchIndexStore()
	index := &candidateIndex{SearchIndexStore: memory}
	embeddings := &countingEmbeddings{}
	runtime, err := sdd.NewProjectRuntime(sdd.ProjectRuntimeOptions{
		Project: sdd.ProjectRef{ID: "base"}, Graph: staticGraphStore{snapshot: snapshot}, Embedder: embeddings, SearchIndex: index, ExcludeEmbeddedFromIndex: true,
		LLM: pkgllm.RunnerFunc(func(context.Context, pkgllm.Request) (pkgllm.Result, error) { return pkgllm.Result{}, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.ReconcileSearchIndex(t.Context(), sdd.ReconcileSearchIndexCmd{}); err != nil {
		t.Fatal(err)
	}
	namespace := sdd.IndexNamespace{Project: "base", Fingerprint: embeddings.Fingerprint(), Metric: "cosine"}
	hits, err := memory.Nearest(t.Context(), []sdd.IndexNamespace{namespace}, keywordVec("alpha"), 100)
	if err != nil {
		t.Fatal(err)
	}
	var closedHit, openHit sdd.ScoredChunkHit
	for _, hit := range hits {
		switch hit.EntryID {
		case closedEntry:
			closedHit = hit
		case openEntry:
			openHit = hit
		}
	}
	if closedHit.EntryID == "" || openHit.EntryID == "" {
		t.Fatal("fixture lacks hits for both entries")
	}
	app, err := sdd.NewApplication(sdd.ApplicationOptions{Access: &multiAccessResolver{base: runtime}, Sessions: noSessionStore{}, StagedBlobs: noBlobStore{}})
	if err != nil {
		t.Fatal(err)
	}
	return app, index, closedHit, openHit
}

// More chunks of closed entries rank first than the first index request asks
// for; a status filter must still find the open entry below them.
func TestVectorSearchStatusFilterFindsEntryBelowTheFirstCut(t *testing.T) {
	app, index, closedHit, openHit := closedOpenSearch(t)
	for range 500 {
		index.hits = append(index.hits, closedHit)
	}
	index.hits = append(index.hits, openHit)

	result, err := app.Search(t.Context(), sdd.RequestIdentity{Subject: "reader"}, "base", sdd.SearchRequest{Filter: sdd.EntryFilter{Statuses: []types.StatusKind{types.StatusOpen}}, SyncMode: sdd.SearchSyncNone, Phrase: "alpha", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EntryIDs) != 1 || result.EntryIDs[0] != openEntry {
		t.Fatalf("results = %v", result.EntryIDs)
	}
}

// With negative similarities a status penalty raises a score, so an unseen
// closed entry just below the first cut can still outrank the open entry seen
// above it.
func TestVectorSearchKeepsAskingBelowNegativeScores(t *testing.T) {
	app, index, closedHit, openHit := closedOpenSearch(t)
	openHit.Score = -0.20
	index.hits = append(index.hits, openHit)
	openHit.Score = -0.30
	for range sdd.MaxSearchLimit {
		index.hits = append(index.hits, openHit)
	}
	closedHit.Score = -0.31 // halved for a closed entry: -0.155
	index.hits = append(index.hits, closedHit)

	result, err := app.Search(t.Context(), sdd.RequestIdentity{Subject: "reader"}, "base", sdd.SearchRequest{SyncMode: sdd.SearchSyncNone, Phrase: "alpha", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EntryIDs) != 1 || result.EntryIDs[0] != closedEntry {
		t.Fatalf("results = %v", result.EntryIDs)
	}
}
