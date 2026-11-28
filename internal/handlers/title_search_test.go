package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/chunking"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/index"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

const (
	describedEntry = "20260201-100000-s-tac-sel"
	untitledNear   = "20260201-100009-s-tac-unt"
	describedBody  = "The index segments are mapped once per process."
)

// nearestIDs ranks the search index's hits: the described entry itself first,
// then an untitled entry, then six titled neighbours.
var nearestIDs = []string{
	describedEntry, untitledNear,
	"20260201-100001-s-tac-nb1", "20260201-100002-s-tac-nb2", "20260201-100003-s-tac-nb3",
	"20260201-100004-s-tac-nb4", "20260201-100005-s-tac-nb5", "20260201-100006-s-tac-nb6",
}

var nearestTitles = []string{"Neighbour title 1", "Neighbour title 2", "Neighbour title 3", "Neighbour title 4", "Neighbour title 5"}

// rankedIndex is an in-memory index whose one chunk per entry lies the
// further from the query vector the later the entry stands in nearestIDs.
func rankedIndex(t *testing.T) *index.Index {
	t.Helper()
	idx := index.OpenInMemory()
	for i, id := range nearestIDs {
		row := index.Row{
			EntryID: id, ChunkID: index.SummaryChunkID(id), Text: id, Body: id, IsSummary: true,
			ModelFingerprint: "fake/v1/4", Embedding: []float32{1, 0.1 * float32(i), 0, 0},
		}
		if err := idx.UpsertEntry(context.Background(), id, nil, []index.Row{row}); err != nil {
			t.Fatal(err)
		}
	}
	return idx
}

// titleSearch hands out its embedder and index, none when it holds none.
type titleSearch struct {
	embedder embed.Embedder
	index    *index.Index
	opened   int
}

func (o *titleSearch) OpenTitleSearch(context.Context) (embed.Embedder, *index.Index, error) {
	o.opened++
	return o.embedder, o.index, nil
}

func searchWith(embedder *queryEmbedder, idx *index.Index) *titleSearch {
	return &titleSearch{embedder: embedder.embedder(), index: idx}
}

// queryEmbedder records the texts it embeds, or fails with err.
type queryEmbedder struct {
	mu    sync.Mutex
	texts []string
	err   error
}

func (e *queryEmbedder) embedder() embed.Embedder {
	return embed.EmbedderFunc{Space: "fake/v1/4", Run: func(_ context.Context, req embed.Request) (embed.Result, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.err != nil {
			return embed.Result{}, e.err
		}
		e.texts = append(e.texts, req.Texts...)
		vectors := make([][]float32, len(req.Texts))
		for i := range vectors {
			vectors[i] = []float32{1, 0, 0, 0}
		}
		return embed.Result{Vectors: vectors}, nil
	}}
}

// promptRunner answers its titles in call order, the last one repeated, and
// records every request.
type promptRunner struct {
	mu       sync.Mutex
	titles   []string
	requests []llm.Request
}

func (r *promptRunner) Run(_ context.Context, request llm.Request) (llm.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
	answer := map[string]string{"title": r.titles[min(len(r.requests), len(r.titles))-1]}
	if request.Purpose == llm.PurposeSummarize {
		answer["summary"] = "A fresh summary."
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return llm.Result{}, err
	}
	return llm.Result{Text: string(data)}, nil
}

// listedTitles reads the similar-titles list out of a prompt, nil when the
// prompt has no such section.
func listedTitles(prompt string) []string {
	_, section, ok := strings.Cut(prompt, "## Titles of the most similar entries")
	if !ok {
		return nil
	}
	var titles []string
	for _, line := range strings.Split(section, "\n") {
		if title, ok := strings.CutPrefix(line, "- "); ok {
			titles = append(titles, title)
		}
	}
	return titles
}

func neighbourEntries() []*model.Entry {
	var entries []*model.Entry
	for i, id := range nearestIDs[2:] {
		entries = append(entries, &model.Entry{
			ID: id, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
			Title: fmt.Sprintf("Neighbour title %d", i+1), Summary: "A neighbour.", Content: "A neighbour.",
		})
	}
	return append(entries, &model.Entry{
		ID: untitledNear, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
		Summary: "No title yet.", Content: "No title yet.",
	})
}

