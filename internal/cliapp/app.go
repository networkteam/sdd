package cliapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/networkteam/sdd/internal/cliout"
	"github.com/networkteam/sdd/internal/cliout/tui"
	"github.com/networkteam/sdd/internal/command"
	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/git"
	"github.com/networkteam/sdd/internal/handlers"
	localembed "github.com/networkteam/sdd/internal/llm/embed"
	"github.com/networkteam/sdd/internal/llm/factory"
	"github.com/networkteam/sdd/internal/llmstats"
	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/internal/repos"
	sddapp "github.com/networkteam/sdd/pkg/application"
	pkgllm "github.com/networkteam/sdd/pkg/llm"
	"github.com/networkteam/slogutils"
	"github.com/urfave/cli/v3"
)

// Options supplies the process boundary for one command tree.
type Options struct {
	Version   string
	Reader    io.Reader
	Writer    io.Writer
	ErrWriter io.Writer
}

// resolveLLMConfig builds the effective LLMConfig for a command from the
// config overlay (user-global base, then .sdd/config.yaml, then
// .sdd/config.local.yaml) and applies CLI flag overrides. Missing config
// yields a zero-value config — the factory supplies defaults (claude-cli
// provider, default model). Flags that were not explicitly set by the user
// are skipped so defaults from file config remain in effect. A parse failure
// in any config layer propagates — broken config must not silently run on
// defaults.
func resolveLLMConfig(cmd *cli.Command) (model.LLMConfig, error) {
	var cfg model.LLMConfig
	fileCfg, err := loadConfig()
	if err != nil {
		return cfg, err
	}
	if fileCfg != nil {
		cfg = fileCfg.LLM
	}
	if cmd.IsSet("provider") {
		cfg.Provider = cmd.String("provider")
	}
	if cmd.IsSet("model") {
		cfg.Model = cmd.String("model")
	}
	// preflight-model is a legacy alias for --model in the `sdd new` context.
	if cmd.IsSet("preflight-model") {
		cfg.Model = cmd.String("preflight-model")
	}
	if cmd.IsSet("concurrency") {
		cfg.Concurrency = int(cmd.Int("concurrency"))
	}
	return cfg, nil
}

// newRunner builds the composed llm.Runner this host injects everywhere: the
// factory's provider + rate-limit + timeout stack, wrapped in the observing
// decorator that writes the stats rows `sdd stats` reads. Errors surface
// misconfiguration (unknown provider, missing API key, broken config file)
// at CLI entry so failures are visible before graph work begins.
// timeoutFlag optionally names a per-command duration flag that overrides the
// configured llm.timeout ("" means config or the factory default).
func newRunner(cmd *cli.Command, timeoutFlag string) (pkgllm.Runner, error) {
	cfg, err := resolveLLMConfig(cmd)
	if err != nil {
		return nil, err
	}
	if timeoutFlag != "" {
		d, err := resolveTimeout(cmd, timeoutFlag)
		if err != nil {
			return nil, err
		}
		if d > 0 {
			cfg.Timeout = d.String()
		}
	}
	runner, err := factory.New(cfg)
	if err != nil {
		return nil, err
	}
	return pkgllm.Observed(runner, statsSink()), nil
}

// statsSink is the recording sink both the chat runner and the embedder are
// observed into: one debug log line per call, and one row in .sdd/stats/llm.jsonl
// that `sdd stats` reads. Best-effort: outside an sdd repo, or when the sink
// directory cannot be created, calls are logged but not recorded.
func statsSink() pkgllm.StatsSink {
	sddDir, err := resolveSDDDir()
	if err != nil {
		return llmstats.Logged(nil)
	}
	fileSink, err := llmstats.NewFileSink(filepath.Join(sddDir, "stats"))
	if err != nil {
		return llmstats.Logged(nil)
	}
	return llmstats.Logged(fileSink)
}

// resolveTimeout returns the per-call LLM timeout for the given flag name,
// preferring the user's explicit --<flag> over the llm.timeout field in
// config. Falls back to the flag's default Value when neither is set.
func resolveTimeout(cmd *cli.Command, flagName string) (time.Duration, error) {
	if cmd.IsSet(flagName) {
		return cmd.Duration(flagName), nil
	}
	d, err := configuredLLMTimeout(cmd)
	if err != nil {
		return 0, err
	}
	if d > 0 {
		return d, nil
	}
	return cmd.Duration(flagName), nil
}

// configuredLLMTimeout returns the llm.timeout field from config, or zero when
// it is unset or unparseable. Callers with no flag of their own (sdd serve)
// take it directly and let their own default stand in for zero.
func configuredLLMTimeout(cmd *cli.Command) (time.Duration, error) {
	cfg, err := resolveLLMConfig(cmd)
	if err != nil {
		return 0, err
	}
	if cfg.Timeout == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(cfg.Timeout)
	if err != nil || d <= 0 {
		return 0, nil
	}
	return d, nil
}

// readOnlyRunner satisfies llm.Runner but always errors on Run. Used by
// read-only CLI commands (status, list, show, lint, wip list) so they
// don't need LLM configuration to operate.
var readOnlyRunner pkgllm.RunnerFunc = func(context.Context, pkgllm.Request) (pkgllm.Result, error) {
	return pkgllm.Result{}, fmt.Errorf("no llm runner configured for this command")
}

// newReadFinder builds a Finder suitable for read-only operations. The
// runner errors on invocation so accidental use in a code path that does
// call Preflight is loud. Config load failures propagate — a malformed
// config is a real problem and the caller decides how to surface it.
// When the CWD is outside an sdd repo or config files simply don't exist,
// loadConfig established that absence is the world state, so the effective
// config is the empty one — resolved here explicitly because a nil config
// on the finder means a wiring fault and errors (s-tac-uya).
func newReadFinder() (*finders.Finder, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		cfg = &model.PerRepoConfig{}
	}
	reg, _, err := defaultRepos()
	if err != nil {
		return nil, err
	}
	return finders.New(finders.Options{
		PreflightRunner: readOnlyRunner,
		Config:          cfg,
		Repos:           reg,
		GitHistory:      git.CLI{},
	}), nil
}

// defaultRepos builds the connected-repos dependencies from the XDG default
// locations — the composition root for every CLI-constructed finder
// (Registry: pure reads) and handler (Manager: clone/pull/config writes,
// backed by the exec git adapter).
func defaultRepos() (*repos.Registry, *repos.Manager, error) {
	loc, err := repos.DefaultLocations()
	if err != nil {
		return nil, nil, err
	}
	reg := repos.NewRegistry(loc)
	return reg, repos.NewManager(reg, git.CLI{}), nil
}

// loadConfig resolves the effective config overlay: the user-global base
// settings (participant, llm, embedding, sync) under .sdd/config.yaml under
// .sdd/config.local.yaml. Returns (nil, nil) when no layer exists — outside
// an sdd repo with no global settings, or inside one with no config files
// and no global settings; both are legitimate "no config" states. Returns
// (nil, err) when any layer fails to parse, so callers fail hard on broken
// config instead of silently running on defaults.
// configLanguage returns the configured graph language, tolerating the nil
// config loadConfig yields outside an sdd repo.
func configLanguage(cfg *model.PerRepoConfig) string {
	if cfg == nil {
		return ""
	}
	return cfg.Language
}

func loadConfig() (*model.PerRepoConfig, error) {
	loc, err := repos.DefaultLocations()
	if err != nil {
		return nil, err
	}
	global, err := repos.LoadConfigFrom(loc.ConfigPath)
	if err != nil {
		return nil, err
	}
	sddDir, err := resolveSDDDir()
	if err != nil {
		// Outside an sdd repo the global settings still apply (they are
		// the user's, not a repo's).
		if global.IsZero() {
			return nil, nil
		}
		return &model.PerRepoConfig{BaseConfig: global.BaseConfig}, nil
	}
	return meta.ResolveConfig(global.BaseConfig, sddDir)
}

// warnUnknownConfigKeys names every config key sdd read past — tolerated is
// not silent. A finder that will not build is left to the command itself,
// which resolves the same config and reports the failure properly.
func warnUnknownConfigKeys(ctx context.Context) {
	f, err := newReadFinder()
	if err != nil {
		return
	}
	sddDir, err := resolveSDDDir()
	if err != nil {
		sddDir = ""
	}
	result, err := f.UnknownConfigKeys(query.UnknownConfigKeysQuery{SDDDir: sddDir})
	if err != nil {
		return
	}
	log := slogutils.FromContext(ctx)
	for _, k := range result.Keys {
		log.Warn("ignoring unknown config key", "key", k.Key, "file", k.File)
	}
}

// resolveConfigAt mirrors loadConfig for an explicit .sdd dir — `sdd init`
// may target a root other than the cwd, and its readiness checks must see
// the same overlay every other command resolves (a participant set globally
// counts as configured).
func resolveConfigAt(sddDir string) (*model.PerRepoConfig, error) {
	loc, err := repos.DefaultLocations()
	if err != nil {
		return nil, err
	}
	global, err := repos.LoadConfigFrom(loc.ConfigPath)
	if err != nil {
		return nil, err
	}
	return meta.ResolveConfig(global.BaseConfig, sddDir)
}

