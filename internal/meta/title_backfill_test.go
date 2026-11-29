package meta_test

import (
	"strings"
	"testing"
	"time"

	"github.com/networkteam/sdd/internal/meta"
	"github.com/networkteam/sdd/internal/model"
)

func TestTitleBackfillNotices(t *testing.T) {
	failed := model.TitleBackfillFailed
	cases := []struct {
		name    string
		state   *model.TitleBackfillState
		enabled bool
		want    string
	}{
		{name: "no record", enabled: true},
		{name: "a success", state: &model.TitleBackfillState{LastAttempt: time.Now()}, enabled: true},
		{name: "a failure", state: &model.TitleBackfillState{LastAttempt: time.Now(), Failure: &failed}, enabled: true, want: "a title call, a write or the commit failed"},
		{name: "a failure while switched off", state: &model.TitleBackfillState{LastAttempt: time.Now(), Failure: &failed}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sddDir := t.TempDir()
			if tc.state != nil {
				if err := meta.WriteTitleBackfillState(sddDir, *tc.state); err != nil {
					t.Fatal(err)
				}
			}
			notices, err := meta.TitleBackfillNotices(sddDir, tc.enabled)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(notices) != 0 {
					t.Errorf("no notice expected, got %q", notices)
				}
				return
			}
			if len(notices) != 1 || !strings.Contains(notices[0], tc.want) {
				t.Errorf("the notice should name the failure, got %q", notices)
			}
		})
	}
}
