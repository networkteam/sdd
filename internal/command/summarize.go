package command

import "github.com/networkteam/sdd/internal/model"

// SummarizeCmd captures intent to generate or regenerate entry summaries and
// titles, which one LLM call writes together.
type SummarizeCmd struct {
	// EntryIDs lists specific entries to summarize. Empty means --all.
	EntryIDs []string
	// Force, on an --all run, regenerates the Only fields of every entry
	// rather than filling only what is missing, a title only where
	// model.Entry.TitleWritable allows it. Named entries always regenerate
	// them, so Force has no effect on them.
	Force bool
	// Only limits the fields the run writes; the zero value writes both. A
	// field outside it keeps what the entry stores, on named entries, --all
	// and --all --force alike.
	Only model.DescriptionFields
	// Model is the LLM model to use for summary generation.
	Model string
	// Concurrency bounds the worker pool for batch summarize. Zero falls
	// back to model.DefaultLLMConcurrency.
	Concurrency int
	// ExplicitText, when non-nil, is written as the entry's summary directly
	// without invoking the LLM. Single entry only — handler rejects when set
	// alongside multiple EntryIDs or empty EntryIDs (--all).
	ExplicitText *string
	// ExplicitTitle, when non-nil, is written as the entry's title directly,
	// under the same single-entry rule as ExplicitText and combinable with it.
	ExplicitTitle *string
	// OnPlanned is called once, before any generation, with the number of
	// entries the run will fill.
	OnPlanned func(n int)
	// OnSummarized is called for each entry that gets a new summary.
	OnSummarized func(id, summary string)
	// OnTitled is called for each entry that gets a new title while keeping
	// its summary.
	OnTitled func(id, title string)
	// OnSkipped is called for each --all entry skipped because it already has
	// a summary and a title.
	OnSkipped func(id string)
	// Backfill titles only untitled entries, newest first and at most
	// model.TitleBackfillBatch of them; each is re-read under the graph lock
	// before it is written and skipped when it gained a title meanwhile.
	Backfill bool
}

// BackfillTitlesCmd captures intent to title a batch of the graph's untitled
// entries in the background and record how it went for the session notice.
type BackfillTitlesCmd struct {
	// Enabled is the titles.backfill switch; off, nothing is titled.
	Enabled bool
	// NoLLM is why no LLM runner could be built; set, the backfill records
	// that failure instead of running.
	NoLLM error
	// OnSkipped is invoked when the cooldown or a backfill already running
	// in the checkout kept this one from running.
	OnSkipped func()
}