// splitCSV returns the comma-split fields of s with each element trimmed of
// surrounding whitespace; empty elements after trimming are dropped. Returns
// nil if s is empty or contains no non-empty fields.
func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// New constructs the SDD command tree. Run returns errors to its caller;
// --version stops early with a cli.ExitCoder whose exit code is zero.
func New(options Options) *cli.Command {
	if options.Version == "" {
		options.Version = "dev"
	}

	app := &cli.Command{
		Name:           "sdd",
		Usage:          "Signal-Dialogue-Decision graph tool",
		Version:        options.Version,
		HideVersion:    true,
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "version",
				Usage: "Print the version",
				Action: func(_ context.Context, cmd *cli.Command, enabled bool) error {
					if !enabled {
						return nil
					}
					cli.ShowVersion(cmd.Root())
					return cli.Exit("", 0)
				},
			},
			&cli.StringFlag{
				Name:    "graph-dir",
				Aliases: []string{"d"},
				Usage:   "Override graph directory (auto-discovered from .sdd/config.yaml)",
			},
			&cli.BoolFlag{
				Name:    "verbose",
				Aliases: []string{"v"},
				Usage:   "Enable info-level logging",
			},
			&cli.BoolFlag{
				Name:    "extra-verbose",
				Aliases: []string{"vv"},
				Usage:   "Enable debug-level logging",
			},
		},
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			if cmd.Bool("version") {
				return ctx, nil
			}
			level := slog.LevelWarn
			// sdd index is an explicit progress command: on a non-TTY it shows
			// its per-entry indexed lines (Info) by default. The transient TTY
			// view governs its own display level independently.
			if cmd.Args().First() == "index" {
				level = slog.LevelInfo
			}
			if cmd.Bool("extra-verbose") {
				level = slog.LevelDebug
			} else if cmd.Bool("verbose") {
				level = slog.LevelInfo
			}
			logger := slog.New(slogutils.NewCLIHandler(cmd.ErrWriter, &slogutils.CLIHandlerOptions{
				Level: level,
			}))
			ctx = slogutils.WithLogger(ctx, logger)

			warnUnknownConfigKeys(ctx)

			// Background sync check runs on every command except `sdd init`
			// (bootstrap may precede remote configuration — sync would emit
			// spurious warnings). Cooldown-bound and timeout-bound internally;
			// any failure logs at Debug and does not affect the command.
			if cmd.Args().First() != "init" {
				runSyncCheck(ctx)
				// Participant-missing nudge (AC 8): one-line stderr
				// warning naming `sdd init` as the fix. Suppressed for
				// `sdd init` itself (it's the resolution path) and
				// silently dropped when no .sdd/ is discoverable (the
				// inner command will emit its own "run sdd init"
				// guidance). The `--quiet` / structured-output
				// suppression branch is deferred until those flags
				// exist as a real surface.
				warnIfParticipantMissing(cmd.ErrWriter)
			}
			return ctx, nil
		},
		Commands: []*cli.Command{
			initCmd(),
			infoCmd(),
			configCmd(),
			showCmd(),
			viewCmd(),
			exportCmd(),
			newCmd(),
			rewriteCmd(),
			wipCmd(),
			lintCmd(),
			summarizeCmd(),
			indexCmd(),
			searchCmd(),
			serveCmd(),
			sessionsCmd(),
			syncCmd(),
			repoCmd(),
			statsCmd(),
		},
	}

	setCommandStreams(app, options.Reader, options.Writer, options.ErrWriter)
	return app
}

func setCommandStreams(cmd *cli.Command, reader io.Reader, writer, errWriter io.Writer) {
	cmd.Reader, cmd.Writer, cmd.ErrWriter = reader, writer, errWriter
	for _, child := range cmd.Commands {
		setCommandStreams(child, reader, writer, errWriter)
	}
}

func loadGraph(cmd *cli.Command) (*model.Graph, error) {
	dir, err := resolveGraphDir(cmd)
	if err != nil {
		return nil, err
	}
	f, err := newReadFinder()
	if err != nil {
		return nil, err
	}
	return f.CurrentGraph(dir)
}

func infoCmd() *cli.Command {
	return &cli.Command{
		Name:  "info",
		Usage: "Show session framing — participant, language, search capability",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			f, err := newReadFinder()
			if err != nil {
				return err
			}
			result, err := f.Info(query.InfoQuery{})
			if err != nil {
				return err
			}
			sddDir, err := resolveSDDDir()
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			result.Notices, err = meta.TitleBackfillNotices(sddDir, cfg != nil && cfg.Titles.Backfills())
			if err != nil {
				return err
			}
			presenters.RenderInfo(cmd.Writer, result)
			return nil
		},
	}
}

func statsCmd() *cli.Command {
	return &cli.Command{
		Name:  "stats",
		Usage: "Show LLM/embedding usage analytics from the local stats sink",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "since",
				Usage: "Date range: all-time (default), a duration (7d, 30d, 2w, 1m), or YYYY-MM-DD",
			},
			&cli.StringFlag{
				Name:  "op",
				Usage: "Filter by operation (preflight, summarize, writing-guide, embed-document, embed-query)",
			},
			&cli.StringFlag{
				Name:  "provider",
				Usage: "Filter by provider (e.g. anthropic, ollama, openai)",
			},
			&cli.StringFlag{
				Name:  "model",
				Usage: "Filter by model name",
			},
			&cli.StringFlag{
				Name:  "format",
				Usage: "Output format: auto (default — styled table on a TTY, JSON otherwise) or json",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			sddDir, err := resolveSDDDir()
			if err != nil {
				return err
			}

			now := time.Now()
			var since *time.Time
			if spec := strings.TrimSpace(cmd.String("since")); spec != "" && spec != "all-time" && spec != "all" {
				cutoff, err := model.ResolveSinceSpec(spec, now)
				if err != nil {
					return err
				}
				since = &cutoff
			}

			f, err := newReadFinder()
			if err != nil {
				return err
			}
			result, err := f.Stats(query.StatsQuery{
				StatsDir: filepath.Join(sddDir, "stats"),
				Since:    since,
				Until:    now,
				Op:       cmd.String("op"),
				Provider: cmd.String("provider"),
				Model:    cmd.String("model"),
			})
			if err != nil {
				return err
			}

			// Non-TTY consumers (and an explicit --format json) get clean
			// structured stdout; interactive terminals get the styled table
			// (per d-cpt-mvb / d-cpt-5f4).
			if cmd.String("format") == "json" || !cliout.IsTerminalWriter(cmd.Writer) {
				return presenters.RenderStatsJSON(cmd.Writer, result)
			}
			presenters.RenderStatsTable(cmd.Writer, result)
			return nil
		},
	}
}