// writeTitleGraph writes the neighbours and the described entry, which holds
// a summary but no title, as an entry from before titles does.
func writeTitleGraph(t *testing.T, graphDir string) {
	t.Helper()
	for _, e := range neighbourEntries() {
		writeEntryFile(t, graphDir, e.ID, model.FormatFrontmatter(e)+"\n"+e.Content+"\n")
	}
	writeEntryFile(t, graphDir, describedEntry, "---\ntype: signal\nlayer: tactical\nkind: gap\nsummary: Segments map once.\n---\n\n"+describedBody+"\n")
}

// summarizeDescribed regenerates the described entry and returns the graph
// directory it lives in.
func summarizeDescribed(t *testing.T, runner llm.Runner, search *titleSearch) (string, error) {
	t.Helper()
	graphDir := t.TempDir()
	writeTitleGraph(t, graphDir)
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, TitleSearch: search,
	})
	return graphDir, h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{describedEntry}})
}

func TestSummarize_ShowsTheTitlesOfTheFiveNearestTitledEntries(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{}
	search := searchWith(embedder, rankedIndex(t))
	if _, err := summarizeDescribed(t, runner, search); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if !slices.Equal(embedder.texts, []string{describedBody}) {
		t.Errorf("the search should embed the entry's body, got %q", embedder.texts)
	}
	if len(runner.requests) != 1 {
		t.Fatalf("a title repeating no other should cost one call, got %d", len(runner.requests))
	}
	if got := listedTitles(runner.requests[0].UserPrompt); !slices.Equal(got, nearestTitles) {
		t.Errorf("the prompt should list the five nearest titled entries other than the entry, got %q", got)
	}
	if search.opened != 1 {
		t.Errorf("the search should be opened once per run, opened %d", search.opened)
	}
}

func TestSummarize_RerunsARepeatedTitleOnce(t *testing.T) {
	runner := &promptRunner{titles: []string{"neighbour title 3", "Distinct fixture title"}}
	graphDir, err := summarizeDescribed(t, runner, searchWith(&queryEmbedder{}, rankedIndex(t)))
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(runner.requests) != 2 || runner.requests[1].Purpose != llm.PurposeTitle {
		t.Fatalf("a repeated title should be re-run once by the title-only call, got %d calls", len(runner.requests))
	}
	want := []string{"Neighbour title 3", "Neighbour title 1", "Neighbour title 2", "Neighbour title 4", "Neighbour title 5"}
	if got := listedTitles(runner.requests[1].UserPrompt); !slices.Equal(got, want) {
		t.Errorf("the re-run should list the repeated title first, got %q", got)
	}
	text := readEntryFile(t, graphDir, describedEntry)
	if !strings.Contains(text, "title: Distinct fixture title") || !strings.Contains(text, "summary: A fresh summary.") {
		t.Errorf("the re-run's title should be stored beside the paired call's summary:\n%s", text)
	}
}

func TestTitleCalls_WithoutEmbedderOrIndex_ShowNoSimilarTitles(t *testing.T) {
	cases := []struct {
		name     string
		embedder *queryEmbedder
		search   *titleSearch
	}{
		{name: "no embedder", search: &titleSearch{index: rankedIndex(t)}},
		{name: "no index", embedder: &queryEmbedder{}, search: &titleSearch{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.embedder != nil {
				tc.search.embedder = tc.embedder.embedder()
			}
			runner := &promptRunner{titles: []string{"Fresh fixture title"}}
			if _, err := summarizeDescribed(t, runner, tc.search); err != nil {
				t.Fatalf("Summarize: %v", err)
			}
			if len(runner.requests) != 1 || strings.Contains(runner.requests[0].Combined(), "most similar entries") {
				t.Errorf("the title call should run without a similar-titles section")
			}
			if tc.search.opened != 1 {
				t.Errorf("the search should be opened once per run, opened %d", tc.search.opened)
			}
			if tc.embedder != nil && len(tc.embedder.texts) != 0 {
				t.Errorf("nothing should be embedded without an index, got %q", tc.embedder.texts)
			}
		})
	}
}

func TestSummarize_FailsWhenTheSimilarSearchFails(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{err: errors.New("embedding provider down")}
	_, err := summarizeDescribed(t, runner, searchWith(embedder, rankedIndex(t)))
	if err == nil || !strings.Contains(err.Error(), "embedding provider down") {
		t.Fatalf("a failed search should fail the summary, got %v", err)
	}
	if len(runner.requests) != 0 {
		t.Errorf("no title call should run without its similar titles, got %d", len(runner.requests))
	}
}

