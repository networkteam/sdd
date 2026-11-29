package meta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"

	"github.com/networkteam/sdd/internal/model"
)

// TitleBackfillStatePath is the checkout's record of its background title
// backfill (model.TitleBackfillState).
func TitleBackfillStatePath(sddDir string) string {
	return filepath.Join(TmpDir(sddDir), "title-backfill.json")
}

// ReadTitleBackfillState reads the checkout's backfill record, the zero
// state when there is none.
func ReadTitleBackfillState(sddDir string) (model.TitleBackfillState, error) {
	var state model.TitleBackfillState
	data, err := os.ReadFile(TitleBackfillStatePath(sddDir))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("reading %s: %w", TitleBackfillStatePath(sddDir), err)
	}
	return state, nil
}

// WriteTitleBackfillState replaces the checkout's backfill record through a
// rename, so a reader never sees half of it.
func WriteTitleBackfillState(sddDir string, state model.TitleBackfillState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	path := TitleBackfillStatePath(sddDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TitleBackfillNotices are the notices served while the checkout's last
// background title backfill failed; none while the backfill is switched off,
// since nothing retries it then.
func TitleBackfillNotices(sddDir string, enabled bool) ([]string, error) {
	if !enabled {
		return nil, nil
	}
	state, err := ReadTitleBackfillState(sddDir)
	if err != nil {
		return nil, err
	}
	if notice := state.Notice(model.TitleBackfillCooldown); notice != "" {
		return []string{notice}, nil
	}
	return nil, nil
}

// TitleBackfillLock keeps one background title backfill running per checkout.
type TitleBackfillLock struct{ SDDDir string }

// TryLockTitleBackfill takes the lock when it is free; release is nil while
// another process holds it.
func (l TitleBackfillLock) TryLockTitleBackfill(context.Context) (release func() error, err error) {
	if err := os.MkdirAll(TmpDir(l.SDDDir), 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(TmpDir(l.SDDDir), "title-backfill.lock"))
	locked, err := lock.TryLock()
	if err != nil || !locked {
		return nil, err
	}
	return lock.Unlock, nil
}
