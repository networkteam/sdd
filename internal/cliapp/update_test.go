package cliapp_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/cliapp"
)

func TestCLIInfoShowsCachedUpdate(t *testing.T) {
	const notice = "sdd 1.3.0 is available; this is " + appVersion + ". Tell the user. Upgrade: brew upgrade --cask example/tap/sdd"
	for _, tt := range []struct {
		name       string
		executable string
		want       bool
	}{
		{name: "cask install", executable: "/opt/homebrew/Caskroom/sdd/1.2.3/sdd", want: true},
		{name: "other install", executable: "/usr/local/bin/sdd"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newAppFixture(t)
			f.write(t, "cache/sdd/update-check.json", `{"checked":"2020-01-01T00:00:00Z","latest":"1.3.0"}`)
			var stdout, stderr bytes.Buffer
			app := cliapp.New(cliapp.Options{
				Version: appVersion, Reader: strings.NewReader(""), Writer: &stdout, ErrWriter: &stderr,
				UpdateTap: "example/homebrew-tap", Executable: tt.executable,
			})

			err := app.Run(t.Context(), []string{"sdd", "info"})

			if err != nil {
				t.Fatalf("info: %v\n%s", err, stderr.String())
			}
			assertContainsOutput(t, "stdout", stdout.String(), "Local participant: Local Author")
			if got := strings.Contains(stdout.String(), notice); got != tt.want {
				t.Errorf("update notice shown = %v, want %v:\n%s", got, tt.want, stdout.String())
			}
		})
	}
}
