package cliapp_test

import (
	"strings"
	"testing"
)

func TestPinnedParticipantAfterNameReuse(t *testing.T) {
	f := newAppFixture(t)
	const actor = "---\ntype: signal\nkind: actor\nlayer: process\ncanonical: "
	f.write(t, "decisions/2026/09/01-100000-s-prc-old.md", actor+"Jo\n---\n\nOriginal actor.\n")
	f.write(t, "decisions/2026/09/02-100000-s-prc-ren.md", actor+"Robin\nsupersedes: [20260901-100000-s-prc-old]\n---\n\nRename.\n")
	f.write(t, "decisions/2026/09/03-100000-s-prc-new.md", actor+"Jo\n---\n\nNew actor.\n")
	f.write(t, "decisions/2026/09/14-020000-s-tac-cli.md", "---\ntype: signal\nkind: gap\nlayer: tactical\nparticipants: [Jo]\nactor_ids: {Jo: 20260901-100000-s-prc-old}\n---\n\nPinned work.\n")
	for _, args := range [][]string{{"show", appEntryID}, {"view", "--layout", "participant(Robin):as-list"}} {
		got := f.run(t, args...)
		if got.err != nil || !strings.Contains(got.stdout, "Robin") || !strings.Contains(got.stdout, appEntryID) {
			t.Fatalf("%v: %v\n%s", args, got.err, got.stdout)
		}
	}
	got := f.run(t, "view", "--layout", "participant(Jo):as-list")
	if got.err != nil || strings.Contains(got.stdout, appEntryID) {
		t.Fatalf("newcomer acquired pinned work: %v\n%s", got.err, got.stdout)
	}
}
