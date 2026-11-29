package model

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// TitleBackfillBatch is the most untitled entries one background title
// backfill titles; the rest wait for a later `sdd serve` start.
const TitleBackfillBatch = 10

// TitleBackfillCooldown is the least time between two background title
// backfills of one checkout, so a failing LLM is not called on every start.
const TitleBackfillCooldown = 15 * time.Minute

// UntitledNewestFirst returns up to limit entries without a title, newest
// first. Embedded entries have no file to write and are left out.
func UntitledNewestFirst(entries []*Entry, limit int) []*Entry {
	var untitled []*Entry
	for _, e := range entries {
		if !e.Embedded && e.Title == "" {
			untitled = append(untitled, e)
		}
	}
	slices.SortFunc(untitled, func(a, b *Entry) int { return strings.Compare(b.ID, a.ID) })
	return untitled[:min(len(untitled), limit)]
}

// TitleBackfillFailureKind names why a background title backfill failed. The
// agent is served a fixed sentence per kind, never an error's own text, since
// served text reads as instructions; the error itself goes to the serve log.
type TitleBackfillFailureKind string

const (
	// TitleBackfillNoLLM: no LLM runner could be built from the config.
	TitleBackfillNoLLM TitleBackfillFailureKind = "no-llm"
	// TitleBackfillFailed: a title call, a write or the commit failed.
	TitleBackfillFailed TitleBackfillFailureKind = "failed"
)

var titleBackfillFailureSentences = map[TitleBackfillFailureKind]string{
	TitleBackfillNoLLM:  "no LLM is configured",
	TitleBackfillFailed: "a title call, a write or the commit failed",
}

// TitleBackfillState is what one checkout records about its background title
// backfill: when the last one started, which bounds the next by
// TitleBackfillCooldown, and how the last one failed, nil after a success.
type TitleBackfillState struct {
	LastAttempt time.Time                 `json:"last_attempt"`
	Failure     *TitleBackfillFailureKind `json:"failure,omitempty"`
}

// Due reports whether a backfill may start at now.
func (s TitleBackfillState) Due(now time.Time, cooldown time.Duration) bool {
	return s.LastAttempt.IsZero() || now.Sub(s.LastAttempt) >= cooldown
}

// Notice is the sentence served while the last backfill failed, empty after
// a success or before any backfill.
func (s TitleBackfillState) Notice(cooldown time.Duration) string {
	if s.Failure == nil {
		return ""
	}
	return fmt.Sprintf("The background title backfill failed: %s. It is tried again after %s; the error is in the `sdd serve` log. Tell the user, who fixes the cause.",
		titleBackfillFailureSentences[*s.Failure], s.LastAttempt.Add(cooldown).Local().Format("2006-01-02 15:04"))
}
