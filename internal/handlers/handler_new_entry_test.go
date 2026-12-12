package handlers_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/cliout"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/llm"
)

// fakeReader bundles every read the handler needs into one stub. Tests
// configure preflightResult/preflightErr and graph as needed; LoadWIPMarkers
// returns nil since the new-entry handler doesn't touch it.
type fakeReader struct {
	preflightResult *query.PreflightResult
	preflightErr    error
	graph           *model.Graph
}

func (f *fakeReader) CurrentGraph(_ string) (*model.Graph, error) {
	if f.graph != nil {
		return f.graph, nil
	}
	return model.NewGraph(nil), nil
}

func (f *fakeReader) LoadWIPMarkers(_ string) ([]*model.WIPMarker, error) {
	return nil, nil
}

func (f *fakeReader) Preflight(ctx context.Context, g *model.Graph, q query.PreflightQuery) (*query.PreflightResult, error) {
	return f.preflightResult, f.preflightErr
}

func (f *fakeReader) SkillStatus(ctx context.Context, q query.SkillStatusQuery) (*query.SkillStatusResult, error) {
	return &query.SkillStatusResult{}, nil
}

func (f *fakeReader) LocalRepoID() (model.RepoID, error) {
	return "", nil
}

func (f *fakeReader) DeclaredDependencies(context.Context, model.RepoID) ([]model.RepoID, error) {
	return nil, nil
}

// fixtureHeading opens every body these tests write: a new entry's body
// opens with its title heading.
const (
	fixtureTitle   = "Handler fixture entry"
	fixtureHeading = "# " + fixtureTitle + "\n\n"
)

// recordingCommitter captures commit calls so tests can assert whether a
// commit was attempted. Set err to make Commit fail (the fail-loud path).
type recordingCommitter struct {
	calls   int
	err     error
	message string
}

func (r *recordingCommitter) Commit(message string, paths ...string) error {
	r.calls++
	r.message = message
	return r.err
}

// The capture commit names the entry's title in its subject and its ID in the
// body, so `git log --grep` finds it by entry.
func TestNewEntry_CommitMessageNamesTitleAndID(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	committer := &recordingCommitter{}
	var id string
	h := handlers.New(handlers.Options{GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{}, Committer: committer, Stderr: &bytes.Buffer{}})

	err := h.NewEntry(context.Background(), &command.NewEntryCmd{
		Type: model.TypeSignal, Layer: model.LayerTactical, Description: "# Entry ID in the commit\n\nA capture commit names its entry.",
		Summary: "The capture commit names its entry.", SkipPreflight: true,
		OnNewEntry: func(newID, _ string) { id = newID },
	})
	if err != nil {
		t.Fatal(err)
	}

	if want := "sdd: signal tactical Entry ID in the commit\n\nEntry: " + id; committer.message != want {
		t.Errorf("commit message = %q, want %q", committer.message, want)
	}
}

// TestNewEntry_CommitFailure_IsLoudAndDurable is the regression test for
// d-tac-zhp: a failed auto-commit must surface as an error (not be swallowed as
// a warning), while the entry file it wrote stays on disk — durable but loud.
func TestNewEntry_CommitFailure_IsLoudAndDurable(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}

	committer := &recordingCommitter{err: errors.New("signing timed out")}
	var reportedID string

	h := handlers.New(handlers.Options{
		GraphDir:  tmp,
		SDDDir:    sddDir,
		Reader:    &fakeReader{},
		Committer: committer,
		Stderr:    &bytes.Buffer{},
	})

	cmd := &command.NewEntryCmd{
		Type:          model.TypeSignal,
		Layer:         model.LayerTactical,
		Description:   fixtureHeading + "durable but loud",
		SkipPreflight: true,
		OnNewEntry:    func(id, _ string) { reportedID = id },
	}

	err := h.NewEntry(context.Background(), cmd)
	if err == nil {
		t.Fatal("NewEntry: expected the commit failure to propagate, got nil")
	}
	if !strings.Contains(err.Error(), "git commit") {
		t.Errorf("error = %v, want it to name the git commit failure", err)
	}
	if committer.calls != 1 {
		t.Errorf("Committer.Commit called %d times, want 1", committer.calls)
	}

	// Durable: the entry was reported before the commit, and its file remains on
	// disk despite the failure.
	if reportedID == "" {
		t.Fatal("OnNewEntry should fire before the commit so the durable entry is still reported")
	}
	relPath, err := model.IDToRelPath(reportedID)
	if err != nil {
		t.Fatalf("IDToRelPath(%s): %v", reportedID, err)
	}
	if _, statErr := os.Stat(filepath.Join(tmp, relPath)); statErr != nil {
		t.Errorf("entry file should remain on disk after a commit failure: %v", statErr)
	}
}

