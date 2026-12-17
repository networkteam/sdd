package cliapp

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/networkteam/sdd/internal/cliout"
	clitui "github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/handlers"
	"github.com/networkteam/sdd/internal/index"
	localembed "github.com/networkteam/sdd/internal/llm/embed"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/repos"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

// resolveEmbeddingConfig builds the effective EmbeddingConfig by merging
// .sdd/config.yaml + .sdd/config.local.yaml and applying CLI flag
// overrides. Mirrors resolveLLMConfig — same precedence rules, same
// IsSet check so unset flags don't clobber config defaults.
func resolveEmbeddingConfig(cmd *cli.Command) (model.EmbeddingConfig, error) {
	var cfg model.EmbeddingConfig
	fileCfg, err := loadConfig()
	if err != nil {
		return cfg, err
	}
	if fileCfg != nil {
		cfg = fileCfg.Embedding
	}
	if cmd.IsSet("embedding-provider") {
		cfg.Provider = cmd.String("embedding-provider")
	}
	if cmd.IsSet("embedding-model") {
		cfg.Model = cmd.String("embedding-model")
	}
	if cmd.IsSet("embedding-endpoint") {
		cfg.Endpoint = cmd.String("embedding-endpoint")
	}
	if cmd.IsSet("embedding-ollama-endpoint") {
		cfg.OllamaEndpoint = cmd.String("embedding-ollama-endpoint")
	}
	if cmd.IsSet("embedding-batch-size") {
		cfg.BatchSize = int(cmd.Int("embedding-batch-size"))
	}
	if cmd.IsSet("embedding-dimensions") {
		cfg.Dimensions = int(cmd.Int("embedding-dimensions"))
	}
	if cmd.IsSet("embedding-rate-limit-rps") {
		cfg.RateLimitRPS = cmd.Float("embedding-rate-limit-rps")
	}
	return cfg, nil
}

// embeddingFlags returns the CLI flag set used by both `sdd index` and
// `sdd search` — they share the same surface so users tune embedding
// behaviour the same way regardless of entry point.
func embeddingFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:  "embedding-provider",
			Usage: "Embedding provider (openai, ollama) — overrides config",
		},
		&cli.StringFlag{
			Name:  "embedding-model",
			Usage: "Embedding model identifier — overrides config",
		},
		&cli.StringFlag{
			Name:  "embedding-endpoint",
			Usage: "OpenAI-compatible base URL — overrides config",
		},
		&cli.StringFlag{
			Name:  "embedding-ollama-endpoint",
			Usage: "Ollama base URL — overrides config",
		},
		&cli.IntFlag{
			Name:  "embedding-batch-size",
			Usage: "Inputs per embedding call — overrides config",
		},
		&cli.IntFlag{
			Name:  "embedding-dimensions",
			Usage: "Override the embedded vector size (e.g. for OpenAI matryoshka)",
		},
		&cli.FloatFlag{
			Name:  "embedding-rate-limit-rps",
			Usage: "Rate limit for remote embedding providers — overrides config",
		},
	}
}

// resolveIndexStore resolves the machine-global index store for the current
// repo under the given embedder: <cacheRoot>/index/<repo-key>/<fp-hash>.
// The repo key is the committed repo_id when declared — shared by the
// checkout, its worktrees, and the connected-repo cache — else a hash of
// the repo root. Returns ("", err) when no .sdd is found.
func resolveIndexStore(emb embed.Embedder) (string, error) {
	sddDir, err := resolveSDDDir()
	if err != nil {
		return "", err
	}
	cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	var repoID model.RepoID
	if cfg != nil {
		repoID = cfg.RepoID
	}
	loc, err := repos.DefaultLocations()
	if err != nil {
		return "", err
	}
	stableRoot, err := git.StableRepoRoot(filepath.Dir(sddDir))
	if err != nil {
		return "", err
	}
	key := index.RepoKey(repoID, stableRoot)
	return index.StoreDir(loc.CacheRoot, key, emb.Fingerprint()), nil
}

