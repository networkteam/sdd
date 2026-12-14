package model

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type PinChange struct {
	EntryID, Name, Before, After string
	Role                         bool
}

type PinRow struct {
	Entry *Entry
	ActorField
	Suggested string
}

type PinReview struct {
	Rows   []PinRow
	Actors []ActorMatch
}

func (g *Graph) ReviewPins() PinReview {
	r := PinReview{Actors: slices.Clone(g.actors.heads)}
	for _, e := range g.Entries {
		if e.Embedded {
			continue
		}
		for _, f := range g.ActorFields(e) {
			row := PinRow{Entry: e, ActorField: f}
			if f.Pin == "" {
				row.Suggested = g.actorFor(f.Name, "").ID
			}
			r.Rows = append(r.Rows, row)
		}
	}
	slices.SortFunc(r.Rows, func(a, b PinRow) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Entry.ID, b.Entry.ID)) })
	return r
}

func (g *Graph) CheckPinChange(c PinChange) error {
	e := g.ByID[c.EntryID]
	if e == nil || e.Embedded {
		return fmt.Errorf("no writable entry %s", c.EntryID)
	}
	if _, ok := g.actors.pins[c.After]; !ok {
		return fmt.Errorf("no actor entry %s", c.After)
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