func TestSummarize_OpensNoIndexWithNothingToDescribe(t *testing.T) {
	graphDir := t.TempDir()
	writeTitledEntry(t, graphDir)
	search := searchWith(&queryEmbedder{}, rankedIndex(t))
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: &promptRunner{titles: []string{"Fresh fixture title"}}, TitleSearch: search,
	})
	if err := h.Summarize(context.Background(), &command.SummarizeCmd{}); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if search.opened != 0 {
		t.Errorf("a run with nothing to describe should not open the search, opened %d", search.opened)
	}
}

func TestSummarize_LeavesTheLinkedEntriesOutOfTheSimilarTitles(t *testing.T) {
	graphDir := t.TempDir()
	writeTitleGraph(t, graphDir)
	linked := &model.Entry{
		ID: describedEntry, Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap,
		Summary: "Segments map once.", Content: describedBody,
		Refs: []model.Ref{{ID: nearestIDs[2], Kind: model.RefKindRelated, Desc: "the first neighbour"}},
	}
	writeEntryFile(t, graphDir, describedEntry, model.FormatFrontmatter(linked)+"\n"+linked.Content+"\n")
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, TitleSearch: searchWith(&queryEmbedder{}, rankedIndex(t)),
	})
	if err := h.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{describedEntry}}); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	want := []string{"Neighbour title 2", "Neighbour title 3", "Neighbour title 4", "Neighbour title 5", "Neighbour title 6"}
	if got := listedTitles(runner.requests[0].UserPrompt); !slices.Equal(got, want) {
		t.Errorf("a ref'd entry should be listed as linked only, not among the similar titles, got %q", got)
	}
	if !strings.Contains(runner.requests[0].UserPrompt, "Title: Neighbour title 1") {
		t.Errorf("the ref'd entry should still be listed as linked:\n%s", runner.requests[0].UserPrompt)
	}
}

// capturedBeside is what newEntryBesideNeighbours left: the graph directory,
// the entry's ID, empty when none is written, and the command's stderr.
type capturedBeside struct {
	graphDir, id, stderr string
}

// newEntryBesideNeighbours captures an entry titled heading against the ranked
// index.
func newEntryBesideNeighbours(t *testing.T, search *titleSearch, runner llm.Runner, heading string) (capturedBeside, error) {
	t.Helper()
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	h := handlers.New(handlers.Options{
		GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{graph: model.NewGraph(neighbourEntries())},
		Committer: &recordingCommitter{}, LLMRunner: runner, Stderr: stderr,
		TitleSearch: search,
	})
	var id string
	err := h.NewEntry(context.Background(), &command.NewEntryCmd{
		Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindGap, Description: "# " + heading + "\n\n" + describedBody,
		SkipPreflight: true, OnNewEntry: func(newID, _ string) { id = newID },
	})
	return capturedBeside{graphDir: tmp, id: id, stderr: stderr.String()}, err
}

