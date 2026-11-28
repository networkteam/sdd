package application

import (
	"context"
	"fmt"

	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

// GuideFinding mirrors query.GuideFinding at the API boundary.
type GuideFinding struct {
	Reasoning string
	Axis      string
	Quote     string
	Repair    string
	Severity  string
}

// WritingGuideResult is a writing guide run: its findings, and the error of the
// search for the nearest titles when it failed and the guide ran without them.
type WritingGuideResult struct {
	Findings         []GuideFinding
	NearestTitlesErr error
}

// WritingGuideCheck runs the writing guide against a draft in isolation — the
// pre-playback half of the capture-guide architecture (d-cpt-20r). The draft's
// own fields feed the prompt and refs stay unresolved, because the guide's
// scope is the entry as a stranger reads it. Two exceptions: the draft's
// closure edges, described one summary sentence deep, since which act an
// entry performs is not inferable from the body alone and a guide that cannot
// see it misreads correct entries (s-tac-fu8); and the titles of the entries
// nearest the body, which the title must be told apart from. Findings are
// drafting input for the dialogue, never a gate.
func (a *Application) WritingGuideCheck(ctx context.Context, identity RequestIdentity, project ProjectID, draft EntryDraft) (*WritingGuideResult, error) {
	_, runtime, err := a.resolve(ctx, identity, project, AccessRead)
	if err != nil {
		return nil, err
	}
	kind := model.Kind(draft.Kind)
	entryType, err := entryTypeForKind(kind)
	if err != nil {
		return nil, err
	}
	layer := model.Layer(draft.Layer)
	if expanded, ok := model.LayerFromAbbrev[draft.Layer]; ok {
		layer = expanded
	}
	entry := &model.Entry{
		Type: entryType, Kind: kind, Layer: layer,
		Intent: model.Intent(draft.Intent), Content: draft.Body,
		Attachments: append([]string(nil), draft.AttachmentHandles...),
	}
	for _, ref := range draft.Refs {
		entry.Refs = append(entry.Refs, model.Ref{ID: ref.ID, Kind: model.RefKind(ref.Kind), Desc: ref.Desc})
	}
	entry.Closes = append([]string(nil), draft.Closes...)
	entry.Supersedes = append([]string(nil), draft.Supersedes...)

	// The snapshot serves three reads: closure targets, the nearest titles,
	// and the reference facts the prompt renders from the graph (type-system
	// overview plus the drafted kind's authoring fact).
	snapshot, err := a.snapshotWithDependencies(ctx, identity, runtime)
	if err != nil {
		return nil, err
	}
	var closureTargets []model.ClosureTarget
	if len(entry.Closes) > 0 || len(entry.Supersedes) > 0 {
		// An ID with no entry behind it passes through resolution unchanged and
		// is described by ID alone; only a genuinely ambiguous ID errors here.
		if entry.Closes, err = snapshot.graph.ResolveIDs(entry.Closes); err != nil {
			return nil, fmt.Errorf("resolving closes: %w", err)
		}
		if entry.Supersedes, err = snapshot.graph.ResolveIDs(entry.Supersedes); err != nil {
			return nil, fmt.Errorf("resolving supersedes: %w", err)
		}
		closureTargets = snapshot.graph.ClosureTargets(entry)
	}

	nearest, nearestErr := runtime.similarTitles(ctx, snapshot, runtime.options.Graph, entry)

	finder := finders.New(finders.Options{WritingGuideRunner: runtime.options.LLM})
	result, err := finder.WritingGuide(ctx, snapshot.graph, query.WritingGuideQuery{Entry: entry, ClosureTargets: closureTargets, NearestTitles: nearest})
	if err != nil {
		return nil, fmt.Errorf("writing guide: %w", err)
	}
	findings := make([]GuideFinding, 0, len(result.Findings))
	for _, f := range result.Findings {
		findings = append(findings, GuideFinding{Reasoning: f.Reasoning, Axis: f.Axis, Quote: f.Quote, Repair: f.Repair, Severity: string(f.Severity)})
	}
	return &WritingGuideResult{Findings: findings, NearestTitlesErr: nearestErr}, nil
}
