package proctest_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

// A capture's title is the body's title heading: assemble serves the title
// rule, the published entry carries the heading as its frontmatter title, and
// no model call writes or checks a title.
func TestCapture_TitleHeadingIsTheTitle(t *testing.T) {
	world, session := newCaptureWorld(t, "title-heading")
	before := entryIDsOnDisk(t, world.GraphDir)
	serve := session.Start(t, "capture", nil)
	if !strings.Contains(serve.Instructions, model.TitleRule) {
		t.Errorf("assemble should state the title rule the title heading is written to:\n%s", serve.Instructions)
	}
	instance := serve.Instance
	session.Report(t, instance, captureDraft())
	serve = session.Answer(t, instance, "playback", "confirm", nil, "publish the observation")
	proctest.RequireStep(t, serve, "verifySummary")

	entryID := writtenEntryID(t, world.GraphDir, before)
	entry := proctest.LoadEntry(t, world.GraphDir, entryID)
	shown, err := world.App.Show(t.Context(), world.Identity, "proctest", sdd.ShowRequest{IDs: []string{entryID}})
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	text := presenters.ShowText(shown.Entries)
	if strings.Contains(text, "title: "+captureTitle) || !strings.Contains(text, "\n# "+captureTitle+"\n") {
		t.Errorf("agent-facing show should name the entry by its title heading alone:\n%s", text)
	}
	if entry.Title != captureTitle {
		t.Errorf("the published entry should carry its title heading as its frontmatter title, got %q", entry.Title)
	}
	if !strings.HasPrefix(entry.Content, "# "+captureTitle+"\n") {
		t.Errorf("the published body should keep its title heading, got %q", entry.Content)
	}
	if got := world.LLM.Calls(llm.PurposeTitle); got != 0 {
		t.Errorf("no title call should run for an entry titled by its heading, got %d", got)
	}
	summaries := world.LLM.Requests(llm.PurposeSummarize)
	if len(summaries) != 1 {
		t.Fatalf("one summary call should run, got %d", len(summaries))
	}
	if strings.Contains(string(summaries[0].ResponseSchema), `"title"`) || strings.Contains(summaries[0].SystemPrompt, "## Title") {
		t.Errorf("the summary call should ask for the summary alone:\n%s\n%s", summaries[0].ResponseSchema, summaries[0].SystemPrompt)
	}
	if strings.Contains(summaries[0].UserPrompt, captureTitle) || !strings.Contains(summaries[0].UserPrompt, "A tactical gap: the fixture observes something.") {
		t.Errorf("the summary call should see the body from its first sentence on, without its title:\n%s", summaries[0].UserPrompt)
	}
	if strings.Contains(serve.Instructions, "Generated title") || strings.Contains(serve.Instructions, model.TitleRule) {
		t.Errorf("the summary check should neither show nor check a title:\n%s", serve.Instructions)
	}
	if _, err := session.AnswerErr(t, instance, "verifySummary", "drifted", map[string]any{"correctedTitle": "Corrected fixture title"}, ""); err == nil {
		t.Error("the summary check should take no title correction")
	}
}

// Assemble refuses a title heading repeating another entry's title, its
// frontmatter title or, without one, its heading, naming that entry and its
// title.
func TestCapture_AssembleRefusesARepeatedTitle(t *testing.T) {
	titled := &model.Entry{ID: "20260601-140000-s-tac-ttl", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Title: "Daemon shutdown order", Summary: "A titled gap.", Content: "A titled gap."}
	headed := &model.Entry{ID: "20260601-150000-s-tac-hdd", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Summary: "A headed gap.", Content: "# Socket reuse on restart\n\nA headed gap."}
	cases := []struct {
		name, heading, clash, title string
	}{
		{name: "frontmatter title", heading: "Daemon Shutdown Order", clash: titled.ID, title: titled.Title},
		{name: "title heading", heading: "socket reuse on restart", clash: headed.ID, title: "Socket reuse on restart"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "title-repeat-"+strings.ReplaceAll(tc.name, " ", "-"), proctest.WithEntries(titled, headed))
			before := entryIDsOnDisk(t, world.GraphDir)
			serve := session.Start(t, "capture", nil)
			draft := captureDraft()
			draft["body"] = "# " + tc.heading + "\n\nA tactical gap: the fixture observes something."
			serve = session.Report(t, serve.Instance, draft)
			proctest.RequireStep(t, serve, "assemble")
			for _, want := range []string{model.ErrRepeatedTitle.Error(), tc.clash, `"` + tc.title + `"`} {
				if !hasDiagnostic(serve, want) {
					t.Errorf("the refusal should name the entry whose title the heading repeats, missing %q in %v", want, serve.Diagnostics)
				}
			}
			if strings.Contains(serve.Instructions, "**Nearest titles.**") {
				t.Errorf("no nearest titles should be served without search by meaning:\n%s", serve.Instructions)
			}
			if after := entryIDsOnDisk(t, world.GraphDir); len(after) != len(before) {
				t.Error("a refused draft should write no entry")
			}
		})
	}
}