func showCmd() *cli.Command {
	return &cli.Command{
		Name:      "show",
		Usage:     "Show entry with upstream and downstream summary chains",
		ArgsUsage: "<id> [id2 id3 ...]",
		Flags: []cli.Flag{
			&cli.IntFlag{
				Name:  "up",
				Value: query.DefaultUpDepth,
				Usage: "Upstream (grounding) expansion depth; 0 = no upstream",
			},
			&cli.IntFlag{
				Name:  "down",
				Value: query.DefaultDownDepth,
				Usage: "Downstream (consumers) expansion depth; 0 = no downstream",
			},
			&cli.BoolFlag{
				Name:  "with-summary",
				Usage: "Include the primary's stored summary in the envelope (for drift review)",
			},
			&cli.StringFlag{
				Name:  "format",
				Usage: "Output format: auto (default — styled on a TTY, plain markdown otherwise) or text",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			ids := cmd.Args().Slice()
			if len(ids) == 0 {
				return fmt.Errorf("usage: sdd show <id> [id2 id3 ...]")
			}

			// Cross-repo IDs read through the dependency caches; refresh them first.
			if len(model.CrossRepoIDs(ids)) > 0 {
				if err := refreshDependencies(ctx, cmd.ErrWriter); err != nil {
					return err
				}
			}

			g, err := loadGraph(cmd)
			if err != nil {
				return err
			}

			f, err := newReadFinder()
			if err != nil {
				return err
			}
			result, err := f.OnGraph(g).Show(query.ShowQuery{
				IDs:       ids,
				UpDepth:   int(cmd.Int("up")),
				DownDepth: int(cmd.Int("down")),
			})
			if err != nil {
				return err
			}
			opts := presenters.ShowOptions{WithSummary: cmd.Bool("with-summary")}

			// Renderer selection: an explicit --format text, NO_COLOR, or a
			// non-terminal stdout all take the plain markdown renderer; an
			// interactive terminal gets the styled view (d-cpt-5f4 / d-cpt-mvb).
			if cmd.String("format") == "text" || os.Getenv("NO_COLOR") != "" || !cliout.IsTerminalWriter(cmd.Writer) {
				presenters.RenderShow(cmd.Writer, result, opts)
				return nil
			}
			if w, _, err := term.GetSize(cmd.Writer.(interface{ Fd() uintptr }).Fd()); err == nil {
				opts.Width = w
			}
			presenters.RenderShowStyled(cmd.Writer, result, opts)
			return nil
		},
	}
}

func newCmd() *cli.Command {
	return &cli.Command{
		Name:      "new",
		Usage:     "Create a new graph entry",
		ArgsUsage: "<type> <layer> [description]",
		Description: "The description is the entry's body. It opens with the entry's title as a level-1 heading, # <title>, " +
			"which is also stored as the frontmatter title; a body without one passing the title rule, or whose title repeats another entry's title, is refused. " + model.TitleRule,
		// Disable v3's slice-flag CSV-splitting at the subcommand level too —
		// the root toggle does not propagate to subcommands in v3, and our
		// JSON-bearing flags (--involvement, --topic) live here.
		DisableSliceFlagSeparator: true,
		Flags: []cli.Flag{
			&cli.StringSliceFlag{
				Name:  "refs",
				Usage: "Reference (repeatable) — JSON object {\"id\":\"<id>\",\"kind\":\"<kind>\",\"desc\":\"<optional>\"}. Kind is one of: grounded-in, builds-on, refines, addresses, surfaces, surfaced-by, depends-on, required-by, related.",
			},
			&cli.StringFlag{
				Name:  "supersedes",
				Usage: "Comma-separated list of entry IDs this supersedes",
			},
			&cli.StringFlag{
				Name:  "closes",
				Usage: "Comma-separated list of entry IDs this closes/resolves",
			},
			&cli.StringFlag{
				Name:  "participants",
				Usage: "Comma-separated list of participants",
			},
			&cli.StringFlag{
				Name:     "confidence",
				Usage:    "Confidence level (high, medium, low)",
				Required: true,
			},
			&cli.StringFlag{
				Name:  "intent",
				Usage: "Directive lifecycle posture (pending, guiding, settled) — required on directives, rejected on other kinds",
			},
			&cli.StringFlag{
				Name:  "kind",
				Usage: "Entry kind: signals — gap (default), fact, question, insight, done, actor, annotation; decisions — directive (default), activity, plan, contract, aspiration, role, focus, procedure",
			},
			&cli.StringFlag{
				Name:  "canonical",
				Usage: "Canonical identity name (kind: actor and kind: procedure) — written into frontmatter",
			},
			&cli.StringFlag{
				Name:  "class",
				Usage: "Procedure execution role (kind: procedure only): move (default) or shell — shells are session bases auto-started by the session door",
			},
			&cli.StringFlag{
				Name:  "aliases",
				Usage: "Comma-separated aliases (kind: actor only) — read-side convenience for mining and comprehension",
			},
			&cli.StringFlag{
				Name:  "actor",
				Usage: "Canonical name the role binds to (kind: role only) — must match an active actor chain's head canonical",
			},
			&cli.StringFlag{
				Name:  "topics",
				Usage: "Comma-separated topic labels (any kind) — inline topic membership written as `topics:` strings",
			},
			&cli.StringFlag{
				Name:  "index",
				Usage: "Fact retrieval cue — JSON object {\"title\":\"<standalone title>\",\"topic\":\"<topic also in --topics>\"}",
			},
			&cli.StringSliceFlag{
				Name:  "topic",
				Usage: "Topic cluster (kind: annotation only) — JSON object {\"label\":\"path\",\"members\":[\"id\",...]}; repeatable. A plain string in --topics works too for whole-refs membership.",
			},
			&cli.StringFlag{
				Name:  "actors",
				Usage: "Comma-separated focus-level default actor canonicals (kind: focus only)",
			},
			&cli.StringFlag{
				Name:  "when",
				Usage: "Focus-level default temporal scope (kind: focus only) — JSON object {\"from\":\"YYYY-MM-DD\",\"to\":\"YYYY-MM-DD\"}; at least one of from/to required",
			},
			&cli.StringSliceFlag{
				Name:  "involvement",
				Usage: "Involvement triple (kind: focus only) — JSON object {\"target\":\"<id>\",\"actors\":[\"...\"],\"when\":{\"from\":\"...\",\"to\":\"...\"}}; repeatable. actors omitted inherits focus default; explicit \"actors\":[] means pull-available.",
			},
			&cli.StringSliceFlag{
				Name:  "attach",
				Usage: "File to attach (repeatable). Supports source:target mapping and -:name for stdin",
			},
			&cli.BoolFlag{
				Name:  "skip-preflight",
				Usage: "Skip pre-flight validation (entry is annotated with preflight: skipped)",
			},
			&cli.StringFlag{
				Name:  "summary",
				Usage: "Store this summary verbatim, skipping LLM summary generation",
			},
			&cli.BoolFlag{
				Name:  "dry-run",
				Usage: "Run validation and pre-flight only, without writing or committing the entry",
			},
			&cli.StringFlag{
				Name:  "provider",
				Usage: "LLM provider (claude-cli, anthropic, openai, ollama) — overrides config",
			},
			&cli.StringFlag{
				Name:  "model",
				Usage: "LLM model identifier — overrides config",
			},
			&cli.StringFlag{
				Name:  "preflight-model",
				Usage: "Legacy alias for --model in the pre-flight context",
			},
			&cli.DurationFlag{
				Name:  "preflight-timeout",
				Usage: "Timeout for pre-flight validation (e.g. 120s, 2m)",
				Value: 120 * time.Second,
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			ctx = slogutils.WithLogger(ctx, slogutils.FromContext(ctx).With("command", "new"))

			args := cmd.Args()
			if args.Len() < 2 {
				return fmt.Errorf("usage: sdd new <type> <layer> [description]")
			}

			typeArg := args.Get(0)
			layerArg := args.Get(1)

			// Migration hint: `sdd new a` was removed in the two-type redesign.
			// Intercept here so the user gets actionable guidance rather than a
			// generic "unknown type" error.
			if typeArg == "a" || typeArg == "action" {
				return fmt.Errorf(`"sdd new %s" was removed in the two-type migration; actions are now done signals — use "sdd new s --kind done" (see README for the kind vocabulary)`, typeArg)
			}

			// Resolve type
			typ, ok := model.TypeFromAbbrev[typeArg]
			if !ok {
				typ = model.EntryType(typeArg)
				if _, exists := model.TypeAbbrev[typ]; !exists {
					return fmt.Errorf("invalid type: %s (use d or s)", typeArg)
				}
			}

			// Resolve layer
			layer, ok := model.LayerFromAbbrev[layerArg]
			if !ok {
				layer = model.Layer(layerArg)
				if _, exists := model.LayerAbbrev[layer]; !exists {
					return fmt.Errorf("invalid layer: %s (use stg, cpt, tac, ops, or prc)", layerArg)
				}
			}

			description := strings.Join(args.Slice()[2:], " ")
			if description == "" {
				description = "[TODO: describe this " + string(typ) + "]"
			}

			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			sddDir, err := resolveSDDDir()
			if err != nil {
				return err
			}

			// Parse attachment specs into command.Attachment values. For stdin,
			// this reads stdin bytes into Attachment.Data — after this point
			// the handler receives fully-materialized command values.
			cliAtts, err := parseAttachFlags(cmd.StringSlice("attach"), cmd.Reader)
			if err != nil {
				return err
			}
			var atts []command.Attachment
			for _, a := range cliAtts {
				atts = append(atts, command.Attachment{
					Source: a.source,
					Target: a.target,
					Data:   a.data,
				})
			}

			var kind model.Kind
			if k := cmd.String("kind"); k != "" {
				kind = model.Kind(k)
			}

			confidence := cmd.String("confidence")
			switch confidence {
			case "high", "medium", "low":
			default:
				return fmt.Errorf("invalid confidence: %q (expected high, medium, or low)", confidence)
			}

			participants, err := resolveParticipantsFlag(cmd.String("participants"), sddDir)
			if err != nil {
				return err
			}

			focusActors := splitCSV(cmd.String("actors"))
			focusWhen, err := parseWhenFlag(cmd.String("when"))
			if err != nil {
				return err
			}
			involvement, err := parseInvolvementFlags(cmd.StringSlice("involvement"))
			if err != nil {
				return err
			}
			annotationTopics, err := parseAnnotationTopicFlags(cmd.StringSlice("topic"))
			if err != nil {
				return err
			}
			factIndex, err := parseFactIndexFlag(cmd.String("index"))
			if err != nil {
				return err
			}
			refs, err := parseRefFlags(cmd.StringSlice("refs"))
			if err != nil {
				return err
			}
			ncmd := &command.NewEntryCmd{
				Type:             typ,
				Layer:            layer,
				Kind:             kind,
				Intent:           strings.TrimSpace(cmd.String("intent")),
				Description:      description,
				Participants:     participants,
				Refs:             refs,
				Supersedes:       splitCSV(cmd.String("supersedes")),
				Closes:           splitCSV(cmd.String("closes")),
				Confidence:       confidence,
				Canonical:        strings.TrimSpace(cmd.String("canonical")),
				Aliases:          splitCSV(cmd.String("aliases")),
				Class:            strings.TrimSpace(cmd.String("class")),
				Actor:            strings.TrimSpace(cmd.String("actor")),
				TopicLabels:      splitCSV(cmd.String("topics")),
				Index:            factIndex,
				AnnotationTopics: annotationTopics,
				FocusActors:      focusActors,
				FocusWhen:        focusWhen,
				Involvement:      involvement,
				Attachments:      atts,
				SkipPreflight:    cmd.Bool("skip-preflight"),
				Summary:          strings.TrimSpace(cmd.String("summary")),
				DryRun:           cmd.Bool("dry-run"),
				PreflightModel:   cmd.String("preflight-model"),
				OnNewEntry: func(id, summary string) {
					fmt.Fprintln(cmd.Writer, id+".md")
					if rel, err := model.IDToRelPath(id); err == nil {
						fmt.Fprintf(cmd.Writer, "  → %s\n", filepath.Join(dir, rel))
					}
					if summary != "" {
						fmt.Fprintf(cmd.Writer, "  Summary: %s\n", summary)
					}
				},
			}

			runner, err := newRunner(cmd, "preflight-timeout")
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			reg, mgr, err := defaultRepos()
			if err != nil {
				return err
			}
			registry, err := sddapp.ProcedureRegistry()
			if err != nil {
				return err
			}
			opts := withTitleSearch(cmd, handlers.Options{
				Stderr:   cmd.ErrWriter,
				GraphDir: dir,
				SDDDir:   sddDir,
				Reader: finders.New(finders.Options{
					PreflightRunner:   runner,
					Config:            cfg,
					Repos:             reg,
					ProcedureRegistry: registry,
				}),
				LLMRunner: runner,
				Committer: git.CLI{},
				Repos:     mgr,
				Language:  configLanguage(cfg),
			})
			return handlers.New(opts).NewEntry(ctx, ncmd)
		}),
	}
}

func rewriteCmd() *cli.Command {
	return &cli.Command{
		Name:      "rewrite",
		Usage:     "Rewrite an entry's type and kind, updating inbound references",
		ArgsUsage: "<id>",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:     "type",
				Aliases:  []string{"t"},
				Usage:    "New entry type (s, d)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "kind",
				Aliases:  []string{"k"},
				Usage:    "New entry kind",
				Required: true,
			},
			&cli.StringFlag{
				Name:    "message",
				Aliases: []string{"m"},
				Usage:   "Override the default commit message",
			},
			&cli.BoolFlag{
				Name:  "dry-run",
				Usage: "Report intended changes without writing or committing",
			},
			&cli.BoolFlag{
				Name:  "no-commit",
				Usage: "Write changes to disk but skip the git commit",
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			ctx = slogutils.WithLogger(ctx, slogutils.FromContext(ctx).With("command", "rewrite"))

			args := cmd.Args()
			if args.Len() < 1 {
				return fmt.Errorf("usage: sdd rewrite <id> --type <t> --kind <k>")
			}

			typeArg := cmd.String("type")
			typ, ok := model.TypeFromAbbrev[typeArg]
			if !ok {
				typ = model.EntryType(typeArg)
				if _, exists := model.TypeAbbrev[typ]; !exists {
					return fmt.Errorf("invalid type: %s (use d or s)", typeArg)
				}
			}

			rcmd := &command.RewriteEntryCmd{
				EntryID:  args.Get(0),
				NewType:  typ,
				NewKind:  model.Kind(cmd.String("kind")),
				Message:  cmd.String("message"),
				DryRun:   cmd.Bool("dry-run"),
				NoCommit: cmd.Bool("no-commit"),
				OnRewritten: func(oldID, newID string, inbound []string) {
					if cmd.Bool("dry-run") {
						fmt.Fprintf(cmd.Writer, "would rewrite %s → %s\n", oldID, newID)
					} else {
						fmt.Fprintf(cmd.Writer, "%s → %s\n", oldID, newID)
					}
					if len(inbound) > 0 {
						fmt.Fprintf(cmd.Writer, "  inbound updates: %d\n", len(inbound))
						for _, id := range inbound {
							fmt.Fprintf(cmd.Writer, "    %s\n", id)
						}
					}
				},
			}

			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			reader, err := newReadFinder()
			if err != nil {
				return err
			}
			handler := handlers.New(handlers.Options{
				Stderr:    cmd.ErrWriter,
				GraphDir:  dir,
				Reader:    reader,
				Committer: git.CLI{},
				Mover:     git.CLI{},
			})
			return handler.RewriteEntry(ctx, rcmd)
		}),
	}
}