// failingRunner fails every LLM call, as an unreachable provider does.
type failingRunner struct{}

func (failingRunner) Run(_ context.Context, _ llm.Request) (llm.Result, error) {
	return llm.Result{}, errors.New("provider unreachable")
}

// A failed summary generation surfaces like a failed commit: the entry is
// written and committed without a summary, and the error names it.
func TestNewEntry_SummaryFailure_IsLoudAndDurable(t *testing.T) {
	cases := []struct {
		name      string
		commitErr error
	}{
		{name: "commit succeeds"},
		{name: "commit fails", commitErr: errors.New("signing timed out")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}

			committer := &recordingCommitter{err: tc.commitErr}
			var reportedID string

			h := handlers.New(handlers.Options{
				GraphDir:  tmp,
				SDDDir:    sddDir,
				Reader:    &fakeReader{},
				Committer: committer,
				LLMRunner: failingRunner{},
				Stderr:    &bytes.Buffer{},
			})

			err := h.NewEntry(context.Background(), &command.NewEntryCmd{
				Type:          model.TypeSignal,
				Layer:         model.LayerTactical,
				Description:   fixtureHeading + "summary fails loud",
				SkipPreflight: true,
				OnNewEntry:    func(id, _ string) { reportedID = id },
			})
			if reportedID == "" {
				t.Fatal("OnNewEntry should fire so the durable entry is still reported")
			}
			if err == nil {
				t.Fatal("the summary failure should propagate")
			}
			want := "entry " + reportedID + " is written without a generated summary (run sdd summarize " + reportedID + " to fill it): summarizing: "
			if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "provider unreachable") {
				t.Errorf("the error should name the entry, the summarize call and the cause, got %v", err)
			}
			if tc.commitErr != nil && !strings.Contains(err.Error(), "git commit: signing timed out") {
				t.Errorf("a failed commit should be joined with the summary failure, got %v", err)
			}
			if committer.calls != 1 {
				t.Errorf("the written entry should still be committed, got %d commits", committer.calls)
			}
			entry := readWrittenEntry(t, tmp, reportedID)
			if entry.Summary != "" || entry.Title != fixtureTitle {
				t.Errorf("the entry should be written with its heading's title and without a summary, got title %q summary %q", entry.Title, entry.Summary)
			}
		})
	}
}

// A body without a title heading passing the title rule is refused before
// any call, naming the rule and what failed.
func TestNewEntry_RefusesABodyWithoutAValidTitleHeading(t *testing.T) {
	cases := []struct {
		name, body, failure string
	}{
		{name: "no heading", body: "An observed gap.", failure: model.ErrNoBodyTitle.Error()},
		{name: "too many words", body: "# One two three four five six seven eight nine\n\nAn observed gap.", failure: model.ErrTitleWords.Error()},
		{name: "too long", body: "# Extraordinarily lengthy characterization of observations\n\nAn observed gap.", failure: model.ErrTitleLength.Error()},
		{name: "quoted", body: "# The \"daemon\" removal plan\n\nAn observed gap.", failure: model.ErrTitleQuotes.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}
			stderr := &bytes.Buffer{}
			h := handlers.New(handlers.Options{
				GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{}, Committer: &recordingCommitter{},
				LLMRunner: &trippingRunner{t: t}, Stderr: stderr,
			})
			var id string
			err := h.NewEntry(context.Background(), &command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerTactical, Description: tc.body, SkipPreflight: true,
				OnNewEntry: func(newID, _ string) { id = newID },
			})
			if err == nil || !strings.Contains(stderr.String(), model.BodyTitleRule) || !strings.Contains(stderr.String(), tc.failure) {
				t.Fatalf("the body should be refused naming the title heading rule and what failed, got %v:\n%s", err, stderr.String())
			}
			if id != "" {
				t.Errorf("no entry should be written, got %s", id)
			}
		})
	}
}

