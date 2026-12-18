package model

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// ActorMatch keeps the historical entry that matched separate from the current identity.
type ActorMatch struct {
	ID, HeadID, Canonical string
	Retired               bool
	chain                 *ActorChain
}

type actorRank struct {
	status     int
	superseded time.Time
	distance   int
	alias      bool
}

type rankedActor struct {
	ActorMatch
	rank actorRank
}

type actorIndex struct {
	pins  map[string]ActorMatch
	names map[string][]rankedActor
	heads []ActorMatch
}

func actorKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (g *Graph) preferActorHead(a, b *Entry) bool {
	closedA, closedB := len(g.ClosedBy[a.ID]) > 0, len(g.ClosedBy[b.ID]) > 0
	if closedA != closedB {
		return !closedA
	}
	if !a.Time.Equal(b.Time) {
		return a.Time.After(b.Time)
	}
	return a.ID > b.ID
}

func compareRank(a, b actorRank) int {
	if v := cmp.Compare(a.status, b.status); v != 0 {
		return v
	}
	if v := b.superseded.Compare(a.superseded); v != 0 {
		return v
	}
	if v := cmp.Compare(a.distance, b.distance); v != 0 {
		return v
	}
	if a.alias == b.alias {
		return 0
	}
	if a.alias {
		return 1
	}
	return -1
}

func indexActors(g *Graph, members map[*Graph]int) actorIndex {
	idx := actorIndex{pins: map[string]ActorMatch{}, names: map[string][]rankedActor{}}
	idx.add(g, 0)
	for member, distance := range members {
		idx.add(member, distance)
	}
	for _, matches := range idx.names {
		slices.SortFunc(matches, func(a, b rankedActor) int { return cmp.Or(compareRank(a.rank, b.rank), cmp.Compare(a.ID, b.ID)) })
	}
	slices.SortFunc(idx.heads, func(a, b ActorMatch) int {
		return cmp.Or(cmp.Compare(a.Canonical, b.Canonical), cmp.Compare(a.ID, b.ID))
	})
	return idx
}

func (idx *actorIndex) add(g *Graph, distance int) {
	for _, c := range g.ActorChains() {
		h := c.Head
		if h == nil {
			continue
		}
		for _, e := range c.Entries {
			id, headID := e.ID, h.ID
			if distance > 0 {
				id, headID = g.nodeKeyFor(e), g.nodeKeyFor(h)
			}
			match := ActorMatch{ID: id, HeadID: headID, Canonical: h.Canonical, Retired: len(g.ClosedBy[h.ID]) > 0, chain: c}
			idx.pins[id] = match
			rank := actorRank{distance: distance}
			if e == h {
				idx.heads = append(idx.heads, match)
				if match.Retired {
					rank.status = 1
				}
			} else {
				rank.status = 2
				for _, next := range g.SupersededBy[e.ID] {
					if n := g.ByID[next]; n != nil && n.Time.After(rank.superseded) {
						rank.superseded = n.Time
					}
				}
			}
			for i, name := range append([]string{e.Canonical}, e.Aliases...) {
				key := actorKey(name)
				if key == "" {
					continue
				}
				rank.alias = i != 0
				idx.names[key] = append(idx.names[key], rankedActor{match, rank})
			}
		}
	}
}

// ActorCandidates returns equally ranked matches, one per identity.
func (g *Graph) ActorCandidates(name string) []ActorMatch {
	matches := g.actors.names[actorKey(name)]
	var out []ActorMatch
	for _, m := range matches {
		if compareRank(m.rank, matches[0].rank) != 0 {
			break
		}
		if !slices.ContainsFunc(out, func(a ActorMatch) bool { return a.HeadID == m.HeadID }) {
			out = append(out, m.ActorMatch)
		}
	}
	return out
}

func (g *Graph) actorMatches(name, pin string) []ActorMatch {
	if pin == "" {
		return g.ActorCandidates(name)
	}
	if a, ok := g.actors.pins[pin]; ok {
		return []ActorMatch{a}
	}
	return nil
}

