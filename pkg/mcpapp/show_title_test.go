package mcpapp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mcpserver "github.com/networkteam/sdd/pkg/mcpapp"
)

// The agent reads an entry's title from its body heading: MCP show leaves the
// envelope's title out beside it, so the title is not read twice.
func TestShowLeavesTheTitleOutBesideATitleHeading(t *testing.T) {
	graphDir := filepath.Join(t.TempDir(), "graph")
	path := filepath.Join(graphDir, "2026/08/20-100000-s-tac-ttl.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\ntype: signal\nlayer: tactical\nkind: gap\ntitle: Graph commit placement\nsummary: Graph commits follow the graph's repository.\n---\n\n# Graph commit placement\n\nGraph commits follow the graph's repository.\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	env := newTestServer(t, nil, graphDir, "")
	cs := connect(t, env.srv)
	session := openSession(t, cs).Session

	var shown mcpserver.ShowResult
	call(t, cs, "show", map[string]any{"session": session, "ids": []string{"20260820-100000-s-tac-ttl"}}, &shown)
	if strings.Contains(shown.Entries, "title: Graph commit placement") || !strings.Contains(shown.Entries, "\n# Graph commit placement\n") {
		t.Errorf("MCP show should name the entry by its title heading alone:\n%s", shown.Entries)
	}
}