// A title heading repeating another entry's title, its frontmatter title or
// its heading, is refused before any call, naming that entry and its title.
func TestNewEntry_RefusesARepeatedTitle(t *testing.T) {
	titled := &model.Entry{ID: "20260101-100000-s-tac-ttl", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Title: "Daemon shutdown order", Content: "The daemon stops."}
	headed := &model.Entry{ID: "20260101-100001-s-tac-hdd", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Content: "# Socket reuse on restart\n\nThe socket stays."}
	cases := []struct {
		name, body, clash, title string
	}{
		{name: "a frontmatter title", body: "# Daemon shutdown order\n\nAn observed gap.", clash: titled.ID, title: titled.Title},
		{name: "a title heading", body: "# socket reuse on restart\n\nAn observed gap.", clash: headed.ID, title: "Socket reuse on restart"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}
			stderr := &bytes.Buffer{}
			h := handlers.New(handlers.Options{
				GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{graph: model.NewGraph([]*model.Entry{titled, headed})}, Committer: &recordingCommitter{},
				LLMRunner: &trippingRunner{t: t}, Stderr: stderr,
			})
			var id string
			err := h.NewEntry(context.Background(), &command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerTactical, Description: tc.body, SkipPreflight: true,
				OnNewEntry: func(newID, _ string) { id = newID },
			})
			out := stderr.String()
			if err == nil || !strings.Contains(out, model.ErrRepeatedTitle.Error()) || !strings.Contains(out, tc.clash) || !strings.Contains(out, `"`+tc.title+`"`) {
				t.Fatalf("the body should be refused naming the entry whose title it repeats, got %v:\n%s", err, out)
			}
			if id != "" {
				t.Errorf("no entry should be written, got %s", id)
			}
		})
	}
}

// A dry run keeps piped stdin even when the command is refused before any
// graph work.
func TestNewEntry_DryRun_SavesStdinOnAnEarlyRefusal(t *testing.T) {
	cases := []struct {
		name string
		cmd  command.NewEntryCmd
	}{
		{name: "invalid command", cmd: command.NewEntryCmd{Type: model.TypeSignal}},
		{name: "body without a title heading", cmd: command.NewEntryCmd{Type: model.TypeSignal, Layer: model.LayerTactical}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}
			stderr := &bytes.Buffer{}
			h := handlers.New(handlers.Options{GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{}, Stderr: stderr})
			cmd := tc.cmd
			cmd.Description = "a refused dry run"
			cmd.Attachments = []command.Attachment{{Source: "-", Target: "plan.md", Data: []byte("piped plan")}}
			cmd.SkipPreflight, cmd.DryRun = true, true
			if err := h.NewEntry(context.Background(), &cmd); err == nil {
				t.Fatal("the command should be refused")
			}
			if !strings.Contains(stderr.String(), "stdin attachment saved (dry-run)") {
				t.Errorf("the piped attachment should be saved for the retry:\n%s", stderr.String())
			}
		})
	}
}

// cancellingSummaryRunner cancels the run during the summary call, as Ctrl-C
// does, and fails the call with the cancellation.
type cancellingSummaryRunner struct{ cancel context.CancelFunc }

func (r cancellingSummaryRunner) Run(ctx context.Context, _ llm.Request) (llm.Result, error) {
	r.cancel()
	<-ctx.Done()
	return llm.Result{}, ctx.Err()
}

// A cancellation after the entry is written keeps what the caller must still
// do: the hint that fills the description and any failed commit.
func TestNewEntry_CancelledSummaryKeepsTheHint(t *testing.T) {
	cases := []struct {
		name      string
		commitErr error
		want      []string
	}{
		{name: "commit succeeds", want: []string{"is written without a generated summary (run sdd summarize "}},
		{name: "commit fails", commitErr: errors.New("signing timed out"), want: []string{"is written without a generated summary", "git commit: signing timed out"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := handlers.New(handlers.Options{
				GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{}, Committer: &recordingCommitter{err: tc.commitErr},
				LLMRunner: cancellingSummaryRunner{cancel: cancel}, Stderr: &bytes.Buffer{},
			})
			err := h.NewEntry(ctx, &command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerTactical, Description: fixtureHeading + "cancelled during the summary call", SkipPreflight: true,
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("the run should fail with the cancellation, got %v", err)
			}
			kept := cliout.Incomplete(err)
			for _, want := range tc.want {
				if kept == nil || !strings.Contains(kept.Error(), want) {
					t.Errorf("the cancellation should keep what is left to do, got %v", kept)
				}
			}
		})
	}
}

// The failure's hint names the command that fills the summary, and the fill
// keeps the title heading's title.
func TestNewEntry_SummaryFailureHint_FillsTheSummaryAlone(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	h := handlers.New(handlers.Options{
		GraphDir: tmp, SDDDir: sddDir, Reader: &graphReader{}, Committer: &recordingCommitter{},
		LLMRunner: failingRunner{}, Stderr: &bytes.Buffer{},
	})
	var id string
	err := h.NewEntry(context.Background(), &command.NewEntryCmd{
		Type: model.TypeSignal, Layer: model.LayerTactical, Description: fixtureHeading + "the hint names the fill", SkipPreflight: true,
		OnNewEntry: func(newID, _ string) { id = newID },
	})
	want := "entry " + id + " is written without a generated summary (run sdd summarize " + id + " to fill it): summarizing: "
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("the failure should name what is missing and the command that fills it, got %v", err)
	}

	runner := &stubRunner{text: "GENERATED"}
	fill := handlers.New(handlers.Options{GraphDir: tmp, Reader: &graphReader{}, Committer: &recordingCommitter{}, LLMRunner: runner})
	if err := fill.Summarize(context.Background(), &command.SummarizeCmd{EntryIDs: []string{id}}); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	entry := readWrittenEntry(t, tmp, id)
	if entry.Summary != "GENERATED" || entry.Title != fixtureTitle || runner.purposeCount(llm.PurposeTitle) != 0 {
		t.Errorf("the hinted fill should write the summary and keep the heading's title, got title %q summary %q, calls %v", entry.Title, entry.Summary, runner.byUse)
	}
}