// nearestIDs ranks the fixture index's hits best first: the draft's ref, an
// untitled entry, then six titled ones.
var nearestIDs = []string{
	captureRefID, "20260601-160000-s-tac-unt",
	"20260601-160001-s-tac-nb1", "20260601-160002-s-tac-nb2", "20260601-160003-s-tac-nb3",
	"20260601-160004-s-tac-nb4", "20260601-160005-s-tac-nb5", "20260601-160006-s-tac-nb6",
}

// rankedIndex answers every nearest-neighbour query with nearestIDs.
type rankedIndex struct {
	sdd.SearchIndexStore
}

func (rankedIndex) Nearest(context.Context, []sdd.IndexNamespace, []float32, int) ([]sdd.ScoredChunkHit, error) {
	hits := make([]sdd.ScoredChunkHit, 0, len(nearestIDs))
	for i, id := range nearestIDs {
		hits = append(hits, sdd.ScoredChunkHit{EntryID: id, ChunkID: id + "#0", Score: 1 - float64(i)/100})
	}
	return hits, nil
}

// neighbourEntries are the entries nearestIDs ranks after the ref.
func neighbourEntries() []*model.Entry {
	var entries []*model.Entry
	for i, id := range nearestIDs[1:] {
		entry := &model.Entry{ID: id, Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Summary: "A neighbour.", Content: "A neighbour."}
		if i > 0 {
			entry.Title = fmt.Sprintf("Neighbour title %d", i)
		}
		entries = append(entries, entry)
	}
	return entries
}

const (
	nearestList   = "- Neighbour title 1\n- Neighbour title 2\n- Neighbour title 3\n- Neighbour title 4\n- Neighbour title 5"
	repeatingBody = "# Neighbour title 3\n\nA tactical gap: the fixture observes something."
	unavailable   = "nearest titles unavailable: "
	providerDown  = "embedding provider down"
)

func newNearestWorld(t *testing.T, connID string, embedder *proctest.Embedder) (*proctest.World, *proctest.Session) {
	t.Helper()
	return newCaptureWorld(t, connID,
		proctest.WithEntries(neighbourEntries()...),
		proctest.WithSearch(embedder, rankedIndex{SearchIndexStore: localadapter.NewMemorySearchIndexStore()}))
}

// The re-serve refusing a title heading that repeats another entry's title
// lists the titles of the five titled entries nearest the drafted body, the
// draft's refs left out. A heading repeating none is served no list and costs
// no search. The writing guide gets the same list.
func TestCapture_RepeatRefusalServesTheNearestTitles(t *testing.T) {
	embedder := &proctest.Embedder{}
	world, session := newNearestWorld(t, "title-nearest", embedder)
	serve := session.Start(t, "capture", nil)
	if strings.Contains(serve.Instructions, "**Nearest titles.**") {
		t.Errorf("no nearest titles should be served before a body is reported:\n%s", serve.Instructions)
	}
	draft := captureDraft()
	delete(draft, "widenReport")
	serve = session.Report(t, serve.Instance, draft)
	proctest.RequireStep(t, serve, "assemble")
	if strings.Contains(serve.Instructions, "**Nearest titles.**") || len(embedder.Texts()) != 0 {
		t.Errorf("a title heading repeating none should be served no nearest titles and search none, embedded %q:\n%s", embedder.Texts(), serve.Instructions)
	}

	serve = session.Report(t, serve.Instance, map[string]any{"body": repeatingBody, "widenReport": "searched from three angles, inspected d-tac-ref"})
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, model.ErrRepeatedTitle.Error()) || !hasDiagnostic(serve, nearestIDs[4]) {
		t.Errorf("the refusal should name the entry whose title the heading repeats, got %v", serve.Diagnostics)
	}
	if !strings.Contains(serve.Instructions, "**Nearest titles.**") || !strings.Contains(serve.Instructions, nearestList) {
		t.Errorf("the refusal should list the five nearest titles for a new heading to stand apart from:\n%s", serve.Instructions)
	}
	if !slices.Contains(embedder.Texts(), repeatingBody) {
		t.Errorf("the search should embed the drafted body, got %q", embedder.Texts())
	}

	serve = session.Report(t, serve.Instance, map[string]any{"body": captureDraft()["body"]})
	proctest.RequireStep(t, serve, "playback")
	guides := world.LLM.Requests(llm.PurposeWritingGuide)
	if len(guides) != 1 || !strings.Contains(guides[0].UserPrompt, nearestList) {
		t.Errorf("the writing guide should get the nearest titles, got %d calls", len(guides))
	}
	if strings.Contains(serve.Instructions, unavailable) {
		t.Errorf("a search that ran should name no error:\n%s", serve.Instructions)
	}
}