func lintCmd() *cli.Command {
	return &cli.Command{
		Name:  "lint",
		Usage: "Check graph entries for integrity issues",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "fix", Usage: "Automatically fix mechanical issues"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Bool("fix") {
				dir, err := resolveGraphDir(cmd)
				if err != nil {
					return err
				}
				fixCmd := &command.LintFixCmd{
					OnFixed: func(id string, fixes []string) {
						for _, f := range fixes {
							fmt.Fprintf(cmd.ErrWriter, "  fixed %s: %s\n", id, f)
						}
					},
				}
				reader, err := newReadFinder()
				if err != nil {
					return err
				}
				handler := handlers.New(handlers.Options{
					Stderr:    cmd.ErrWriter,
					GraphDir:  dir,
					Reader:    reader,
					Committer: git.CLI{},
				})
				if err := handler.LintFix(ctx, fixCmd); err != nil {
					return err
				}
			}

			g, err := loadGraph(cmd)
			if err != nil {
				return err
			}

			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			repoReg, _, err := defaultRepos()
			if err != nil {
				return err
			}
			registry, err := sddapp.ProcedureRegistry()
			if err != nil {
				return err
			}
			f := finders.New(finders.Options{
				PreflightRunner:   readOnlyRunner,
				Config:            cfg,
				Repos:             repoReg,
				ProcedureRegistry: registry,
			})
			result, err := f.OnGraph(g).Lint(query.LintQuery{})
			if err != nil {
				return err
			}
			// Index health rides along when an embedding provider is
			// configured; a store that can't be resolved (no .sdd, no
			// embedder) degrades to the graph-only report, matching the
			// finder's silent posture.
			embCfg, err := resolveEmbeddingConfig(cmd)
			if err != nil {
				return err
			}
			var idxDir string
			if embCfg.Provider != "" {
				if emb, err := localembed.New(embCfg); err == nil {
					idxDir, _ = resolveIndexStore(emb)
				}
			}
			f.IndexLint(query.IndexLintQuery{
				Embedding: embCfg,
				IndexDir:  idxDir,
			}, result)
			presenters.RenderLint(cmd.Writer, result)
			// Advisories never flip the exit code (d-cpt-xc3): an
			// overshooting spec still runs; only errors are integrity
			// failures.
			if errs := result.Errors(); errs > 0 {
				return fmt.Errorf("lint found %d error(s)", errs)
			}
			return nil
		},
	}
}

