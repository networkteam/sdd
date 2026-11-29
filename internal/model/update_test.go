package model_test

import (
	"errors"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/model"
)

func TestParseCaskVersion(t *testing.T) {
	for _, tt := range []struct {
		name    string
		cask    string
		want    string
		wantErr error
	}{
		{name: "cask version line", cask: "cask \"sdd\" do\n  version \"0.17.0\"\n\n  on_macos do\n", want: "0.17.0"},
		{name: "prerelease", cask: "cask \"sdd\" do\n  version \"1.0.0-rc.1\"\n", want: "1.0.0-rc.1"},
		{name: "interpolated version in url ignored", cask: "  url \"https://example.test/v#{version}/sdd\"\n  version \"2.1.0\"\n", want: "2.1.0"},
		{name: "no version line", cask: "cask \"sdd\" do\nend\n", wantErr: model.ErrNoCaskVersion},
		{name: "not semver", cask: "  version \"latest\"\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := model.ParseCaskVersion([]byte(tt.cask))
			if tt.want == "" {
				if err == nil {
					t.Fatalf("a cask without a semver version should fail, got %q", got)
				}
				if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
					t.Fatalf("error should name the missing version line, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("ParseCaskVersion = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIsNewerVersion(t *testing.T) {
	for _, tt := range []struct {
		latest, running string
		want            bool
	}{
		{"0.18.0", "0.17.0", true},
		{"0.17.1", "0.17.0", true},
		{"0.17.0", "0.17.0-rc.1", true},
		{"0.17.0", "0.17.0", false},
		{"0.16.9", "0.17.0", false},
		{"0.18.0", "dev", false},
		{"", "0.17.0", false},
	} {
		t.Run(tt.latest+" over "+tt.running, func(t *testing.T) {
			if got := model.IsNewerVersion(tt.latest, tt.running); got != tt.want {
				t.Errorf("IsNewerVersion = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsCaskroomPath(t *testing.T) {
	for _, tt := range []struct {
		path string
		want bool
	}{
		{"/opt/homebrew/Caskroom/sdd/0.17.0/sdd", true},
		{"/usr/local/Caskroom/sdd/0.17.0/sdd", true},
		{"/home/linuxbrew/.linuxbrew/Caskroom/sdd/0.17.0/sdd", true},
		{"/opt/homebrew/bin/sdd", false},
		{"/usr/local/bin/sdd", false},
		{"/home/me/go/bin/sdd", false},
		{"/tmp/NotCaskroom/sdd", false},
	} {
		t.Run(tt.path, func(t *testing.T) {
			if got := model.IsCaskroomPath(tt.path); got != tt.want {
				t.Errorf("IsCaskroomPath = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateCheckApplies(t *testing.T) {
	const cask = "/opt/homebrew/Caskroom/sdd/0.17.0/sdd"
	for _, tt := range []struct {
		name       string
		running    string
		tap        model.UpdateTap
		executable string
		want       bool
	}{
		{name: "release build from a cask", running: "0.17.0", tap: "networkteam/homebrew-tap", executable: cask, want: true},
		{name: "dev build", running: "dev", tap: "networkteam/homebrew-tap", executable: cask},
		{name: "not installed as a cask", running: "0.17.0", tap: "networkteam/homebrew-tap", executable: "/usr/local/bin/sdd"},
		{name: "no tap", running: "0.17.0", executable: cask},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.UpdateCheckApplies(tt.running, tt.tap, tt.executable); got != tt.want {
				t.Errorf("UpdateCheckApplies = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateCheckDue(t *testing.T) {
	checked := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "just checked", now: checked, want: false},
		{name: "inside the interval", now: checked.Add(model.UpdateCheckInterval - time.Second), want: false},
		{name: "interval elapsed", now: checked.Add(model.UpdateCheckInterval), want: true},
		{name: "long ago", now: checked.Add(72 * time.Hour), want: true},
		{name: "checked in the future", now: checked.Add(-time.Second), want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.UpdateCheckDue(checked, tt.now); got != tt.want {
				t.Errorf("UpdateCheckDue = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateTap(t *testing.T) {
	tap := model.UpdateTap("networkteam/homebrew-tap")
	if got := tap.CaskURL(); got != "https://raw.githubusercontent.com/networkteam/homebrew-tap/main/Casks/sdd.rb" {
		t.Errorf("CaskURL = %q", got)
	}
	if got := tap.BrewName(); got != "networkteam/tap" {
		t.Errorf("BrewName = %q", got)
	}
}

func TestUpdateNotice(t *testing.T) {
	tap := model.UpdateTap("networkteam/homebrew-tap")
	want := "sdd 0.18.0 is available; this is 0.17.0. Tell the user. Upgrade: brew upgrade --cask networkteam/tap/sdd"
	if got := model.UpdateNotice("0.18.0", "0.17.0", tap); got != want {
		t.Errorf("UpdateNotice = %q, want %q", got, want)
	}
	if got := model.UpdateNotice("0.17.0", "0.17.0", tap); got != "" {
		t.Errorf("a release no newer than the running one should give no notice, got %q", got)
	}
}