// TestNewEntry_DryRun_SavesStdinOnValidationFailure is the regression test for
// d-prc-31v / d-tac-q5p: dry-run + validation failure must still save stdin.
// The bug was that the reportSavedStdin call was placed after graph validation,
// so an invalid ref would return early without persisting stdin — contradicting
// the plan's "save on every dry-run (pass or fail)" spec.
func TestNewEntry_DryRun_SavesStdinOnValidationFailure(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	committer := &recordingCommitter{}

	h := handlers.New(handlers.Options{
		GraphDir:  tmp,
		SDDDir:    sddDir,
		Reader:    &fakeReader{},
		Committer: committer,
		Stderr:    stderr,
	})

	stdinContent := []byte("plan content for iteration")
	onNewEntryCalled := false

	cmd := &command.NewEntryCmd{
		Type:        model.TypeSignal,
		Layer:       model.LayerTactical,
		Description: fixtureHeading + "test signal",
		Refs:        []model.Ref{{ID: "nonexistent-dangling-ref", Kind: model.RefKindUnknown}}, // triggers validation failure
		Attachments: []command.Attachment{
			{Source: "-", Target: "plan.md", Data: stdinContent},
		},
		SkipPreflight: true, // skip preflight so this test doesn't need a runner
		DryRun:        true,
		OnNewEntry:    func(id, summary string) { onNewEntryCalled = true },
	}

	err := h.NewEntry(context.Background(), cmd)
	if err == nil {
		t.Fatal("NewEntry: expected validation error, got nil")
	}
	if !strings.Contains(err.Error(), "validation failed") {
		t.Errorf("error = %v, want validation failure", err)
	}

	// The regression: on dry-run + validation failure, stdin MUST be saved.
	saveDir := filepath.Join(sddDir, "tmp")
	entries, err := os.ReadDir(saveDir)
	if err != nil {
		t.Fatalf(".sdd/tmp/ should exist after dry-run + stdin: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf(".sdd/tmp/ should contain 1 file, got %d", len(entries))
	}

	saved := entries[0].Name()
	if !strings.HasSuffix(saved, "-plan.md") {
		t.Errorf("saved file %q should end with -plan.md", saved)
	}
	data, err := os.ReadFile(filepath.Join(saveDir, saved))
	if err != nil {
		t.Fatalf("reading saved file: %v", err)
	}
	if string(data) != string(stdinContent) {
		t.Errorf("saved content = %q, want %q", string(data), string(stdinContent))
	}

	// Rejection path must NOT fire the success callback and NOT commit.
	if onNewEntryCalled {
		t.Error("OnNewEntry should not be called on validation failure")
	}
	if committer.calls != 0 {
		t.Errorf("Committer.Commit called %d times; want 0 on failure", committer.calls)
	}

	// Stderr should mention the save for the user's benefit.
	if !strings.Contains(stderr.String(), "stdin attachment saved (dry-run)") {
		t.Errorf("stderr should announce the dry-run save, got:\n%s", stderr.String())
	}
}

// TestNewEntry_DryRun_Pass_SavesStdinOnce verifies that dry-run with a passing
// pre-flight still saves stdin, and that the save message appears only once
// (the defer + explicit post-pre-flight call are idempotent).
func TestNewEntry_DryRun_Pass_SavesStdinOnce(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}

	h := handlers.New(handlers.Options{
		GraphDir: tmp,
		SDDDir:   sddDir,
		Reader:   &fakeReader{},
		Stderr:   stderr,
	})

	cmd := &command.NewEntryCmd{
		Type:        model.TypeSignal,
		Layer:       model.LayerTactical,
		Description: fixtureHeading + "valid signal",
		Attachments: []command.Attachment{
			{Source: "-", Target: "plan.md", Data: []byte("hello")},
		},
		SkipPreflight: true,
		DryRun:        true,
	}

	if err := h.NewEntry(context.Background(), cmd); err != nil {
		t.Fatalf("NewEntry: %v", err)
	}

	saveDir := filepath.Join(sddDir, "tmp")
	entries, err := os.ReadDir(saveDir)
	if err != nil {
		t.Fatalf(".sdd/tmp/ should exist: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf(".sdd/tmp/ should contain 1 file, got %d", len(entries))
	}

	// The save message should appear exactly once (idempotency).
	if got := strings.Count(stderr.String(), "stdin attachment saved"); got != 1 {
		t.Errorf("save message appears %d times, want 1; stderr:\n%s", got, stderr.String())
	}
}

// TestNewEntry_PreflightReject_SavesStdin covers the real-run rejection path:
// stdin gets saved for re-piping even when the user didn't ask for --dry-run.
func TestNewEntry_PreflightReject_SavesStdin(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}

	h := handlers.New(handlers.Options{
		GraphDir: tmp,
		SDDDir:   sddDir,
		Reader: &fakeReader{
			preflightResult: &query.PreflightResult{Findings: []query.Finding{
				{Severity: query.SeverityHigh, Category: "missing-ref", Observation: "missing ref"},
			}},
		},
		Stderr: stderr,
	})

	cmd := &command.NewEntryCmd{
		Type:        model.TypeSignal,
		Layer:       model.LayerTactical,
		Description: fixtureHeading + "signal the validator will reject",
		Attachments: []command.Attachment{
			{Source: "-", Target: "plan.md", Data: []byte("rejection test content")},
		},
	}

	err := h.NewEntry(context.Background(), cmd)
	if err == nil {
		t.Fatal("NewEntry: expected pre-flight rejection error")
	}
	if !strings.Contains(err.Error(), "pre-flight rejected") {
		t.Errorf("error = %v, want pre-flight rejection", err)
	}

	saveDir := filepath.Join(sddDir, "tmp")
	if _, err := os.Stat(saveDir); err != nil {
		t.Fatalf(".sdd/tmp/ should exist after rejection: %v", err)
	}
	entries, err := os.ReadDir(saveDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf(".sdd/tmp/ should contain 1 file; err=%v, entries=%v", err, entries)
	}
	if !strings.Contains(stderr.String(), "stdin attachment saved (pre-flight rejected)") {
		t.Errorf("stderr should announce the pre-flight save, got:\n%s", stderr.String())
	}
}