func summarizeCmd() *cli.Command {
	return &cli.Command{
		Name:      "summarize",
		Usage:     "Generate or regenerate entry summaries and titles",
		ArgsUsage: "[id...]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "all",
				Usage: "Fill what is missing on every entry (in topological order): the summary, and the title of an entry without a frontmatter title",
			},
			&cli.BoolFlag{
				Name:  "force",
				Usage: "With --all, regenerate the summary and title of every entry rather than only a missing one; a title mirroring the entry's title heading is kept",
			},
			&cli.StringFlag{
				Name:  "provider",
				Usage: "LLM provider (claude-cli, anthropic, openai, ollama) — overrides config",
			},
			&cli.StringFlag{
				Name:  "model",
				Usage: "LLM model identifier — overrides config",
			},
			&cli.IntFlag{
				Name:  "concurrency",
				Usage: "Worker pool size for batch summarize — overrides config",
			},
			&cli.DurationFlag{
				Name:  "timeout",
				Usage: "Timeout per summary generation (e.g. 60s, 1m)",
				Value: 60 * time.Second,
			},
			&cli.StringFlag{
				Name:  "only",
				Usage: "Write only these fields: title, summary or title,summary (default); the other keeps what is stored. Limits what --all fills and what --force regenerates; not with --text or --title",
			},
			&cli.StringFlag{
				Name:  "text",
				Usage: "Write the supplied text as the summary, bypassing the LLM. Use '-' to read from stdin. Single entry only.",
			},
			&cli.StringFlag{
				Name: "title",
				// urfave takes the first backtick pair as the value
				// placeholder; naming it keeps the title rule's code spans intact.
				Usage: "Write `TITLE` as the frontmatter title of an entry whose body opens with no title heading, bypassing the LLM; an entry with one is refused. Single entry only; combinable with --text. " + model.TitleRule,
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			ctx = slogutils.WithLogger(ctx, slogutils.FromContext(ctx).With("command", "summarize"))

			ids := cmd.Args().Slice()
			if len(ids) == 0 && !cmd.Bool("all") {
				return fmt.Errorf("usage: sdd summarize <id>... or sdd summarize --all")
			}
			// Checked again in the handler; here it comes before stdin is read.
			if cmd.IsSet("only") && (cmd.IsSet("text") || cmd.IsSet("title")) {
				return fmt.Errorf("--only cannot be combined with --text or --title")
			}

			var explicitText *string
			if cmd.IsSet("text") {
				if cmd.Bool("all") {
					return fmt.Errorf("--text cannot be combined with --all (single entry only)")
				}
				if len(ids) != 1 {
					return fmt.Errorf("--text requires exactly one entry ID (got %d)", len(ids))
				}
				value := cmd.String("text")
				if value == "-" {
					data, err := io.ReadAll(cmd.Reader)
					if err != nil {
						return fmt.Errorf("reading --text from stdin: %w", err)
					}
					value = string(data)
				}
				explicitText = &value
			}
			var explicitTitle *string
			if cmd.IsSet("title") {
				if cmd.Bool("all") {
					return fmt.Errorf("--title cannot be combined with --all (single entry only)")
				}
				if len(ids) != 1 {
					return fmt.Errorf("--title requires exactly one entry ID (got %d)", len(ids))
				}
				value := cmd.String("title")
				explicitTitle = &value
			}

			var only model.DescriptionFields
			if cmd.IsSet("only") {
				var err error
				only, err = model.ParseDescriptionFields(cmd.String("only"))
				if err != nil {
					return err
				}
			}

			sumCmd := &command.SummarizeCmd{
				EntryIDs:      ids,
				Only:          only,
				Force:         cmd.Bool("force"),
				Model:         cmd.String("model"),
				Concurrency:   int(cmd.Int("concurrency")),
				ExplicitText:  explicitText,
				ExplicitTitle: explicitTitle,
				OnSummarized: func(id, summary string) {
					fmt.Fprintf(cmd.ErrWriter, "  summarized %s\n", id)
				},
				OnTitled: func(id, title string) {
					fmt.Fprintf(cmd.ErrWriter, "  titled %s\n", id)
				},
				OnSkipped: func(id string) {
					fmt.Fprintf(cmd.ErrWriter, "  skipped %s (nothing missing)\n", id)
				},
			}

			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			runner, err := newRunner(cmd, "timeout")
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			reg, _, err := defaultRepos()
			if err != nil {
				return err
			}
			opts := withTitleSearch(cmd, handlers.Options{
				Stderr:   cmd.ErrWriter,
				GraphDir: dir,
				Reader: finders.New(finders.Options{
					PreflightRunner: runner,
					Config:          cfg,
					Repos:           reg,
				}),
				LLMRunner: runner,
				Committer: git.CLI{},
				Language:  configLanguage(cfg),
			})
			handler := handlers.New(opts)
			if len(ids) > 0 {
				return handler.Summarize(ctx, sumCmd)
			}
			return fillMissing(ctx, cmd, handler, sumCmd)
		}),
	}
}

// resolveGraphDir determines the graph directory from the --graph-dir flag
// or by discovering .sdd/config.yaml. Errors if neither is available.
func resolveGraphDir(cmd *cli.Command) (string, error) {
	// Explicit flag takes priority.
	if dir := cmd.String("graph-dir"); dir != "" {
		if !filepath.IsAbs(dir) {
			dir, _ = filepath.Abs(dir)
		}
		return dir, nil
	}

	// Auto-discover from .sdd/config.yaml.
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getting working directory: %w", err)
	}
	repoRoot := meta.DiscoverRoot(cwd)
	if repoRoot == "" {
		return "", fmt.Errorf("no .sdd/ directory found; run 'sdd init' first")
	}
	sddDir := meta.SDDDir(repoRoot)
	cfg, err := meta.ReadConfig(sddDir)
	if err != nil {
		return "", fmt.Errorf("reading .sdd/config.yaml: %w", err)
	}
	return meta.ResolveGraphDir(repoRoot, cfg), nil
}

// resolveParticipantsFlag is the shared fallback rule for capture commands.
// An explicit flag value is used exactly as given — splitCSV, no merging with
// the local config (matches --refs semantics per d-tac-q5p). Flag empty falls
// back to the canonical participant in .sdd/config.local.yaml. Missing both
// is an error pointing the user at `sdd init`.
func resolveParticipantsFlag(flagValue, sddDir string) ([]string, error) {
	if flagValue != "" {
		return splitCSV(flagValue), nil
	}
	cfg, err := resolveConfigAt(sddDir)
	if err != nil {
		return nil, fmt.Errorf("resolving config: %w", err)
	}
	if cfg == nil || cfg.Participant == "" {
		return nil, fmt.Errorf("no participant configured; run `sdd init` or pass --participants")
	}
	return []string{cfg.Participant}, nil
}

// resolveParticipantFlag is the singular counterpart for `sdd wip start`.
// Same rule as resolveParticipantsFlag but returns a single string.
func resolveParticipantFlag(flagValue, sddDir string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	cfg, err := resolveConfigAt(sddDir)
	if err != nil {
		return "", fmt.Errorf("resolving config: %w", err)
	}
	if cfg == nil || cfg.Participant == "" {
		return "", fmt.Errorf("no participant configured; run `sdd init` or pass --participant")
	}
	return cfg.Participant, nil
}

// resolveSDDDir discovers the .sdd/ directory by walking up from cwd.
// Errors if not found.
func resolveSDDDir() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getting working directory: %w", err)
	}
	repoRoot := meta.DiscoverRoot(cwd)
	if repoRoot == "" {
		return "", fmt.Errorf("no .sdd/ directory found; run 'sdd init' first")
	}
	return meta.SDDDir(repoRoot), nil
}

// promptGraphDir runs an interactive prompt for the graph directory. Empty
// input accepts the default; cancellation returns an error.
func promptGraphDir(cmd *cli.Command, defaultValue string) (string, error) {
	return tui.RunTextPrompt(tui.TextPrompt{
		Reader:  cmd.Reader,
		Writer:  cmd.Writer,
		Label:   "Graph directory (relative to repo root)",
		Default: defaultValue,
		Width:   60,
	})
}

// promptParticipant runs an interactive prompt for the local participant name.
// Empty input accepts the default; cancellation returns an error.
func promptParticipant(cmd *cli.Command, defaultValue string) (string, error) {
	return tui.RunTextPrompt(tui.TextPrompt{
		Reader:  cmd.Reader,
		Writer:  cmd.Writer,
		Label:   "Participant name",
		Default: defaultValue,
		Width:   60,
	})
}

// promptLanguage runs an interactive prompt for the graph authoring language.
// Empty input accepts the default; cancellation returns an error.
func promptLanguage(cmd *cli.Command, defaultValue string) (string, error) {
	return tui.RunTextPrompt(tui.TextPrompt{
		Reader:  cmd.Reader,
		Writer:  cmd.Writer,
		Label:   "Graph language",
		Default: defaultValue,
		Width:   20,
	})
}

// promptScope runs the skill-scope selector. Per d-tac-07q the cursor starts on
// `project` so the keystroke-free path installs into the repo-local tree. The
// caller owns the non-interactive branch — this unconditionally opens a TTY.
func promptScope(cmd *cli.Command) (model.Scope, error) {
	return tui.RunSelect(tui.SelectPrompt[model.Scope]{
		Reader: cmd.Reader,
		Writer: cmd.Writer,
		Header: "Where should skills be installed? (↑/↓ to navigate, enter to confirm)",
		Options: []tui.SelectOption[model.Scope]{
			{Label: "project", Hint: ".claude/skills/ in this repo (recommended for shared SDD-instrumented repos)", Value: model.ScopeProject},
			{Label: "user", Hint: "~/.claude/skills/ shared across all projects on this machine", Value: model.ScopeUser},
		},
	})
}

// promptAgents runs the supported-agents multi-select shown on fresh init.
// Claude starts selected so the keystroke-light path matches the pre-multi-agent
// default. The caller owns the non-interactive branch.
func promptAgents(cmd *cli.Command) ([]model.AgentTarget, error) {
	return tui.RunMultiSelect(tui.MultiSelectPrompt[model.AgentTarget]{
		Reader: cmd.Reader,
		Writer: cmd.Writer,
		Header: "Which agents should sdd render skills for? (↑/↓ navigate, space toggle, enter confirm)",
		Options: []tui.MultiSelectOption[model.AgentTarget]{
			{Label: "claude", Hint: ".claude/skills/ — Claude Code", Value: model.AgentClaude, Selected: true},
			{Label: "codex", Hint: ".agents/skills/ — Codex (Agent Skills standard)", Value: model.AgentCodex},
		},
	})
}

