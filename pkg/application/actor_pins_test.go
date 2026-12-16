package application_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdd "github.com/networkteam/sdd/pkg/application"
	"github.com/networkteam/sdd/pkg/application/types"
	"github.com/networkteam/sdd/pkg/llm"
)

const (
	joID       = "20261201-100000-s-prc-abc"
	samID      = "20261201-110000-s-prc-def"
	firstWork  = "20261202-100000-s-tac-xyz"
	secondWork = "20261202-110000-s-tac-two"
)

func writePinEntry(t *testing.T, dir, id, fields string) string {
	t.Helper()
	rel, err := sdd.EntryRelPath(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	raw := "---\ntype: signal\n" + fields + "\n---\n\nBody.  \n\n"
	if err := os.WriteFile(path, []byte(raw), 0640); err != nil {
		t.Fatal(err)
	}
	return path
}

func pinFixture(t *testing.T, options ...writeFixtureOptions) (*writeFixture, string) {
	t.Helper()
	f := newWriteFixture(t, options...)
	writePinEntry(t, f.graphDir, joID, "kind: actor\ncanonical: Jo\naliases: [Alex, Joseph]\nlayer: process")
	writePinEntry(t, f.graphDir, samID, "kind: actor\ncanonical: Sam\naliases: [Alex]\nlayer: process")
	path := writePinEntry(t, f.graphDir, firstWork, "layer: tactical\nkind: fact\nparticipants: [Jo, Alex, Kate] # keep\nother: [123]")
	writePinEntry(t, f.graphDir, secondWork, "layer: tactical\nkind: fact\nparticipants: [Joseph]")
	return f, path
}

func TestActorPinsAndCorrection(t *testing.T) {
	f, path := pinFixture(t)
	ctx := t.Context()
	query := func(id string) sdd.ActorPinsResult {
		t.Helper()
		r, err := f.app.ActorPins(ctx, f.identity, "example", sdd.ActorPinsRequest{EntryID: id})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := query("")
	if r.Target.Branch != "main" || r.Target.Project != "example" || r.Revision == "" || len(r.Groups) != 3 || len(r.Rows) != 4 || len(r.Groups[1].Rows) != 2 {
		t.Fatal(r)
	}
	if r.Rows[0].Name != "Alex" || len(r.Rows[0].Matches) != 2 || r.Rows[0].Suggested != "" || r.Rows[1].Suggested != joID || r.Rows[2].Suggested != joID || r.Rows[3].Name != "Kate" || len(r.Rows[3].Matches) != 0 || r.Rows[3].Suggested != "" {
		t.Fatal(r.Rows)
	}
	req := sdd.ResolveActorsRequest{Target: r.Target, RequestID: "approve", Changes: []types.PinChange{
		{EntryID: firstWork, Name: "Jo", After: joID},
		{EntryID: firstWork, Name: "Alex", After: samID},
		{EntryID: secondWork, Name: "Joseph", After: joID},
	}}
	result, err := f.app.ResolveActors(ctx, f.identity, "example", req)
	if err != nil || result.Pins != 3 || result.Entries != 2 || result.Revision == r.Revision {
		t.Fatal(result, err)
	}
	if left := query(""); len(left.Rows) != 1 || left.Rows[0].Name != "Kate" {
		t.Fatal(left)
	}
	correction := query("s-tac-xyz")
	if correction.Entry == nil || correction.Entry.ID != firstWork || len(correction.Rows) != 3 || correction.Rows[0].Pin != samID || correction.Rows[0].Entry.Lead != "Body." {
		t.Fatal(correction)
	}
	fix := sdd.ResolveActorsRequest{Target: r.Target, RequestID: "correct", Changes: []types.PinChange{{EntryID: firstWork, Name: "Alex", Before: samID, After: joID}}}
	if _, err := f.app.ResolveActors(ctx, f.identity, "example", fix); err != nil {
		t.Fatal(err)
	}
	if retry, err := f.app.ResolveActors(ctx, f.identity, "example", req); err != nil || retry != result {
		t.Fatal(retry, err)
	}
	if got := query(firstWork).Rows[0].Pin; got != joID {
		t.Fatalf("retry undid correction: %s", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "participants: [Jo, Alex, Kate] # keep\nother: [123]\nactor_ids:") || !strings.HasSuffix(string(raw), "\n---\n\nBody.  \n\n") {
		t.Fatalf("unexpected entry %s: %v", raw, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
		t.Fatal(info, err)
	}
}

func TestResolveActorsRejectsInvalidBatch(t *testing.T) {
	f, _ := pinFixture(t)
	ctx := t.Context()
	review, err := f.app.ActorPins(ctx, f.identity, "example", sdd.ActorPinsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	valid := types.PinChange{EntryID: firstWork, Name: "Jo", After: joID}
	for name, invalid := range map[string]types.PinChange{
		"unrelated actor": {EntryID: secondWork, Name: "Joseph", After: samID},
		"stale":           {EntryID: secondWork, Name: "Joseph", Before: samID, After: joID},
		"missing field":   {EntryID: secondWork, Name: "Jo", After: joID},
		"role mismatch":   {EntryID: secondWork, Name: "Joseph", Role: true, After: joID},
		"duplicate":       valid,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.app.ResolveActors(ctx, f.identity, "example", sdd.ResolveActorsRequest{Target: review.Target, RequestID: name, Changes: []types.PinChange{valid, invalid}})
			var appErr *sdd.ApplicationError
			if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorGraphConflict {
				t.Fatal(err)
			}
		})
	}
	for _, target := range []sdd.MutationTarget{{Project: "other", Branch: "main"}, {Project: "example", Branch: "other"}, {Project: "example"}} {
		_, err := f.app.ResolveActors(ctx, f.identity, "example", sdd.ResolveActorsRequest{Target: target, RequestID: "denied", Changes: []types.PinChange{valid}})
		var appErr *sdd.ApplicationError
		if !errors.As(err, &appErr) || appErr.Code != sdd.ErrorWriteDenied {
			t.Fatal(err)
		}
	}
	if after, err := f.app.ActorPins(ctx, f.identity, "example", sdd.ActorPinsRequest{}); err != nil || after.Revision != review.Revision {
		t.Fatal(after, err)
	}
}

func TestResolveActorsRetriesFinalization(t *testing.T) {
	finalizer := &failOnceFinalizer{}
	f, _ := pinFixture(t, writeFixtureOptions{Finalizers: []sdd.MutationFinalizer{finalizer}})
	req := sdd.ResolveActorsRequest{Target: sdd.MutationTarget{Project: "example", Branch: "main"}, RequestID: "retry", Changes: []types.PinChange{{EntryID: firstWork, Name: "Jo", After: joID}}}
	if _, err := f.app.ResolveActors(t.Context(), f.identity, "example", req); err == nil || !strings.Contains(err.Error(), "finalizer failed once") {
		t.Fatal(err)
	}
	if result, err := f.app.ResolveActors(t.Context(), f.identity, "example", req); err != nil || result.Pins != 1 || finalizer.calls != 2 {
		t.Fatal(result, err)
	}
}

func TestActorPinsFromDependencyAndRoleOnCRLFEntry(t *testing.T) {
	const repo = "example.org/dep"
	dep, err := sdd.BuildSnapshot(t.Context(), sdd.SnapshotData{Project: repo, Revision: "r1", Entries: []sdd.EntryDocument{
		{LogicalPath: "2026/12/01-100000-s-prc-abc.md", Frontmatter: map[string]any{"type": "signal", "kind": "actor", "canonical": "Jo", "layer": "process"}, Body: "Jo."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f := newWriteFixture(t, writeFixtureOptions{Dependency: acquiredRuntime(t, repo, staticGraphStore{snapshot: dep}), Dependencies: []sdd.RepoID{repo}})
	const role = "20261202-100000-d-prc-rol"
	path := writePinEntry(t, f.graphDir, role, "layer: process")
	const original = "---\r\ntype: decision\r\nkind: role\r\nlayer: process\r\nactor: Jo\r\nparticipants: [Jo]\r\n---\r\n\r\nBody.\r\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	r, err := f.app.ActorPins(t.Context(), f.identity, "example", sdd.ActorPinsRequest{})
	if err != nil || len(r.Rows) != 2 || r.Rows[0].Role == r.Rows[1].Role {
		t.Fatal(r, err)
	}
	var changes []types.PinChange
	for _, row := range r.Rows {
		if row.Suggested != repo+":"+joID {
			t.Fatal(row)
		}
		changes = append(changes, types.PinChange{EntryID: row.Entry.ID, Name: row.Name, Role: row.Role, After: row.Suggested})
	}
	result, err := f.app.ResolveActors(t.Context(), f.identity, "example", sdd.ResolveActorsRequest{Target: r.Target, RequestID: "role", Changes: changes})
	if err != nil || result.Pins != 2 || result.Entries != 1 {
		t.Fatal(result, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Count(string(data), repo+":"+joID) != 2 || strings.Contains(strings.ReplaceAll(string(data), "\r\n", ""), "\n") {
		t.Fatalf("entry %q, err %v", data, err)
	}
}

type pinAccess struct {
	runtimeAccessResolver
	canWrite bool
}

func (a *pinAccess) ResolveProject(ctx context.Context, p sdd.Principal, id sdd.ProjectID, access sdd.Access) (*sdd.ProjectRuntime, error) {
	if access == sdd.AccessWrite && !a.canWrite {
		return nil, &sdd.ApplicationError{Code: sdd.ErrorWriteDenied}
	}
	return a.runtimeAccessResolver.ResolveProject(ctx, p, id, access)
}

type pinStore struct {
	staticGraphStore
	raw       []byte
	published int
}

func (s *pinStore) ReplaceDocuments(_ context.Context, request sdd.DocumentReplacements) (sdd.AppliedMutation, error) {
	if request.Revision != s.snapshot.Revision() || len(request.Paths) != 1 || request.Paths[0] != "2026/12/02-100000-s-tac-xyz.md" {
		return sdd.AppliedMutation{}, errors.New("unexpected replacement source")
	}
	next, err := request.Patch(request.Paths[0], s.raw)
	if err != nil {
		return sdd.AppliedMutation{}, err
	}
	s.raw = next
	s.published++
	return sdd.AppliedMutation{Project: s.snapshot.Project(), BatchID: request.ID, Revision: "r2", Batch: sdd.MutationBatch{ID: request.ID, Changes: []sdd.DocumentChange{{LogicalPath: request.Paths[0], CanonicalBytes: next}}}}, nil
}

func TestActorPinsUseAuthorizedBranchWithoutFilesystem(t *testing.T) {
	ctx := t.Context()
	raw := []byte("---\ntype: signal\nkind: fact\nlayer: tactical\nparticipants: [Jo]\n---\n\nOriginal.\n")
	work, err := sdd.ParseEntryDocument("2026/12/02-100000-s-tac-xyz.md", raw)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := sdd.BuildSnapshot(ctx, sdd.SnapshotData{Project: "example", Revision: "r1", Entries: []sdd.EntryDocument{
		work, {LogicalPath: "2026/12/01-100000-s-prc-abc.md", Frontmatter: map[string]any{"type": "signal", "kind": "actor", "canonical": "Jo", "layer": "process"}, Body: "Jo."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	store := &pinStore{staticGraphStore: staticGraphStore{snapshot: snapshot}, raw: raw}
	target := sdd.MutationTarget{Project: "example", Branch: "work"}
	releases := 0
	reader := acquiredReadStore{acquire: func(_ context.Context, q sdd.SnapshotReadQuery) (*sdd.AcquiredSnapshot, error) {
		if q.Branch != target.Branch {
			t.Fatalf("read branch %q", q.Branch)
		}
		return &sdd.AcquiredSnapshot{Snapshot: snapshot, Attachments: store, Release: func() error { releases++; return nil }}, nil
	}}
	runtime, err := sdd.NewProjectRuntime(sdd.ProjectRuntimeOptions{Project: sdd.ProjectRef{ID: target.Project}, DefaultBranch: "main", Graph: reader, Targets: sdd.FixedTargetAcquirer{Target: target, Graph: store}, LLM: llm.RunnerFunc(func(context.Context, llm.Request) (llm.Result, error) {
		t.Fatal("unexpected LLM call")
		return llm.Result{}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	access := &pinAccess{runtimeAccessResolver: runtimeAccessResolver{runtime: runtime}}
	app, err := sdd.NewApplication(sdd.ApplicationOptions{Access: access, Sessions: noSessionStore{}, StagedBlobs: noBlobStore{}})
	if err != nil {
		t.Fatal(err)
	}
	identity := sdd.RequestIdentity{Subject: "reader"}
	review, err := app.ActorPins(ctx, identity, target.Project, sdd.ActorPinsRequest{Branch: target.Branch})
	if err != nil || len(review.Rows) != 1 || review.Target != target || releases != 1 {
		t.Fatal(review, err, releases)
	}
	row := review.Rows[0]
	req := sdd.ResolveActorsRequest{Target: review.Target, RequestID: "approval", Changes: []types.PinChange{{EntryID: row.Entry.ID, Name: row.Name, Before: row.Pin, After: row.Suggested}}}
	if _, err := app.ResolveActors(ctx, identity, target.Project, req); err == nil || store.published != 0 {
		t.Fatal("read access allowed a write", err)
	}
	access.canWrite = true
	result, err := app.ResolveActors(ctx, identity, target.Project, req)
	if err != nil || result.Revision != "r2" || store.published != 1 || !strings.Contains(string(store.raw), joID) {
		t.Fatal(result, err, string(store.raw))
	}
}
