package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/networkteam/sdd/internal/bundledskills"
	"github.com/networkteam/sdd/internal/engine"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/application/types"
)

// Clock is the application's time source, replaceable for tests.
type Clock interface{ Now() time.Time }

// ClockFunc adapts a function to Clock.
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

// ApplicationOptions composes the application. Sessions and staged blobs are
// scaffolding of the composition as a whole, keyed by session ID and
// namespaced by subject, not of any project (d-cpt-yjc); a nil Clock is the
// system clock.
type ApplicationOptions struct {
	Access      AccessResolver
	Sessions    SessionStore
	StagedBlobs StagedBlobStore
	Clock       Clock
	// PrepareSearch runs once after authorized semantic-search snapshots are
	// selected. nil preserves SyncMode preparation. Returning nil claims no
	// coverage; SDD reads publication afterwards. Callback failures propagate.
	PrepareSearch func(context.Context, SearchTarget) error
	// EntrySuffix supplies the random part of a new entry ID; nil draws it
	// from the system's randomness (d-cpt-t8i).
	EntrySuffix func(length int) (string, error)
}

// Application resolves current access and dispatches protocol-neutral SDD
// operations. Every method resolves identity and project afresh; a
// session-addressed method resolves the session's home project from the
// session's own record.
type Application struct {
	access        AccessResolver
	sessions      SessionStore
	blobs         StagedBlobStore
	clock         Clock
	prepareSearch func(context.Context, SearchTarget) error
	entrySuffix   func(length int) (string, error)
}

func NewApplication(options ApplicationOptions) (*Application, error) {
	if options.Access == nil {
		return nil, fmt.Errorf("sdd: AccessResolver is required")
	}
	if options.Sessions == nil {
		return nil, fmt.Errorf("sdd: SessionStore is required")
	}
	if options.StagedBlobs == nil {
		return nil, fmt.Errorf("sdd: StagedBlobStore is required")
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	suffix := options.EntrySuffix
	if suffix == nil {
		suffix = model.RandomSuffix
	}
	return &Application{
		access:        options.Access,
		sessions:      legacyEndStore{options.Sessions},
		blobs:         options.StagedBlobs,
		clock:         clock,
		prepareSearch: options.PrepareSearch,
		entrySuffix:   suffix,
	}, nil
}

func (a *Application) now() time.Time { return a.clock.Now() }

func (a *Application) Info(ctx context.Context, identity RequestIdentity, project ProjectID, request InfoRequest) (InfoResult, error) {
	result, err := a.infoForBranch(ctx, identity, project, request.Branch)
	return result, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
}

func (a *Application) infoForBranch(ctx context.Context, identity RequestIdentity, project ProjectID, branch string) (InfoResult, error) {
	principal, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return InfoResult{}, err
	}
	_, runtime, err = readMaterializedSnapshot(ctx, runtime, branch)
	if err != nil {
		return InfoResult{}, err
	}
	return a.infoFromRuntime(ctx, principal, runtime)
}

func (a *Application) infoFromRuntime(ctx context.Context, principal Principal, runtime *ProjectRuntime) (InfoResult, error) {
	search := "text"
	if runtime.options.Embedder != nil && runtime.options.SearchIndex != nil {
		search = "vector,text"
	}
	participant, err := a.participantFor(ctx, principal, runtime)
	if err != nil {
		return InfoResult{}, err
	}
	return InfoResult{
		Project: runtime.options.Project, Participant: participant, Language: runtime.options.Language,
		Search: search,
	}, nil
}

