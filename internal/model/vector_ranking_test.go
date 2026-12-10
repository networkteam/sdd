package model_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
)

func TestVectorChunkLimit(t *testing.T) {
	tests := map[string]struct {
		limit    int
		filtered bool
		want     int
	}{
		"floor":            {limit: 1, want: 50},
		"ten per hit":      {limit: 20, want: 200},
		"filtered floor":   {limit: 1, filtered: true, want: 150},
		"filtered per hit": {limit: 20, filtered: true, want: 600},
	}
	for name, tc := range tests {
		if got := model.VectorChunkLimit(tc.limit, tc.filtered); got != tc.want {
			t.Errorf("%s: VectorChunkLimit = %d, want %d", name, got, tc.want)
		}
	}
}

func TestVectorRankingFinal(t *testing.T) {
	tests := map[string]struct {
		scores          []float32
		limit           int
		asked, returned int
		bound           float32
		want            bool
	}{
		"index exhausted":             {scores: nil, limit: 3, asked: 50, returned: 10, bound: 0.9, want: true},
		"too few entries":             {scores: []float32{0.9, 0.8}, limit: 3, asked: 50, returned: 50, bound: 0.1, want: false},
		"limit-th entry above bound":  {scores: []float32{0.9, 0.8, 0.7, 0.2}, limit: 3, asked: 50, returned: 50, bound: 0.6, want: true},
		"limit-th entry at bound":     {scores: []float32{0.9, 0.8, 0.6}, limit: 3, asked: 50, returned: 50, bound: 0.6, want: true},
		"unseen chunk could outscore": {scores: []float32{0.9, 0.8, 0.5}, limit: 3, asked: 50, returned: 50, bound: 0.6, want: false},
	}
	for name, tc := range tests {
		if got := model.VectorRankingFinal(tc.scores, tc.limit, tc.asked, tc.returned, tc.bound); got != tc.want {
			t.Errorf("%s: VectorRankingFinal = %v, want %v", name, got, tc.want)
		}
	}
}

func TestGraphFilterIsZero(t *testing.T) {
	if !(model.GraphFilter{}).IsZero() {
		t.Error("zero filter reports a criterion")
	}
	for name, f := range map[string]model.GraphFilter{
		"ids":            {IDs: []string{}},
		"type":           {Types: []model.EntryType{model.TypeSignal}},
		"layer":          {Layers: []model.Layer{model.LayerTactical}},
		"kind":           {Kinds: []model.Kind{model.KindGap}},
		"open only":      {OpenOnly: true},
		"statuses":       {Statuses: []model.StatusKind{model.StatusOpen}},
		"participants":   {Participants: []string{"Ada"}},
		"created after":  {CreatedAfter: time.Unix(1, 0)},
		"created before": {CreatedBefore: time.Unix(1, 0)},
	} {
		if f.IsZero() {
			t.Errorf("%s filter reports zero", name)
		}
	}
}

func TestVectorScoreBound(t *testing.T) {
	tests := map[string]struct {
		lowest, want float32
	}{
		"positive takes the largest factor":  {lowest: 0.5, want: 0.55},
		"negative takes the smallest factor": {lowest: -0.4, want: -0.1},
		"zero":                               {lowest: 0, want: 0},
	}
	for name, tc := range tests {
		if got := model.VectorScoreBound(tc.lowest, 0.25, 1.1); math.Abs(float64(got-tc.want)) > 1e-6 {
			t.Errorf("%s: VectorScoreBound = %v, want %v", name, got, tc.want)
		}
	}
}

func TestGraphFilterForRepo(t *testing.T) {
	f := model.GraphFilter{IDs: []string{"20260101-100000-s-tac-aaa", "dep:20260101-100000-s-tac-bbb", "other:20260101-100000-s-tac-ccc"}}
	if got := f.ForRepo("").IDs; !slices.Equal(got, []string{"20260101-100000-s-tac-aaa"}) {
		t.Errorf("local IDs = %v", got)
	}
	if got := f.ForRepo("dep").IDs; !slices.Equal(got, []string{"20260101-100000-s-tac-bbb"}) {
		t.Errorf("dep IDs = %v", got)
	}
	if got := f.ForRepo("none").IDs; got == nil || len(got) != 0 {
		t.Errorf("IDs naming no entry of the repo = %#v, want empty and non-nil", got)
	}
	if got := (model.GraphFilter{}).ForRepo("dep").IDs; got != nil {
		t.Errorf("no ID filter = %#v, want nil", got)
	}
}
