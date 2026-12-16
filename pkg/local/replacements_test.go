package local_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	sdd "github.com/networkteam/sdd/pkg/application"
)

func TestReplaceDocumentsGitBatch(t *testing.T) {
	repo := newGitRepository(t)
	const graph = ".sdd/graph/"
	paths := []string{"2026/12/02-100000-s-tac-xyz.md", "2026/12/02-110000-s-tac-two.md"}
	const original = "---\ntype: signal\nkind: fact\nlayer: tactical\n---\n\nOriginal.\n"
	for _, path := range paths {
		repo.write(graph+path, original)
	}
	repo.git("add", "--", graph)
	repo.git("commit", "-m", "test: seed entries")
	repo.write("README", "keep staged\n")
	repo.git("add", "README")
	store := repo.graphStore()
	ctx := t.Context()
	snapshot, err := store.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	request := sdd.DocumentReplacements{ID: "pin-batch", Revision: snapshot.Revision(), Paths: paths, Message: "sdd: resolve actor pins", Patch: func(_ string, raw []byte) ([]byte, error) {
		return bytes.Replace(raw, []byte("Original"), []byte("New"), 1), nil
	}}
	restore := repo.failCommits()
	if _, err := store.ReplaceDocuments(ctx, request); err == nil || !strings.Contains(err.Error(), "git finalizer commit") {
		t.Fatal(err)
	}
	if status := repo.git("status", "--porcelain", "--", graph+paths[0], graph+paths[1]); status != "" {
		t.Fatalf("partial publication: %s", status)
	}
	restore()
	applied, err := store.ReplaceDocuments(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Revision != repo.git("rev-parse", "HEAD") || len(applied.Batch.Changes) != 2 {
		t.Fatal(applied)
	}
	if err := repo.finalizer().Finalize(ctx, applied); err != nil {
		t.Fatal(err)
	}
	request.Patch = func(string, []byte) ([]byte, error) { t.Fatal("retried a published edit"); return nil, nil }
	replay, err := repo.graphStore().ReplaceDocuments(ctx, request)
	if err != nil || replay.Revision != applied.Revision || len(replay.Batch.Changes) != 2 {
		t.Fatal(replay, err)
	}
	if got := repo.git("log", "--grep=SDD-Mutation: pin-batch", "--format=%H"); got != applied.Revision {
		t.Fatal(got)
	}
	if staged := repo.git("diff", "--cached", "--name-only"); staged != "README" {
		t.Fatal(staged)
	}
	for _, path := range paths {
		if !strings.Contains(repo.git("show", "HEAD:"+graph+path), "New.") {
			t.Fatal(path)
		}
	}
	request.ID = "different"
	if _, err := store.ReplaceDocuments(ctx, request); err == nil {
		t.Fatal("accepted a stale snapshot")
	} else {
		var conflict *sdd.ApplicationError
		if !errors.As(err, &conflict) || conflict.Code != sdd.ErrorGraphConflict {
			t.Fatal(err)
		}
	}
	repo.write(graph+paths[1], "local edits\n")
	current, err := store.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	request.Revision = current.Revision()
	request.Patch = func(_ string, raw []byte) ([]byte, error) { return append(raw, '!'), nil }
	if _, err := store.ReplaceDocuments(ctx, request); err == nil || !strings.Contains(err.Error(), "local edits") {
		t.Fatal(err)
	}
	if diff := repo.git("diff", "--name-only"); diff != graph+paths[1] {
		t.Fatal(diff)
	}
}