// crossRepoEmbedder builds the embedder for a cross-repo search: the
// user-global embedding config defines the one vector space every selected
// index shares, so it wins over the project-local block; with no global
// embedding configured, the local resolution applies (and member indexes
// build under that fingerprint instead).
func crossRepoEmbedder(cmd *cli.Command) (handlers.IndexEmbedder, error) {
	reg, _, err := defaultRepos()
	if err != nil {
		return handlers.IndexEmbedder{}, err
	}
	gcfg, err := reg.Load()
	if err != nil {
		// A broken global config must surface, not silently fall back to
		// the local embedder (which would build in a different vector space).
		return handlers.IndexEmbedder{}, err
	}
	if gcfg.Embedding.Provider != "" {
		return newEmbedder(gcfg.Embedding)
	}
	return buildEmbedder(cmd)
}

// buildEmbedder constructs the configured embedder, or returns the zero value
// (nil Embedder) when no provider is configured. Errors only on
// misconfiguration (unknown provider, missing required fields).
func buildEmbedder(cmd *cli.Command) (handlers.IndexEmbedder, error) {
	cfg, err := resolveEmbeddingConfig(cmd)
	if err != nil {
		return handlers.IndexEmbedder{}, err
	}
	if cfg.Provider == "" {
		return handlers.IndexEmbedder{}, nil
	}
	return newEmbedder(cfg)
}

// newEmbedder composes the local embedder the way newRunner composes the chat
// runner: the factory's bounded, rate-limited adapter, observed into the stats
// sink per request, batched to the configured size outside the observer so one
// stats row is one round-trip.
func newEmbedder(cfg model.EmbeddingConfig) (handlers.IndexEmbedder, error) {
	emb, err := localembed.New(cfg)
	if err != nil {
		return handlers.IndexEmbedder{}, err
	}
	size := localembed.BatchSize(cfg)
	return handlers.IndexEmbedder{Embedder: embed.Batched(embed.Observed(emb, statsSink()), size), BatchSize: size}, nil
}

// withTitleSearch gives the handler's title calls the configured embedder over
// the repo's search index; without an embedding provider they search nothing.
func withTitleSearch(cmd *cli.Command, opts handlers.Options) handlers.Options {
	opts.TitleSearch = handlers.TitleSearchFunc(func(ctx context.Context) (embed.Embedder, *index.Index, error) {
		emb, err := buildEmbedder(cmd)
		if err != nil || emb.Embedder == nil {
			return nil, nil, err
		}
		dir, err := resolveIndexStore(emb)
		if err != nil {
			return nil, nil, err
		}
		store, err := index.OpenBuilt(dir)
		if err != nil || store == nil {
			return nil, nil, err
		}
		return emb.Embedder, store, nil
	})
	return opts
}

