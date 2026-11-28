package proctest_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/proctest"
	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/llm"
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
	if strings.Contains(shown.Entries, "title: "+captureTitle) || !strings.Contains(shown.Entries, "\n# "+captureTitle+"\n") {
		t.Errorf("agent-facing show should name the entry by its title heading alone:\n%s", shown.Entries)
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
