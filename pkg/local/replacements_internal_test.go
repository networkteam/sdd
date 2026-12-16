package local

import (
	"os"
	"path/filepath"
	"testing"

	app "github.com/networkteam/sdd/pkg/application"
)

func TestInterruptedReplacementsRecoverBeforeReading(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFilesystemGraphStore(FilesystemGraphStoreOptions{Project: "example", GraphDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	const path = "2026/12/02-100000-s-tac-xyz.md"
	if err := root.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	old := []byte("---\ntype: signal\nlayer: tactical\nkind: fact\n---\nOriginal.\n")
	next := []byte("interrupted")
	journal := replacementJournal{ID: "interrupted", Documents: []undoDocument{{Path: path, Original: old, Mode: 0640, ReplacementBlob: app.GitBlobID(next)}}}
	if err := writeRecord(root, pendingReplacements, journal); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(path, next, 0640); err != nil {
		t.Fatal(err)
	}
	current, err := store.ReadDocument(t.Context(), path)
	if err != nil || string(current.Content) != string(old) {
		t.Fatal(current, err)
	}
}
