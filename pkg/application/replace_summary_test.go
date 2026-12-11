package application_test

import (
	"os"
	"path/filepath"
	"testing"

	sdd "github.com/networkteam/sdd/pkg/application"
)

// TestReplaceSummaryKeepsWhatTheModelDoesNotCarry covers a procedure whose
// spec does not decode (a step key this version does not know) and a
// frontmatter key it does not know: replacing the summary changes only the
// summary line.
func TestReplaceSummaryKeepsWhatTheModelDoesNotCarry(t *testing.T) {
	f := newWriteFixture(t)
	const id = "20260427-120000-d-prc-tx3"
	const frontmatter = `---
type: decision
layer: process
kind: procedure
canonical: move
futureKey: kept
steps:
    - id: work
      timeout: 5
`
	const body = `---

A move.
`
	path := filepath.Join(f.graphDir, "2026", "04", "27-120000-d-prc-tx3.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(frontmatter+"summary: Old summary.\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := f.app.ReplaceSummary(t.Context(), f.identity, "example", f.binding, sdd.SummaryReplacement{
		Publication: sdd.PublicationKey{Session: f.binding.SessionID, Sequence: 1, Discriminator: "replaceSummary:" + id},
		EntryID:     id, Summary: "New summary.",
	})
	if err != nil {
		t.Fatalf("ReplaceSummary: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := frontmatter + "summary: New summary.\n" + body; string(data) != want {
		t.Errorf("entry file:\n%s\nwant:\n%s", data, want)
	}
}
