package model

import (
	"maps"
	"slices"
	"strings"

	"github.com/networkteam/sdd/pkg/application/types"
)

var statusKindOrder = []StatusKind{StatusNone, StatusActive, StatusSettled, StatusOpen, StatusClosedBy, StatusSupersededBy, StatusCascadeClosedBy, StatusCascadeOrphan}

// Label is the status kind on the structured surface, where StatusNone has
// its own name.
func (k StatusKind) Label() types.StatusKind {
	if k == StatusNone {
		return types.StatusNone
	}
	return types.StatusKind(k)
}

// ParseStatusLabel resolves a structured-surface status kind.
func ParseStatusLabel(s types.StatusKind) (StatusKind, bool) {
	for _, k := range statusKindOrder {
		if k.Label() == s {
			return k, true
		}
	}
	return "", false
}

// FilterByParticipants keeps entries listing at least one of names. Matching
// is exact against the stored canonicals (d-cpt-979).
func FilterByParticipants(entries []*Entry, names []string) []*Entry {
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[n] = struct{}{}
	}
	var out []*Entry
	for _, e := range entries {
		for _, p := range e.Participants {
			if _, ok := want[p]; ok {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

// qualifyIn prefixes id for display outside repo's graph, leaving embedded
// entries bare (see nodeKeyFor).
func (g *Graph) qualifyIn(repo RepoID, id string) string {
	if repo == "" {
		return id
	}
	if e, ok := g.ByID[id]; ok && e.Embedded {
		return id
	}
	return CrossRepoID(repo, id)
}

// StructuredEntry maps e, owned by g, to its exported form with the derived
// status and effective topics the presenters render. repo qualifies display
// IDs for a member graph loaded standalone; empty uses g's own repo.
// summaryOnly leaves the body out.
func (g *Graph) StructuredEntry(e *Entry, repo RepoID, summaryOnly bool) types.GraphEntry {
	if repo == "" {
		repo = g.repoID
	}
	// An embedded entry's own ID stays bare, but its status targets live in
	// the owning graph and keep that graph's prefix.
	statusRepo := repo
	if e.Embedded {
		repo = ""
	}
	status, trail := g.itemStatus(e)
	out := types.GraphEntry{
		ID:           e.ID,
		DisplayID:    g.qualifyIn(repo, e.ID),
		ShortID:      ShortID(e.ID),
		RepoID:       repo,
		Type:         types.EntryType(e.TypeLabel()),
		Kind:         types.Kind(e.Kind),
		Layer:        types.Layer(e.LayerLabel()),
		Status:       types.Status{Kind: status.Kind.Label()},
		Created:      e.Time,
		Participants: append([]string(nil), e.Participants...),
		Confidence:   types.Confidence(e.Confidence),
		Intent:       types.Intent(e.Intent),
		Title:        e.Title,
		Summary:      e.Summary,
		Lead:         e.FirstSummarySentence(),
		Closes:       append([]string(nil), e.Closes...),
		Supersedes:   append([]string(nil), e.Supersedes...),
		Canonical:    e.Canonical,
		Aliases:      append([]string(nil), e.Aliases...),
		Class:        types.ProcedureClass(e.Class),
		Actor:        e.Actor,
	}
	if e.Index != nil {
		out.Index = &types.FactIndex{Title: e.Index.Title, Topic: e.Index.Topic.Structured()}
	}
	if e.ProcedureSpec != nil {
		spec := cloneProcedureSpec(*e.ProcedureSpec)
		out.Procedure = &spec
	}
	if repo != "" {
		out.ShortID = CrossRepoID(repo, out.ShortID)
	}
	if status.By != "" {
		out.Status.By = g.qualifyIn(statusRepo, status.By)
	}
	for _, id := range trail {
		out.Status.SupersedePath = append(out.Status.SupersedePath, g.qualifyIn(statusRepo, id))
	}
	if !summaryOnly {
		out.Body = e.Content
	}
	for _, t := range g.EffectiveTopics(e) {
		out.Topics = append(out.Topics, t.Structured())
	}
	for _, r := range e.Refs {
		out.Refs = append(out.Refs, types.EntryRef{ID: r.ID, Kind: types.RefKind(r.Kind), Desc: r.Desc})
	}
	// Stores list attachments by graph path or by path below the entry's
	// attachment directory; both read as the name read_attachment takes.
	dir, _ := AttachDirRelPath(e.ID)
	for _, a := range e.Attachments {
		out.Attachments = append(out.Attachments, strings.TrimPrefix(a, dir+"/"))
	}
	return out
}

// StructuredTreeItems maps show tree items to their exported form.
func StructuredTreeItems(items []ShowTreeItem) []types.ShowTreeItem {
	out := make([]types.ShowTreeItem, 0, len(items))
	for _, item := range items {
		mapped := types.ShowTreeItem{
			Depth:           item.Depth,
			Relations:       structuredRelations(item.Relations),
			RefKind:         types.RefKind(item.RefKind),
			RefDesc:         item.RefDesc,
			LinkKind:        LinkKind(item.RefKind, item.Relations),
			TargetID:        item.NodeID(),
			ShownAbove:      item.ShownAbove,
			ShownBelow:      item.ShownBelow,
			Truncated:       StructuredTruncatedRefs(item.Truncated),
			TruncatedReason: item.TruncatedReason,
		}
		if item.Entry != nil {
			entry := item.Owner.StructuredEntry(item.Entry, "", item.SummaryOnly)
			mapped.Entry = &entry
		}
		out = append(out, mapped)
	}
	return out
}

// StructuredTruncatedRefs maps truncated refs to their exported form.
func StructuredTruncatedRefs(refs []TruncatedRef) []types.TruncatedRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]types.TruncatedRef, len(refs))
	for i, r := range refs {
		out[i] = types.TruncatedRef{ID: r.ID, Relations: structuredRelations(r.Relations), Kind: types.Kind(r.Kind), RefKind: types.RefKind(r.RefKind), RefDesc: r.RefDesc, LinkKind: LinkKind(r.RefKind, r.Relations)}
	}
	return out
}

