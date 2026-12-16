package model

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/networkteam/sdd/pkg/application/types"
	"gopkg.in/yaml.v3"
)

type PinChange = types.PinChange

func pinEntry(e *Entry) types.PinEntry {
	return types.PinEntry{ID: e.ID, Type: types.EntryType(e.Type), Kind: types.Kind(e.Kind), Layer: types.Layer(e.Layer), Time: e.Time, Lead: e.FirstSummarySentence()}
}

func (a ActorMatch) publicMatch() types.ActorMatch {
	return types.ActorMatch{ID: a.ID, HeadID: a.HeadID, Canonical: a.Canonical, Retired: a.Retired}
}

func (g *Graph) ReviewPins() types.PinReview {
	return g.reviewPins(g.Entries, nil)
}

func (g *Graph) ReviewEntryPins(input string) (types.PinReview, error) {
	id, err := g.ResolveID(input)
	if err != nil {
		return types.PinReview{}, err
	}
	e := g.ByID[id]
	if e == nil || e.Embedded {
		return types.PinReview{}, fmt.Errorf("no writable entry %s", input)
	}
	return g.reviewPins([]*Entry{e}, e), nil
}

// A preferred match today cannot settle who used the name in an older entry.
func (g *Graph) historicalMatches(name string) []types.ActorMatch {
	var matches []types.ActorMatch
	for _, m := range g.actors.names[actorKey(name)] {
		if !slices.ContainsFunc(matches, func(a types.ActorMatch) bool { return a.HeadID == m.HeadID }) {
			matches = append(matches, m.publicMatch())
		}
	}
	return matches
}

func (g *Graph) reviewPins(entries []*Entry, entry *Entry) types.PinReview {
	r := types.PinReview{Heads: make(map[string]string)}
	if entry != nil {
		r.Entry = new(pinEntry(entry))
	}
	for _, a := range g.actors.heads {
		r.Actors = append(r.Actors, a.publicMatch())
	}
	for id, match := range g.actors.pins {
		if match.HeadID != id {
			r.Heads[id] = match.HeadID
		}
	}
	for _, e := range entries {
		if e.Embedded {
			continue
		}
		for _, f := range g.ActorFields(e) {
			if entry == nil && f.Pin != "" {
				continue
			}
			row := types.PinRow{Entry: pinEntry(e), ActorField: f, Matches: g.historicalMatches(f.Name)}
			if entry == nil && len(row.Matches) == 1 {
				row.Suggested = row.Matches[0].ID
			}
			r.Rows = append(r.Rows, row)
		}
	}
	slices.SortFunc(r.Rows, func(a, b types.PinRow) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Entry.ID, b.Entry.ID))
	})
	r.Groups = pinGroups(r.Rows)
	return r
}

func pinGroups(rows []types.PinRow) []types.PinGroup {
	var groups []types.PinGroup
	type key struct{ head, name string }
	index := map[key]int{}
	for i, row := range rows {
		k := key{name: actorKey(row.Name)}
		if len(row.Matches) == 1 {
			k = key{head: row.Matches[0].HeadID}
		}
		j, ok := index[k]
		if !ok {
			j = len(groups)
			index[k] = j
			groups = append(groups, types.PinGroup{Matches: row.Matches})
		}
		g := &groups[j]
		if !slices.Contains(g.Names, row.Name) {
			g.Names = append(g.Names, row.Name)
		}
		g.Rows = append(g.Rows, i)
	}
	for _, group := range groups {
		slices.SortStableFunc(group.Rows, func(a, b int) int { return cmp.Compare(rows[a].Entry.ID, rows[b].Entry.ID) })
	}
	slices.SortStableFunc(groups, func(a, b types.PinGroup) int {
		return cmp.Compare(min(2, len(a.Matches)), min(2, len(b.Matches)))
	})
	return groups
}

var ErrPinConflict = errors.New("actor pin conflict")

func (g *Graph) ApplyPinChanges(original []byte, changes []PinChange) ([]byte, error) {
	type field struct {
		name string
		role bool
	}
	seen := map[field]bool{}
	raw := string(original)
	for _, change := range changes {
		key := field{change.Name, change.Role}
		if seen[key] {
			return nil, fmt.Errorf("%w: duplicate field %q on %s", ErrPinConflict, change.Name, change.EntryID)
		}
		seen[key] = true
		if err := g.checkPinChange(change); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrPinConflict, err)
		}
		patched, err := PatchActorPin(raw, change)
		if err != nil {
			return nil, fmt.Errorf("patching %s: %w", change.EntryID, err)
		}
		raw = patched
	}
	return []byte(raw), nil
}