// warnIfParticipantMissing emits a one-line stderr nudge when no local
// participant is configured. Silently noops outside SDD-instrumented
// repos and on any read error — the surface is informational, not a
// gate, and downstream commands have their own "no participant
// configured" errors for the cases where one is actually required.
//
// The root Before hook guards `sdd init` so the warning never
// fires from inside the resolution path. A future `--quiet` / structured
// output mode would suppress it here too; the call site is the right
// place to attach that branch when those flags land.
func warnIfParticipantMissing(errWriter io.Writer) {
	if _, err := resolveSDDDir(); err != nil {
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		return
	}
	if cfg == nil || strings.TrimSpace(cfg.Participant) == "" {
		fmt.Fprintln(errWriter, "sdd: no participant configured — run `sdd init` to set one")
	}
}

// readRecordedSkillScope reads the persisted skill_scope value from
// .sdd/config.yaml only (no overlay from config.local.yaml). Returns empty
// when the file is missing, unparseable, or the field is absent — every
// non-empty case means the operator (or a prior init) made a deliberate
// choice we should honor.
//
// The CLI uses this before deciding whether to prompt; the handler does
// the same check to gate persistence and the contradiction error. Both
// callers stick to the shared file because skill_scope is a project-level
// decision (everyone on the repo installs to the same place) — local
// override is undefined behavior.
func readRecordedSkillScope(sddDir string) model.Scope {
	data, err := os.ReadFile(filepath.Join(sddDir, "config.yaml"))
	if err != nil {
		return ""
	}
	cfg, err := model.ParseConfig(data)
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.SkillScope
}

// promptOverwriteModified asks the user whether to overwrite a user-edited
// skill file during sdd init. Default N (preserve). Returns false on empty
// input, EOF, or cancellation — the safe side is always "leave it alone."
func promptOverwriteModified(cmd *cli.Command, absPath string) (bool, error) {
	return promptConfirmation(cmd, fmt.Sprintf("Overwrite user-edited %s?", absPath))
}

func promptConfirmation(cmd *cli.Command, prompt string) (bool, error) {
	return tui.RunConfirm(tui.ConfirmPrompt{Reader: cmd.Reader, Writer: cmd.Writer, Prompt: prompt})
}

func initCmd() *cli.Command {
	return &cli.Command{
		Name:  "init",
		Usage: "Initialize or refresh the SDD project (idempotent)",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "graph-dir",
				Usage: "Graph directory relative to repo root (prompted interactively on fresh init)",
			},
			&cli.StringFlag{
				Name:  "participant",
				Usage: "Canonical author name recorded in .sdd/config.local.yaml (prompted interactively with git user.name as default when unset)",
			},
			&cli.StringFlag{
				Name:  "language",
				Usage: "Graph authoring language as a locale code, e.g. en, de (prompted interactively on fresh init with en as default)",
			},
			&cli.StringFlag{
				Name:  "scope",
				Usage: "Where to install skills: user (~/.claude/skills) or project (.claude/skills)",
				Value: string(model.DefaultScope),
			},
			&cli.StringSliceFlag{
				Name:  "agents",
				Usage: "Agent targets to render skills for: claude, codex (prompted interactively on fresh init; defaults to claude)",
			},
			&cli.BoolFlag{
				Name:  "force",
				Usage: "Overwrite user-modified skill files without prompting",
			},
			&cli.BoolFlag{
				Name:  "bump",
				Usage: "Raise .sdd/meta.json minimum_version to this binary's version (released builds only)",
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			// `--bump` cannot be honoured from a dev build — fail before
			// any other side effects so the operator gets the explicit
			// guidance instead of a partial run.
			if cmd.Bool("bump") && model.IsDevVersion(cmd.Root().Version) {
				return fmt.Errorf("cannot bump from a dev build, use a released sdd binary")
			}
			repoRoot, err := git.RepoRoot()
			if err != nil {
				return fmt.Errorf("finding repo root: %w", err)
			}

			sddDir := filepath.Join(repoRoot, model.SDDDirName)
			sddExists := false
			if _, err := os.Stat(sddDir); err == nil {
				sddExists = true
			}

			// Read everything we know about the current state up-front so
			// the missing-piece detection (for the non-interactive
			// aggregated error) and the per-piece prompts work from the
			// same picture.
			scope := model.Scope(cmd.String("scope"))
			scopeExplicit := cmd.IsSet("scope")
			if scope != model.ScopeUser && scope != model.ScopeProject {
				return fmt.Errorf("invalid --scope: %s (use user or project)", scope)
			}
			var recordedScope model.Scope
			if sddExists {
				recordedScope = readRecordedSkillScope(sddDir)
			}
			var existingMerged *model.PerRepoConfig
			if sddExists {
				// Overlay-aware: a participant configured globally counts
				// as configured, so init does not demand a per-repo one.
				existingMerged, err = resolveConfigAt(sddDir)
				if err != nil {
					return fmt.Errorf("resolving existing configuration before init: %w", err)
				}
			}
			recordedParticipant := ""
			if existingMerged != nil {
				recordedParticipant = existingMerged.Participant
			}
			languageFlag := strings.TrimSpace(cmd.String("language"))
			participantFlag := strings.TrimSpace(cmd.String("participant"))
			remoteURL := git.RemoteURL(repoRoot)
			defaultBranch := ""
			if existingMerged != nil {
				defaultBranch = strings.TrimSpace(existingMerged.DefaultBranch)
			}
			if defaultBranch == "" {
				var branchErr error
				defaultBranch, branchErr = git.CurrentBranch(repoRoot)
				if branchErr != nil {
					return branchErr
				}
			}

			// Aggregated non-interactive error (AC 5): a single message
			// names every missing piece and the exact flag to fix it,
			// rather than failing the run on the first one. Runs only
			// when stdin is not a TTY — interactive callers fall through
			// to the per-piece prompts below.
			if !cliout.IsTerminalReader(cmd.Reader) {
				var missing []string
				if !sddExists && languageFlag == "" {
					missing = append(missing, "--language LOCALE   (e.g. --language en — graph authoring language)")
				}
				if !scopeExplicit && recordedScope == "" {
					missing = append(missing, "--scope project|user   (where to install skills)")
				}
				if participantFlag == "" && recordedParticipant == "" {
					missing = append(missing, "--participant NAME   (canonical author name)")
				}
				if len(missing) > 0 {
					return fmt.Errorf(
						"sdd init needs values for the following flags to run non-interactively:\n  %s",
						strings.Join(missing, "\n  "),
					)
				}
			}

			graphDir := cmd.String("graph-dir")
			if graphDir == "" && !sddExists && cliout.IsTerminalReader(cmd.Reader) {
				prompted, err := promptGraphDir(cmd, model.DefaultGraphDir)
				if err != nil {
					return fmt.Errorf("prompt: %w", err)
				}
				graphDir = prompted
			}
			if graphDir == "" {
				graphDir = model.DefaultGraphDir
			}

			// Resolve graph language: explicit flag wins; otherwise prompt
			// only on fresh init with stdin interactive. The default is
			// `en` (English); choosing it still writes the key so future
			// readers of the file don't have to infer default vs. unset.
			language := languageFlag
			if language == "" && !sddExists && cliout.IsTerminalReader(cmd.Reader) {
				prompted, err := promptLanguage(cmd, "en")
				if err != nil {
					return fmt.Errorf("prompt: %w", err)
				}
				language = prompted
			}

			// Run the scope selector when no value has been recorded and the
			// operator didn't pass --scope. The non-interactive branch is
			// already handled by the aggregated error above; here we only
			// reach the prompt when stdin is a TTY. The choice flows
			// through with ScopeExplicit=true; the handler's contradiction
			// check is a no-op against an absent recorded value, so
			// flipping the bool doesn't change behavior.
			if !scopeExplicit && recordedScope == "" {
				chosen, err := promptScope(cmd)
				if err != nil {
					return fmt.Errorf("prompt: %w", err)
				}
				scope = chosen
				scopeExplicit = true
			}
			userHome, _ := os.UserHomeDir()

			// Resolve participant name: explicit flag wins; otherwise we
			// only prompt when the config doesn't already carry a
			// participant. Non-interactive runs are caught by the
			// aggregated error above; here we only prompt on a TTY.
			participant := participantFlag
			if participant == "" && recordedParticipant == "" && cliout.IsTerminalReader(cmd.Reader) {
				def := git.UserName()
				prompted, err := promptParticipant(cmd, def)
				if err != nil {
					return fmt.Errorf("prompt: %w", err)
				}
				participant = prompted
			}

			// Resolve agent targets: an explicit --agents flag wins; otherwise,
			// on a fresh tree with a TTY, run the multi-select. On existing
			// trees we pass nothing and let the handler honor the recorded
			// supported_agents (or the Claude-only default).
			var targets []model.AgentTarget
			if agentsFlag := cmd.StringSlice("agents"); len(agentsFlag) > 0 {
				for _, a := range agentsFlag {
					t, err := model.ParseAgentTarget(strings.TrimSpace(a))
					if err != nil {
						return fmt.Errorf("invalid --agents: %w", err)
					}
					targets = append(targets, t)
				}
			} else if !sddExists && cliout.IsTerminalReader(cmd.Reader) {
				chosen, err := promptAgents(cmd)
				if err != nil {
					return fmt.Errorf("prompt: %w", err)
				}
				targets = chosen
			}

			stableRepoRoot, err := git.StableRepoRoot(repoRoot)
			if err != nil {
				return err
			}
			icmd := &command.InitCmd{
				RepoRoot:       repoRoot,
				StableRepoRoot: stableRepoRoot,
				GraphDir:       graphDir,
				DefaultBranch:  defaultBranch,
				Participant:    participant,
				Language:       language,
				BinaryVersion:  cmd.Root().Version,
				Targets:        targets,
				Scope:          scope,
				ScopeExplicit:  scopeExplicit,
				UserHome:       userHome,
				RemoteURL:      remoteURL,
				Force:          cmd.Bool("force"),
				Bump:           cmd.Bool("bump"),
				OnMinimumVersionBumped: func(previous, current string) {
					if previous == "" {
						fmt.Fprintf(cmd.Writer, "  minimum_version: → %s\n", current)
					} else {
						fmt.Fprintf(cmd.Writer, "  minimum_version: %s → %s\n", previous, current)
					}
				},
				OnMinimumVersionUnchanged: func(current string) {
					fmt.Fprintf(cmd.Writer, "  minimum_version: %s (unchanged)\n", current)
				},
				PromptOverwrite: func(path string) (bool, error) {
					if !cliout.IsTerminalReader(cmd.Reader) {
						return false, nil
					}
					return promptOverwriteModified(cmd, path)
				},
				OnCreated: func(sddDir, absGraphDir string) {
					fmt.Fprintf(cmd.Writer, "created %s\n", sddDir)
					fmt.Fprintf(cmd.Writer, "  graph: %s\n", absGraphDir)
				},
				OnMigrated: func(count int) {
					fmt.Fprintf(cmd.ErrWriter, "  migrated %d file(s) from .sdd-tmp/\n", count)
				},
				OnGitignoreUpdated: func(path string) {
					fmt.Fprintf(cmd.ErrWriter, "  updated %s\n", path)
				},
				OnMetaWritten: func(path string) {
					fmt.Fprintf(cmd.Writer, "  meta: %s\n", path)
				},
				OnParticipantWritten: func(path, name string) {
					fmt.Fprintf(cmd.Writer, "  participant: %s → %s\n", name, path)
				},
				OnRepoIDWritten: func(repoID model.RepoID) {
					fmt.Fprintf(cmd.Writer, "  repo_id: %s\n", repoID)
				},
				OnSkillsInstalled: func(result command.SkillInstallResult) {
					// result.InstallDir reflects the scope the handler
					// actually used — which may be the recorded value
					// rather than the flag default — so it stays
					// authoritative even when the CLI's local `scope`
					// variable is just the fallback.
					presenters.RenderInitSkills(cmd.Writer, result.InstallDir, result)
				},
				OnBridgeScaffolded: func(paths []string) {
					for _, p := range paths {
						fmt.Fprintf(cmd.Writer, "  bridge: %s\n", p)
					}
				},
				OnMCPRegistered: func(target model.AgentTarget, path string) {
					fmt.Fprintf(cmd.Writer, "  mcp (%s): %s\n", target, path)
				},
				OnAgentSkillsPruned: func(result command.AgentPruneResult) {
					presenters.RenderInitPrune(cmd.Writer, result)
				},
				OnSkillOrphansPruned: func(result command.AgentPruneResult) {
					presenters.RenderInitOrphans(cmd.Writer, result)
				},
				OnIndexMigrated: func(legacyDir, storeDir string, moved bool) {
					if moved {
						fmt.Fprintf(cmd.Writer, "  index migrated: %s → %s\n", legacyDir, storeDir)
						return
					}
					fmt.Fprintf(cmd.Writer, "  index store already exists at %s — the legacy copy at %s is unused and can be removed\n", storeDir, legacyDir)
				},
			}

			reader, err := newReadFinder()
			if err != nil {
				return err
			}
			_, mgr, err := defaultRepos()
			if err != nil {
				return err
			}
			handler := handlers.New(handlers.Options{
				Stderr:    cmd.ErrWriter,
				Reader:    reader,
				Committer: git.CLI{},
				Repos:     mgr,
			})
			if err := handler.Init(ctx, icmd); err != nil {
				return err
			}
			notifyUnconnectedDependencies(cmd.ErrWriter, sddDir)
			return nil
		}),
	}
}

