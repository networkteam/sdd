package updatecheck_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/updatecheck"
)

//go:embed testdata/sdd.rb
var caskFixture []byte

const (
	caskExecutable = "/opt/homebrew/Caskroom/sdd/0.17.0/sdd"
	tap            = model.UpdateTap("example/homebrew-tap")
	newerNotice    = "sdd 0.18.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

type tapServer struct {
	*httptest.Server
	requests atomic.Int32
}

func newTapServer(t *testing.T, status int, body []byte) *tapServer {
	t.Helper()
	srv := &tapServer{}
	srv.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.requests.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type fixture struct {
	srv       *tapServer
	cacheFile string
	opts      updatecheck.Options
}

func newFixture(t *testing.T, status int, body []byte) *fixture {
	t.Helper()
	srv := newTapServer(t, status, body)
	cacheFile := filepath.Join(t.TempDir(), "sdd", updatecheck.CacheFileName)
	return &fixture{srv: srv, cacheFile: cacheFile, opts: updatecheck.Options{
		Version:    "0.17.0",
		Tap:        tap,
		CaskURL:    srv.URL + "/Casks/sdd.rb",
		Executable: caskExecutable,
		CacheFile:  cacheFile,
		Client:     srv.Client(),
		Now:        func() time.Time { return now },
	}}
}

func (f *fixture) writeCache(t *testing.T, checked time.Time, latest string) {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"checked": checked.Format(time.RFC3339), "latest": latest})
	if err != nil {
		t.Fatal(err)
	}
	err = os.MkdirAll(filepath.Dir(f.cacheFile), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(f.cacheFile, raw, 0o644)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) readCache(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(f.cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	var cache map[string]string
	err = json.Unmarshal(raw, &cache)
	if err != nil {
		t.Fatalf("cache file should hold JSON: %v (%s)", err, raw)
	}
	return cache
}

func TestCheckFetchesWithoutCache(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	checker := updatecheck.New(f.opts)

	err := checker.Check(t.Context())

	if err != nil {
		t.Fatal(err)
	}
	if got := f.srv.requests.Load(); got != 1 {
		t.Fatalf("a missing cache should fetch the cask once, fetched %d times", got)
	}
	if got := checker.Notice(); got != newerNotice {
		t.Errorf("Notice = %q, want %q", got, newerNotice)
	}
	cache := f.readCache(t)
	if cache["latest"] != "0.18.0" || cache["checked"] != now.Format(time.RFC3339) {
		t.Errorf("cache should record the fetched version and the check time, got %v", cache)
	}
	entries, err := os.ReadDir(filepath.Dir(f.cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the cache directory should hold the cache file alone, got %v", entries)
	}
}

func TestCheckUsesFreshCache(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	f.writeCache(t, now.Add(-model.UpdateCheckInterval+time.Minute), "0.18.0")
	checker := updatecheck.New(f.opts)

	err := checker.Check(t.Context())

	if err != nil {
		t.Fatal(err)
	}
	if got := f.srv.requests.Load(); got != 0 {
		t.Fatalf("a fresh cache should not fetch, fetched %d times", got)
	}
	if got := checker.Notice(); got != newerNotice {
		t.Errorf("Notice = %q, want %q", got, newerNotice)
	}
}

func TestCheckRefetchesStaleCache(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	f.writeCache(t, now.Add(-model.UpdateCheckInterval), "0.17.0")
	checker := updatecheck.New(f.opts)

	err := checker.Check(t.Context())

	if err != nil {
		t.Fatal(err)
	}
	if got := f.srv.requests.Load(); got != 1 {
		t.Fatalf("a stale cache should fetch the cask once, fetched %d times", got)
	}
	if got := f.readCache(t)["latest"]; got != "0.18.0" {
		t.Errorf("the refetched version should replace the cached one, got %q", got)
	}
}

func TestCheckRefetchesUnreadableCache(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	err := os.MkdirAll(filepath.Dir(f.cacheFile), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(f.cacheFile, []byte("{not json"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	checker := updatecheck.New(f.opts)

	err = checker.Check(t.Context())

	if err != nil {
		t.Fatal(err)
	}
	if got := f.readCache(t)["latest"]; got != "0.18.0" {
		t.Errorf("an unreadable cache should be rewritten from a fetch, got %q", got)
	}
}

func TestCheckFailureKeepsStoredVersion(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   []byte
		want   string
	}{
		{name: "http error", status: http.StatusInternalServerError, body: []byte("boom"), want: "500"},
		{name: "cask without version", status: http.StatusOK, body: []byte("cask \"sdd\" do\nend\n"), want: "version"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.status, tt.body)
			stale := now.Add(-2 * model.UpdateCheckInterval)
			f.writeCache(t, stale, "0.18.0")
			checker := updatecheck.New(f.opts)

			err := checker.Check(t.Context())

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("a failed fetch should report its cause, got %v", err)
			}
			if got := checker.Notice(); got != newerNotice {
				t.Errorf("the stored version should stay in use, Notice = %q", got)
			}
			if got := f.readCache(t)["checked"]; got != stale.Format(time.RFC3339) {
				t.Errorf("a failed fetch should leave the cache for the next turn to retry, checked = %q", got)
			}
		})
	}
}

func TestCheckSkipsBuildsThatDoNotApply(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*updatecheck.Options)
	}{
		{name: "dev build", mutate: func(o *updatecheck.Options) { o.Version = "dev" }},
		{name: "not under Caskroom", mutate: func(o *updatecheck.Options) { o.Executable = "/usr/local/bin/sdd" }},
		{name: "no tap", mutate: func(o *updatecheck.Options) { o.Tap = "" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, http.StatusOK, caskFixture)
			f.writeCache(t, now.Add(-2*model.UpdateCheckInterval), "0.18.0")
			tt.mutate(&f.opts)
			checker := updatecheck.New(f.opts)

			err := checker.Check(t.Context())

			if err != nil {
				t.Fatal(err)
			}
			if got := f.srv.requests.Load(); got != 0 {
				t.Fatalf("a build the check does not apply to should make no request, made %d", got)
			}
			if got := checker.Notice(); got != "" {
				t.Errorf("a build the check does not apply to should show no notice, got %q", got)
			}
		})
	}
}