func indexCmd() *cli.Command {
	return &cli.Command{
		Name:     "index",
		Usage:    "Build or refresh the search index over .sdd/graph",
		Commands: []*cli.Command{indexGCCmd()},
		Flags: append(embeddingFlags(),
			&cli.BoolFlag{
				Name:  "force",
				Usage: "Re-embed every entry, even those whose hash and fingerprint match the manifest; stored versions of other derivation rules stay",
			},
			&cli.StringSliceFlag{
				Name:  "repo",
				Usage: "Also build a dependency's index by its repo-id (repeatable; must be in the declared dependency closure) — eager pre-indexing so the first cross-repo search is warm",
			},
			&cli.BoolFlag{
				Name:  "all-repos",
				Usage: "Also build the index of every repo in the declared dependency closure",
			},
		),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			repoSelection := repoIDArgs(cmd.StringSlice("repo"))
			allRepos := cmd.Bool("all-repos")
			crossRepo := allRepos || len(repoSelection) > 0

			// Cross-repo pre-indexing must build under the one vector space
			// every connected index shares (the global embedding config), so
			// the local index it warms matches what a cross-repo search reads.
			var emb handlers.IndexEmbedder
			var err error
			if crossRepo {
				emb, err = crossRepoEmbedder(cmd)
			} else {
				emb, err = buildEmbedder(cmd)
			}
			if err != nil {
				return err
			}
			if emb.Embedder == nil {
				return fmt.Errorf("no embedding provider configured (set embedding.provider in .sdd/config.local.yaml or pass --embedding-provider)")
			}

			graphDir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			idxDir, err := resolveIndexStore(emb)
			if err != nil {
				return err
			}
			reader, err := newReadFinder()
			if err != nil {
				return err
			}

			h := handlers.NewIndexHandler(handlers.IndexHandlerOptions{
				Stderr:   cmd.ErrWriter,
				GraphDir: graphDir,
				IndexDir: idxDir,
				Embedder: emb,
				Reader:   reader,
			})

			force := cmd.Bool("force")

			start := time.Now()
			prog := newEmbedProgress()

			var doneIndexed, doneSkipped int
			var haveSummary bool
			buildCmd := prog.localBuild(force, func(indexed, skipped int) {
				doneIndexed, doneSkipped, haveSummary = indexed, skipped, true
			})

			var connH *handlers.Handler
			var repoIDs []model.RepoID
			if crossRepo {
				_, mgr, err := defaultRepos()
				if err != nil {
					return err
				}
				connH = handlers.New(handlers.Options{Stderr: cmd.ErrWriter, Reader: reader, Repos: mgr})
				if err := connH.RefreshDependencyClosure(ctx, dependencyRefreshCmd(ctx)); err != nil {
					return err
				}
				closure, err := reader.DependencyClosure(ctx, query.DependencyClosureQuery{})
				if err != nil {
					return err
				}
				if repoIDs, err = model.SelectRepos(repoSelection, allRepos, closure); err != nil {
					return err
				}
			}
			// --force reaches connected member stores too, repairing a stale
			// or corrupt connected index rather than stopping at the local one.
			fill := prog.connected(force)

			work := func(ctx context.Context) (struct{}, error) {
				if err := h.Build(ctx, buildCmd); err != nil {
					return struct{}{}, err
				}
				if crossRepo {
					if err := connH.BuildConnectedIndexes(ctx, repoIDs, emb, fill); err != nil {
						return struct{}{}, err
					}
				}
				return struct{}{}, nil
			}

			// Indexing logs persist (the per-entry indexed lines scroll above
			// the footer). On a TTY the coordinator owns whether a program
			// runs: a warm index does no work and stays dormant/silent; a real
			// build arms and shows the inline view.
			if cliout.IsInteractive(cmd.ErrWriter) {
				_, err = clitui.Interactive(ctx, transientViewPolicy(),
					clitui.View{Reader: cmd.Reader, Writer: cmd.ErrWriter, InitialPhase: model.PhaseIndexing, Progress: prog.reporter, StreamLogs: true}, work)
			} else {
				_, err = work(ctx)
			}
			if err != nil {
				return err
			}
			if haveSummary { // styled summary to clean stdout, after teardown
				detail := fmt.Sprintf("(%d skipped) in %s", doneSkipped, time.Since(start).Round(time.Millisecond))
				if crossRepo {
					detail = fmt.Sprintf("(%d skipped) + %d connected repo(s) in %s",
						doneSkipped, len(repoIDs), time.Since(start).Round(time.Millisecond))
				}
				// Nothing collects on its own any more, so the store size is
				// the prompt for `sdd index gc` (d-tac-c9c).
				if size, err := index.StoreSize(idxDir); err == nil {
					detail += " · store " + presenters.HumanBytes(size)
				}
				presenters.RenderResultLine(cmd.Writer,
					fmt.Sprintf("indexed %d entries", doneIndexed), detail)
			}
			return nil
		},
	}
}

// embedNote renders the live footer note naming the batch currently being
// embedded — the "what's in flight" the chunk count alone can't convey.
func embedNote(entryIDs []string, chunks int) string {
	entryWord, chunkWord := "entries", "chunks"
	if len(entryIDs) == 1 {
		entryWord = "entry"
	}
	if chunks == 1 {
		chunkWord = "chunk"
	}
	return fmt.Sprintf("embedding %d %s · %d %s", len(entryIDs), entryWord, chunks, chunkWord)
}

