package handlers

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/model"
)

type ActorPinHandler struct {
	Graph   *model.Graph
	Publish func(ctx context.Context, paths []string, patch func(string, []byte) ([]byte, error)) error
}

func (h ActorPinHandler) ResolveActors(ctx context.Context, cmd command.ResolveActorsCmd) error {
	byPath := make(map[string][]model.PinChange)
	var paths []string
	for _, change := range cmd.Changes {
		if strings.ContainsAny(change.EntryID, "/\\\x00") {
			return fmt.Errorf("invalid entry ID %q", change.EntryID)
		}
		if _, err := model.ParseID(change.EntryID); err != nil {
			return err
		}
		rel, err := model.IDToRelPath(change.EntryID)
		if err != nil {
			return err
		}
		path := filepath.ToSlash(rel)
		if len(byPath[path]) == 0 {
			paths = append(paths, path)
		}
		byPath[path] = append(byPath[path], change)
	}
	return h.Publish(ctx, paths, func(path string, original []byte) ([]byte, error) {
		changes := byPath[path]
		if len(changes) == 0 {
			return nil, fmt.Errorf("unexpected entry path %q", path)
		}
		return h.Graph.ApplyPinChanges(original, changes)
	})
}
