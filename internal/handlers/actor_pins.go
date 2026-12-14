package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/model"
)

func (h *Handler) ResolveActors(ctx context.Context, cmd command.ResolveActorsCmd) error {
	if len(cmd.Changes) == 0 {
		return nil
	}
	graph, err := h.reader.CurrentGraph(h.graphDir)
	if err != nil {
		return err
	}
	originals := map[string]string{}
	files := map[string]string{}
	var paths []string
	for _, c := range cmd.Changes {
		if err := graph.CheckPinChange(c); err != nil {
			return err
		}
		rel, err := model.IDToRelPath(c.EntryID)
		if err != nil {
			return err
		}
		path := filepath.Join(h.graphDir, rel)
		raw, ok := files[path]
		if !ok {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			paths = append(paths, path)
			raw = string(data)
			originals[path] = raw
		}
		patched, err := model.PatchActorPin(raw, c)
		if err != nil {
			return fmt.Errorf("patching %s: %w", c.EntryID, err)
		}
		files[path] = patched
	}
	if checker, ok := h.committer.(interface {
		CheckCleanPaths(context.Context, ...string) error
	}); ok {
		if err := checker.CheckCleanPaths(ctx, paths...); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, path := range paths {
		if err := replaceEntry(path, originals[path], files[path]); err != nil {
			return err
		}
	}
	if h.committer != nil {
		return h.committer.Commit(fmt.Sprintf("sdd: resolve actor pins on %d entries", len(paths)), paths...)
	}
	return nil
}

func replaceEntry(path, original, patched string) (err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular entry file: %s", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".actor-pin-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	_, writeErr := tmp.WriteString(patched)
	if err = errors.Join(writeErr, tmp.Chmod(info.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(current) != original {
		return fmt.Errorf("entry changed during pinning: %s", path)
	}
	return os.Rename(tmp.Name(), path)
}
