package mcpapp_test

import (
	"strings"
	"sync"
	"testing"

	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

type updateNotices struct {
	mu     sync.Mutex
	notice string
}

func (u *updateNotices) set(notice string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.notice = notice
}

func (u *updateNotices) Notice() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.notice
}

func TestUpdateNoticeServesOnceInFraming(t *testing.T) {
	const (
		notice = "sdd 0.18.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
		later  = "sdd 0.19.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
	)
	updates := &updateNotices{}
	env := newTestServer(t, nil, t.TempDir(), "", func(o *testServerOptions) { o.MCP.Updates = updates })
	cs := connect(t, env.srv)
	opening := openSession(t, cs)
	if strings.Contains(opening.Framing, "is available") {
		t.Fatalf("framing should carry no update notice while none is known: %q", opening.Framing)
	}

	updates.set(notice)
	var first, second, third mcpserver.ServeResult
	call(t, cs, "start_procedure", map[string]any{"session": opening.Session, "canonical": "capture"}, &first)
	call(t, cs, "start_procedure", map[string]any{"session": opening.Session, "canonical": "capture"}, &second)

	if !strings.Contains(first.Framing, notice) {
		t.Fatalf("the first serve after a newer release is known should carry the notice: %q", first.Framing)
	}
	if strings.Contains(second.Framing, notice) {
		t.Fatalf("an unchanged notice should serve once: %q", second.Framing)
	}

	updates.set(later)
	call(t, cs, "start_procedure", map[string]any{"session": opening.Session, "canonical": "capture"}, &third)
	if !strings.Contains(third.Framing, later) {
		t.Fatalf("a changed notice should serve again: %q", third.Framing)
	}

	var info mcpserver.InfoResult
	call(t, cs, "info", map[string]any{"session": opening.Session}, &info)
	if info.Update != later {
		t.Errorf("info should carry the update notice, got %q", info.Update)
	}

	other := openSession(t, connect(t, env.srv))
	if !strings.Contains(other.Framing, later) {
		t.Errorf("a new session should get the notice in its opening framing: %q", other.Framing)
	}
}

func TestInfoOmitsUpdateWithoutNotifier(t *testing.T) {
	env := newTestServer(t, nil, t.TempDir(), "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session

	raw := callRaw(t, cs, "info", map[string]any{"session": session})

	if _, present := raw["update"]; present {
		t.Errorf("info should omit update when no notifier is set: %v", raw)
	}
}
