package model

// Vector search asks the index for the nearest chunks, then filters and rolls
// them up per entry. Filters remove hits after the index has cut its top K, so
// a fixed K can leave too few entries. Searches therefore widen K until the
// ranking is final.

// VectorChunkLimit is the first number of chunks to ask the index for. It
// oversamples because one large entry can own many chunks, and more when a
// filter will drop hits.
func VectorChunkLimit(limit int, filtered bool) int {
	k := max(limit*10, 50)
	if filtered {
		k *= 3
	}
	return k
}

// VectorRankingFinal reports whether the top-limit ranking from chunks seen
// so far can no longer change: the index returned fewer chunks than asked for
// (it has no more), or the limit-th entry score is at least bound, the highest
// score any unseen chunk could still give an entry (the lowest raw score seen
// times the largest boost a score can get). scores are the entry scores in
// descending order.
func VectorRankingFinal(scores []float32, limit, asked, returned int, bound float32) bool {
	if returned < asked {
		return true
	}
	return len(scores) >= limit && scores[limit-1] >= bound
}