// testEntry is a minimal helper that builds an entry for seeding the test graph.
// Parses type/layer from the ID so suffix-search resolution works the same way
// it does against a real graph.
func testEntry(id string) *model.Entry {
	parts, err := model.ParseID(id)
	if err != nil {
		panic(err)
	}
	typ := model.TypeFromAbbrev[parts.TypeCode]
	layer := model.LayerFromAbbrev[parts.LayerCode]
	kind := model.Kind("")
	if typ == model.TypeDecision {
		kind = model.KindDirective
	}
	return &model.Entry{
		ID:      id,
		Type:    typ,
		Layer:   layer,
		Kind:    kind,
		Content: id,
		Time:    parts.Time,
	}
}

// TestNewEntry_ResolvesShortRefs verifies that short-form IDs in --refs get
// resolved to full IDs before validation. Without resolution the dangling-ref
// check would surface a validation error for the short form; with it, the
// entry passes validation against the existing full-ID entry.
func TestNewEntry_ResolvesShortRefs(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}

	existing := testEntry("20260406-100000-s-stg-aaa")
	graph := model.NewGraph([]*model.Entry{existing})

	h := handlers.New(handlers.Options{
		GraphDir: tmp,
		SDDDir:   sddDir,
		Reader:   &fakeReader{graph: graph},
		Stderr:   stderr,
	})

	cmd := &command.NewEntryCmd{
		Type:          model.TypeDecision,
		Layer:         model.LayerTactical,
		Kind:          model.KindDirective,
		Intent:        "guiding",
		Description:   fixtureHeading + "new decision referencing short-form ID",
		Refs:          []model.Ref{{ID: "s-stg-aaa", Kind: model.RefKindUnknown}},
		SkipPreflight: true,
		DryRun:        true, // stop before writing; we only care about resolution + validation
	}

	if err := h.NewEntry(context.Background(), cmd); err != nil {
		t.Fatalf("NewEntry: %v (short-form ref should resolve to an existing entry)", err)
	}

	// Stderr must not contain a validation-failure log about the short ref —
	// the handler logs each Warning before returning the validation error.
	if strings.Contains(stderr.String(), "dangling ref") {
		t.Errorf("stderr reports a dangling ref; resolution did not happen:\n%s", stderr.String())
	}
}