func (g *Graph) checkPinChange(c PinChange) error {
	e := g.ByID[c.EntryID]
	if e == nil || e.Embedded {
		return fmt.Errorf("no writable entry %s", c.EntryID)
	}
	if !slices.ContainsFunc(g.historicalMatches(c.Name), func(m types.ActorMatch) bool { return m.ID == c.After }) {
		return fmt.Errorf("actor %s is not a candidate for %q on %s", c.After, c.Name, c.EntryID)
	}
	for _, f := range g.ActorFields(e) {
		if c.Name == f.Name && c.Role == f.Role && c.Before == f.Pin && c.Before != c.After {
			return nil
		}
	}
	return fmt.Errorf("stale pin for %q on %s", c.Name, c.EntryID)
}

// PatchActorPin splices at YAML source positions. Re-encoding the document would
// also change unrelated keys, comments and formatting.
func PatchActorPin(raw string, c PinChange) (string, error) {
	patched, err := splicePin(raw, c)
	if err != nil {
		return "", err
	}
	before, _, err := parseFrontmatter(raw)
	if err != nil {
		return "", err
	}
	after, _, err := parseFrontmatter(patched)
	if err != nil {
		return "", err
	}
	if c.Role {
		if c.Before == "" {
			before.Refs = append([]Ref{{ID: c.After, Kind: RefKindGroundedIn}}, before.Refs...)
		} else {
			for i, ref := range before.Refs {
				if ref.ID == c.Before {
					before.Refs[i].ID = c.After
					break
				}
			}
		}
	} else {
		if before.ActorIDs == nil {
			before.ActorIDs = map[string]string{}
		}
		before.ActorIDs[c.Name] = c.After
	}
	if !reflect.DeepEqual(before, after) {
		return "", fmt.Errorf("pin would change other frontmatter")
	}
	return patched, nil
}

func splicePin(raw string, c PinChange) (string, error) {
	if _, err := ParseID(c.After); err != nil {
		if err := ValidateCrossRepoID(c.After); err != nil {
			return "", err
		}
	}
	newline := "\n"
	if strings.HasPrefix(raw, "---\r\n") {
		newline = "\r\n"
	}
	body, ok := strings.CutPrefix(raw, "---"+newline)
	fm, _, end := strings.Cut(body, newline+"---")
	if !ok || !end {
		return "", fmt.Errorf("missing frontmatter delimiters")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(fm), &doc); err != nil {
		return "", err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || doc.Content[0].Style&yaml.FlowStyle != 0 {
		return "", fmt.Errorf("expected block frontmatter")
	}
	root := doc.Content[0]
	key, item := "actor_ids", strconv.Quote(c.Name)+": "+strconv.Quote(c.After)
	kind := yaml.MappingNode
	if c.Role {
		key = "refs"
		kind = yaml.SequenceNode
		item = "{id: " + strconv.Quote(c.After) + ", kind: grounded-in}"
	}
	node := mappingValue(root, key)
	if node == nil {
		if c.Before != "" {
			return "", fmt.Errorf("missing %s", key)
		}
		if c.Role {
			item = "- " + item
		}
		at := len(raw) - len(body) + len(fm)
		return raw[:at] + newline + key + ":" + newline + "    " + item + raw[at:], nil
	}
	if node.Kind != kind || node.Anchor != "" {
		return "", fmt.Errorf("unsupported %s layout", key)
	}
	if c.Before != "" {
		target := mappingValue(node, c.Name)
		if c.Role {
			target = nil
			for _, ref := range node.Content {
				v := ref
				if v.Kind == yaml.MappingNode {
					v = mappingValue(v, "id")
				}
				if v != nil && v.Value == c.Before {
					target = v
					break
				}
			}
		}
		if target == nil || target.Kind != yaml.ScalarNode || target.Value != c.Before || target.Anchor != "" {
			return "", fmt.Errorf("stale or indirect %s pin", key)
		}
		at := yamlOffset(raw, target)
		if target.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			at++
		}
		if !strings.HasPrefix(raw[at:], c.Before) {
			return "", fmt.Errorf("unsupported pin scalar in %s", key)
		}
		return raw[:at] + c.After + raw[at+len(c.Before):], nil
	}
	if !c.Role && mappingValue(node, c.Name) != nil {
		return "", fmt.Errorf("pin already exists for %q", c.Name)
	}
	at := yamlOffset(raw, node)
	if node.Style&yaml.FlowStyle != 0 {
		if len(node.Content) > 0 {
			item += ", "
		}
		return raw[:at+1] + item + raw[at+1:], nil
	}
	if c.Role {
		item = "- " + item
	}
	return raw[:at] + item + newline + strings.Repeat(" ", node.Column-1) + raw[at:], nil
}

func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func yamlOffset(raw string, node *yaml.Node) int {
	at := strings.IndexByte(raw, '\n') + 1
	for i := 1; i < node.Line; i++ {
		at += strings.IndexByte(raw[at:], '\n') + 1
	}
	for i := 1; i < node.Column; i++ {
		_, size := utf8.DecodeRuneInString(raw[at:])
		at += size
	}
	return at
}
