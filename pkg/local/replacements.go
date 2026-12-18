package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/model"
	app "github.com/networkteam/sdd/pkg/application"
)

const pendingReplacements = ".sdd-runtime/replacements.json"

type undoDocument struct {
	Path            string
	Original        []byte
	ReplacementBlob string
	Mode            fs.FileMode
}

type replacementJournal struct {
	ID        string
	Branch    string
	Documents []undoDocument
}

func validateReplacementPath(path string) error {
	id, err := model.RelPathToID(path)
	if err != nil {
		return err
	}
	if _, err := model.ParseID(id); err != nil {
		return err
	}
	rel, err := model.IDToRelPath(id)
	if err != nil {
		return err
	}
	if filepath.ToSlash(rel) != path {
		return fmt.Errorf("invalid replacement path %q", path)
	}
	return nil
}

func receiptPath(id string) string {
	return fmt.Sprintf(".sdd-runtime/replaced-%x.json", sha256.Sum256([]byte(id)))
}

func (s *FilesystemGraphStore) ReplaceDocuments(ctx context.Context, request app.DocumentReplacements) (_ app.AppliedMutation, err error) {
	var applied app.AppliedMutation
	if request.ID == "" || strings.ContainsAny(request.ID, "\n\r\x00") || len(request.Paths) == 0 || request.Patch == nil || request.Revision == "" {
		return applied, fmt.Errorf("invalid document replacement")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := s.lock()
	if err != nil {
		return applied, err
	}
	defer unlock(lock)
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return applied, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	applied = app.AppliedMutation{Project: s.project, BatchID: request.ID, Batch: app.MutationBatch{ID: request.ID, Message: request.Message}}
	if replay, found, err := s.replayReplacements(ctx, root, request, applied); err != nil || found {
		return replay, err
	}
	before, err := graphDirectoryRevision(s.dir)
	if err != nil {
		return applied, err
	}
	if request.Revision != before {
		return applied, &app.ApplicationError{Code: app.ErrorGraphConflict, Message: "graph changed during publication", Revision: before}
	}
	journal := replacementJournal{ID: request.ID}
	seen := map[string]bool{}
	for _, path := range request.Paths {
		if err := ctx.Err(); err != nil {
			return applied, err
		}
		if err := validateReplacementPath(path); err != nil {
			return applied, err
		}
		info, err := root.Lstat(path)
		if err != nil {
			return applied, err
		}
		if seen[path] || !info.Mode().IsRegular() {
			return applied, fmt.Errorf("expected a distinct regular entry: %s", path)
		}
		seen[path] = true
		raw, err := root.ReadFile(path)
		if err != nil {
			return applied, err
		}
		next, err := request.Patch(path, bytes.Clone(raw))
		if err != nil {
			return applied, err
		}
		if len(next) == 0 || bytes.Equal(raw, next) {
			return applied, fmt.Errorf("invalid replacement for %s", path)
		}
		journal.Documents = append(journal.Documents, undoDocument{Path: path, Original: raw, ReplacementBlob: app.GitBlobID(next), Mode: info.Mode().Perm()})
		applied.Batch.Changes = append(applied.Batch.Changes, app.DocumentChange{LogicalPath: path, CanonicalBytes: next})
	}
	var gitPaths []string
	if git := s.publicationGit; git != nil {
		journal.Branch = git.Branch
		gitPaths, err = git.cleanReplacementPaths(ctx, request.Paths)
		if err != nil {
			return applied, err
		}
	}
	if err := writeRecord(root, pendingReplacements, journal); err != nil {
		return applied, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, recoverReplacements(s.dir))
		} else {
			err = clearJournal(root)
		}
	}()
	for i, doc := range journal.Documents {
		current, err := root.ReadFile(doc.Path)
		if err != nil {
			return applied, err
		}
		if !bytes.Equal(current, doc.Original) {
			return applied, &app.ApplicationError{Code: app.ErrorGraphConflict, Message: "entry changed during publication: " + doc.Path}
		}
		if err := publishFileMode(ctx, root, doc.Path, bytes.NewReader(applied.Batch.Changes[i].CanonicalBytes), &doc.Mode); err != nil {
			return applied, err
		}
	}
	applied.Revision, err = graphDirectoryRevision(s.dir)
	if err != nil {
		return applied, err
	}
	if err := ctx.Err(); err != nil {
		return applied, err
	}
	after := applied.Revision
	if git := s.publicationGit; git != nil {
		if err := git.checkCheckout(ctx); err != nil {
			return applied, err
		}
		if err := verifyReplacements(root, journal.Documents); err != nil {
			return applied, err
		}
		timeout := git.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := git.commitPaths(ctx, applied, gitPaths); err != nil {
			return applied, err
		}
		applied.Revision, err = git.lookupTrailer(ctx, mutationTrailer(request.ID))
		if err != nil {
			return applied, err
		}
		if applied.Revision == "" {
			return applied, fmt.Errorf("missing Git publication trailer for %s", request.ID)
		}
	} else if err := writeRecord(root, receiptPath(request.ID), applied); err != nil {
		return applied, err
	}
	s.recordLineage(before, after)
	return applied, nil
}