// TestNewEntry_AmbiguousShortRefErrors verifies that an ambiguous short-form
// ref in --refs is surfaced as a hard error (no fallback to "first match").
func TestNewEntry_AmbiguousShortRefErrors(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}

	graph := model.NewGraph([]*model.Entry{
		testEntry("20260406-100000-s-stg-xyz"),
		testEntry("20260407-110000-s-stg-xyz"),
	})

	h := handlers.New(handlers.Options{
		GraphDir: tmp,
		SDDDir:   sddDir,
		Reader:   &fakeReader{graph: graph},
	})

	cmd := &command.NewEntryCmd{
		Type:          model.TypeDecision,
		Layer:         model.LayerTactical,
		Kind:          model.KindDirective,
		Intent:        "guiding",
		Description:   fixtureHeading + "decision with ambiguous short ref",
		Refs:          []model.Ref{{ID: "s-stg-xyz", Kind: model.RefKindUnknown}},
		SkipPreflight: true,
		DryRun:        true,
	}

	err := h.NewEntry(context.Background(), cmd)
	if err == nil {
		t.Fatal("NewEntry: want error for ambiguous short ID in refs")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error = %v, want ambiguous message", err)
	}
}

// actorSeed returns a kind: actor signal to stand in as an existing
// actor head for tests that seed an actor-identity chain.
func actorSeed(id, canonical string) *model.Entry {
	e := &model.Entry{
		ID:        id,
		Type:      model.TypeSignal,
		Kind:      model.KindActor,
		Layer:     model.LayerProcess,
		Canonical: canonical,
		Content:   "actor " + canonical,
	}
	parts, _ := model.ParseID(id)
	e.Time = parts.Time
	return e
}