func TestNoticeOnlyForNewerRelease(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	f.writeCache(t, now, "0.17.0")
	checker := updatecheck.New(f.opts)

	err := checker.Check(t.Context())

	if err != nil {
		t.Fatal(err)
	}
	if got := checker.Notice(); got != "" {
		t.Errorf("the running release should show no notice, got %q", got)
	}
}

func TestLoadReadsCacheWithoutFetching(t *testing.T) {
	f := newFixture(t, http.StatusOK, caskFixture)
	checker := updatecheck.New(f.opts)

	err := checker.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := checker.Notice(); got != "" {
		t.Errorf("no cache should leave nothing known, got %q", got)
	}

	f.writeCache(t, now.Add(-10*model.UpdateCheckInterval), "0.18.0")
	err = checker.Load()

	if err != nil {
		t.Fatal(err)
	}
	if got := f.srv.requests.Load(); got != 0 {
		t.Fatalf("Load should not fetch, fetched %d times", got)
	}
	if got := checker.Notice(); got != newerNotice {
		t.Errorf("Notice = %q, want %q", got, newerNotice)
	}
}

func TestRunChecksAtStartAndLogsFailure(t *testing.T) {
	f := newFixture(t, http.StatusBadGateway, nil)
	var logs safeBuffer
	ctx, cancel := context.WithCancel(slogutils.WithLogger(t.Context(), slog.New(slog.NewTextHandler(&logs, nil))))
	done := make(chan struct{})
	go func() {
		updatecheck.New(f.opts).Run(ctx)
		close(done)
	}()

	deadline := time.After(5 * time.Second)
	for !strings.Contains(logs.String(), "update check failed") {
		select {
		case <-deadline:
			t.Fatalf("a failed check at start should log a warning, logs: %q", logs.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done

	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "502") {
		t.Errorf("the warning should carry the failure, logs: %q", logs.String())
	}
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