// A failed search for the nearest titles is named where they would be used:
// in the repeat refusal's re-serve, whose refusal holds, and to the agent
// with the writing guide's findings and at playback, the guide having judged
// the draft without them.
func TestCapture_FailedNearestTitleSearchIsNamed(t *testing.T) {
	world, session := newNearestWorld(t, "title-nearest-failed", &proctest.Embedder{Err: errors.New(providerDown)})
	world.LLM.GuideFindings = []proctest.GuideFinding{{
		Reasoning: "the body leans on 'something' without naming it", Axis: "stranding", Quote: "something", Repair: "write-in", Severity: "minor",
	}}
	serve := session.Start(t, "capture", nil)
	draft := captureDraft()
	draft["body"] = repeatingBody
	serve = session.Report(t, serve.Instance, draft)
	proctest.RequireStep(t, serve, "assemble")
	if !hasDiagnostic(serve, model.ErrRepeatedTitle.Error()) {
		t.Errorf("the repeated title should still be refused, got %v", serve.Diagnostics)
	}
	if !strings.Contains(serve.Instructions, unavailable) || !strings.Contains(serve.Instructions, providerDown) || strings.Contains(serve.Instructions, "- Neighbour title") {
		t.Errorf("the refusal should name the search's error in place of the nearest titles:\n%s", serve.Instructions)
	}

	serve = session.Report(t, serve.Instance, map[string]any{"body": captureDraft()["body"]})
	proctest.RequireStep(t, serve, "guideReview")
	if !strings.Contains(serve.Instructions, unavailable) || !strings.Contains(serve.Instructions, providerDown) {
		t.Errorf("the guide's findings should be served with the search's error:\n%s", serve.Instructions)
	}
	guides := world.LLM.Requests(llm.PurposeWritingGuide)
	if len(guides) != 1 || strings.Contains(guides[0].UserPrompt, "## Titles of the nearest entries") {
		t.Errorf("the writing guide should run once without the nearest titles, got %d calls", len(guides))
	}
	serve = session.Answer(t, serve.Instance, "guideReview", "proceed", nil, "")
	proctest.RequireStep(t, serve, "playback")
	if !strings.Contains(serve.Instructions, unavailable) || !strings.Contains(serve.Instructions, providerDown) {
		t.Errorf("playback should name the search's error the guide ran without:\n%s", serve.Instructions)
	}
}

// Assemble refuses a body without a title heading passing the title rule,
// naming the rule and what failed.
func TestCapture_AssembleRefusesABodyWithoutAValidTitleHeading(t *testing.T) {
	cases := []struct {
		name, body, failure string
	}{
		{name: "no heading", body: "A tactical gap: the fixture observes something.", failure: model.ErrNoBodyTitle.Error()},
		{name: "level-2 heading", body: "## Fixture observation gap\n\nA tactical gap.", failure: model.ErrNoBodyTitle.Error()},
		{name: "too few words", body: "# Fixture gap\n\nA tactical gap.", failure: model.ErrTitleWords.Error()},
		{name: "lowercase opening", body: "# fixture observation gap\n\nA tactical gap.", failure: model.ErrTitleOpening.Error()},
		{name: "trailing period", body: "# Fixture observation gap.\n\nA tactical gap.", failure: model.ErrTitleTrailer.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			world, session := newCaptureWorld(t, "title-refused-"+strings.ReplaceAll(tc.name, " ", "-"))
			before := entryIDsOnDisk(t, world.GraphDir)
			serve := session.Start(t, "capture", nil)
			draft := captureDraft()
			draft["body"] = tc.body
			serve = session.Report(t, serve.Instance, draft)
			proctest.RequireStep(t, serve, "assemble")
			if !hasDiagnostic(serve, model.BodyTitleRule) || !hasDiagnostic(serve, tc.failure) {
				t.Errorf("the refusal should name the title heading rule and what failed, got %v", serve.Diagnostics)
			}
			if after := entryIDsOnDisk(t, world.GraphDir); len(after) != len(before) {
				t.Error("a refused draft should write no entry")
			}
		})
	}
}
