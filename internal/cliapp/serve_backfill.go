package cliapp

import (
	"context"
	"errors"
	"time"

	"github.com/networkteam/slogutils"
	"github.com/urfave/cli/v3"

	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/repos"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	localadapter "github.com/networkteam/sdd/pkg/local"
)

// backfillStopWait bounds how long a stopping `sdd serve` waits for its title
// backfill to finish the write and commit it is in.
const backfillStopWait = 10 * time.Second

// backfillTitles starts the background title backfill of a `sdd serve` where
// titles.backfill is on, and returns the wait for it. The backfill outlives
// ctx so a session ending mid-batch does not cut a commit short; the wait
// stops it and gives it backfillStopWait to commit what it wrote. Its
// failure is logged here and recorded for the session notice.
func backfillTitles(ctx context.Context, cmd *cli.Command, graphDir, sddDir string, cfg *model.PerRepoConfig, reg *repos.Registry, runner pkgllm.Runner) (wait func()) {
	if cfg == nil || !cfg.Titles.Backfills() {
		return func() {}
	}
	backfill := &command.BackfillTitlesCmd{Enabled: true}
	if runner == nil {
		backfill.NoLLM = errors.New("no LLM runner is configured")
	}
	handler := handlers.New(withTitleSearch(cmd, handlers.Options{
		Stderr:            cmd.ErrWriter,
		GraphDir:          graphDir,
		SDDDir:            sddDir,
		Reader:            finders.New(finders.Options{Config: cfg, Repos: reg}),
		LLMRunner:         runner,
		Committer:         git.CLI{},
		Language:          configLanguage(cfg),
		TitleBackfillLock: meta.TitleBackfillLock{SDDDir: sddDir},
		GraphLock:         localadapter.GraphLock{Dir: graphDir},
	}))
	log := slogutils.FromContext(ctx)
	runCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := handler.BackfillTitles(runCtx, backfill)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Warn("title backfill failed", "err", err)
		}
	}()
	return func() {
		stop()
		select {
		case <-done:
		case <-time.After(backfillStopWait):
			log.Warn("title backfill still running at exit", "waited", backfillStopWait)
		}
	}
}
