package finders

import (
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
)

func (f *Finder) ActorPins(q query.ActorPinsQuery) (model.PinReview, error) {
	g, err := f.CurrentGraph(q.GraphDir)
	if err != nil {
		return model.PinReview{}, err
	}
	return g.ReviewPins(), nil
}
