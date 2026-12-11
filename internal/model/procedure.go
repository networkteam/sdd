package model

import (
	"bytes"
	"fmt"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/networkteam/sdd/pkg/application/types"
)

// ProcedureSpecWarningField is the warning field under which ParseEntry
// reports a procedure spec that does not decode.
const ProcedureSpecWarningField = "procedure"

// ProcedureSpecProblem returns why e's procedure spec did not decode, or
// empty.
func (e *Entry) ProcedureSpecProblem() string {
	for _, w := range e.Warnings {
		if w.Field == ProcedureSpecWarningField {
			return w.Message
		}
	}
	return ""
}

// decodeProcedureSpec reads a procedure's machine part from its frontmatter
// sections, rejecting unknown keys so a typo'd step key fails instead of
// being silently dropped. What the values mean is checked by the engine on
// load.
func decodeProcedureSpec(params, state, steps, framing *yaml.Node, serveBudget int) (*types.ProcedureSpec, error) {
	spec := &types.ProcedureSpec{ServeBudget: serveBudget}
	for _, section := range []struct {
		name string
		node *yaml.Node
		out  any
	}{
		{"params", params, &spec.Params},
		{"state", state, &spec.State},
		{"steps", steps, &spec.Steps},
		{"framing", framing, &spec.Framing},
	} {
		if err := decodeStrict(section.node, section.out); err != nil {
			return nil, fmt.Errorf("%s: %w", section.name, err)
		}
	}
	return spec, nil
}

func decodeStrict(node *yaml.Node, out any) error {
	if node.IsZero() {
		return nil
	}
	raw, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	return dec.Decode(out)
}

// ProcedureSpecFromDocument reads a workflow declaration reported as one
// structured value — {params?, state?, steps, framing?, serveBudget?}, as the
// report schema advertises it. Unknown sections and keys are rejected so a
// typo fails the capture instead of being silently dropped.
func ProcedureSpecFromDocument(doc map[string]any) (*types.ProcedureSpec, error) {
	sections := map[string]*yaml.Node{"params": {}, "state": {}, "steps": {}, "framing": {}}
	serveBudget := 0
	for key, value := range doc {
		if key == "serveBudget" {
			n, ok := value.(int)
			if !ok {
				if f, isFloat := value.(float64); isFloat && f == float64(int(f)) {
					n, ok = int(f), true
				}
			}
			if !ok || n < 0 {
				return nil, fmt.Errorf("serveBudget must be a non-negative integer, got %v", value)
			}
			serveBudget = n
			continue
		}
		node, ok := sections[key]
		if !ok {
			return nil, fmt.Errorf("unknown workflow section %q (params, state, steps, framing, serveBudget)", key)
		}
		if value == nil {
			continue
		}
		if err := node.Encode(value); err != nil {
			return nil, fmt.Errorf("encoding workflow section %q: %w", key, err)
		}
	}
	spec, err := decodeProcedureSpec(sections["params"], sections["state"], sections["steps"], sections["framing"], serveBudget)
	if err != nil {
		return nil, err
	}
	if len(spec.Steps) == 0 {
		return nil, fmt.Errorf("a workflow declares steps")
	}
	return spec, nil
}

// ProcedureChain represents a supersession chain of kind: procedure
// decisions — one playbook move's identity across revisions, base-shipped
// and project-captured alike. Procedure canonicals are their own namespace,
// separate from actor canonicals.
type ProcedureChain struct {
	CanonicalChain
	// LiveHeads are the Heads that are also not closed — the candidates for
	// execution-head resolution. More than one means the chain is forked: a
	// shipped base successor and a project override compete (or two project
	// overrides do). Lint flags forks as grooming candidates.
	LiveHeads []*Entry
	// Head is the resolved execution head — what a canonical resolves to
	// when the engine loads a move. Among live heads the project
	// (non-embedded) head wins over a shipped base successor; within each
	// class the newest wins, so resolution is total and deterministic even
	// on a fork. A chain with no live heads (retired) resolves to its
	// newest non-superseded entry so status can still render. This decides
	// execution only — resolving the fork in the graph stays a deliberate,
	// merge-style grooming step.
	Head *Entry
}

