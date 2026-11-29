package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/llm"
)

// backfillEntryID is the ID of the n-th untitled entry; a higher n is newer.
func backfillEntryID(n int) string {
	return fmt.Sprintf("20261101-%06d-s-tac-b%02d", 100000+n, n)
}

// writeUntitled writes an untitled entry whose stored summary names its ID,
// so a title-only call can be told apart by its prompt.
func writeUntitled(t *testing.T, graphDir string, n int) string {
	t.Helper()
	id := backfillEntryID(n)
	writeEntryFile(t, graphDir, id, fmt.Sprintf("---\ntype: signal\nlayer: tactical\nkind: gap\nsummary: Summary of %s.\n---\n\nBody of %s.\n", id, id))
	return id
}

var promptedID = regexp.MustCompile(`20261101-\d{6}-s-tac-b\d{2}`)

// titleRunner answers each description call with a title naming the entry it
// was asked about, failing every call while failAll is set and running
// before, when set, ahead of every answer.
type titleRunner struct {
	mu      sync.Mutex
	calls   int
	failAll bool
	before  func(id string)
}

func (r *titleRunner) Run(ctx context.Context, request llm.Request) (llm.Result, error) {
	id := promptedID.FindString(request.UserPrompt)
	r.mu.Lock()
	r.calls++
	failed := r.failAll
	r.mu.Unlock()
	if failed {
		return llm.Result{}, errors.New("title route unavailable")
	}
	if r.before != nil {
		r.before(id)
	}
	if err := ctx.Err(); err != nil {
		return llm.Result{}, err
	}
	answer := map[string]string{"title": "Title of entry " + id[len(id)-3:]}
	if request.Purpose == llm.PurposeSummarize {
		answer["summary"] = "A generated summary text."
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return llm.Result{}, err
	}
	return llm.Result{Text: string(data)}, nil
}