// LinkKind names a show edge as the citing entry sets it: the stored ref kind
// (legacy aliases are resolved at parse time), else closes or supersedes for
// those relations in either direction, else refs — also for a legacy ref
// without a kind.
func LinkKind(refKind RefKind, relations []string) types.LinkKind {
	if refKind != "" && refKind != RefKindUnknown {
		return types.LinkKind(refKind)
	}
	for _, relation := range relations {
		switch types.Relation(relation) {
		case types.RelationCloses, types.RelationClosedBy:
			return types.LinkCloses
		case types.RelationSupersedes, types.RelationSupersededBy:
			return types.LinkSupersedes
		}
	}
	return types.LinkRefs
}

func structuredRelations(relations []string) []types.Relation {
	out := make([]types.Relation, len(relations))
	for i, r := range relations {
		out[i] = types.Relation(r)
	}
	return out
}

// cloneProcedureSpec copies s, literal values included, so a caller cannot
// change the graph's entry through the exported form.
func cloneProcedureSpec(s types.ProcedureSpec) types.ProcedureSpec {
	s.Params = cloneVars(s.Params)
	s.State = cloneVars(s.State)
	s.Framing = cloneInjects(s.Framing)
	s.Steps = slices.Clone(s.Steps)
	for i, step := range s.Steps {
		step.Collect = slices.Clone(step.Collect)
		step.Inject = cloneInjects(step.Inject)
		step.Options = slices.Clone(step.Options)
		for j, o := range step.Options {
			o.Collect = slices.Clone(o.Collect)
			if o.Dispatch != nil {
				d := *o.Dispatch
				d.Seed = maps.Clone(d.Seed)
				o.Dispatch = &d
			}
			step.Options[j] = o
		}
		step.Transitions = slices.Clone(step.Transitions)
		step.ServeDelta = slices.Clone(step.ServeDelta)
		s.Steps[i] = step
	}
	return s
}

func cloneInjects(in []types.ProcedureInject) []types.ProcedureInject {
	out := slices.Clone(in)
	for i := range out {
		if out[i].Args != nil {
			out[i].Args = cloneLiteral(out[i].Args).(map[string]any)
		}
	}
	return out
}

func cloneVars(in map[string]types.ProcedureVar) map[string]types.ProcedureVar {
	out := maps.Clone(in)
	for name, v := range out {
		v.Default = cloneLiteral(v.Default)
		out[name] = v
	}
	return out
}

// cloneLiteral deep-copies a decoded YAML literal: scalars, lists and maps of
// them.
func cloneLiteral(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneLiteral(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = cloneLiteral(item)
		}
		return out
	default:
		return v
	}
}
