package finders

import (
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

func (gf *GraphFinder) ActorPins(q query.ActorPinsQuery) (model.PinReview, error) {
	if q.EntryID != "" {
		return gf.graph.ReviewEntryPins(q.EntryID)
	}
	return gf.graph.ReviewPins(), nil
}