func (g *Graph) actorFor(name, pin string) ActorMatch {
	if candidates := g.actorMatches(name, pin); len(candidates) == 1 {
		return candidates[0]
	}
	return ActorMatch{}
}

func (g *Graph) RolePin(e *Entry) string {
	if !e.IsRole() {
		return ""
	}
	for _, r := range e.Refs {
		if _, ok := g.actors.pins[r.ID]; ok {
			return r.ID
		}
	}
	return ""
}

func (g *Graph) ActorNames(e *Entry, names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if actor := g.actorFor(name, e.ActorIDs[name]); actor.ID != "" {
			name = actor.Canonical
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	if names == nil {
		return nil
	}
	return out
}

func (g *Graph) RoleName(e *Entry) string {
	if a := g.actorFor(e.Actor, g.RolePin(e)); a.ID != "" {
		return a.Canonical
	}
	return e.Actor
}

func (g *Graph) matchesParticipant(e *Entry, names []string) bool {
	for _, p := range e.Participants {
		got := g.actorFor(p, e.ActorIDs[p])
		for _, n := range names {
			want := g.actorFor(n, "")
			if got.HeadID != "" && got.HeadID == want.HeadID || got.HeadID == "" && actorKey(p) == actorKey(n) {
				return true
			}
		}
	}
	return false
}

// All non-role fields share actor_ids. Reserve both the recorded names and
// the proposed canonicals before rewriting any field, including unpinned names.
func (g *Graph) pinNames(e *Entry) (names, pins map[string]string) {
	matches := make(map[string]ActorMatch)
	owners := make(map[string]string)
	maps.Copy(owners, e.ActorIDs)
	reserve := func(name, id string) {
		if other, ok := owners[name]; ok && other != id {
			owners[name] = ""
			return
		}
		owners[name] = id
	}
	for _, field := range g.ActorFields(e) {
		if field.Role {
			continue
		}
		actor := g.actorFor(field.Name, field.Pin)
		reserve(field.Name, actor.ID)
		if actor.ID != "" {
			reserve(actor.Canonical, actor.ID)
			matches[field.Name] = actor
		}
	}
	pins = maps.Clone(e.ActorIDs)
	if pins == nil && len(matches) > 0 {
		pins = make(map[string]string)
	}
	names = make(map[string]string, len(matches))
	for name, actor := range matches {
		stored := name
		if owners[actor.Canonical] == actor.ID {
			stored = actor.Canonical
		}
		names[name] = stored
		pins[stored] = actor.ID
	}
	return names, pins
}

// PinActors resolves the draft before validation, leaving the caller's slices untouched.
func (g *Graph) PinActors(e *Entry) {
	stored, pins := g.pinNames(e)
	pin := func(names []string) []string {
		out := slices.Clone(names)
		for i, name := range names {
			if resolved, ok := stored[name]; ok {
				out[i] = resolved
			}
		}
		return out
	}
	e.Participants = pin(e.Participants)
	e.FocusActors = pin(e.FocusActors)
	e.Involvement = slices.Clone(e.Involvement)
	for i, inv := range e.Involvement {
		e.Involvement[i].Actors = pin(inv.Actors)
	}
	e.ActorIDs = pins
	if !e.IsRole() {
		return
	}
	rolePin := g.RolePin(e)
	holder := g.actorFor(e.Actor, rolePin)
	if holder.ID == "" {
		return
	}
	e.Actor = holder.Canonical
	if rolePin == "" {
		e.Refs = append([]Ref{{ID: holder.ID, Kind: RefKindGroundedIn}}, e.Refs...)
	}
}

func (g *Graph) ParticipantGroups(e *Entry) []string {
	var groups []string
	for _, name := range e.Participants {
		a := g.actorFor(name, e.ActorIDs[name])
		label := name
		if a.ID != "" {
			label = a.Canonical
			if current := g.actorFor(label, ""); current.HeadID != a.HeadID {
				label += " (" + a.HeadID + ")"
			}
		}
		if !slices.Contains(groups, label) {
			groups = append(groups, label)
		}
	}
	return groups
}
