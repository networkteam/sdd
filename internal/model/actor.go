package model

import "sort"

// ActorChain represents a supersession chain of kind: actor signals — one
// participant identity across its revisions.
type ActorChain struct {
	CanonicalChain
	owner *Graph
	Head  *Entry
}

// ActorChains groups all kind: actor signals into supersession chains.
// Each chain surfaces its head, full entry list, and canonical history.
// Pure computation — no I/O. Returned in deterministic order by head ID.
func (g *Graph) ActorChains() []*ActorChain {
	result := make([]*ActorChain, 0)
	for _, group := range g.chainGroups((*Entry).IsActor) {
		chain := &ActorChain{CanonicalChain: g.newCanonicalChain(group), owner: g}
		for _, candidate := range chain.Heads {
			if chain.Head == nil || g.preferActorHead(candidate, chain.Head) {
				chain.Head = candidate
			}
		}
		result = append(result, chain)
	}
	sort.Slice(result, func(i, j int) bool {
		switch {
		case result[i].Head == nil && result[j].Head == nil:
			return false
		case result[i].Head == nil:
			return true
		case result[j].Head == nil:
			return false
		default:
			return result[i].Head.ID < result[j].Head.ID
		}
	})
	return result
}

// ActiveActorHeads returns the head actor signal of every active actor-identity
// chain — the head must not be closed. Ordered by head ID.
func (g *Graph) ActiveActorHeads() []*Entry {
	closed := g.closedSet()
	var active []*Entry
	for _, chain := range g.ActorChains() {
		if chain.Head == nil {
			continue
		}
		if closed[chain.Head.ID] {
			continue
		}
		active = append(active, chain.Head)
	}
	return active
}

func (g *Graph) AliasCanonical(name string) (string, bool) {
	a := g.actorFor(name, "")
	if a.ID == "" || a.Retired || a.Canonical == name {
		return "", false
	}
	return a.Canonical, true
}

func (g *Graph) ChainForCanonical(canonical string) *ActorChain {
	return g.actorFor(canonical, "").chain
}

func (g *Graph) ChainsForCanonical(canonical string) []*ActorChain {
	if canonical == "" {
		return nil
	}
	var matches []*ActorChain
	for _, chain := range g.ActorChains() {
		if chain.HasCanonical(canonical) {
			matches = append(matches, chain)
		}
	}
	return matches
}

func (g *Graph) ResolveRoleChain(role *Entry) *ActorChain {
	if !role.IsRole() {
		return nil
	}
	return g.actorFor(role.Actor, g.RolePin(role)).chain
}

// ActiveRoles returns all kind: role decisions that are derived-active by
// the cascade (DerivedStatus == StatusActive). Ordered by bound actor
// canonical then role entry ID so presenters can group without re-sorting.
func (g *Graph) ActiveRoles() []*Entry {
	var roles []*Entry
	for _, e := range g.Entries {
		if !e.IsRole() {
			continue
		}
		if g.DerivedStatus(e).Kind == StatusActive {
			roles = append(roles, e)
		}
	}
	sort.Slice(roles, func(i, j int) bool {
		if roles[i].Actor != roles[j].Actor {
			return roles[i].Actor < roles[j].Actor
		}
		return roles[i].ID < roles[j].ID
	})
	return roles
}

// Roles returns all kind: role decisions regardless of derived status.
// Used by list/filter paths that render all roles (including retired).
func (g *Graph) Roles() []*Entry {
	var roles []*Entry
	for _, e := range g.Entries {
		if e.IsRole() {
			roles = append(roles, e)
		}
	}
	return roles
}

// Actors returns all kind: actor signals regardless of chain status.
// Used by list/filter paths.
func (g *Graph) Actors() []*Entry {
	var actors []*Entry
	for _, e := range g.Entries {
		if e.IsActor() {
			actors = append(actors, e)
		}
	}
	return actors
}