// A title heading repeating another entry's title is refused beside the
// titles of the five entries nearest the body, or the search's error when it
// fails; without an embedder the refusal names the clash alone.
func TestNewEntry_RefusesARepeatedTitleBesideTheNearestTitles(t *testing.T) {
	clash := fmt.Sprintf("error: %s: %s is titled %q\n", model.ErrRepeatedTitle, nearestIDs[4], "Neighbour title 3")
	cases := []struct {
		name           string
		search         func() *titleSearch
		want, unwanted []string
	}{
		{
			name:     "search",
			search:   func() *titleSearch { return searchWith(&queryEmbedder{}, rankedIndex(t)) },
			want:     []string{clash + "titles of the entries nearest the draft:\n- Neighbour title 1\n- Neighbour title 2\n- Neighbour title 3\n- Neighbour title 4\n- Neighbour title 5\n"},
			unwanted: []string{"nearest titles unavailable"},
		},
		{
			name: "failed search",
			search: func() *titleSearch {
				return searchWith(&queryEmbedder{err: errors.New("embedding provider down")}, rankedIndex(t))
			},
			want:     []string{clash + "nearest titles unavailable: ", "embedding provider down\n"},
			unwanted: []string{"- Neighbour title"},
		},
		{
			name:     "no embedder",
			search:   func() *titleSearch { return &titleSearch{index: rankedIndex(t)} },
			want:     []string{clash},
			unwanted: []string{"- Neighbour title", "nearest titles unavailable"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &promptRunner{titles: []string{"Fresh fixture title"}}
			captured, err := newEntryBesideNeighbours(t, tc.search(), runner, "neighbour title 3")
			if err == nil || captured.id != "" {
				t.Fatalf("the repeated title should be refused without a write, got %v, %q", err, captured.id)
			}
			for _, want := range tc.want {
				if !strings.Contains(captured.stderr, want) {
					t.Errorf("the refusal should name the clash with the nearest titles or the search's error, missing %q:\n%s", want, captured.stderr)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(captured.stderr, unwanted) {
					t.Errorf("the refusal should not show %q:\n%s", unwanted, captured.stderr)
				}
			}
			if len(runner.requests) != 0 {
				t.Errorf("a refused entry should cost no model call, got %d", len(runner.requests))
			}
		})
	}
}

func readWrittenEntry(t *testing.T, graphDir, id string) *model.Entry {
	t.Helper()
	entry, err := model.ParseEntry(id+".md", readEntryFile(t, graphDir, id))
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

// A new entry is titled by its heading, so it writes no title to keep apart
// from its neighbours': nothing is searched, and a broken embedder costs
// nothing.
func TestNewEntry_SearchesNoSimilarTitles(t *testing.T) {
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	embedder := &queryEmbedder{err: errors.New("embedding provider down")}
	search := searchWith(embedder, rankedIndex(t))
	captured, err := newEntryBesideNeighbours(t, search, runner, "Segment mapping per process")
	if err != nil {
		t.Fatalf("NewEntry: %v", err)
	}
	graphDir, id := captured.graphDir, captured.id
	if search.opened != 0 || len(embedder.texts) != 0 {
		t.Errorf("no similar-title search should run, opened %d, embedded %q", search.opened, embedder.texts)
	}
	if len(runner.requests) != 1 || strings.Contains(runner.requests[0].Combined(), "most similar entries") {
		t.Fatalf("one summary call without similar titles should run, got %d", len(runner.requests))
	}
	entry := readWrittenEntry(t, graphDir, id)
	if entry.Title != "Segment mapping per process" || entry.Summary != "A fresh summary." {
		t.Errorf("the entry should carry its heading's title and the generated summary, got title %q summary %q", entry.Title, entry.Summary)
	}
}

// A run summarizing only entries that hold a title opens no search.
func TestSummarize_SearchesNothingForATitledEntry(t *testing.T) {
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, titledEntry, "---\ntype: signal\nlayer: process\nkind: gap\ntitle: Kept fixture title\n---\n\nNeeds a summary.\n")
	embedder := &queryEmbedder{}
	search := searchWith(embedder, rankedIndex(t))
	runner := &promptRunner{titles: []string{"Fresh fixture title"}}
	h := handlers.New(handlers.Options{GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{}, LLMRunner: runner, TitleSearch: search})
	if err := h.Summarize(context.Background(), &command.SummarizeCmd{}); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if search.opened != 0 || len(embedder.texts) != 0 || len(runner.requests) != 1 {
		t.Errorf("a summary-only fill should search nothing, opened %d, embedded %q, %d calls", search.opened, embedder.texts, len(runner.requests))
	}
}

// One worker's embedding call waits until another worker has written its
// entry; the write needs the graph's write lock, so the embedding call must
// not hold the graph lock.
func TestSummarize_EmbedsOutsideTheGraphLock(t *testing.T) {
	const (
		slowID, slowBody = "20260301-100000-s-tac-slw", "The slow entry waits on its embedding."
		fastID, fastBody = "20260301-100001-s-tac-fst", "The fast entry is written meanwhile."
	)
	graphDir := t.TempDir()
	writeEntryFile(t, graphDir, slowID, "---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\n"+slowBody+"\n")
	writeEntryFile(t, graphDir, fastID, "---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\n"+fastBody+"\n")

	slowEmbedding, fastWritten := make(chan struct{}), make(chan struct{})
	var closeSlowEmbedding sync.Once
	var slowEmbeds atomic.Int32
	embedder := embed.EmbedderFunc{Space: "fake/v1/4", Run: func(ctx context.Context, req embed.Request) (embed.Result, error) {
		if req.Texts[0] == slowBody {
			slowEmbeds.Add(1)
			closeSlowEmbedding.Do(func() { close(slowEmbedding) })
			select {
			case <-fastWritten:
			case <-time.After(2 * time.Second):
				return embed.Result{}, errors.New("the other worker's write waited on this embedding call")
			}
		}
		return embed.Result{Vectors: [][]float32{{1, 0, 0, 0}}}, nil
	}}
	runner := llm.RunnerFunc(func(ctx context.Context, request llm.Request) (llm.Result, error) {
		title := "Slow fixture title"
		if strings.Contains(request.UserPrompt, fastBody) {
			title = "Fast fixture title"
			<-slowEmbedding
		}
		data, err := json.Marshal(map[string]string{"title": title, "summary": "A summary."})
		return llm.Result{Text: string(data)}, err
	})
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, TitleSearch: &titleSearch{embedder: embedder, index: rankedIndex(t)},
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{
		Concurrency: 2,
		OnSummarized: func(id, _ string) {
			if id == fastID {
				close(fastWritten)
			}
		},
	})
	if err != nil {
		t.Fatalf("a worker's write should not wait on another worker's embedding call: %v", err)
	}
	if n := slowEmbeds.Load(); n != 1 {
		t.Errorf("the body should be embedded once, ahead of the search, got %d", n)
	}
}