// notifyUnconnectedDependencies reports declared dependencies that have no
// connection on this machine — `sdd init` is the post-clone contract, and a
// connection's clone_url is per-user (never committed), so init can only
// name what is missing and prompt for the URL. Informational like
// warnIfParticipantMissing: errors here never fail an init that succeeded.
func notifyUnconnectedDependencies(errWriter io.Writer, sddDir string) {
	cfg, err := meta.ReadConfig(sddDir)
	if err != nil || cfg == nil || len(cfg.Dependencies) == 0 {
		return
	}
	reg, _, err := defaultRepos()
	if err != nil {
		return
	}
	gcfg, err := reg.Load()
	if err != nil {
		return
	}
	for _, dep := range gcfg.UnconnectedDependencies(cfg.Dependencies) {
		fmt.Fprintf(errWriter, "sdd: declared dependency %s is not connected on this machine — run `sdd repo add <clone-url>` (conventionally https://%s.git)\n", dep, dep)
	}
}

func wipCmd() *cli.Command {
	return &cli.Command{
		Name:  "wip",
		Usage: "Manage work-in-progress markers",
		Commands: []*cli.Command{
			wipStartCmd(),
			wipDoneCmd(),
			wipListCmd(),
		},
	}
}

func wipStartCmd() *cli.Command {
	return &cli.Command{
		Name:      "start",
		Usage:     "Create a WIP marker for a graph entry",
		ArgsUsage: "<entry-id> [description]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "exclusive",
				Usage: "Discourage parallel work on this entry",
			},
			&cli.StringFlag{
				Name:  "participant",
				Usage: "Participant name (falls back to .sdd/config.local.yaml; run `sdd init` to configure)",
			},
			&cli.BoolFlag{
				Name:  "branch",
				Usage: "Create a git branch and check out to it",
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			args := cmd.Args()
			if args.Len() < 1 {
				return fmt.Errorf("usage: sdd wip start <entry-id> [description]")
			}

			sddDir, err := resolveSDDDir()
			if err != nil {
				return err
			}
			participant, err := resolveParticipantFlag(cmd.String("participant"), sddDir)
			if err != nil {
				return err
			}

			startCmd := &command.StartWIPCmd{
				EntryID:     args.Get(0),
				Description: strings.Join(args.Slice()[1:], " "),
				Participant: participant,
				Exclusive:   cmd.Bool("exclusive"),
				Branch:      cmd.Bool("branch"),
				OnStarted: func(markerID, markerPath string) {
					fmt.Fprintln(cmd.Writer, markerID)
					fmt.Fprintf(cmd.Writer, "  → %s\n", markerPath)
				},
				OnBranchCreated: func(branch string) {
					fmt.Fprintf(cmd.Writer, "  branch: %s (checked out)\n", branch)
				},
				OnExclusiveCollision: func(existing *model.WIPMarker) {
					fmt.Fprintf(cmd.ErrWriter, "warning: exclusive marker exists for %s by %s (%s)\n",
						existing.Entry, existing.Participant, existing.ID)
				},
			}

			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			reader, err := newReadFinder()
			if err != nil {
				return err
			}
			handler := handlers.New(handlers.Options{
				Stderr:    cmd.ErrWriter,
				GraphDir:  dir,
				Reader:    reader,
				Committer: git.CLI{},
				Brancher:  git.CLI{},
			})
			return handler.StartWIP(ctx, startCmd)
		}),
	}
}

func wipDoneCmd() *cli.Command {
	return &cli.Command{
		Name:      "done",
		Usage:     "Remove a WIP marker",
		ArgsUsage: "<marker-id>",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "force",
				Usage: "Force-delete unmerged branch (discard flow)",
			},
		},
		Action: withWriteGate(func(ctx context.Context, cmd *cli.Command) error {
			args := cmd.Args()
			if args.Len() < 1 {
				return fmt.Errorf("usage: sdd wip done <marker-id>")
			}

			doneCmd := &command.FinishWIPCmd{
				MarkerID: args.Get(0),
				Force:    cmd.Bool("force"),
				OnRemoved: func(id string) {
					fmt.Fprintf(cmd.Writer, "removed %s\n", id)
				},
				OnBranchDeleted: func(branch string, forced bool) {
					if forced {
						fmt.Fprintf(cmd.Writer, "  force-deleted branch %s (unmerged)\n", branch)
					} else {
						fmt.Fprintf(cmd.Writer, "  deleted branch %s (merged)\n", branch)
					}
				},
				OnBranchPreserved: func(branch string) {
					fmt.Fprintf(cmd.ErrWriter, "  warning: branch %s has unmerged changes — marker removed but branch preserved\n", branch)
					fmt.Fprintln(cmd.ErrWriter, "  use --force to delete the unmerged branch, or merge it first")
				},
			}

			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			reader, err := newReadFinder()
			if err != nil {
				return err
			}
			handler := handlers.New(handlers.Options{
				Stderr:    cmd.ErrWriter,
				GraphDir:  dir,
				Reader:    reader,
				Committer: git.RemovalCommitter{},
				Brancher:  git.CLI{},
			})
			return handler.FinishWIP(ctx, doneCmd)
		}),
	}
}

