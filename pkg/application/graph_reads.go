package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/application/types"
)

// Changes reports what changed in the local graph between two revisions. It
// compares the two snapshots as given and does not check that From precedes
// To on one history; swapped or unrelated revisions yield a meaningless diff.
func (a *Application) Changes(ctx context.Context, identity RequestIdentity, project ProjectID, request ChangesRequest) (result ChangesResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ChangesResult{}, err
	}
	if request.From == "" {
		return ChangesResult{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: changes require a from revision"}
	}
	from, err := acquireRevision(ctx, runtime, request.Branch, request.From)
	if err != nil {
		return ChangesResult{}, err
	}
	defer from.releaseInto(&err)
	to, err := acquireRevision(ctx, runtime, request.Branch, request.To)
	if err != nil {
		return ChangesResult{}, err
	}
	defer to.releaseInto(&err)
	diff := model.DiffGraphs(from.snapshot.graph, to.snapshot.graph)
	if err := checkChangesSize(diff); err != nil {
		return ChangesResult{}, err
	}
	return ChangesResult{
		Project: runtime.options.Project, From: from.snapshot.Revision(), To: to.snapshot.Revision(),
		Added: diff.Added, StatusChanged: diff.StatusChanged, SummaryChanged: diff.SummaryChanged,
	}, nil
}

// ListEntries pages a filtered, time-ordered listing of the local graph and
// the selected dependency repos.
func (a *Application) ListEntries(ctx context.Context, identity RequestIdentity, project ProjectID, request ListEntriesRequest) (result ListEntriesResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ListEntriesResult{}, err
	}
	if err := checkListLimits(request); err != nil {
		return ListEntriesResult{}, err
	}
	if request.Limit == 0 {
		request.Limit = DefaultListLimit
	}
	filter, err := listFilter(request)
	if err != nil {
		return ListEntriesResult{}, err
	}
	selected, err := acquireRevision(ctx, runtime, request.Branch, request.Revision)
	if err != nil {
		return ListEntriesResult{}, err
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	members := []model.ListMember{{Graph: selected.snapshot.graph}}
	repos, reach, err := a.selectedDependencies(ctx, identity, runtime, request.Repos, request.AllRepos)
	if err != nil {
		return ListEntriesResult{}, err
	}
	for _, repoID := range repos {
		dependency, err := reach.member(repoID)
		if err != nil {
			return ListEntriesResult{}, err
		}
		member, err := reach.view(dependency, "")
		if err != nil {
			return ListEntriesResult{}, err
		}
		members = append(members, model.ListMember{Graph: member.snapshot.graph, Repo: repoID})
	}
	list := model.ListEntries(members, filter, request.NewestFirst)
	page := list.Page(request.Offset, request.Limit)
	entries := make([]types.GraphEntry, len(page))
	for i, item := range page {
		entries[i] = item.Owner.StructuredEntry(item.Entry, item.Repo, false)
	}
	return ListEntriesResult{
		Project: runtime.options.Project, Revision: selected.snapshot.Revision(),
		Total: len(list.Entries), Entries: entries, Facets: list.Facets,
	}, nil
}

// acquireRevision acquires the branch's current revision, or exactly revision
// when given. A store's ErrRevisionUnavailable becomes ErrorRevisionUnavailable;
// every other failure passes through.
func acquireRevision(ctx context.Context, runtime *ProjectRuntime, branch, revision string) (*readSnapshotSelection, error) {
	selected, err := acquireSnapshotSelection(ctx, runtime, SnapshotReadQuery{Branch: branch, ExactRevision: revision})
	if err != nil && revision != "" && errors.Is(err, ErrRevisionUnavailable) {
		return nil, &ApplicationError{Code: ErrorRevisionUnavailable, Message: fmt.Sprintf("sdd: revision %s is unavailable", revision), Revision: revision, Cause: err}
	}
	return selected, err
}

func listFilter(request ListEntriesRequest) (model.EntryListFilter, error) {
	graph, err := graphFilter(request.Filter)
	if err != nil {
		return model.EntryListFilter{}, err
	}
	terms, err := model.CompileSearchTerms(request.Terms)
	if err != nil {
		return model.EntryListFilter{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: " + err.Error(), Cause: err}
	}
	return model.EntryListFilter{Graph: graph, Terms: terms, IncludeEmbedded: request.IncludeEmbedded}, nil
}
