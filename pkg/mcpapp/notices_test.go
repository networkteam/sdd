package mcpapp_test

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const failedBackfillNotice = "The background title backfill failed: a title call, a write or the commit failed."

// A host notice reaches the session opening's framing and the info tool, so
// an agent hears of a failed background job without asking for it.
func TestHostNoticesReachTheOpeningAndInfo(t *testing.T) {
	env := newTestServer(t, nil, "", "", func(opts *testServerOptions) {
		opts.Notices = func(context.Context) ([]string, error) { return []string{failedBackfillNotice}, nil }
	})
	cs := connect(t, env.srv)
	door := openSession(t, cs)
	if !strings.Contains(door.Framing, "Notices:\n- "+failedBackfillNotice) {
		t.Errorf("the opening framing should carry the notice, got %q", door.Framing)
	}
	var info struct {
		Notices []string `json:"notices"`
	}
	call(t, cs, "info", map[string]any{"session": door.Session}, &info)
	if !slices.Equal(info.Notices, []string{failedBackfillNotice}) {
		t.Errorf("info should list the notice, got %q", info.Notices)
	}
}

func TestNoNoticesLeaveNoNoticesBlock(t *testing.T) {
	env := newTestServer(t, nil, "", "")
	cs := connect(t, env.srv)
	door := openSession(t, cs)
	if strings.Contains(door.Framing, "Notices:") {
		t.Errorf("without notices the framing should carry no notices block, got %q", door.Framing)
	}
}