func wipListCmd() *cli.Command {
	return &cli.Command{
		Name:  "list",
		Usage: "List all active WIP markers",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			dir, err := resolveGraphDir(cmd)
			if err != nil {
				return err
			}
			f, err := newReadFinder()
			if err != nil {
				return err
			}
			result, err := f.WIPList(query.WIPListQuery{GraphDir: dir})
			if err != nil {
				return fmt.Errorf("loading WIP markers: %w", err)
			}
			presenters.RenderWIPList(cmd.Writer, result)
			return nil
		},
	}
}

// parseAttachSpec splits an --attach value into source and target.
// Formats: "path" (target=""), "source:target", "-:target" (stdin).
// Splits on the last colon to tolerate colons in source paths.
func parseAttachSpec(spec string) (source, target string) {
	i := strings.LastIndex(spec, ":")
	if i < 0 {
		return spec, ""
	}
	return spec[:i], spec[i+1:]
}

type attachment struct {
	source string // file path or "-" for stdin
	target string // destination filename
	data   []byte // populated for stdin
}

// parseAttachFlags parses and validates a list of --attach flag values.
// stdinReader is used when source is "-"; pass nil if stdin is not available.
func parseAttachFlags(specs []string, stdinReader io.Reader) ([]attachment, error) {
	var attachments []attachment
	stdinUsed := false
	for _, spec := range specs {
		src, tgt := parseAttachSpec(spec)
		if src == "-" {
			if stdinUsed {
				return nil, fmt.Errorf("stdin (-) can only be used once in --attach")
			}
			if tgt == "" {
				return nil, fmt.Errorf("stdin (-) requires a target name: --attach -:filename")
			}
			stdinUsed = true
			if stdinReader == nil {
				return nil, fmt.Errorf("stdin not available")
			}
			data, err := io.ReadAll(stdinReader)
			if err != nil {
				return nil, fmt.Errorf("reading stdin for attachment: %w", err)
			}
			attachments = append(attachments, attachment{source: "-", target: tgt, data: data})
		} else {
			if _, err := os.Stat(src); err != nil {
				return nil, fmt.Errorf("attachment file not found: %s", src)
			}
			if tgt == "" {
				tgt = filepath.Base(src)
			}
			attachments = append(attachments, attachment{source: src, target: tgt})
		}
	}
	return attachments, nil
}

// parseWhenFlag parses a --when JSON value into a *model.FocusWhen.
// Empty input returns nil so the field is omitted on entries that don't
// declare a focus-level temporal default.
func parseWhenFlag(s string) (*model.FocusWhen, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var w model.FocusWhen
	if err := json.Unmarshal([]byte(s), &w); err != nil {
		return nil, fmt.Errorf("--when: invalid JSON: %w", err)
	}
	if err := w.Validate(); err != nil {
		return nil, fmt.Errorf("--when: %w", err)
	}
	return &w, nil
}

func parseFactIndexFlag(s string) (*model.FactIndex, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	decoder := json.NewDecoder(strings.NewReader(s))
	decoder.DisallowUnknownFields()
	var raw struct {
		Title string `json:"title"`
		Topic string `json:"topic"`
	}
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("--index: invalid JSON object: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("--index: expected one JSON object")
	}
	index, err := model.NewFactIndex(raw.Title, raw.Topic)
	if err != nil {
		return nil, fmt.Errorf("--index: %w", err)
	}
	return index, nil
}

// parseInvolvementFlags parses each --involvement JSON value into a
// model.Involvement, preserving the actors-omitted vs explicit-empty
// distinction (the latter declares pull-available involvement).
func parseInvolvementFlags(specs []string) ([]model.Involvement, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]model.Involvement, 0, len(specs))
	for i, spec := range specs {
		raw := struct {
			Target string           `json:"target"`
			Actors *[]string        `json:"actors,omitempty"`
			When   *model.FocusWhen `json:"when,omitempty"`
		}{}
		if err := json.Unmarshal([]byte(spec), &raw); err != nil {
			return nil, fmt.Errorf("--involvement[%d]: invalid JSON: %w", i, err)
		}
		if strings.TrimSpace(raw.Target) == "" {
			return nil, fmt.Errorf("--involvement[%d]: missing required `target`", i)
		}
		if raw.When != nil {
			if err := raw.When.Validate(); err != nil {
				return nil, fmt.Errorf("--involvement[%d].when: %w", i, err)
			}
		}
		inv := model.Involvement{
			Target: raw.Target,
			When:   raw.When,
		}
		if raw.Actors != nil {
			inv.Actors = *raw.Actors
			inv.ActorsSet = true
		}
		out = append(out, inv)
	}
	return out, nil
}

// parseAnnotationTopicFlags parses each --topic JSON value into a
// model.AnnotationTopic. The CLI accepts either a JSON object
// {"label":"...","members":["..."]} or a bare JSON-quoted string for the
// plain "all-refs" form, mirroring the on-disk shape that AnnotationTopic
// already round-trips. A non-JSON value (e.g. plain `foo`) is treated as a
// label string for ergonomics — quoting in shells is fiddly enough that
// this small forgiveness is worth it.
func parseAnnotationTopicFlags(specs []string) ([]model.AnnotationTopic, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]model.AnnotationTopic, 0, len(specs))
	for i, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		// Object form first.
		if strings.HasPrefix(spec, "{") {
			var raw struct {
				Label   string   `json:"label"`
				Members []string `json:"members,omitempty"`
			}
			if err := json.Unmarshal([]byte(spec), &raw); err != nil {
				return nil, fmt.Errorf("--topic[%d]: invalid JSON: %w", i, err)
			}
			if strings.TrimSpace(raw.Label) == "" {
				return nil, fmt.Errorf("--topic[%d]: missing required `label`", i)
			}
			out = append(out, model.AnnotationTopic{Label: raw.Label, Members: raw.Members})
			continue
		}
		// JSON-quoted scalar string.
		if strings.HasPrefix(spec, `"`) {
			var label string
			if err := json.Unmarshal([]byte(spec), &label); err != nil {
				return nil, fmt.Errorf("--topic[%d]: invalid JSON: %w", i, err)
			}
			out = append(out, model.AnnotationTopic{Label: label})
			continue
		}
		// Bare label string (shell-friendly shortcut).
		out = append(out, model.AnnotationTopic{Label: spec})
	}
	return out, nil
}

// parseRefFlags parses each --refs JSON value into a model.Ref. The flag
// is strictly JSON object form ({"id":"...","kind":"...","desc":"..."});
// bare ID strings or comma-separated IDs are rejected with a clear error
// pointing at the new shape. The kind value is required and must be one
// of the capturable kinds (the legacy `unknown` sentinel is rejected at
// capture).
func parseRefFlags(specs []string) ([]model.Ref, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]model.Ref, 0, len(specs))
	for i, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		if !strings.HasPrefix(spec, "{") {
			return nil, fmt.Errorf("--refs[%d]: expected JSON object like '{\"id\":\"<id>\",\"kind\":\"<kind>\"}'; got %q. Use one --refs flag per reference (the legacy comma-separated form was dropped because each ref now requires a `kind`)", i, spec)
		}
		var raw struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
			Desc string `json:"desc,omitempty"`
		}
		if err := json.Unmarshal([]byte(spec), &raw); err != nil {
			return nil, fmt.Errorf("--refs[%d]: invalid JSON: %w", i, err)
		}
		raw.ID = strings.TrimSpace(raw.ID)
		raw.Kind = strings.TrimSpace(raw.Kind)
		if raw.ID == "" {
			return nil, fmt.Errorf("--refs[%d]: missing required `id`", i)
		}
		if raw.Kind == "" {
			return nil, fmt.Errorf("--refs[%d]: missing required `kind` (one of: %s)", i, refKindsForUsage())
		}
		k := model.RefKind(raw.Kind)
		if !model.IsCapturableRefKind(k) {
			return nil, fmt.Errorf("--refs[%d]: invalid kind %q (expected one of: %s)", i, raw.Kind, refKindsForUsage())
		}
		if model.IsCrossRepoID(raw.ID) {
			if err := model.ValidateCrossRepoID(raw.ID); err != nil {
				return nil, fmt.Errorf("--refs[%d]: %w", i, err)
			}
		}
		out = append(out, model.Ref{ID: raw.ID, Kind: k, Desc: raw.Desc})
	}
	return out, nil
}

func refKindsForUsage() string {
	values := model.RefKindValues()
	parts := make([]string, len(values))
	for i, k := range values {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}
