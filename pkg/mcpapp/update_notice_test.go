package mcpapp_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

const (
	updateNotice = "sdd 0.18.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
	laterNotice  = "sdd 0.19.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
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

// carriesNotice reports whether a tool's wire result holds the notice
// anywhere: framing, nested base serves and resumed moves alike.
func carriesNotice(t *testing.T, raw map[string]any, notice string) bool {
	t.Helper()
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(encoded), notice)
}

func startCapture(t *testing.T, cs *mcp.ClientSession, session string) map[string]any {
	t.Helper()
	return callRaw(t, cs, "start_procedure", map[string]any{"session": session, "canonical": "capture"})
}

func TestUpdateNoticeServesOncePerServer(t *testing.T) {
	updates := &updateNotices{}
	env := newTestServer(t, nil, t.TempDir(), "", func(o *testServerOptions) { o.MCP.Updates = updates })
	cs := connect(t, env.srv)
	opening := openSession(t, cs)
	if strings.Contains(opening.Framing, "is available") {
		t.Fatalf("framing should carry no update notice while none is known: %q", opening.Framing)
	}

	updates.set(updateNotice)
	if !carriesNotice(t, startCapture(t, cs, opening.Session), updateNotice) {
		t.Fatal("the first serve after a newer release is known should carry the notice")
	}
	if carriesNotice(t, startCapture(t, cs, opening.Session), updateNotice) {
		t.Error("the session that got the notice should not get it again")
	}
	other := connect(t, env.srv)
	if carriesNotice(t, callRaw(t, other, "start_session", map[string]any{}), updateNotice) {
		t.Error("another session on the same server should not get a notice the server sent")
	}
	if carriesNotice(t, callRaw(t, cs, "resume_session", map[string]any{"session": opening.Session}), updateNotice) {
		t.Error("a resume should not re-serve a notice the server sent")
	}

	var info mcpserver.InfoResult
	call(t, cs, "info", map[string]any{"session": opening.Session}, &info)
	if info.Update != updateNotice {
		t.Errorf("info should carry the update notice on every call, got %q", info.Update)
	}
	call(t, cs, "info", map[string]any{"session": opening.Session}, &info)
	if info.Update != updateNotice {
		t.Errorf("info should carry the update notice on every call, got %q", info.Update)
	}

	updates.set(laterNotice)
	second := openSession(t, other)
	if !strings.Contains(second.Framing, laterNotice) {
		t.Fatalf("a changed notice should serve once more: %q", second.Framing)
	}
	if carriesNotice(t, startCapture(t, cs, opening.Session), laterNotice) {
		t.Error("a changed notice should serve once only")
	}
}

// A notice that returns after a newer one sends once more: to the session
// that held it already when that session's own served-once memory lets it
// through, else to the next session, so a result that drops the block
// leaves it unsent.
func TestAReturningUpdateNoticeServesOnceMore(t *testing.T) {
	updates := &updateNotices{notice: updateNotice}
	env := newTestServer(t, nil, t.TempDir(), "", func(o *testServerOptions) { o.MCP.Updates = updates })
	cs := connect(t, env.srv)
	first := openSession(t, cs)
	if !strings.Contains(first.Framing, updateNotice) {
		t.Fatalf("the opening serve should carry the notice: %q", first.Framing)
	}
	updates.set(laterNotice)
	if !carriesNotice(t, startCapture(t, cs, first.Session), laterNotice) {
		t.Fatal("a changed notice should serve once more")
	}

	updates.set(updateNotice)
	again := carriesNotice(t, startCapture(t, cs, first.Session), updateNotice)
	other := carriesNotice(t, callRaw(t, connect(t, env.srv), "start_session", map[string]any{}), updateNotice)
	if again == other {
		t.Errorf("the returning notice should reach exactly one of the two results: same session %v, next session %v", again, other)
	}
}

func TestUpdateNoticeServesOnceAcrossConcurrentSessions(t *testing.T) {
	updates := &updateNotices{notice: updateNotice}
	env := newTestServer(t, nil, t.TempDir(), "", func(o *testServerOptions) { o.MCP.Updates = updates })
	const sessions = 8
	clients := make([]*mcp.ClientSession, sessions)
	for i := range clients {
		clients[i] = connect(t, env.srv)
	}

	results := make([]*mcp.CallToolResult, sessions)
	errs := make([]error, sessions)
	var wg sync.WaitGroup
	for i, cs := range clients {
		wg.Go(func() {
			results[i], errs[i] = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "start_session", Arguments: map[string]any{}})
		})
	}
	wg.Wait()

	carried := 0
	for i, res := range results {
		checkToolCall(t, "start_session", res, errs[i])
		var serve mcpserver.ServeResult
		decodeStructured(t, res, &serve)
		if strings.Contains(serve.Framing, updateNotice) {
			carried++
		}
	}
	if carried != 1 {
		t.Errorf("exactly one of the concurrent openings should carry the notice, %d did", carried)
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
