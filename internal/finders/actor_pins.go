package finders

import (
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/application/types"
)

func (gf *GraphFinder) ActorPins(q query.ActorPinsQuery) (types.PinReview, error) {
	if q.EntryID != "" {
		return gf.graph.ReviewEntryPins(q.EntryID)
	}
	return gf.graph.ReviewPins(), nil
}