// TestNewEntry_WritesEntryByKind is a table-driven pin of the
// NewEntryCmd → handler → file write path for every kind in the 6+6
// system introduced by plan d-cpt-d34. Each scenario asserts that
// kind-specific frontmatter (canonical + aliases for actor, actor for
// role) and the common kind field round-trip through the writer. Model-
// level tests don't cover this stack; skipping it is what let actor
// and role capture flags ship broken.
func TestNewEntry_WritesEntryByKind(t *testing.T) {
	const (
		closeTargetID = "20260406-100000-d-tac-tgt"
		actorHeadID   = "20260410-120000-s-prc-act"
	)

	closeTarget := testEntry(closeTargetID)
	existingActor := actorSeed(actorHeadID, "Christopher")

	cases := []struct {
		name    string
		seed    []*model.Entry
		cmd     command.NewEntryCmd
		asserts func(t *testing.T, e *model.Entry)
	}{
		{
			name: "signal gap",
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerConceptual, Kind: model.KindGap,
				Description: fixtureHeading + "A gap needing attention.", Confidence: "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindGap)
			},
		},
		{
			name: "signal fact",
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerConceptual, Kind: model.KindFact,
				Description: fixtureHeading + "A fact observed in practice.", Confidence: "high",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindFact)
			},
		},
		{
			name: "signal question",
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerConceptual, Kind: model.KindQuestion,
				Description: fixtureHeading + "How should X behave under Y?", Confidence: "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindQuestion)
			},
		},
		{
			name: "signal insight",
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerConceptual, Kind: model.KindInsight,
				Description: fixtureHeading + "Synthesis across recent dialogue.", Confidence: "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindInsight)
			},
		},
		{
			name: "signal done",
			seed: []*model.Entry{closeTarget},
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerTactical, Kind: model.KindDone,
				Description: fixtureHeading + "Implemented the thing.", Confidence: "high",
				Closes: []string{closeTargetID},
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindDone)
				if len(e.Closes) != 1 || e.Closes[0] != closeTargetID {
					t.Errorf("closes = %v, want [%s]", e.Closes, closeTargetID)
				}
			},
		},
		{
			name: "signal actor",
			cmd: command.NewEntryCmd{
				Type: model.TypeSignal, Layer: model.LayerProcess, Kind: model.KindActor,
				Description: fixtureHeading + "Christopher is the primary human contributor on the SDD project.",
				Confidence:  "high",
				Canonical:   "Christopher",
				Aliases:     []string{"Chris", "CH"},
			},
			asserts: func(t *testing.T, e *model.Entry) {
				if e.Kind != model.KindActor {
					t.Errorf("kind = %q, want actor", e.Kind)
				}
				if e.Canonical != "Christopher" {
					t.Errorf("canonical = %q, want Christopher", e.Canonical)
				}
				if len(e.Aliases) != 2 || e.Aliases[0] != "Chris" || e.Aliases[1] != "CH" {
					t.Errorf("aliases = %v, want [Chris CH]", e.Aliases)
				}
				if e.Actor != "" {
					t.Errorf("actor should be empty on an actor signal, got %q", e.Actor)
				}
			},
		},
		{
			name: "decision directive",
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerConceptual, Kind: model.KindDirective,
				Description: fixtureHeading + "Go in direction X.", Confidence: "high", Intent: "guiding",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindDirective)
				if e.Intent != model.IntentGuiding {
					t.Errorf("intent = %q, want %q (directive intent must round-trip through the writer)", e.Intent, model.IntentGuiding)
				}
			},
		},
		{
			name: "decision activity",
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerTactical, Kind: model.KindActivity,
				Description: fixtureHeading + "Do the scoped work.", Confidence: "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindActivity)
			},
		},
		{
			name: "decision plan",
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerTactical, Kind: model.KindPlan,
				Description: fixtureHeading + "Plan body.\n\n## Acceptance criteria\n- [ ] finish X\n",
				Confidence:  "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindPlan)
				if !strings.Contains(e.Content, "## Acceptance criteria") {
					t.Errorf("plan content missing AC section, got %q", e.Content)
				}
			},
		},
		{
			name: "decision contract",
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerConceptual, Kind: model.KindContract,
				Description: fixtureHeading + "Always honor invariant Z.", Confidence: "high",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindContract)
			},
		},
		{
			name: "decision aspiration",
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerStrategic, Kind: model.KindAspiration,
				Description: fixtureHeading + "Pull toward W.", Confidence: "medium",
			},
			asserts: func(t *testing.T, e *model.Entry) {
				assertKindAndNoKindSpecificFields(t, e, model.KindAspiration)
			},
		},
		{
			name: "decision role",
			seed: []*model.Entry{existingActor},
			cmd: command.NewEntryCmd{
				Type: model.TypeDecision, Layer: model.LayerProcess, Kind: model.KindRole,
				Description: fixtureHeading + "Christopher reviews architectural decisions.",
				Confidence:  "medium",
				Actor:       "Christopher",
				Refs:        []model.Ref{{ID: actorHeadID, Kind: model.RefKindUnknown}},
			},
			asserts: func(t *testing.T, e *model.Entry) {
				if e.Kind != model.KindRole {
					t.Errorf("kind = %q, want role", e.Kind)
				}
				if e.Actor != "Christopher" {
					t.Errorf("actor = %q, want Christopher", e.Actor)
				}
				if e.Canonical != "" || len(e.Aliases) != 0 {
					t.Errorf("role should not carry canonical/aliases, got canonical=%q aliases=%v", e.Canonical, e.Aliases)
				}
				if len(e.Refs) != 1 || e.Refs[0].ID != actorHeadID {
					t.Errorf("refs = %v, want [%s]", e.Refs, actorHeadID)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// End-to-end: seed graph → handler writes entry → parse file
			// back → assert. Inlined rather than factored to a helper so
			// the test body reads as "here's the path a capture travels"
			// instead of "here's a helper call and an assertion lambda."
			tmp := t.TempDir()
			sddDir := filepath.Join(tmp, ".sdd")
			if err := os.MkdirAll(sddDir, 0755); err != nil {
				t.Fatal(err)
			}

			h := handlers.New(handlers.Options{
				GraphDir: tmp,
				SDDDir:   sddDir,
				Reader:   &fakeReader{graph: model.NewGraph(tc.seed)},
			})

			var writtenID string
			cmd := tc.cmd
			cmd.SkipPreflight = true
			cmd.OnNewEntry = func(id, summary string) { writtenID = id }

			if err := h.NewEntry(context.Background(), &cmd); err != nil {
				t.Fatalf("NewEntry: %v", err)
			}
			if writtenID == "" {
				t.Fatal("OnNewEntry was not invoked — no id captured")
			}

			rel, err := model.IDToRelPath(writtenID)
			if err != nil {
				t.Fatalf("IDToRelPath: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(tmp, rel))
			if err != nil {
				t.Fatalf("read written entry: %v", err)
			}
			parsed, err := model.ParseEntry(writtenID+".md", string(data))
			if err != nil {
				t.Fatalf("ParseEntry: %v", err)
			}

			tc.asserts(t, parsed)
		})
	}
}

// assertKindAndNoKindSpecificFields covers the common assertion for kinds
// that carry no kind-specific frontmatter: the written kind matches, and
// actor/role-specific fields stay empty. Prevents regressions where a
// future kind accidentally inherits one of the dedicated fields.
func assertKindAndNoKindSpecificFields(t *testing.T, e *model.Entry, want model.Kind) {
	t.Helper()
	if e.Kind != want {
		t.Errorf("kind = %q, want %q", e.Kind, want)
	}
	if e.Canonical != "" {
		t.Errorf("%s should not carry canonical, got %q", want, e.Canonical)
	}
	if len(e.Aliases) != 0 {
		t.Errorf("%s should not carry aliases, got %v", want, e.Aliases)
	}
	if e.Actor != "" {
		t.Errorf("%s should not carry actor, got %q", want, e.Actor)
	}
}

// trippingRunner fails the test if the handler makes any LLM call. Used to
// prove a caller-supplied summary and title skip generation entirely rather
// than racing it.
type trippingRunner struct {
	t *testing.T
}

func (r *trippingRunner) Run(_ context.Context, _ llm.Request) (llm.Result, error) {
	r.t.Error("LLM runner invoked despite a caller-supplied summary and title")
	return llm.Result{}, errors.New("must not be called")
}

// TestNewEntry_ExplicitSummary_SkipsLLM: a caller-supplied Summary and Title
// store in the written entry and the LLM runner is never consulted.
func TestNewEntry_ExplicitSummary_SkipsLLM(t *testing.T) {
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}

	const custom = "A custom summary provided at capture time, no LLM involved."
	var reportedID, reportedSummary string

	h := handlers.New(handlers.Options{
		GraphDir:  tmp,
		SDDDir:    sddDir,
		Reader:    &fakeReader{},
		Committer: &recordingCommitter{},
		LLMRunner: &trippingRunner{t: t},
		Stderr:    &bytes.Buffer{},
	})

	cmd := &command.NewEntryCmd{
		Type:          model.TypeSignal,
		Layer:         model.LayerTactical,
		Description:   fixtureHeading + "exercising the explicit summary path",
		Summary:       custom,
		SkipPreflight: true,
		OnNewEntry: func(id, summary string) {
			reportedID = id
			reportedSummary = summary
		},
	}

	if err := h.NewEntry(context.Background(), cmd); err != nil {
		t.Fatalf("NewEntry: %v", err)
	}
	if reportedSummary != custom {
		t.Errorf("OnNewEntry summary = %q, want the verbatim custom summary", reportedSummary)
	}

	// The written entry's frontmatter carries the summary verbatim.
	relPath, err := model.IDToRelPath(reportedID)
	if err != nil {
		t.Fatalf("IDToRelPath(%s): %v", reportedID, err)
	}
	data, err := os.ReadFile(filepath.Join(tmp, relPath))
	if err != nil {
		t.Fatalf("reading written entry: %v", err)
	}
	entry, err := model.ParseEntry(reportedID+".md", string(data))
	if err != nil {
		t.Fatalf("parsing written entry: %v", err)
	}
	if entry.Summary != custom {
		t.Errorf("stored summary = %q, want %q", entry.Summary, custom)
	}
}

