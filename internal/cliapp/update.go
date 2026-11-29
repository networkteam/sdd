package cliapp

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/repos"
	"github.com/networkteam/sdd/internal/updatecheck"
)

const caskFetchTimeout = 30 * time.Second

type updateSource struct {
	version    string
	tap        model.UpdateTap
	executable string
}

// checker builds the update checker; a build that never checks resolves
// neither the cache root nor the executable.
func (u updateSource) checker() (*updatecheck.Checker, error) {
	opts := updatecheck.Options{
		Version:    u.version,
		Tap:        u.tap,
		CaskURL:    u.tap.CaskURL(),
		Executable: u.executable,
		Client:     &http.Client{Timeout: caskFetchTimeout},
		Now:        time.Now,
	}
	if u.tap == "" || model.IsDevVersion(u.version) {
		return updatecheck.New(opts), nil
	}
	loc, err := repos.DefaultLocations()
	if err != nil {
		return nil, err
	}
	opts.CacheFile = filepath.Join(loc.CacheRoot, updatecheck.CacheFileName)
	if opts.Executable == "" {
		path, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locating the sdd executable: %w", err)
		}
		opts.Executable, err = filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("resolving the sdd executable: %w", err)
		}
	}
	return updatecheck.New(opts), nil
}
