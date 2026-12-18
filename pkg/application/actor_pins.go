package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/application/types"
)

type ActorPinsRequest struct {
	Branch string
	// EntryID includes existing pins on this entry for correction.
	// Empty selects unpinned fields across the graph, including undeclared names.
	EntryID string
}

type ActorPinsResult struct {
	Project  ProjectRef
	Revision string
	Target   MutationTarget
	types.PinReview
}

func (a *Application) ActorPins(ctx context.Context, identity RequestIdentity, project ProjectID, request ActorPinsRequest) (ActorPinsResult, error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ActorPinsResult{}, err
	}
	target := MutationTarget{Project: runtime.Project().ID, Branch: request.Branch}
	if request.Branch != "" || runtime.options.Base != nil || runtime.options.DefaultBranch != "" {
		target, err = resolveMutationTarget(ctx, runtime, target)
		if err != nil {
			return ActorPinsResult{}, err
		}
	}
	branch := request.Branch
	if runtime.options.Base != nil {
		branch = target.Branch
	}
	base, runtime, err := readMaterializedSnapshot(ctx, runtime, branch)
	if err != nil {
		return ActorPinsResult{}, err
	}
	if base.Project() != target.Project {
		return ActorPinsResult{}, &ApplicationError{Code: ErrorReadDenied, Message: "actor pin snapshot belongs to another project"}
	}
	snapshot, err := a.snapshotWithDependenciesFrom(ctx, identity, runtime, base)
	if err != nil {
		return ActorPinsResult{}, err
	}
	review, err := snapshot.finder.ActorPins(query.ActorPinsQuery{EntryID: request.EntryID})
	if err != nil {
		return ActorPinsResult{}, &ApplicationError{Code: ErrorInvalidArgument, Message: err.Error(), Cause: err}
	}
	return ActorPinsResult{Project: runtime.Project(), Revision: snapshot.Revision(), Target: target, PinReview: review}, nil
}

type ResolveActorsRequest struct {
	Target MutationTarget
	// RequestID identifies one approval. Generate a fresh ID for a new
	// approval and reuse the exact request after an uncertain result.
	RequestID string
	Changes   []types.PinChange
}

type ResolveActorsResult struct {
	Revision string
	Pins     int
	Entries  int
}

func (a *Application) ResolveActors(ctx context.Context, identity RequestIdentity, project ProjectID, request ResolveActorsRequest) (result ResolveActorsResult, err error) {
	principal, runtime, err := a.resolve(ctx, identity, project, AccessWrite)
	if err != nil {
		return result, err
	}
	target := request.Target
	if err := target.Validate(runtime.Project().ID); err != nil {
		return result, err
	}
	if strings.TrimSpace(request.RequestID) == "" || len(request.Changes) == 0 {
		return result, &ApplicationError{Code: ErrorInvalidArgument, Message: "actor resolution requires a request ID and at least one change"}
	}
	acquired, err := runtime.acquire(ctx, target)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, acquired.Release()) }()
	store, ok := acquired.Graph.(ReplacementStore)
	if !ok {
		return result, fmt.Errorf("atomic document replacement is not configured for project %s", target.Project)
	}
	source := *runtime
	source.options.Graph = acquired.Graph
	snapshot, err := a.snapshotWithDependencies(ctx, identity, &source)
	if err != nil {
		return result, err
	}
	if snapshot.Project() != target.Project {
		return result, &ApplicationError{Code: ErrorWriteDenied, Message: "actor resolution snapshot belongs to another project"}
	}
	encoded, err := json.Marshal(struct {
		Subject string
		ResolveActorsRequest
	}{principal.Subject, request})
	if err != nil {
		return result, err
	}
	id := fmt.Sprintf("actor-pins:v1:%x", sha256.Sum256(encoded))
	handler := handlers.ActorPinHandler{Graph: snapshot.graph}
	handler.Publish = func(ctx context.Context, paths []string, patch func(string, []byte) ([]byte, error)) error {
		applied, err := store.ReplaceDocuments(ctx, DocumentReplacements{
			ID: id, Revision: snapshot.Revision(), Paths: paths, Patch: patch,
			Message: fmt.Sprintf("sdd: resolve actor pins on %d entries", len(paths)),
		})
		if err != nil {
			return err
		}
		if applied.Project != target.Project || applied.BatchID != id || applied.Revision == "" || len(applied.Batch.Changes) != len(paths) {
			return fmt.Errorf("invalid actor pin publication for project %s", target.Project)
		}
		for _, f := range acquired.Finalizers {
			if err := f.Finalize(ctx, applied); err != nil {
				return fmt.Errorf("completing actor pin publication (%s): %w", f.Name(), err)
			}
		}
		result = ResolveActorsResult{Revision: applied.Revision, Pins: len(request.Changes), Entries: len(paths)}
		return nil
	}
	err = handler.ResolveActors(ctx, command.ResolveActorsCmd{Changes: request.Changes})
	if errors.Is(err, model.ErrPinConflict) {
		err = &ApplicationError{Code: ErrorGraphConflict, Message: err.Error(), Cause: err}
	}
	return result, err
}