func searchCmd() *cli.Command {
	return &cli.Command{
		Name:  "search",
		Usage: "Search the graph by keyword (--term), semantic phrase (--query), or both (hybrid)",
		Flags: append(embeddingFlags(),
			&cli.StringSliceFlag{
				Name:    "term",
				Aliases: []string{"t"},
				Usage:   "Keyword (regex) — repeatable; multiple values combine with AND",
			},
			&cli.StringFlag{
				Name:    "query",
				Aliases: []string{"q"},
				Usage:   "Phrase for semantic vector search; required for --query / hybrid mode",
			},
			&cli.StringFlag{
				Name:  "type",
				Usage: "Filter by type (d, s)",
			},
			&cli.StringFlag{
				Name:  "layer",
				Usage: "Filter by layer (stg, cpt, tac, ops, prc)",
			},
			&cli.StringFlag{
				Name:  "kind",
				Usage: "Filter by kind",
			},
			&cli.BoolFlag{
				Name:  "include-superseded",
				Usage: "Include entries whose status is superseded-by another (excluded by default)",
			},
			&cli.IntFlag{
				Name:  "limit",
				Usage: "Maximum entries returned (default 10)",
				Value: query.DefaultSearchLimit,
			},
			&cli.IntFlag{
				Name:  "max-citations",
				Usage: "Maximum citations per entry (default 1: the strongest matching chunk) — 0 for entry headers only (no snippets), higher to surface multiple matching chunks",
			},
			&cli.StringSliceFlag{
				Name:  "repo",
				Usage: "Also search a dependency by its repo-id (repeatable, additive to the local graph; must be in the declared dependency closure)",
			},
			&cli.BoolFlag{
				Name:  "all-repos",
				Usage: "Also search every repo in the declared dependency closure",
			},
		),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			terms := cmd.StringSlice("term")
			phrase := cmd.String("query")
			if len(terms) == 0 && phrase == "" {
				return fmt.Errorf("at least one of --term or --query is required")
			}
			repoSelection := repoIDArgs(cmd.StringSlice("repo"))
			allRepos := cmd.Bool("all-repos")
			crossRepo := allRepos || len(repoSelection) > 0

			g, err := loadGraph(cmd)
			if err != nil {
				return err
			}

			graphDir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}

			var (
				emb    handlers.IndexEmbedder
				idxDir string
				ih     *handlers.IndexHandler
			)
			needsVector := phrase != ""
			if needsVector {
				if crossRepo {
					emb, err = crossRepoEmbedder(cmd)
				} else {
					emb, err = buildEmbedder(cmd)
				}
				if err != nil {
					return err
				}
				if emb.Embedder == nil {
					return fmt.Errorf("vector search requires an embedding provider — set embedding.provider in .sdd/config.local.yaml")
				}
				idxDir, err = resolveIndexStore(emb)
				if err != nil {
					return err
				}
				reader, err := newReadFinder()
				if err != nil {
					return err
				}
				ih = handlers.NewIndexHandler(handlers.IndexHandlerOptions{
					Stderr:   cmd.ErrWriter,
					GraphDir: graphDir,
					IndexDir: idxDir,
					Embedder: emb,
					Reader:   reader,
				})
			}

			reg, mgr, err := defaultRepos()
			if err != nil {
				return err
			}

			var typ model.EntryType
			if t := cmd.String("type"); t != "" {
				if resolved, ok := model.TypeFromAbbrev[t]; ok {
					typ = resolved
				} else {
					typ = model.EntryType(t)
				}
			}
			var layer model.Layer
			if l := cmd.String("layer"); l != "" {
				if resolved, ok := model.LayerFromAbbrev[l]; ok {
					layer = resolved
				} else {
					layer = model.Layer(l)
				}
			}
			var kind model.Kind
			if k := cmd.String("kind"); k != "" {
				kind = model.Kind(k)
			}

			// The default is applied here, not in the struct: an unset flag
			// uses DefaultMaxCitationsPerEntry, while an explicit value —
			// including --max-citations 0 (headers only) — passes through
			// literally. cmd.IsSet distinguishes "user gave 0" from "unset".
			maxCitations := query.DefaultMaxCitationsPerEntry
			if cmd.IsSet("max-citations") {
				maxCitations = int(cmd.Int("max-citations"))
			}
			sq := query.SearchQuery{
				SyncMode:             query.SearchSyncAll,
				Terms:                terms,
				Phrase:               phrase,
				Filter:               searchFilter(typ, layer, kind),
				IncludeSuperseded:    cmd.Bool("include-superseded"),
				Limit:                int(cmd.Int("limit")),
				MaxCitationsPerEntry: maxCitations,
				Repos:                repoSelection,
				AllRepos:             allRepos,
			}

			// Lazy-fill (when vector search needs a warm index) then query. On a
			// TTY the coordinator owns whether a footer appears: a warm index
			// does no work and stays dormant/silent, while a real fill — local,
			// or the connected-repo member builds that were the silent
			// 35-minute hang — arms the determinate footer that clears before
			// results render. Indexing is transient for search, so its per-entry
			// log lines are not streamed. Off-TTY (and for agents) the plain
			// path stays quiet at the Warn floor.
			showView := cliout.IsInteractive(cmd.ErrWriter)
			var prog *embedProgress
			if showView {
				prog = newEmbedProgress()
			}
			work := func(ctx context.Context) (*query.SearchResult, error) {
				if needsVector {
					lazy := &command.LazyFillIndexCmd{}
					if prog != nil {
						lazy = prog.lazyFill()
					}
					if err := ih.LazyFill(ctx, lazy); err != nil {
						return nil, err
					}
				}
				// Build the finder after lazy-fill so its index snapshot reflects
				// the chunks the fill just committed — the fill writes under its
				// own exclusive lock (index.WriteStore), so a snapshot opened
				// before it would miss the new rows.
				var idxStore *index.Index
				if needsVector {
					idxStore, err = index.Open(idxDir)
					if err != nil {
						return nil, err
					}
				}
				opts := finders.SearchFinderOptions{
					Graph:      g,
					GraphDir:   graphDir,
					Embedder:   emb,
					IndexStore: idxStore,
					Repos:      reg,
				}
				if !crossRepo {
					return finders.NewSearchFinder(opts).Search(ctx, sq)
				}
				// Side effects first (closure refresh + member index fill, the
				// cross-repo analog of the local lazy-fill above), then the pure
				// cross-graph read over the refreshed closure.
				reader, err := newReadFinder()
				if err != nil {
					return nil, err
				}
				h := handlers.New(handlers.Options{Stderr: cmd.ErrWriter, Reader: reader, Repos: mgr})
				refresh := dependencyRefreshCmd(ctx)
				var fill *command.BuildConnectedIndexesCmd
				if prog != nil {
					fill = prog.connected(false)
					refresh.OnPhase = fill.OnPhase
				}
				if err := h.PrepareCrossRepoSearch(ctx, sq, emb, refresh, fill); err != nil {
					return nil, err
				}
				if opts.Closure, err = reader.DependencyClosure(ctx, query.DependencyClosureQuery{}); err != nil {
					return nil, err
				}
				return finders.MultiSearch(ctx, finders.NewSearchFinder(opts), sq)
			}

			var res *query.SearchResult
			if showView {
				// Vector search: the footer tracks the fill (embedding) — the
				// work taking time; the bar appears once a chunk total is known
				// and the phase label reads "indexing".
				view := clitui.View{Reader: cmd.Reader, Writer: cmd.ErrWriter, InitialPhase: model.PhaseIndexing, Progress: prog.reporter, StreamLogs: false}
				if !needsVector {
					// Text-only cross-repo does no embedding — the work is
					// freshening connected caches. The freshen step reports
					// connecting/syncing, so the label stays phase-true (never
					// "indexing"); no chunk bar (no total), and the "cloning
					// connected repo" log streams rather than hiding the wait.
					view = clitui.View{Reader: cmd.Reader, Writer: cmd.ErrWriter, InitialPhase: model.PhaseConnecting, Progress: prog.reporter, StreamLogs: true}
				}
				res, err = clitui.Interactive(ctx, transientViewPolicy(), view, work)
			} else {
				res, err = work(ctx)
			}
			if err != nil {
				return err
			}

			presenters.RenderSearch(cmd.Writer, res.Structured())
			return nil
		},
	}
}

// transientViewPolicy is the durable-vs-ephemeral policy shared by the
// indexing commands: the live view is chatty (Info), warnings and above
// survive to the durable stderr sink, and on an error the last entries (any
// level) are flushed so the context around a failure isn't lost with the view.
func transientViewPolicy() cliout.Policy {
	return cliout.Policy{
		Display:        slog.LevelInfo,
		KeepAtOrAbove:  slog.LevelWarn,
		FingersCrossed: &cliout.FingersCrossed{Trigger: slog.LevelError, Tail: 50},
	}
}

// searchFilter keeps the entries matching each flag given.
func searchFilter(typ model.EntryType, layer model.Layer, kind model.Kind) model.GraphFilter {
	var f model.GraphFilter
	if typ != "" {
		f.Types = []model.EntryType{typ}
	}
	if layer != "" {
		f.Layers = []model.Layer{layer}
	}
	if kind != "" {
		f.Kinds = []model.Kind{kind}
	}
	return f
}
