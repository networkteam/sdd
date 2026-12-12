package cliapp_test

import (
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestTitleHelpStatesTheTitleRule(t *testing.T) {
	cases := []struct {
		command string
		want    []string
	}{
		{command: "new", want: []string{"# <title>", "repeats the title of another entry not superseded", model.TitleRule}},
		{command: "summarize", want: []string{"--title TITLE", "title heading", model.TitleRule}},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			f := newAppFixture(t)
			result := f.run(t, tc.command, "--help")
			if result.err != nil {
				t.Fatalf("%s --help: %v\n%s", tc.command, result.err, result.stderr)
			}
			help := result.stdout + result.stderr
			for _, want := range tc.want {
				if !strings.Contains(help, want) {
					t.Errorf("the help should say where the title comes from and state the title rule whole, missing %q:\n%s", want, help)
				}
			}
		})
	}
}
