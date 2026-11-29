package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/llmops"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
)

// BackfillTitles titles one batch of the graph's untitled entries through the
// backfill path of Summarize, at most once per model.TitleBackfillCooldown
// and one backfill per checkout. The attempt is stamped before any work, so a
// crash counts toward the cooldown. A failure is recorded for the session
// notice and returned; a stop is no failure, and a success clears the record.
func (h *Handler) BackfillTitles(ctx context.Context, cmd *command.BackfillTitlesCmd) (err error) {
	if !cmd.Enabled {
		return nil
	}
	skip := func() {
		if cmd.OnSkipped != nil {
			cmd.OnSkipped()
		}
	}
	release, err := h.titleBackfillLock.TryLockTitleBackfill(ctx)
	if err != nil {
		return fmt.Errorf("taking the title backfill lock: %w", err)
	}
	if release == nil {
		skip()
		return nil
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the title backfill lock: %w", releaseErr))
		}
	}()

	state, err := meta.ReadTitleBackfillState(h.sddDir)
	if err != nil {
		return fmt.Errorf("reading the title backfill record: %w", err)
	}
	if !state.Due(h.now(), model.TitleBackfillCooldown) {
		skip()
		return nil
	}
	state.LastAttempt = h.now()
	if err := meta.WriteTitleBackfillState(h.sddDir, state); err != nil {
		return fmt.Errorf("stamping the title backfill attempt: %w", err)
	}

	if cmd.NoLLM != nil {
		return h.recordTitleBackfill(state, model.TitleBackfillNoLLM, fmt.Errorf("title backfill: %w", cmd.NoLLM))
	}
	runErr := h.Summarize(ctx, &command.SummarizeCmd{Backfill: true, Concurrency: 1})
	if runErr != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if runErr != nil {
		return h.recordTitleBackfill(state, model.TitleBackfillFailed, fmt.Errorf("title backfill: %w", runErr))
	}
	state.Failure = nil
	if err := meta.WriteTitleBackfillState(h.sddDir, state); err != nil {
		return fmt.Errorf("clearing the title backfill failure: %w", err)
	}
	return nil
}

// recordTitleBackfill records the failure kind and returns cause, joined
// with a failure to record it.
func (h *Handler) recordTitleBackfill(state model.TitleBackfillState, kind model.TitleBackfillFailureKind, cause error) error {
	state.Failure = &kind
	if err := meta.WriteTitleBackfillState(h.sddDir, state); err != nil {
		return errors.Join(cause, fmt.Errorf("recording the title backfill failure: %w", err))
	}
	return cause
}

// writeBackfilledTitle writes a backfilled title under the graph lock onto the
// entry as it is on disk now, and reports false for an entry that gained a
// title since the backfill read it, which keeps that title.
func (h *Handler) writeBackfilledTitle(ctx context.Context, id, filePath string, result llmops.DescriptionResult, titleOnly bool) (written bool, err error) {
	release, err := h.graphLock.LockGraph(ctx)
	if err != nil {
		return false, fmt.Errorf("taking the graph lock: %w", err)
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the graph lock: %w", releaseErr))
		}
	}()
	data, err := os.ReadFile(filePath)
	if err != nil {
		return false, fmt.Errorf("re-reading %s: %w", filePath, err)
	}
	current, err := model.ParseEntry(id+".md", string(data))
	if err != nil {
		return false, fmt.Errorf("re-reading %s: %w", filePath, err)
	}
	if current.Title != "" {
		return false, nil
	}
	current.Title = result.Title
	if !titleOnly && current.Summary == "" {
		current.Summary = result.Summary
	}
	if err := os.WriteFile(filePath, []byte(model.FormatFrontmatter(current)+"\n"+current.Content+"\n"), 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", filePath, err)
	}
	return true, nil
}