// participantFor resolves the participant the principal appears as in the
// resolved project.
func (a *Application) participantFor(ctx context.Context, principal Principal, runtime *ProjectRuntime) (string, error) {
	participant, err := a.access.ResolveParticipant(ctx, principal, runtime.options.Project.ID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(participant), nil
}

// Projects lists the projects the request's principal can reach, with
// per-project access. It resolves no project: it is the read a shell needs
// before a project is chosen (d-tac-1z6).
func (a *Application) Projects(ctx context.Context, identity RequestIdentity) (ProjectList, error) {
	principal, err := a.resolvePrincipal(ctx, identity)
	if err != nil {
		return ProjectList{}, err
	}
	return a.access.ListProjects(ctx, principal)
}

func (a *Application) Vocabulary(ctx context.Context, identity RequestIdentity, project ProjectID) (string, error) {
	info, err := a.Info(ctx, identity, project, InfoRequest{})
	if err != nil {
		return "", err
	}
	if info.Language == "" {
		return "", nil
	}
	locale := strings.ToLower(info.Language)
	base := locale
	if index := strings.IndexAny(base, "-_"); index >= 0 {
		base = base[:index]
	}
	if base == "en" {
		return "", nil
	}
	for _, candidate := range []string{locale, base} {
		body, readErr := bundledskills.ReadReference("sdd", "references/vocabulary-"+candidate+".md")
		if readErr == nil {
			return strings.TrimSpace(string(body)), nil
		}
		if candidate == base {
			break
		}
	}
	return fmt.Sprintf("(configured graph language %q has no bundled vocabulary reference — render user-facing terms in English canonical form; adding references/vocabulary-%s.md is a framework-level contribution)", info.Language, base), nil
}

// Lint runs the categorized lint providers over the project's graph — the
// composition-root lint query (d-cpt-xc3): shells render the findings by
// category and derive their exit state from LintResult.Errors alone. Index
// findings need shell-resolved inputs (IndexLintQuery) and stay a shell
// concern.
func (a *Application) Lint(ctx context.Context, identity RequestIdentity, project ProjectID, request types.LintQuery) (result *types.LintResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return nil, err
	}
	selected, err := acquireSnapshotForReadBranch(ctx, runtime, "")
	if err != nil {
		return nil, err
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	registry, err := ProcedureRegistry()
	if err != nil {
		return nil, err
	}
	finder := finders.New(finders.Options{
		Config:            &model.PerRepoConfig{Dependencies: runtime.options.Dependencies},
		ProcedureRegistry: registry,
	})
	return finder.OnGraph(selected.snapshot.graph).Lint(request)
}

func (a *Application) View(ctx context.Context, identity RequestIdentity, project ProjectID, request ViewRequest) (result ViewResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ViewResult{}, err
	}
	selected, err := acquireSnapshotForReadBranch(ctx, runtime, request.Branch)
	if err != nil {
		return ViewResult{}, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	snapshot, err := a.snapshotWithDependencyPolicy(ctx, identity, runtime, selected.snapshot, false)
	if err != nil {
		return ViewResult{}, err
	}
	return a.viewFromSnapshot(ctx, identity, runtime, snapshot, request)
}

func (a *Application) viewFromSnapshot(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime, snapshot *Snapshot, request ViewRequest) (ViewResult, error) {
	layout, err := query.ParseLayout(request.Layout)
	if err != nil {
		return ViewResult{}, err
	}
	layout, err = query.ExpandMacros(layout)
	if err != nil {
		return ViewResult{}, err
	}
	viewResult, err := snapshot.finder.View(query.ViewQuery{Layout: layout, Budget: request.Budget})
	if err != nil {
		return ViewResult{}, err
	}
	var rendered bytes.Buffer
	presenters.RenderView(&rendered, viewResult)
	// Matched count is a read-side fact owned by the finder; sum it across the
	// local graph and every queried dependency so "empty" means nothing
	// rendered anywhere, not just an empty rendered string (which is also false
	// once a repo header prints).
	matched := viewResult.MatchedCount()
	repos, reach, err := a.selectedDependencies(ctx, identity, runtime, request.Repos, request.AllRepos)
	if err != nil {
		return ViewResult{}, err
	}
	for _, repoID := range repos {
		dependency, err := reach.member(repoID)
		if err != nil {
			return ViewResult{}, err
		}
		member, err := reach.view(dependency, "")
		if err != nil {
			return ViewResult{}, err
		}
		memberResult, err := member.snapshot.finder.View(query.ViewQuery{Layout: layout})
		if err != nil {
			return ViewResult{}, err
		}
		matched += memberResult.MatchedCount()
		fmt.Fprintf(&rendered, "\n── repo: %s ──\n", repoID)
		presenters.RenderView(&rendered, memberResult)
	}
	// When a participant filter matched nothing, name the participants the
	// local graph knows: participant() resolves names, so an
	// empty result usually means a wrong spelling rather than genuinely no
	// work. Only the local graph's names are offered (the useful hint).
	var knownParticipants []string
	if matched == 0 && layout.UsesFunction("participant") {
		knownParticipants = snapshot.graph.AllParticipants()
	}
	return ViewResult{
		Project:           runtime.options.Project,
		Sections:          strings.TrimRight(rendered.String(), "\n"),
		MatchedCount:      matched,
		KnownParticipants: knownParticipants,
	}, nil
}

func (a *Application) Show(ctx context.Context, identity RequestIdentity, project ProjectID, request ShowRequest) (result ShowResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ShowResult{}, err
	}
	if len(request.IDs) == 0 {
		return ShowResult{}, fmt.Errorf("sdd: at least one entry ID is required")
	}
	if err := checkShowLimits(request); err != nil {
		return ShowResult{}, err
	}
	selected, err := acquireRevision(ctx, runtime, request.Branch, request.Revision)
	if err != nil {
		return ShowResult{}, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	local := selected.snapshot
	snapshot, err := a.snapshotWithDependenciesFrom(ctx, identity, runtime, local)
	if err != nil {
		return ShowResult{}, err
	}
	return showFromSnapshot(runtime, snapshot, request)
}

func showFromSnapshot(runtime *ProjectRuntime, snapshot *Snapshot, request ShowRequest) (ShowResult, error) {
	up, down := request.UpDepth, request.DownDepth
	if up < 0 || down < 0 {
		return ShowResult{}, fmt.Errorf("sdd: show depths cannot be negative")
	}
	showResult, err := snapshot.finder.Show(query.ShowQuery{IDs: request.IDs, UpDepth: up, DownDepth: down, Budget: request.Budget, UpPage: request.UpstreamPage, DownPage: request.DownstreamPage, OmitMissing: request.OmitMissing})
	var notFound *model.EntryNotFoundError
	if errors.As(err, &notFound) {
		return ShowResult{}, &ApplicationError{Code: ErrorEntryNotFound, Message: notFound.Error(), EntryID: notFound.ID, Cause: err}
	}
	if err != nil {
		return ShowResult{}, err
	}
	show := ShowResult{Project: runtime.options.Project, Entries: showResult.Structured(), Revision: snapshot.Revision(), Missing: showResult.Missing}
	for _, group := range showResult.Groups {
		if group.Primary != nil {
			if group.PrimaryID != "" {
				show.FullIDs = append(show.FullIDs, group.PrimaryID)
			} else {
				show.FullIDs = append(show.FullIDs, group.Primary.ID)
			}
		}
		for _, items := range [][]model.ShowTreeItem{group.Upstream, group.Downstream} {
			for _, item := range items {
				if item.Entry != nil {
					show.SummaryIDs = append(show.SummaryIDs, item.NodeID())
				}
			}
		}
	}
	return show, nil
}

func (a *Application) Search(ctx context.Context, identity RequestIdentity, project ProjectID, request SearchRequest) (result SearchResult, err error) {
	if !request.SyncMode.Valid() {
		return SearchResult{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: search synchronization mode is required: none, local, or all"}
	}
	if err := checkSearchLimits(request); err != nil {
		return SearchResult{}, err
	}
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return SearchResult{}, err
	}
	selected, err := acquireSnapshotForSearch(ctx, runtime, request.Branch, request.IncludesRevision)
	if err != nil {
		return SearchResult{}, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	snapshot, err := a.snapshotWithDependencyPolicy(ctx, identity, runtime, selected.snapshot, false)
	if err != nil {
		return SearchResult{}, err
	}
	selected.snapshot = snapshot
	filter, err := graphFilter(request.Filter)
	if err != nil {
		return SearchResult{}, err
	}
	includeSuperseded := request.IncludeSuperseded || slices.Contains(filter.Statuses, model.StatusSupersededBy)
	q := query.SearchQuery{
		SyncMode: request.SyncMode,
		Terms:    request.Terms, Phrase: request.Phrase, Filter: filter,
		IncludeSuperseded: includeSuperseded, Limit: request.Limit, MaxCitationsPerEntry: request.MaxCitations,
	}
	members := []*searchTargetMember{{runtime: runtime, selected: selected}}
	target := SearchTarget{state: &searchTargetState{members: members, mode: request.SyncMode}}
	defer target.state.closed.Store(true)
	repos, reach, err := a.selectedDependencies(ctx, identity, runtime, request.Repos, request.AllRepos)
	if err != nil {
		return SearchResult{}, err
	}
	for _, repoID := range repos {
		dependency, err := reach.member(repoID)
		if err != nil {
			return SearchResult{}, err
		}
		member, err := acquireSnapshotForSearch(ctx, dependency, "", "")
		if err != nil {
			return SearchResult{}, err
		}
		defer member.releaseInto(&err)
		target.state.members = append(target.state.members, &searchTargetMember{runtime: member.runtime, selected: member, repoID: repoID})
	}
	searchResult, coverage, err := a.searchTarget(ctx, target, q)
	if err != nil {
		return SearchResult{}, err
	}

	sort.SliceStable(searchResult.Entries, func(i, j int) bool { return searchResult.Entries[i].Score > searchResult.Entries[j].Score })
	search := SearchResult{Project: runtime.options.Project, Coverage: coverage, Revision: snapshot.Revision()}
	for _, member := range coverage {
		if !member.Complete {
			search.Notice = "Search indexing is incomplete for the selected snapshots. Available matches are shown; retry later."
			break
		}
	}
	// Every member graph carries the embedded entries, which keep one bare
	// display ID; the best-ranked copy stands for them all.
	listed := map[string]bool{}
	for _, entry := range searchResult.Entries {
		if len(search.Hits) == q.EffectiveLimit() {
			break
		}
		if entry.Entry == nil {
			continue
		}
		hit := entry.Structured()
		if listed[hit.Entry.DisplayID] {
			continue
		}
		listed[hit.Entry.DisplayID] = true
		search.EntryIDs = append(search.EntryIDs, hit.Entry.DisplayID)
		search.Hits = append(search.Hits, hit)
	}
	return search, nil
}

type readSnapshotSelection struct {
	snapshot *Snapshot
	store    GraphStore
	runtime  *ProjectRuntime
	release  func() error
	branch   string
}

// Empty branch keeps current read authority, independently of write routing.
func acquireSnapshotForReadBranch(ctx context.Context, runtime *ProjectRuntime, branch string) (*readSnapshotSelection, error) {
	return acquireSnapshotSelection(ctx, runtime, SnapshotReadQuery{Branch: branch})
}

func (s *readSnapshotSelection) releaseInto(errp *error) {
	if s == nil || s.release == nil {
		return
	}
	release := s.release
	s.release = nil
	if releaseErr := snapshotRelease(release); releaseErr != nil {
		*errp = errors.Join(*errp, fmt.Errorf("releasing read target %s: %w", s.branch, releaseErr))
	}
}

func (a *Application) ReadAttachment(ctx context.Context, identity RequestIdentity, project ProjectID, request ReadAttachmentRequest) (result ReadAttachmentResult, err error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ReadAttachmentResult{}, err
	}
	selected, err := acquireSnapshotForReadBranch(ctx, runtime, request.Branch)
	if err != nil {
		return ReadAttachmentResult{}, withSessionBindingTargetError(request.Branch, request.BranchFromSession, err)
	}
	defer selected.releaseInto(&err)
	runtime = selected.runtime
	entryID := request.EntryID
	if repoID, memberID, qualified := model.SplitCrossRepoID(request.EntryID); qualified {
		dependency, depErr := a.dependency(ctx, identity, runtime, repoID)
		if depErr != nil {
			return ReadAttachmentResult{}, depErr
		}
		member, depErr := acquireSnapshotForReadBranch(ctx, dependency, "")
		if depErr != nil {
			return ReadAttachmentResult{}, depErr
		}
		defer member.releaseInto(&err)
		selected = member
		entryID = memberID
	}
	snapshot := selected.snapshot
	entry, ok := snapshot.graph.ByID[entryID]
	if !ok {
		return ReadAttachmentResult{}, fmt.Errorf("entry not found: %s", entryID)
	}
	page, err := selected.store.ReadAttachmentPage(ctx, entryID, request.Filename, request.Offset, request.MaxBytes)
	if err != nil {
		return ReadAttachmentResult{}, err
	}
	available := make([]string, 0, len(entry.Attachments))
	for _, attachment := range entry.Attachments {
		available = append(available, filepath.Base(attachment))
	}
	return ReadAttachmentResult{Project: runtime.options.Project, Page: page, Available: available}, nil
}

func (a *Application) Procedures(ctx context.Context, identity RequestIdentity, project ProjectID, _ ProcedureListRequest) (ProcedureListResult, error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return ProcedureListResult{}, err
	}
	snapshot, _, err := readMaterializedSnapshot(ctx, runtime, "")
	if err != nil {
		return ProcedureListResult{}, err
	}
	return ProcedureListResult{Project: runtime.options.Project, Procedures: renderProcedureList(snapshot.graph)}, nil
}

