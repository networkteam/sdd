package application_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	sdd "github.com/networkteam/sdd/pkg/application"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/sdd/pkg/llm/embed"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

const capturedTitle = "Captured entry title heading"

// summaryRequests records the summary and title calls.
type summaryRequests struct {
	mu       sync.Mutex
	requests []pkgllm.Request
}

func (p *summaryRequests) runner() pkgllm.Runner {
	return pkgllm.RunnerFunc(func(_ context.Context, request pkgllm.Request) (pkgllm.Result, error) {
		identity := pkgllm.Identity{Provider: "test", Model: "test"}
		if request.Purpose == pkgllm.PurposePreflight {
			return pkgllm.Result{Text: `{"findings":[]}`, Identity: identity}, nil
		}
		p.mu.Lock()
		p.requests = append(p.requests, request)
		p.mu.Unlock()
		return pkgllm.Result{Text: `{"title": "Generated fixture title", "summary": "A captured entry."}`, Identity: identity}, nil
	})
}

// A capture is titled by its body's heading: publish stores it as the
// frontmatter title, asks the model for the summary alone and searches no
// similar titles, so even a broken embedder costs nothing.
func TestCreateEntryMirrorsTheTitleHeading(t *testing.T) {
	requests := &summaryRequests{}
	f := newWriteFixture(t, writeFixtureOptions{
		Runner: requests.runner(),
		Embedder: embed.EmbedderFunc{Space: "fake/v1/4", Run: func(context.Context, embed.Request) (embed.Result, error) {
			return embed.Result{}, errors.New("embedding provider down")
		}},
		SearchIndex: localadapter.NewMemorySearchIndexStore(),
	})
	draft := f.identifiedDraft(sdd.EntryDraft{Kind: "gap", Layer: "tactical", Confidence: "high", Body: "# " + capturedTitle + "\n\nCaptured entries are titled by their heading."})
	created, err := f.app.CreateEntry(t.Context(), f.identity, "example", f.binding, draft)
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}
	if len(requests.requests) != 1 || requests.requests[0].Purpose != pkgllm.PurposeSummarize || strings.Contains(string(requests.requests[0].ResponseSchema), `"title"`) {
		t.Fatalf("one summary-only call should run, got %+v", requests.requests)
	}
	entry := loadEntryByID(t, f.graphDir, created.EntryID)
	if entry.Title != capturedTitle || entry.Summary != "A captured entry." {
		t.Errorf("the title heading should be stored as the title beside the generated summary, got title %q summary %q", entry.Title, entry.Summary)
	}
}

// A draft whose body breaks the title heading rule is refused before any
// model call, naming the rule.
func TestCreateEntryRefusesABodyWithoutATitleHeading(t *testing.T) {
	requests := &summaryRequests{}
	f := newWriteFixture(t, writeFixtureOptions{Runner: requests.runner()})
	draft := f.identifiedDraft(sdd.EntryDraft{Kind: "gap", Layer: "tactical", Confidence: "high", Body: "A body without a title heading."})
	_, err := f.app.CreateEntry(t.Context(), f.identity, "example", f.binding, draft)
	var validation *sdd.ValidationError
	if !errors.As(err, &validation) || !strings.Contains(err.Error(), model.BodyTitleRule) {
		t.Fatalf("the draft should be refused naming the title heading rule, got %v", err)
	}
	if len(requests.requests) != 0 {
		t.Errorf("no summary call should run for a refused draft, got %d", len(requests.requests))
	}
}

// A failed search for the nearest titles runs the writing guide without them
// and returns the search's error beside its findings.
func TestWritingGuideCheckRunsWithoutTheNearestTitlesWhenTheSearchFails(t *testing.T) {
	var guides []pkgllm.Request
	runner := pkgllm.RunnerFunc(func(_ context.Context, request pkgllm.Request) (pkgllm.Result, error) {
		if request.Purpose != pkgllm.PurposeWritingGuide {
			return pkgllm.Result{}, errors.New("only the writing guide should be called")
		}
		guides = append(guides, request)
		return pkgllm.Result{Text: `{"findings":[]}`, Identity: pkgllm.Identity{Provider: "test", Model: "test"}}, nil
	})
	f := newWriteFixture(t, writeFixtureOptions{
		Runner: runner,
		Embedder: embed.EmbedderFunc{Space: "fake/v1/4", Run: func(context.Context, embed.Request) (embed.Result, error) {
			return embed.Result{}, errors.New("embedding provider down")
		}},
		SearchIndex: localadapter.NewMemorySearchIndexStore(),
	})
	// A titled entry gives the nearest-titles search a candidate, so it reaches
	// the embedder.
	dir := filepath.Join(f.graphDir, "2026", "01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	titled := "---\ntype: signal\nkind: gap\nlayer: tactical\ntitle: An earlier titled gap\n---\n\nAn earlier gap.\n"
	if err := os.WriteFile(filepath.Join(dir, "01-100000-s-tac-ttl.md"), []byte(titled), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := f.app.WritingGuideCheck(t.Context(), f.identity, "example", sdd.EntryDraft{Kind: "gap", Layer: "tactical", Body: "# " + capturedTitle + "\n\nA gap the guide reads."})
	if err != nil {
		t.Fatalf("a failed search should not fail the writing guide: %v", err)
	}
	if result.NearestTitlesErr == nil || !strings.Contains(result.NearestTitlesErr.Error(), "embedding provider down") {
		t.Errorf("the search's error should be returned, got %v", result.NearestTitlesErr)
	}
	if len(guides) != 1 || strings.Contains(guides[0].UserPrompt, "## Titles of the nearest entries") {
		t.Errorf("the writing guide should run once without the nearest titles, got %d calls", len(guides))
	}
}