// newEntryWith runs NewEntry with the given summary against runner and
// returns the written entry.
func newEntryWith(t *testing.T, runner llm.Runner, summary string) *model.Entry {
	t.Helper()
	tmp := t.TempDir()
	sddDir := filepath.Join(tmp, ".sdd")
	if err := os.MkdirAll(sddDir, 0755); err != nil {
		t.Fatal(err)
	}
	h := handlers.New(handlers.Options{
		GraphDir: tmp, SDDDir: sddDir, Reader: &fakeReader{}, Committer: &recordingCommitter{},
		LLMRunner: runner, Stderr: &bytes.Buffer{},
	})
	var id string
	err := h.NewEntry(context.Background(), &command.NewEntryCmd{
		Type: model.TypeSignal, Layer: model.LayerTactical, Description: fixtureHeading + "exercising the title heading",
		Summary: summary, SkipPreflight: true,
		OnNewEntry: func(newID, _ string) { id = newID },
	})
	if err != nil {
		t.Fatalf("NewEntry: %v", err)
	}
	return readWrittenEntry(t, tmp, id)
}

// The title heading is mirrored into the frontmatter title; the model writes
// the summary alone, and a supplied summary costs no call.
func TestNewEntry_TitleHeadingIsTheTitle(t *testing.T) {
	cases := []struct {
		name        string
		summary     string
		wantCalls   int
		wantSummary string
	}{
		{name: "a generated summary comes from a summary-only call", wantCalls: 1, wantSummary: "GENERATED"},
		{name: "a supplied summary costs no call", summary: "A supplied summary.", wantSummary: "A supplied summary."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &stubRunner{text: "GENERATED"}
			entry := newEntryWith(t, runner, tc.summary)
			if runner.purposeCount(llm.PurposeSummarize) != tc.wantCalls || runner.purposeCount(llm.PurposeTitle) != 0 {
				t.Errorf("no title call should run, got %v", runner.byUse)
			}
			if entry.Title != fixtureTitle || entry.Summary != tc.wantSummary {
				t.Errorf("the entry should carry its heading's title beside the expected summary, got title %q summary %q", entry.Title, entry.Summary)
			}
			if !strings.HasPrefix(entry.Content, fixtureHeading) {
				t.Errorf("the body should keep its title heading, got %q", entry.Content)
			}
		})
	}
}
