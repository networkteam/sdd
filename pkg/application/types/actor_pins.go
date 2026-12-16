package types

import (
	"cmp"
	"time"
)

// PinChange identifies one recorded field. Before is empty for a new pin.
// After is the historical match ID, which can differ from its current head.
type PinChange struct {
	EntryID, Name, Before, After string
	Role                         bool
}

// ActorField combines uses of a name sharing one pin. A role holder has
// a separate pin even when also listed as a participant.
type ActorField struct {
	Name, Pin        string
	Role, Assignment bool
}

type ActorMatch struct {
	ID, HeadID, Canonical string
	Retired               bool
}

type PinEntry struct {
	ID    string
	Type  EntryType
	Layer Layer
	Kind  Kind
	Time  time.Time
	Lead  string
}

type PinRow struct {
	Entry PinEntry
	ActorField
	Suggested string
	Matches   []ActorMatch
}

// PinGroup.Rows indexes PinReview.Rows in entry order.
type PinGroup struct {
	Names   []string
	Rows    []int
	Matches []ActorMatch
}

type PinReview struct {
	Rows   []PinRow
	Groups []PinGroup
	Actors []ActorMatch
	Entry  *PinEntry
	Heads  map[string]string
}

func (r PinReview) ActorHeadID(id string) string { return cmp.Or(r.Heads[id], id) }
