package tui

import (
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/networkteam/sdd/internal/presenters"
	"github.com/networkteam/sdd/internal/query"
	"github.com/networkteam/sdd/pkg/application/types"
)

type ShowEntries func(query.ShowQuery) (*query.ShowResult, error)

type entryReader struct {
	entries []types.ShownEntry
	plain   bool
	body    viewport.Model
}

func newEntryReader(show ShowEntries, id string, width, height int, plain bool) (entryReader, error) {
	result, err := show(query.ShowQuery{
		IDs:       []string{id},
		UpDepth:   query.DefaultUpDepth,
		DownDepth: query.DefaultDownDepth,
	})
	if err != nil {
		return entryReader{}, err
	}
	r := entryReader{entries: result.Structured(), plain: plain, body: viewport.New()}
	r.body.SoftWrap = true
	r.resize(width, height)
	return r, nil
}

func (r *entryReader) resize(width, height int) {
	r.body.SetHeight(max(1, height-3))
	if width < 32 || r.body.Width() == width {
		if r.body.PastBottom() {
			r.body.GotoBottom()
		}
		return
	}
	r.body.SetWidth(width)
	var buf strings.Builder
	opts := presenters.ShowOptions{Width: width, AttachmentPaths: true}
	if r.plain {
		presenters.RenderShow(&buf, r.entries, opts)
	} else {
		presenters.RenderShowANSI(&buf, r.entries, opts)
	}
	r.body.SetContent(strings.TrimSuffix(buf.String(), "\n"))
}

func (r *entryReader) update(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.Code {
	case tea.KeyHome:
		r.body.GotoTop()
		return nil
	case tea.KeyEnd:
		r.body.GotoBottom()
		return nil
	}
	var cmd tea.Cmd
	r.body, cmd = r.body.Update(msg)
	return cmd
}

func (r *entryReader) view() string {
	keys := []shortcut{{"Esc", "Back"}}
	if !r.body.AtTop() || !r.body.AtBottom() {
		keys = append([]shortcut{{"↑↓", "Scroll"}}, keys...)
	}
	return r.body.View() + "\n\n" + shortcuts(r.body.Width(), keys)
}