func (r *titleRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// countingGraphLock is the graph lock of one process, counting its takes.
type countingGraphLock struct {
	mu    sync.Mutex
	held  sync.Mutex
	takes int
}

func (l *countingGraphLock) LockGraph(context.Context) (func() error, error) {
	l.held.Lock()
	l.mu.Lock()
	l.takes++
	l.mu.Unlock()
	return func() error { l.held.Unlock(); return nil }, nil
}

type batchCommitter struct {
	mu      sync.Mutex
	commits [][]string
	message string
}

func (c *batchCommitter) Commit(message string, paths ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.commits = append(c.commits, paths)
	c.message = message
	return nil
}

type backfillFixture struct {
	graphDir  string
	sddDir    string
	runner    *titleRunner
	committer *batchCommitter
	graphLock *countingGraphLock
	now       time.Time
}

func newBackfillFixture(t *testing.T) *backfillFixture {
	t.Helper()
	return &backfillFixture{
		graphDir: t.TempDir(), sddDir: t.TempDir(), runner: &titleRunner{},
		committer: &batchCommitter{}, graphLock: &countingGraphLock{}, now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
	}
}

func (f *backfillFixture) handler() *handlers.Handler {
	return handlers.New(handlers.Options{
		GraphDir: f.graphDir, SDDDir: f.sddDir, Reader: &graphReader{}, LLMRunner: f.runner, Committer: f.committer,
		TitleBackfillLock: meta.TitleBackfillLock{SDDDir: f.sddDir}, GraphLock: f.graphLock,
		Now: func() time.Time { return f.now },
	})
}

func (f *backfillFixture) backfill(ctx context.Context, cmd *command.BackfillTitlesCmd) error {
	if cmd == nil {
		cmd = &command.BackfillTitlesCmd{Enabled: true}
	}
	return f.handler().BackfillTitles(ctx, cmd)
}

func (f *backfillFixture) title(t *testing.T, id string) string {
	t.Helper()
	entry, err := model.ParseEntry(id+".md", readEntryFile(t, f.graphDir, id))
	if err != nil {
		t.Fatal(err)
	}
	return entry.Title
}

func (f *backfillFixture) state(t *testing.T) model.TitleBackfillState {
	t.Helper()
	state, err := meta.ReadTitleBackfillState(f.sddDir)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestBackfillTitlesDoesNothingWhileSwitchedOff(t *testing.T) {
	f := newBackfillFixture(t)
	id := writeUntitled(t, f.graphDir, 1)
	if err := f.backfill(context.Background(), &command.BackfillTitlesCmd{}); err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	if f.runner.callCount() != 0 || f.title(t, id) != "" || len(f.committer.commits) != 0 {
		t.Errorf("a switched-off backfill should call, write and commit nothing, got %d calls", f.runner.callCount())
	}
	if _, err := os.Stat(meta.TitleBackfillStatePath(f.sddDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a switched-off backfill should record nothing, got %v", err)
	}
}

func TestBackfillTitlesTitlesTheNewestBatchInOneCommit(t *testing.T) {
	f := newBackfillFixture(t)
	var ids []string
	for n := 1; n <= model.TitleBackfillBatch+2; n++ {
		ids = append(ids, writeUntitled(t, f.graphDir, n))
	}
	if err := f.backfill(context.Background(), nil); err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	for i, id := range ids {
		titled := f.title(t, id) != ""
		if newest := i >= 2; titled != newest {
			t.Errorf("%s titled = %v, want %v: only the newest %d are titled", id, titled, newest, model.TitleBackfillBatch)
		}
	}
	if len(f.committer.commits) != 1 || len(f.committer.commits[0]) != model.TitleBackfillBatch || f.committer.message != fmt.Sprintf("sdd: summarize %d entries", model.TitleBackfillBatch) {
		t.Errorf("the batch should land in one commit, got %d commits, message %q", len(f.committer.commits), f.committer.message)
	}
	if f.graphLock.takes != model.TitleBackfillBatch+1 {
		t.Errorf("each write and the commit should take the graph lock, got %d takes", f.graphLock.takes)
	}
	if state := f.state(t); state.Failure != nil || !state.LastAttempt.Equal(f.now) {
		t.Errorf("a successful backfill should stamp its attempt and record no failure, got %+v", state)
	}
}

func TestBackfillTitlesKeepsATitleWrittenMeanwhile(t *testing.T) {
	f := newBackfillFixture(t)
	raced := writeUntitled(t, f.graphDir, 1)
	other := writeUntitled(t, f.graphDir, 2)
	f.runner.before = func(id string) {
		if id == raced {
			writeEntryFile(t, f.graphDir, raced, "---\ntype: signal\nlayer: tactical\nkind: gap\ntitle: Title another writer stored\nsummary: Kept.\n---\n\n# Title another writer stored\n\nBody.\n")
		}
	}
	if err := f.backfill(context.Background(), nil); err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	if got := f.title(t, raced); got != "Title another writer stored" {
		t.Errorf("a title written meanwhile should be kept, got %q", got)
	}
	if f.title(t, other) == "" || len(f.committer.commits) != 1 || len(f.committer.commits[0]) != 1 {
		t.Errorf("only the other entry should be written and committed, got %v", f.committer.commits)
	}
}

func TestBackfillTitlesFailureIsRecordedAndServedUntilASuccess(t *testing.T) {
	f := newBackfillFixture(t)
	id := writeUntitled(t, f.graphDir, 1)
	f.runner.failAll = true
	err := f.backfill(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "title route unavailable") {
		t.Fatalf("a failed backfill should return its cause, got %v", err)
	}
	state := f.state(t)
	if state.Failure == nil || *state.Failure != model.TitleBackfillFailed {
		t.Fatalf("the failure should be recorded, got %+v", state)
	}
	notice := state.Notice(model.TitleBackfillCooldown)
	if !strings.Contains(notice, "a title call, a write or the commit failed") || strings.Contains(notice, "title route unavailable") {
		t.Errorf("the notice should name the failure in a fixed sentence, never the error's text: %q", notice)
	}

	f.runner.failAll = false
	if err := f.backfill(context.Background(), nil); err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	if f.title(t, id) != "" {
		t.Fatalf("a backfill inside the cooldown should not run")
	}
	f.now = f.now.Add(model.TitleBackfillCooldown)
	if err := f.backfill(context.Background(), nil); err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	if f.title(t, id) == "" || f.state(t).Failure != nil || f.state(t).Notice(model.TitleBackfillCooldown) != "" {
		t.Errorf("a backfill after the cooldown should title the entry and clear the failure, got %+v", f.state(t))
	}
}

func TestBackfillTitlesWithoutAnLLMRecordsTheFailure(t *testing.T) {
	f := newBackfillFixture(t)
	writeUntitled(t, f.graphDir, 1)
	err := f.backfill(context.Background(), &command.BackfillTitlesCmd{Enabled: true, NoLLM: errors.New("no provider configured")})
	if err == nil || !strings.Contains(err.Error(), "no provider configured") {
		t.Fatalf("the missing LLM should be returned, got %v", err)
	}
	if state := f.state(t); state.Failure == nil || *state.Failure != model.TitleBackfillNoLLM || f.runner.callCount() != 0 {
		t.Errorf("the missing LLM should be recorded without a call, got %+v", state)
	}
}

// A backfill stopped midway commits the titles it wrote and records no
// failure: a stop is none.
func TestBackfillTitlesStoppedMidwayCommitsWhatItWrote(t *testing.T) {
	f := newBackfillFixture(t)
	first := writeUntitled(t, f.graphDir, 2)
	writeUntitled(t, f.graphDir, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.runner.before = func(id string) {
		if id != first {
			cancel()
		}
	}
	err := f.backfill(ctx, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped backfill should return the stop, got %v", err)
	}
	if f.title(t, first) == "" || len(f.committer.commits) != 1 {
		t.Errorf("the title written before the stop should be committed, got %v", f.committer.commits)
	}
	if f.state(t).Failure != nil {
		t.Errorf("a stop should record no failure, got %+v", f.state(t))
	}
}

func TestBackfillTitlesRunsOncePerCheckout(t *testing.T) {
	f := newBackfillFixture(t)
	id := writeUntitled(t, f.graphDir, 1)
	release, err := meta.TitleBackfillLock{SDDDir: f.sddDir}.TryLockTitleBackfill(context.Background())
	if err != nil || release == nil {
		t.Fatalf("taking the lock: %v", err)
	}
	var skipped bool
	err = f.backfill(context.Background(), &command.BackfillTitlesCmd{Enabled: true, OnSkipped: func() { skipped = true }})
	if err != nil {
		t.Fatalf("BackfillTitles: %v", err)
	}
	if !skipped || f.title(t, id) != "" || f.runner.callCount() != 0 {
		t.Errorf("a backfill should skip while another holds the lock")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := f.backfill(context.Background(), nil); err != nil || f.title(t, id) == "" {
		t.Errorf("a backfill should run once the lock is free, got %v", err)
	}
}
