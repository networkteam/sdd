package model_test

import (
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestSetEntryFieldKeepsWhatTheModelDoesNotCarry(t *testing.T) {
	const frontmatter = `---
type: decision
layer: process
kind: procedure
canonical: move
futureKey: kept
# A comment on the steps.
steps:
    - id: work
      timeout: 5
      transitions:
        - {when: done, to: end(completed)}
`
	const body = `---

Body with a --- rule.

---

More body.
`
	for name, tc := range map[string]struct{ in, want string }{
		"adds a missing summary": {
			in:   frontmatter + body,
			want: frontmatter + "summary: New summary.\n" + body,
		},
		"replaces a summary": {
			in:   frontmatter + "summary: Old summary.\n" + body,
			want: frontmatter + "summary: New summary.\n" + body,
		},
	} {
		got, err := model.SetEntryField([]byte(tc.in), "summary", "New summary.")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s:\n got:\n%s\nwant:\n%s", name, got, tc.want)
		}
	}
}

func TestSetEntryFieldRejectsContentWithoutFrontmatter(t *testing.T) {
	for _, in := range []string{"no frontmatter\n", "---\ntype: signal\n"} {
		if _, err := model.SetEntryField([]byte(in), "summary", "x"); err == nil {
			t.Errorf("SetEntryField(%q) succeeded", in)
		}
	}
}