func verifyReplacements(root *os.Root, docs []undoDocument) error {
	for _, doc := range docs {
		raw, err := root.ReadFile(doc.Path)
		if err != nil {
			return err
		}
		if app.GitBlobID(raw) != doc.ReplacementBlob {
			return &app.ApplicationError{Code: app.ErrorGraphConflict, Message: "entry changed during publication: " + doc.Path}
		}
	}
	return nil
}

func (f GitFinalizer) checkCheckout(ctx context.Context) error {
	branch, err := exec.CommandContext(ctx, "git", "-C", f.Checkout, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(branch)) != f.Branch {
		return fmt.Errorf("checkout no longer on branch %q", f.Branch)
	}
	return nil
}

func (f GitFinalizer) cleanReplacementPaths(ctx context.Context, paths []string) ([]string, error) {
	if err := f.checkCheckout(ctx); err != nil {
		return nil, err
	}
	var names []string
	for _, path := range paths {
		names = append(names, filepath.Join(f.GraphDir, filepath.FromSlash(path)))
	}
	args := append([]string{"-C", f.Checkout, "status", "--porcelain", "--"}, names...)
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("checking entry paths: %w", err)
	}
	if len(out) > 0 {
		return nil, fmt.Errorf("cannot commit pins over local edits:\n%s", out)
	}
	return names, nil
}

func writeRecord(root *os.Root, name string, record any) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return publishBytes(root, name, data)
}

func (s *FilesystemGraphStore) replayReplacements(ctx context.Context, root *os.Root, request app.DocumentReplacements, applied app.AppliedMutation) (app.AppliedMutation, bool, error) {
	if s.publicationGit == nil {
		data, err := root.ReadFile(receiptPath(request.ID))
		if errors.Is(err, fs.ErrNotExist) {
			return applied, false, nil
		}
		if err != nil {
			return applied, false, err
		}
		err = json.Unmarshal(data, &applied)
		return applied, true, err
	}
	rev, err := s.publicationGit.lookupTrailer(ctx, mutationTrailer(request.ID))
	if err != nil || rev == "" {
		return applied, false, err
	}
	applied.Revision = rev
	for _, path := range request.Paths {
		data, ok, err := s.publicationGit.readCommittedFile(ctx, rev, path)
		if err != nil {
			return applied, false, err
		}
		if !ok {
			return applied, false, fmt.Errorf("missing published entry %s at %s", path, rev)
		}
		applied.Batch.Changes = append(applied.Batch.Changes, app.DocumentChange{LogicalPath: path, CanonicalBytes: data})
	}
	return applied, true, nil
}

// The journal precedes the first rename. The Git trailer or receipt is the
// commit point, including when a process dies before dropping the journal.
func recoverReplacements(dir string) (err error) {
	raw, err := os.ReadFile(filepath.Join(dir, pendingReplacements))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal replacementJournal
	if err := json.Unmarshal(raw, &journal); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	committed := false
	if journal.Branch != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		git := GitFinalizer{Checkout: dir, Branch: journal.Branch}
		if err := git.checkCheckout(ctx); err != nil {
			return err
		}
		rev, err := git.lookupTrailer(ctx, mutationTrailer(journal.ID))
		if err != nil {
			return err
		}
		committed = rev != ""
	} else {
		_, err := root.Stat(receiptPath(journal.ID))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		committed = err == nil
	}
	if !committed {
		var failures []error
		for _, doc := range journal.Documents {
			if err := doc.restore(root); err != nil {
				failures = append(failures, err)
			}
		}
		if len(failures) > 0 {
			return errors.Join(failures...)
		}
	}
	return clearJournal(root)
}

func (doc undoDocument) restore(root *os.Root) error {
	if err := validateReplacementPath(doc.Path); err != nil {
		return err
	}
	current, err := root.ReadFile(doc.Path)
	if err != nil {
		return err
	}
	if bytes.Equal(current, doc.Original) {
		return nil
	}
	if app.GitBlobID(current) != doc.ReplacementBlob {
		return fmt.Errorf("cannot restore externally edited entry %s", doc.Path)
	}
	return publishFileMode(context.Background(), root, doc.Path, bytes.NewReader(doc.Original), &doc.Mode)
}

func clearJournal(root *os.Root) error {
	if err := root.Remove(pendingReplacements); err != nil {
		return err
	}
	return syncRootDir(root, ".sdd-runtime")
}
