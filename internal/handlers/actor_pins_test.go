package handlers_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
)

func TestResolveActorsValidatesWholeBatchBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	const actor = "20261201-100000-s-prc-abc"
	const id = "20261202-100000-s-tac-xyz"
	write := func(id, raw string) string {
		t.Helper()
		rel, err := model.IDToRelPath(id)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(raw), 0640); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(actor, "---\ntype: signal\nkind: actor\ncanonical: Jo\nlayer: process\n---\n\nJo.\n")
	header := "---\ntype: signal\nlayer: tactical\nkind: fact\nparticipants: [Jo] # keep\nother: [123]"
	body := "\n---\n\nBody.  \n\n"
	path := write(id, header+body)
	check := func(want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("got %q, err %v", data, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("mode changed: %v, %v", info, err)
		}
	}
	h := handlers.New(handlers.Options{GraphDir: dir, Reader: finders.New(finders.Options{Config: &model.PerRepoConfig{}})})
	change := model.PinChange{EntryID: id, Name: "Jo", After: actor}
	stale := change
	stale.Name = "Pat"
	if err := h.ResolveActors(t.Context(), command.ResolveActorsCmd{Changes: []model.PinChange{change, stale}}); err == nil {
		t.Fatal("accepted a stale batch")
	}
	check(header + body)
	cmd := command.ResolveActorsCmd{Changes: []model.PinChange{change}}
	if err := h.ResolveActors(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	want := header + "\nactor_ids:\n    \"Jo\": \"" + actor + "\"" + body
	check(want)
	if err := h.ResolveActors(t.Context(), cmd); err == nil {
		t.Fatal("accepted a stale pin")
	}
	check(want)
}