func renderParticipantNames(local string, graph *model.Graph) string {
	var lines []string
	if local != "" {
		lines = append(lines, "Local participant: "+local)
	}
	for _, actor := range graph.ActiveActorHeads() {
		line := "- " + actor.Canonical
		if len(actor.Aliases) > 0 {
			line += " (aliases: " + strings.Join(actor.Aliases, ", ") + ")"
		}
		lines = append(lines, line)
	}
	for _, participant := range graph.AllParticipants() {
		if len(graph.ActorCandidates(participant)) == 0 {
			lines = append(lines, "- "+participant+" (undeclared)")
		}
	}
	return strings.Join(lines, "\n")
}

func renderProcedureList(graph *model.Graph) string {
	var lines []string
	for _, chain := range graph.ProcedureChains() {
		head := chain.Head
		if head == nil || head.Canonical == "" || head.IsShellProcedure() || head.IsTaskProcedure() || len(chain.LiveHeads) == 0 {
			continue
		}
		signature, err := publicProcedureSignature(head)
		if err != nil {
			// A broken spec is listed as broken, never silently signature-less
			// — the author's only load test is this surface and the start.
			lines = append(lines, fmt.Sprintf("- %s — spec fails to load: %s", head.Canonical, oneLineError(err)))
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s%s — %s", head.Canonical, signature, head.FirstSummarySentence()))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (a *Application) resolvePrincipal(ctx context.Context, identity RequestIdentity) (Principal, error) {
	principal, err := a.access.ResolvePrincipal(ctx, identity)
	if err != nil {
		return Principal{}, err
	}
	if principal.Subject == "" || principal.Subject != identity.Subject {
		return Principal{}, &ApplicationError{Code: ErrorAuthenticationRequired, Message: "resolved principal does not match current request"}
	}
	return principal, nil
}

func (a *Application) resolve(ctx context.Context, identity RequestIdentity, project ProjectID, required Access) (Principal, *ProjectRuntime, error) {
	principal, err := a.resolvePrincipal(ctx, identity)
	if err != nil {
		return Principal{}, nil, err
	}
	if project == "" {
		projects, err := a.access.ListProjects(ctx, principal)
		if err != nil {
			return Principal{}, nil, err
		}
		for _, candidate := range projects.Projects {
			allowed := candidate.CanRead
			if required == AccessWrite {
				allowed = candidate.CanWrite
			}
			if candidate.State == ProjectReady && allowed {
				if project != "" {
					return Principal{}, nil, &ApplicationError{Code: ErrorProjectRequired, Message: "more than one accessible project; select one explicitly"}
				}
				project = candidate.ID
			}
		}
		if project == "" {
			return Principal{}, nil, &ApplicationError{Code: ErrorProjectRequired, Message: "no accessible project could be inferred"}
		}
	}
	runtime, err := a.resolveProject(ctx, principal, project, required)
	if err != nil {
		return Principal{}, nil, err
	}
	return principal, runtime, nil
}

func (a *Application) resolveProject(ctx context.Context, principal Principal, project ProjectID, required Access) (*ProjectRuntime, error) {
	runtime, err := a.access.ResolveProject(ctx, principal, project, required)
	if err != nil {
		return nil, err
	}
	if runtime == nil || runtime.options.Project.ID != project {
		return nil, &ApplicationError{Code: ErrorProjectUnavailable, Message: "project resolver returned no matching runtime"}
	}
	return runtime, nil
}

// resolveSession is the one door every session-addressed operation passes
// (d-cpt-yjc): a keyed load with no policy, the composition's continuation
// policy, then current membership in the session's home project with the
// access the operation needs. The store is read before membership is asked;
// the ID carries 128 random bits and the caller learns nothing until both
// checks pass. Whether an ended session may still be acted on is the
// caller's question — recovery reads a concluded log, a move never does.
func (a *Application) resolveSession(ctx context.Context, identity RequestIdentity, id SessionID) (Principal, *ProjectRuntime, StoredSession, error) {
	if id == "" {
		return Principal{}, nil, StoredSession{}, &ApplicationError{Code: ErrorInvalidArgument, Message: "session ID is required"}
	}
	principal, err := a.resolvePrincipal(ctx, identity)
	if err != nil {
		return Principal{}, nil, StoredSession{}, err
	}
	stored, err := a.sessions.Load(ctx, id)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return Principal{}, nil, StoredSession{}, fmt.Errorf("unknown session %q", id)
		}
		return Principal{}, nil, StoredSession{}, err
	}
	if err := a.access.AuthorizeSession(ctx, SessionAccessRequest{
		Actor: principal, Owner: Principal{Subject: stored.Metadata.Subject},
		Session: id, Project: stored.Metadata.Project,
	}); err != nil {
		return Principal{}, nil, StoredSession{}, err
	}
	runtime, err := a.resolveProject(ctx, principal, stored.Metadata.Project, AccessRead)
	if err != nil {
		return Principal{}, nil, StoredSession{}, err
	}
	if err := validateStoredSession(stored); err != nil {
		return Principal{}, nil, StoredSession{}, err
	}
	return principal, runtime, stored, nil
}

