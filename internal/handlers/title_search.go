package handlers

import (
	"context"
	"fmt"

	"github.com/networkteam/sdd/internal/finders"
	"github.com/networkteam/sdd/internal/index"
	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/llm/embed"
)

// TitleSearchOpener opens the embedder and the search index a title call's
// similar titles, and a repeated-title refusal's nearest titles, are searched
// with. Only those open it, so a command making neither never reads the
// embedding config. A nil embedder or index means none is configured or built.
type TitleSearchOpener interface {
	OpenTitleSearch(ctx context.Context) (embed.Embedder, *index.Index, error)
}

// TitleSearchFunc adapts a function to TitleSearchOpener.
type TitleSearchFunc func(ctx context.Context) (embed.Embedder, *index.Index, error)

func (f TitleSearchFunc) OpenTitleSearch(ctx context.Context) (embed.Embedder, *index.Index, error) {
	return f(ctx)
}

// openTitleSearch opens the vector search a title call's similar titles come
// from. It returns a nil finder without an embedder or a built index.
func (h *Handler) openTitleSearch(ctx context.Context, graph *model.Graph) (*finders.SearchFinder, error) {
	if h.titleSearch == nil {
		return nil, nil
	}
	embedder, store, err := h.titleSearch.OpenTitleSearch(ctx)
	if err != nil || embedder == nil || store == nil {
		return nil, err
	}
	return finders.NewSearchFinder(finders.SearchFinderOptions{
		Graph:      graph,
		GraphDir:   h.graphDir,
		Embedder:   embedder,
		IndexStore: store,
	}), nil
}

// embedSimilarTitles embeds the search for the titled entries nearest entry's
// body: nil from a nil finder or for an entry without a body. It reads no
// graph and only entry fields no summarize worker writes, so it runs outside
// the graph lock.
func embedSimilarTitles(ctx context.Context, finder *finders.SearchFinder, entry *model.Entry) (*query.SearchQuery, error) {
	if finder == nil {
		return nil, nil
	}
	q, ok := query.SimilarTitles(entry)
	if !ok {
		return nil, nil
	}
	q, err := finder.EmbedPhrase(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("searching titles similar to %s: %w", entry.ID, err)
	}
	return &q, nil
}

// reportNearestTitles lists the titles of the entries nearest entry's body
// beside a repeated-title refusal, for a new title heading to stand apart
// from; a failed search is named in their place, the refusal standing either
// way.
func (h *Handler) reportNearestTitles(ctx context.Context, graph *model.Graph, entry *model.Entry) {
	titles, err := h.nearestTitles(ctx, graph, entry)
	if err != nil {
		fmt.Fprintf(h.stderr, "nearest titles unavailable: %v\n", err)
		return
	}
	if len(titles) == 0 {
		return
	}
	fmt.Fprintln(h.stderr, "titles of the entries nearest the draft:")
	for _, title := range titles {
		fmt.Fprintf(h.stderr, "- %s\n", title)
	}
}

func (h *Handler) nearestTitles(ctx context.Context, graph *model.Graph, entry *model.Entry) ([]string, error) {
	finder, err := h.openTitleSearch(ctx, graph)
	if err != nil {
		return nil, fmt.Errorf("opening the title search: %w", err)
	}
	search, err := embedSimilarTitles(ctx, finder, entry)
	if err != nil {
		return nil, err
	}
	return similarTitles(ctx, finder, entry.ID, search)
}

// similarTitles runs an embedded search against the finder's graph, returning
// the titles it finds; none for a nil search.
func similarTitles(ctx context.Context, finder *finders.SearchFinder, id string, q *query.SearchQuery) ([]string, error) {
	if q == nil {
		return nil, nil
	}
	result, err := finder.Search(ctx, *q)
	if err != nil {
		return nil, fmt.Errorf("searching titles similar to %s: %w", id, err)
	}
	return result.Titles(), nil
}
