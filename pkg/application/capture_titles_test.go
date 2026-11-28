package application_test

import (
	"context"
	"errors"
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