func (r *ProjectRuntime) searchSnapshot(ctx context.Context, snapshot *Snapshot, attachments GraphStore, request query.SearchQuery) (*query.SearchResult, error) {
	if request.Phrase == "" {
		return finders.NewSearchFinder(finders.SearchFinderOptions{Graph: snapshot.graph}).Search(ctx, request)
	}
	return r.vectorSearch(ctx, snapshot, attachments, request)
}

func (a *Application) snapshotWithDependencies(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime) (*Snapshot, error) {
	base, runtime, err := readMaterializedSnapshot(ctx, runtime, "")
	if err != nil {
		return nil, err
	}
	return a.snapshotWithDependenciesFrom(ctx, identity, runtime, base)
}

func (a *Application) snapshotWithDependenciesFrom(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime, base *Snapshot) (*Snapshot, error) {
	return a.snapshotWithDependencyPolicy(ctx, identity, runtime, base, true)
}

func (a *Application) snapshotWithDependencyPolicy(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime, base *Snapshot, requireSources bool) (*Snapshot, error) {
	if len(runtime.options.Dependencies) == 0 {
		return base, nil
	}
	principal, err := a.access.ResolvePrincipal(ctx, identity)
	if err != nil {
		return nil, err
	}
	local := base.graph.Detached()
	children := map[RepoID][]RepoID{}
	type memberResult struct {
		graph *model.Graph
		err   error
	}
	members := make(map[RepoID]memberResult, len(runtime.options.Dependencies))
	for _, repoID := range runtime.options.Dependencies {
		dependency, depErr := a.access.ResolveDependency(ctx, principal, runtime.options.Project.ID, repoID)
		if depErr != nil || dependency == nil {
			members[repoID] = memberResult{err: dependencyUnavailable()}
			continue
		}
		selected, readErr := acquireSnapshotForReadBranch(ctx, dependency, "")
		if readErr != nil {
			var cleanup *snapshotReleaseError
			if requireSources || ctx.Err() != nil || errors.As(readErr, &cleanup) {
				return nil, readErr
			}
			// A write's existing ref validation decides whether an unavailable
			// dependency matters; eagerly loading it adds no new write gate.
			members[repoID] = memberResult{err: dependencyUnavailable()}
			continue
		}
		members[repoID] = memberResult{graph: selected.snapshot.graph.Detached()}
		children[repoID] = selected.runtime.options.Dependencies
		selected.releaseInto(&readErr)
		if readErr != nil {
			return nil, readErr
		}
	}
	var reach *horizon
	multi := model.NewMultiGraph(local, append([]RepoID(nil), runtime.options.Dependencies...), func(repoID RepoID) (*model.Graph, error) {
		if member, ok := members[repoID]; ok {
			return member.graph, member.err
		}
		if reach == nil {
			h, err := a.horizon(ctx, principal, runtime)
			if err != nil {
				return nil, err
			}
			reach = h
		}
		dependency, err := reach.member(repoID)
		if err != nil {
			return nil, err
		}
		view, err := reach.view(dependency, "")
		if err != nil {
			var cleanup *snapshotReleaseError
			if ctx.Err() != nil || errors.As(err, &cleanup) {
				return nil, err
			}
			return nil, dependencyUnavailable()
		}
		children[repoID] = view.runtime.options.Dependencies
		return view.snapshot.graph.Detached(), nil
	})
	if err := multi.IncludeActors(RepoID(runtime.options.Project.ID), func(repo RepoID) ([]RepoID, error) { return children[repo], nil }, func(err error) bool {
		var e *ApplicationError
		return errors.As(err, &e) && e.Code == ErrorProjectUnavailable
	}); err != nil {
		return nil, err
	}
	clone := *base
	clone.graph = local
	// The finder is the read authority, so rewrap it around the cross-graph
	// assembled graph — otherwise reads through clone.finder would see the
	// pre-assembly base graph. The base snapshot's WIP markers carry over.
	clone.finder = finders.New(finders.Options{}).OnGraph(local).WithWIP(base.wip)
	return &clone, nil
}

