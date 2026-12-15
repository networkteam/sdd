// Package updatecheck learns whether the Homebrew tap a cask-installed sdd
// came from carries a newer release. One cache file per machine lets every
// sdd process share a fetch for model.UpdateCheckInterval.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/model"
)

// CacheFileName is the cache file's name under the sdd cache root.
const CacheFileName = "update-check.json"

const maxCaskBytes = 1 << 20

// Options configure a Checker.
type Options struct {
	// Version is the running binary's version.
	Version string
	Tap     model.UpdateTap
	// CaskURL is where the tap's cask is fetched from.
	CaskURL string
	// Executable is the running binary's path, symlinks resolved.
	Executable string
	CacheFile  string
	Client     *http.Client
	Now        func() time.Time
}

// Checker holds the latest version known for the tap.
type Checker struct {
	opts   Options
	mu     sync.Mutex
	latest string
}

func New(opts Options) *Checker {
	return &Checker{opts: opts}
}

// Applies reports whether this binary checks for updates at all; when it
// does not, no request is made and no notice shown.
func (c *Checker) Applies() bool {
	return model.UpdateCheckApplies(c.opts.Version, c.opts.Tap, c.opts.Executable)
}

// Run checks at once and then every model.UpdateCheckInterval until ctx
// ends. A failed check is logged and retried on the next turn; it never
// stops the caller.
func (c *Checker) Run(ctx context.Context) {
	if !c.Applies() {
		return
	}
	ticker := time.NewTicker(model.UpdateCheckInterval)
	defer ticker.Stop()
	for {
		err := c.Check(ctx)
		if err != nil {
			slogutils.FromContext(ctx).Warn("update check failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Check takes the latest version from the cache file, fetching the cask and
// rewriting the file when the cached one is stale, missing or unreadable.
// On a failed fetch the previously stored version stays in use.
func (c *Checker) Check(ctx context.Context) error {
	if !c.Applies() {
		return nil
	}
	entry, err := readCache(c.opts.CacheFile)
	switch {
	case err == nil:
		c.remember(entry.Latest)
		if !model.UpdateCheckDue(entry.Checked, c.opts.Now()) {
			return nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		slogutils.FromContext(ctx).Warn("update check cache unreadable, fetching", "file", c.opts.CacheFile, "err", err)
	}
	latest, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	c.remember(latest)
	return writeCache(c.opts.CacheFile, cacheEntry{Checked: c.opts.Now(), Latest: latest})
}

// Load takes the latest version from the cache file without fetching. A
// missing file leaves nothing known.
func (c *Checker) Load() error {
	if !c.Applies() {
		return nil
	}
	entry, err := readCache(c.opts.CacheFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	c.remember(entry.Latest)
	return nil
}

// Notice is the line telling the user to upgrade, empty unless a newer
// release is known.
func (c *Checker) Notice() string {
	if !c.Applies() {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return model.UpdateNotice(c.latest, c.opts.Version, c.opts.Tap)
}

func (c *Checker) remember(latest string) {
	if latest == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = latest
}

func (c *Checker) fetch(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.opts.CaskURL, nil)
	if err != nil {
		return "", fmt.Errorf("building cask request: %w", err)
	}
	resp, err := c.opts.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching cask %s: %w", c.opts.CaskURL, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetching cask %s: %s", c.opts.CaskURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCaskBytes))
	if err != nil {
		return "", fmt.Errorf("reading cask %s: %w", c.opts.CaskURL, err)
	}
	version, err := model.ParseCaskVersion(body)
	if err != nil {
		return "", fmt.Errorf("parsing cask %s: %w", c.opts.CaskURL, err)
	}
	return version, nil
}

type cacheEntry struct {
	Checked time.Time
	Latest  string
}

type cacheFile struct {
	Checked string `json:"checked"`
	Latest  string `json:"latest"`
}

func readCache(path string) (cacheEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return cacheEntry{}, err
	}
	var file cacheFile
	err = json.Unmarshal(raw, &file)
	if err != nil {
		return cacheEntry{}, fmt.Errorf("decoding %s: %w", path, err)
	}
	checked, err := time.Parse(time.RFC3339, file.Checked)
	if err != nil {
		return cacheEntry{}, fmt.Errorf("decoding %s: %w", path, err)
	}
	return cacheEntry{Checked: checked, Latest: file.Latest}, nil
}

func writeCache(path string, entry cacheEntry) error {
	raw, err := json.Marshal(cacheFile{Checked: entry.Checked.UTC().Format(time.RFC3339), Latest: entry.Latest})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	_, err = tmp.Write(append(raw, '\n'))
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