// savedIndex writes the titled neighbours to an index on disk, each version
// recorded at its graph state so its hits stay fresh, and opens it as the CLI
// does.
func savedIndex(t *testing.T, graphDir string) *index.Index {
	t.Helper()
	ctx := context.Background()
	graph, err := (&graphReader{}).CurrentGraph(graphDir)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = index.WriteStore(ctx, dir, func(idx *index.Index) error {
		manifest, err := index.LoadManifest(dir)
		if err != nil {
			return err
		}
		for i, id := range nearestIDs[2:] {
			hash, err := chunking.EntryStateHash(ctx, graph.ByID[id], chunking.DiskAttachmentReader{GraphDir: graphDir})
			if err != nil {
				return err
			}
			row := index.Row{
				EntryID: id, EntryHash: hash, ChunkID: index.SummaryChunkID(id), Text: id, Body: id, IsSummary: true,
				ModelFingerprint: "fake/v1/4", Embedding: []float32{1, 0.1 * float32(i+2), 0, 0},
			}
			if err := idx.UpsertEntry(ctx, id, nil, []index.Row{row}); err != nil {
				return err
			}
			manifest.AddVersion(id, index.EntryVersion{Hash: hash, Fingerprint: "fake/v1/4", ChunkIDs: []string{row.ChunkID}})
		}
		return manifest.Save(dir)
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := index.OpenBuilt(dir)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// Every worker of a default parallel fill embeds before any searches, so all
// of them query the saved index's read view together.
func TestSummarize_ParallelFillsShareASavedIndex(t *testing.T) {
	graphDir := t.TempDir()
	for _, e := range neighbourEntries() {
		writeEntryFile(t, graphDir, e.ID, model.FormatFrontmatter(e)+"\n"+e.Content+"\n")
	}
	for i := range model.DefaultLLMConcurrency - 1 {
		id := fmt.Sprintf("20260401-10000%d-s-tac-fl%d", i, i)
		writeEntryFile(t, graphDir, id, fmt.Sprintf("---\ntype: signal\nlayer: tactical\nkind: gap\n---\n\nFill %d.\n", i))
	}
	var planned, arrived atomic.Int32
	searching := make(chan struct{})
	embedder := embed.EmbedderFunc{Space: "fake/v1/4", Run: func(_ context.Context, req embed.Request) (embed.Result, error) {
		if arrived.Add(1) == planned.Load() {
			close(searching)
		}
		select {
		case <-searching:
		case <-time.After(2 * time.Second):
			return embed.Result{}, errors.New("the fills should embed together")
		}
		return embed.Result{Vectors: [][]float32{{1, 0, 0, 0}}}, nil
	}}
	runner := &promptRunner{titles: []string{"Fill title 1", "Fill title 2", "Fill title 3", "Fill title 4"}}
	h := handlers.New(handlers.Options{
		GraphDir: graphDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, TitleSearch: &titleSearch{embedder: embedder, index: savedIndex(t, graphDir)},
	})
	err := h.Summarize(context.Background(), &command.SummarizeCmd{OnPlanned: func(n int) { planned.Store(int32(n)) }})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if n := planned.Load(); n != model.DefaultLLMConcurrency {
		t.Fatalf("the run should fill one entry per worker, planned %d", n)
	}
	if len(runner.requests) != model.DefaultLLMConcurrency {
		t.Fatalf("each fill should cost one call, got %d", len(runner.requests))
	}
	for _, request := range runner.requests {
		if got := listedTitles(request.UserPrompt); !slices.Equal(got, nearestTitles) {
			t.Errorf("each fill should list the saved index's five nearest titles, got %q", got)
		}
	}
}