// dependency resolves a repo in runtime's dependency closure, the horizon
// a cross-repo ID may name.
func (a *Application) dependency(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime, repoID RepoID) (*ProjectRuntime, error) {
	principal, err := a.access.ResolvePrincipal(ctx, identity)
	if err != nil {
		return nil, err
	}
	reach, err := a.horizon(ctx, principal, runtime)
	if err != nil {
		return nil, err
	}
	return reach.member(repoID)
}

// selectedDependencies resolves a read's repo selection against runtime's
// dependency closure, walked only when the read selects any.
func (a *Application) selectedDependencies(ctx context.Context, identity RequestIdentity, runtime *ProjectRuntime, named []RepoID, all bool) ([]RepoID, *horizon, error) {
	if !all && len(named) == 0 {
		return nil, nil, nil
	}
	principal, err := a.access.ResolvePrincipal(ctx, identity)
	if err != nil {
		return nil, nil, err
	}
	reach, err := a.horizon(ctx, principal, runtime)
	if err != nil {
		return nil, nil, err
	}
	selected, err := model.SelectRepos(named, all, reach.repos)
	if errors.Is(err, model.ErrNotInClosure) {
		return nil, nil, dependencyUnavailable()
	}
	return selected, reach, err
}

func dependencyUnavailable() error {
	return &ApplicationError{Code: ErrorProjectUnavailable, Message: "dependency unavailable"}
}