// Forked reports whether the chain has more than one live head — a shipped
// base successor and a project override (or two overrides) competing.
func (c *ProcedureChain) Forked() bool {
	return c != nil && len(c.LiveHeads) > 1
}

// ProcedureChains groups all kind: procedure decisions into supersession
// chains and resolves each chain's execution head under the project-head-
// wins fork rule. Pure computation — no I/O. Returned in deterministic
// order by resolved head ID.
func (g *Graph) ProcedureChains() []*ProcedureChain {
	closed := g.closedSet()

	result := make([]*ProcedureChain, 0)
	for _, group := range g.chainGroups((*Entry).IsProcedure) {
		chain := &ProcedureChain{CanonicalChain: g.newCanonicalChain(group)}
		for _, e := range chain.Heads {
			if !closed[e.ID] {
				chain.LiveHeads = append(chain.LiveHeads, e)
			}
		}
		chain.Head = resolveProcedureHead(chain.LiveHeads, chain.Heads)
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

// resolveProcedureHead picks the execution head from a chain's head
// candidates: live heads when any exist (an active move), otherwise all
// non-superseded heads (a retired move still resolves for status
// rendering). Within the candidate set a project (non-embedded) entry wins
// over a base-shipped one, and the newest wins within each class.
func resolveProcedureHead(live, heads []*Entry) *Entry {
	pick := func(candidates []*Entry) *Entry {
		var best *Entry
		for _, e := range candidates {
			if e.Embedded {
				continue
			}
			if best == nil || e.Time.After(best.Time) {
				best = e
			}
		}
		if best != nil {
			return best
		}
		for _, e := range candidates {
			if best == nil || e.Time.After(best.Time) {
				best = e
			}
		}
		return best
	}
	if len(live) > 0 {
		return pick(live)
	}
	return pick(heads)
}

// ProcedureChainForCanonical returns the procedure chain that has ever held
// the given canonical. Returns nil when no chain matches. The write-once-
// across-chains invariant guarantees at most one match in a well-formed
// graph; callers that care about violations use ProcedureChainsForCanonical.
func (g *Graph) ProcedureChainForCanonical(canonical string) *ProcedureChain {
	if canonical == "" {
		return nil
	}
	for _, chain := range g.ProcedureChains() {
		if chain.HasCanonical(canonical) {
			return chain
		}
	}
	return nil
}

// ProcedureChainsForCanonical returns every procedure chain that has ever
// held the given canonical. In a well-formed graph this is zero or one;
// multiple results indicate a write-once invariant violation, surfaced by
// lint.
func (g *Graph) ProcedureChainsForCanonical(canonical string) []*ProcedureChain {
	if canonical == "" {
		return nil
	}
	var matches []*ProcedureChain
	for _, chain := range g.ProcedureChains() {
		if chain.HasCanonical(canonical) {
			matches = append(matches, chain)
		}
	}
	return matches
}

// ResolveProcedure resolves a procedure canonical to its chain's execution
// head under the project-head-wins fork rule. Returns nil when no chain has
// ever held the canonical. Callers that need liveness (the engine loading a
// move) check the head's derived status; a retired chain still resolves so
// status and show surfaces work.
func (g *Graph) ResolveProcedure(canonical string) *Entry {
	chain := g.ProcedureChainForCanonical(canonical)
	if chain == nil {
		return nil
	}
	return chain.Head
}

// Procedures returns all kind: procedure decisions regardless of chain
// status. Used by list/filter paths.
func (g *Graph) Procedures() []*Entry {
	var procedures []*Entry
	for _, e := range g.Entries {
		if e.IsProcedure() {
			procedures = append(procedures, e)
		}
	}
	return procedures
}
