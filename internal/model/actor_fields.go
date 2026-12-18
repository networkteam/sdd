package model

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/networkteam/sdd/pkg/application/types"
)

type ActorField = types.ActorField

func (g *Graph) ActorFields(e *Entry) []ActorField {
	var fields []ActorField
	add := func(names []string, assignment bool) {
		for _, name := range names {
			if i := slices.IndexFunc(fields, func(f ActorField) bool { return f.Name == name }); i >= 0 {
				fields[i].Assignment = fields[i].Assignment || assignment
				continue
			}
			fields = append(fields, ActorField{Name: name, Pin: e.ActorIDs[name], Assignment: assignment})
		}
	}
	add(e.Participants, false)
	add(e.FocusActors, true)
	for _, inv := range e.Involvement {
		add(inv.Actors, true)
	}
	if e.IsRole() && e.Actor != "" {
		fields = append(fields, ActorField{Name: e.Actor, Pin: g.RolePin(e), Role: true, Assignment: true})
	}
	return fields
}

func (g *Graph) validateActors() {
	for id, warnings := range g.actorWarnings {
		e := g.ByID[id]
		e.Warnings = slices.DeleteFunc(e.Warnings, func(w Warning) bool { return slices.Contains(warnings, w) })
	}
	g.actorWarnings = map[string][]Warning{}
	warn := func(e *Entry, w Warning) {
		g.actorWarnings[e.ID] = append(g.actorWarnings[e.ID], w)
		e.Warnings = append(e.Warnings, w)
	}
	type count struct {
		entry *Entry
		name  string
		n     int
		field string
	}
	missing := map[string]*count{}
	for _, e := range g.Entries {
		if e.Embedded {
			continue
		}
		seen := map[string]bool{}
		for _, f := range g.ActorFields(e) {
			if f.Pin != "" || len(g.ActorCandidates(f.Name)) != 0 {
				continue
			}
			key := actorKey(f.Name)
			if missing[key] == nil {
				missing[key] = &count{entry: e, name: f.Name, field: "participants"}
			}
			if f.Role {
				missing[key].field = "actor"
				missing[key].entry = e
			}
			if !seen[key] {
				missing[key].n++
				seen[key] = true
			}
		}
		for name, id := range e.ActorIDs {
			if _, ok := g.actors.pins[id]; !ok {
				warn(e, Warning{Field: "actor_ids", Value: id, Message: fmt.Sprintf("actor pin for %q points to no actor entry: %s", name, id)})
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(g.actors.names)) {
		matches := g.actors.names[key]
		first := matches[0]
		if first.rank.status != 0 {
			continue
		}
		for _, a := range matches[1:] {
			if a.rank.status == 0 && a.rank.distance > first.rank.distance {
				anchor := first.chain.Head
				if first.rank.distance != 0 {
					if len(g.Entries) == 0 {
						break
					}
					anchor = g.Entries[0]
				}
				warn(anchor, Warning{Field: "actor", Value: key, Message: fmt.Sprintf("nearer actor %s hides %s for %q", first.ID, a.ID, key)})
				break
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(missing)) {
		c := missing[key]
		warn(c.entry, Warning{Field: c.field, Value: c.name, Message: fmt.Sprintf("undeclared actor %q (%d entries)", c.name, c.n)})
	}
	for _, a := range g.actors.heads {
		if a.Retired || a.chain.owner != g {
			continue
		}
		e := a.chain.Head
		if len(g.ActorCandidates(e.Canonical)) > 1 {
			warn(e, Warning{Field: "canonical", Value: e.Canonical, Message: fmt.Sprintf("multiple active actors share canonical %q", e.Canonical)})
		}
	}
}

func (g *Graph) ActorFeedback(e *Entry) []string {
	var lines []string
	for _, f := range g.ActorFields(e) {
		matches := g.actorMatches(f.Name, f.Pin)
		switch len(matches) {
		case 0:
			lines = append(lines, fmt.Sprintf("%s is undeclared, stored without a pin", f.Name))
		case 1:
			a := matches[0]
			line := fmt.Sprintf("%s → %s (%s)", f.Name, a.Canonical, a.ID)
			if f.Role {
				line += " as role ref"
			}
			if a.Retired && f.Assignment {
				line += " (retired actor)"
			}
			lines = append(lines, line)
		default:
			var labels []string
			for _, m := range matches {
				labels = append(labels, m.Canonical+" ("+m.ID+")")
			}
			lines = append(lines, fmt.Sprintf("%s is ambiguous, stored without a pin. Candidates: %s", f.Name, strings.Join(labels, ", ")))
		}
	}
	if e.IsActor() {
		for _, a := range g.actors.heads {
			if actorKey(a.Canonical) == actorKey(e.Canonical) && !slices.Contains(e.Supersedes, a.ID) {
				lines = append(lines, fmt.Sprintf("%s already names %s. Same actor?", e.Canonical, a.ID))
			}
		}
	}
	return lines
}