// graphFilter maps a request's entry filter to the model's, failing on
// unknown values.
func graphFilter(f EntryFilter) (model.GraphFilter, error) {
	out := model.GraphFilter{IDs: f.IDs, Participants: f.Participants, CreatedAfter: f.CreatedAfter, CreatedBefore: f.CreatedBefore}
	for _, value := range f.Types {
		t, err := parseEntryType(value)
		if err != nil {
			return model.GraphFilter{}, err
		}
		out.Types = append(out.Types, t)
	}
	for _, value := range f.Layers {
		l, err := parseLayer(value)
		if err != nil {
			return model.GraphFilter{}, err
		}
		out.Layers = append(out.Layers, l)
	}
	for _, value := range f.Kinds {
		k, err := parseKind(value)
		if err != nil {
			return model.GraphFilter{}, err
		}
		out.Kinds = append(out.Kinds, k)
	}
	statuses, err := parseStatusFilter(f.Statuses)
	if err != nil {
		return model.GraphFilter{}, err
	}
	out.Statuses = statuses
	return out, nil
}

func parseEntryType(value types.EntryType) (model.EntryType, error) {
	t := model.EntryType(value)
	if t != model.TypeSignal && t != model.TypeDecision {
		return "", &ApplicationError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("sdd: unknown type %q", value)}
	}
	return t, nil
}

