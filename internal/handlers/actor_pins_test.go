package handlers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
)

func TestResolveActorsPublishesOncePerBatch(t *testing.T) {
	const id = "20261202-100000-s-tac-xyz"
	failure := errors.New("publication failed")
	calls := 0
	h := handlers.ActorPinHandler{Publish: func(_ context.Context, paths []string, _ func(string, []byte) ([]byte, error)) error {
		calls++
		if len(paths) != 2 || paths[0] != "2026/12/02-100000-s-tac-xyz.md" {
			t.Fatal(paths)
		}
		return failure
	}}
	err := h.ResolveActors(t.Context(), command.ResolveActorsCmd{Changes: []model.PinChange{{EntryID: id, Name: "Jo"}, {EntryID: id, Name: "Alex"}, {EntryID: "20261202-110000-s-tac-two", Name: "Jo"}}})
	if !errors.Is(err, failure) || calls != 1 {
		t.Fatal(calls, err)
	}
}
