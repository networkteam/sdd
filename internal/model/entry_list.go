package model

import (
	"regexp"
	"sort"

	"github.com/networkteam/sdd/pkg/application/types"
)

// EntryListFilter selects entries for a structured listing: Graph over the
// members' entries, with IDs as display IDs, and Terms over summary and body
// (MatchesSearchTerms). Embedded base entries are left out unless
// IncludeEmbedded is set or Graph.IDs names them.
type EntryListFilter struct {
	Graph           GraphFilter
	Terms           []*regexp.Regexp
	IncludeEmbedded bool
}

// ListMember is one graph contributing to a listing. Repo qualifies a
// connected repo's graph loaded standalone; empty for the local graph.
type ListMember struct {
	Graph *Graph
	Repo  RepoID
}

// ListedEntry is one entry of a listing with the graph that owns it.
type ListedEntry struct {
	Entry *Entry
	Owner *Graph
	Repo  RepoID
}

// EntryList is a filtered, time-ordered listing with facets over the whole
// filtered set.
type EntryList struct {
	Entries []ListedEntry
	Facets  types.EntryFacets
}

// ListEntries filters the members' entries, orders them by creation time
// (ties by ID) and counts facets. Included embedded entries surface once,
// from the first member. A non-nil empty IDs filter lists nothing.
func ListEntries(members []ListMember, f EntryListFilter, newestFirst bool) EntryList {
	list := EntryList{Facets: types.EntryFacets{
		Types: map[types.EntryType]int{}, Kinds: map[types.Kind]int{}, Layers: map[types.Layer]int{}, Statuses: map[types.StatusKind]int{},
	}}
	for i, m := range members {
		for _, e := range m.Graph.Filter(f.Graph.ForRepo(m.Repo)) {
			if e.Embedded && (i > 0 || (!f.IncludeEmbedded && f.Graph.IDs == nil)) {
				continue
			}
			if !e.MatchesSearchTerms(f.Terms) {
				continue
			}
			status := m.Graph.DerivedStatus(e)
			list.Entries = append(list.Entries, ListedEntry{Entry: e, Owner: m.Graph, Repo: m.Repo})
			list.Facets.Types[types.EntryType(e.TypeLabel())]++
			list.Facets.Kinds[types.Kind(e.Kind)]++
			list.Facets.Layers[types.Layer(e.LayerLabel())]++
			list.Facets.Statuses[status.Kind.Label()]++
		}
	}
	sort.SliceStable(list.Entries, func(i, j int) bool {
		a, b := list.Entries[i].Entry, list.Entries[j].Entry
		if !a.Time.Equal(b.Time) {
			return a.Time.Before(b.Time) != newestFirst
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return list.Entries[i].Repo < list.Entries[j].Repo
	})
	return list
}

// Page returns the listing window at offset; a non-positive limit means the
// rest of the listing.
func (l EntryList) Page(offset, limit int) []ListedEntry {
	offset = max(offset, 0)
	if offset >= len(l.Entries) {
		return nil
	}
	end := len(l.Entries)
	if limit > 0 && limit < end-offset {
		end = offset + limit
	}
	return l.Entries[offset:end]
}