func parseLayer(value types.Layer) (model.Layer, error) {
	l := model.Layer(value)
	if _, ok := model.LayerAbbrev[l]; !ok {
		return "", &ApplicationError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("sdd: unknown layer %q", value)}
	}
	return l, nil
}

func parseKind(value types.Kind) (model.Kind, error) {
	k := model.Kind(value)
	if !model.IsKnownKind(k) {
		return "", &ApplicationError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("sdd: unknown kind %q", value)}
	}
	return k, nil
}

func parseStatusFilter(labels []types.StatusKind) ([]model.StatusKind, error) {
	var out []model.StatusKind
	for _, label := range labels {
		k, ok := model.ParseStatusLabel(label)
		if !ok {
			return nil, &ApplicationError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("sdd: unknown status %q", label)}
		}
		out = append(out, k)
	}
	return out, nil
}

// oneLineError compacts a (possibly multi-line, joined) spec error into one
// served list line.
func oneLineError(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

func publicProcedureSignature(head *model.Entry) (string, error) {
	spec, err := engine.ParseSpec(head)
	if err != nil {
		return "", err
	}
	if len(spec.Params) == 0 {
		return "", nil
	}
	var names []string
	for name := range spec.Params {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		decl := spec.Params[name]
		optional := ""
		if decl.Optional {
			optional = "?"
		}
		parts = append(parts, fmt.Sprintf("%s%s: %s", name, optional, decl.Type))
	}
	return "(" + strings.Join(parts, ", ") + ")", nil
}

var errVectorUnavailable = errors.New("vector search requires an Embedder and a SearchIndexStore")
