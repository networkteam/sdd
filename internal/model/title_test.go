package model_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/networkteam/sdd/internal/model"
)

func TestTitleSurvivesTheFrontmatterRoundTrip(t *testing.T) {
	for _, title := range []string{"Daemon project removal", "`sdd` info JSON output"} {
		t.Run(title, func(t *testing.T) {
			entry := &model.Entry{ID: "20260101-100000-s-tac-ttl", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Title: title, Summary: "S.", Content: "Body."}
			written := model.FormatFrontmatter(entry) + "\n" + entry.Content + "\n"
			if !strings.Contains(written, "title: ") {
				t.Fatalf("the title should be written to the frontmatter:\n%s", written)
			}
			parsed, err := model.ParseEntry(entry.ID+".md", written)
			if err != nil {
				t.Fatalf("ParseEntry: %v", err)
			}
			if parsed.Title != entry.Title {
				t.Errorf("the title should read back unchanged, got %q", parsed.Title)
			}
		})
	}
}

func TestUntitledEntryWritesNoTitleKey(t *testing.T) {
	entry := &model.Entry{ID: "20260101-100000-s-tac-ttl", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Summary: "S.", Content: "Body."}
	if written := model.FormatFrontmatter(entry); strings.Contains(written, "title:") {
		t.Errorf("an untitled entry should carry no title key:\n%s", written)
	}
}

func TestListingTitle(t *testing.T) {
	cases := []struct {
		name  string
		entry model.Entry
		want  string
	}{
		{name: "the title names a titled entry", entry: model.Entry{Title: "Daemon project removal", Summary: "The daemon project goes. It was unused."}, want: "Daemon project removal"},
		{name: "an untitled entry falls back to its first summary sentence", entry: model.Entry{Summary: "The daemon project goes. It was unused."}, want: "The daemon project goes."},
		{name: "the title heading names an entry without a frontmatter title", entry: model.Entry{Summary: "The daemon project goes.", Content: "# Daemon project removal\n\nThe daemon project goes."}, want: "Daemon project removal"},
		{name: "the frontmatter title wins over the title heading", entry: model.Entry{Title: "Generated daemon title", Content: "# Daemon project removal\n\nThe daemon project goes."}, want: "Generated daemon title"},
		{name: "an untitled body falls back past its title heading", entry: model.Entry{Content: "#\n\nThe daemon project goes. It was unused."}, want: "The daemon project goes."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.entry.ListingTitle(); got != tc.want {
				t.Errorf("listing title should name the entry, got %q", got)
			}
		})
	}
}

// A short excerpt quotes the prose, never the title heading above it, for an
// entry and for a body given as text alike.
func TestShortContentSkipsTheTitleHeading(t *testing.T) {
	body := "# Daemon project removal\n\nThe daemon project goes."
	entry := model.Entry{Content: body}
	if got := entry.ShortContent(72); got != "The daemon project goes." {
		t.Errorf("an entry's excerpt should start after its title heading, got %q", got)
	}
	if got := model.ShortText(body, 72); got != "The daemon project goes." {
		t.Errorf("a body's excerpt should start after its title heading, got %q", got)
	}
}

func TestCaptureCommitMessage(t *testing.T) {
	cases := []struct {
		name  string
		entry model.Entry
		want  string
	}{
		{
			name:  "the title names a titled entry and the body its ID",
			entry: model.Entry{ID: "20260914-020000-s-tac-cap", Type: model.TypeSignal, Layer: model.LayerTactical, Title: "Daemon project removal", Content: "The daemon project goes."},
			want:  "sdd: signal tactical Daemon project removal\n\nEntry: 20260914-020000-s-tac-cap",
		},
		{
			name:  "the title heading names an entry without a frontmatter title",
			entry: model.Entry{ID: "20260914-020002-s-tac-cap", Type: model.TypeSignal, Layer: model.LayerTactical, Content: "# Daemon project removal\n\nThe daemon project goes."},
			want:  "sdd: signal tactical Daemon project removal\n\nEntry: 20260914-020002-s-tac-cap",
		},
		{
			name:  "an untitled entry falls back to its opening content",
			entry: model.Entry{ID: "20260914-020001-s-tac-cap", Type: model.TypeSignal, Layer: model.LayerTactical, Content: "The daemon project goes."},
			want:  "sdd: signal tactical The daemon project goes.\n\nEntry: 20260914-020001-s-tac-cap",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.entry.CaptureCommitMessage(); got != tc.want {
				t.Errorf("the capture commit should name the entry in its subject and its ID in the body, got %q", got)
			}
		})
	}
}

func TestNormalizeTitle(t *testing.T) {
	cases := []struct{ in, want string }{
		{in: "daemon project removal", want: "Daemon project removal"},
		{in: "übergabe der projekte", want: "Übergabe der projekte"},
		{in: "3d printing setup", want: "3d printing setup"},
		{in: "`sdd` info JSON output", want: "`sdd` info JSON output"},
		{in: "`go.mod` replace directive", want: "`go.mod` replace directive"},
		{in: "daemon project removal.", want: "Daemon project removal"},
		{in: "  Daemon removal...  ", want: "Daemon removal"},
		{in: "Daemon removal …", want: "Daemon removal"},
		{in: "Daemon removal, ; : ! - – —", want: "Daemon removal"},
		{in: "Should the daemon go?", want: "Should the daemon go?"},
		{in: "Should the daemon go?!.", want: "Should the daemon go?"},
		{in: "Info output of `sdd`", want: "Info output of `sdd`"},
		{in: "Search index (beta).", want: "Search index (beta)"},
		{in: `The "daemon" runs`, want: "The daemon runs"},
		{in: "Die „Daemon“ Entfernung", want: "Die Daemon Entfernung"},
		{in: "Le « démon » part.", want: "Le démon part"},
		{in: "“Daemon removal”.", want: "Daemon removal"},
		{in: `"daemon removal"`, want: "Daemon removal"},
		{in: `"daemon removal" plan`, want: "Daemon removal plan"},
		{in: `"daemon removal plan`, want: "Daemon removal plan"},
		{in: `"sdd" output`, want: "`sdd` output"},
		{in: "„go.mod“ replace directive", want: "`go.mod` replace directive"},
		{in: `"sdd" info JSON output`, want: "`sdd` info JSON output"},
		{in: "\"a`b\" c", want: "A`b c"},
		{in: "\"`sdd`\" x", want: "`sdd` x"},
		{in: "The team's daemon’s exit", want: "The team's daemon’s exit"},
		{in: "Self-hosted runners", want: "Self-hosted runners"},
		{in: "...", want: ""},
		{in: "„…“", want: ""},
		{in: `"-" removal`, want: "- removal"},
		{in: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := model.NormalizeTitle(tc.in)
			if got != tc.want {
				t.Errorf("double quotes and trailing punctuation but a question mark should go, a quoted leading word become a code span and a first letter outside a code span a capital, got %q", got)
			}
			// Every writer may normalize a title already normalized.
			if again := model.NormalizeTitle(got); again != got {
				t.Errorf("normalizing a normalized title should change nothing, got %q", again)
			}
		})
	}
}

func TestParseTitle(t *testing.T) {
	cases := []struct {
		given, want string
		wantErr     error
	}{
		{given: ` “daemon project removal”. `, want: "Daemon project removal"},
		{given: "daemon removal", wantErr: model.ErrTitleWords},
		{given: "3d printing setup", wantErr: model.ErrTitleOpening},
		{given: "...", wantErr: model.ErrEmptyTitle},
		{given: "  ", wantErr: model.ErrEmptyTitle},
		{given: `""`, wantErr: model.ErrEmptyTitle},
		{given: "Daemon\nremoval", wantErr: model.ErrMultiLineTitle},
	}
	for _, tc := range cases {
		t.Run(tc.given, func(t *testing.T) {
			got, err := model.ParseTitle(tc.given)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Errorf("a given title should be stored normalized or refused, got %q, %v", got, err)
			}
		})
	}
}

func TestCheckTitle(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		refused []error
	}{
		{name: "a noun phrase passes", title: "Daemon project removal"},
		{name: "an opening code span passes", title: "`sdd` info JSON output"},
		{name: "a closing question mark passes", title: "Should the daemon go?"},
		{name: "an apostrophe passes", title: "The team's daemon exit"},
		{name: "a caseless opening letter passes", title: "日本 語 版"},
		{name: "eight words pass", title: "One two three four five six seven eight"},
		{name: "fifty characters pass", title: "Abcdefghij abcdefghij abcdefghij abcdefghij abcdef"},
		{name: "a newline", title: "Daemon\nproject removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a carriage return", title: "Daemon\rproject removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a line separator", title: "Daemon\u2028project removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a paragraph separator", title: "Daemon\u2029project removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a next line", title: "Daemon\u0085project removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a vertical tab", title: "Daemon\vproject removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "a form feed", title: "Daemon\fproject removal", refused: []error{model.ErrMultiLineTitle}},
		{name: "blank", title: "  ", refused: []error{model.ErrEmptyTitle}},
		{name: "two words", title: "Daemon removal", refused: []error{model.ErrTitleWords}},
		{name: "nine words", title: "One two three four five six seven eight nine", refused: []error{model.ErrTitleWords}},
		{name: "a dash is no word", title: "Daemon — removal", refused: []error{model.ErrTitleWords}},
		{name: "fifty-one characters", title: "Abcdefghij abcdefghij abcdefghij abcdefghij abcdefg", refused: []error{model.ErrTitleLength}},
		{name: "a lowercase opening", title: "daemon project removal", refused: []error{model.ErrTitleOpening}},
		{name: "a digit opening", title: "3d printing setup", refused: []error{model.ErrTitleOpening}},
		{name: "a bracket opening", title: "(Daemon) project removal", refused: []error{model.ErrTitleOpening}},
		{name: "double quotes", title: `The "daemon" project removal`, refused: []error{model.ErrTitleQuotes}},
		{name: "typographic quotes", title: "The „daemon“ project removal", refused: []error{model.ErrTitleQuotes}},
		{name: "a trailing period", title: "Daemon project removal.", refused: []error{model.ErrTitleTrailer}},
		{name: "a trailing colon", title: "Daemon project removal:", refused: []error{model.ErrTitleTrailer}},
		{name: "a trailing dash", title: "Daemon project removal —", refused: []error{model.ErrTitleTrailer}},
		{name: "every failure at once", title: "\"x.", refused: []error{model.ErrTitleWords, model.ErrTitleOpening, model.ErrTitleQuotes, model.ErrTitleTrailer}},
	}
	every := []error{model.ErrMultiLineTitle, model.ErrEmptyTitle, model.ErrTitleWords, model.ErrTitleLength, model.ErrTitleOpening, model.ErrTitleQuotes, model.ErrTitleTrailer}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.CheckTitle(tc.title)
			for _, rule := range every {
				if want := slices.Contains(tc.refused, rule); errors.Is(err, rule) != want {
					t.Errorf("the title should fail exactly the rules it breaks, got %v", err)
				}
			}
		})
	}
}

// A code span counts as the words it holds, so wrapping a term in backticks
// never changes a title's word count.
func TestTitleWords(t *testing.T) {
	cases := []struct {
		title string
		want  int
	}{
		{title: "Daemon project removal", want: 3},
		{title: "`sdd` info JSON output", want: 4},
		{title: "`sdd info` JSON output", want: 4},
		{title: "Daemon — removal", want: 2},
		{title: "Self-hosted runners", want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			if got := model.TitleWords(tc.title); got != tc.want {
				t.Errorf("a title should count its words, a code span by its content, got %d", got)
			}
		})
	}
}

func TestBodyTitle(t *testing.T) {
	cases := []struct {
		name, body, title, rest string
		ok                      bool
	}{
		{name: "an opening level-1 heading", body: "# Daemon project removal\n\nThe daemon goes.", title: "Daemon project removal", rest: "The daemon goes.", ok: true},
		{name: "prose first", body: "The daemon goes.\n\n# Later heading", rest: "The daemon goes.\n\n# Later heading"},
		{name: "a level-2 heading", body: "## Daemon project removal\n\nThe daemon goes.", rest: "## Daemon project removal\n\nThe daemon goes."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, rest, ok := model.BodyTitle(tc.body)
			if title != tc.title || rest != tc.rest || ok != tc.ok {
				t.Errorf("only an opening level-1 heading should split off as the title, got %q, %q, %v", title, rest, ok)
			}
		})
	}
}

func TestCheckBodyTitle(t *testing.T) {
	cases := []struct {
		name, body, failure string
	}{
		{name: "a valid title heading passes", body: "# Daemon project removal\n\nThe daemon goes."},
		{name: "no heading", body: "The daemon goes.", failure: model.ErrNoBodyTitle.Error()},
		{name: "an empty heading", body: "#\n\nThe daemon goes.", failure: model.ErrEmptyTitle.Error()},
		{name: "a heading breaking the title rule", body: "# Daemon removal\n\nThe daemon goes.", failure: model.ErrTitleWords.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.CheckBodyTitle(tc.body)
			if tc.failure == "" {
				if err != nil {
					t.Errorf("a valid title heading should pass, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), model.BodyTitleRule) || !strings.Contains(err.Error(), tc.failure) {
				t.Errorf("the refusal should name the title heading rule and what failed, got %v", err)
			}
		})
	}
}

func TestMirrorHeadingTitle(t *testing.T) {
	cases := []struct {
		name  string
		entry model.Entry
		want  string
	}{
		{name: "the heading becomes the frontmatter title", entry: model.Entry{Content: "# Daemon project removal\n\nThe daemon goes."}, want: "Daemon project removal"},
		{name: "a body without a heading keeps its title", entry: model.Entry{Title: "Stored daemon title", Content: "The daemon goes."}, want: "Stored daemon title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.entry.MirrorHeadingTitle()
			if tc.entry.Title != tc.want {
				t.Errorf("the title heading should be mirrored into the frontmatter title, got %q", tc.entry.Title)
			}
		})
	}
}

func TestTitleWritable(t *testing.T) {
	cases := []struct {
		name             string
		entry            model.Entry
		fill, regenerate bool
	}{
		{name: "an untitled entry", entry: model.Entry{Content: "# Daemon project removal\n\nThe daemon goes."}, fill: true, regenerate: true},
		{name: "a title without a title heading", entry: model.Entry{Title: "Stored daemon title", Content: "The daemon goes."}, regenerate: true},
		{name: "a title differing from its title heading", entry: model.Entry{Title: "Stored daemon title", Content: "# Daemon project removal\n\nThe daemon goes."}, regenerate: true},
		{name: "a title mirroring its title heading", entry: model.Entry{Title: "Daemon project removal", Content: "# Daemon project removal\n\nThe daemon goes."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.entry.TitleWritable(false); got != tc.fill {
				t.Errorf("a fill should write the title: %v, got %v", tc.fill, got)
			}
			if got := tc.entry.TitleWritable(true); got != tc.regenerate {
				t.Errorf("a regenerating run should write the title: %v, got %v", tc.regenerate, got)
			}
		})
	}
}

// repeatTitleEntries carry a frontmatter title, a title heading alone, both
// differing, neither, a superseded title with its successor, and a live title
// a new entry may supersede.
var repeatTitleEntries = []*model.Entry{
	{ID: "20260101-100000-s-tac-aaa", Title: "Daemon shutdown order", Content: "The daemon stops."},
	{ID: "20260101-100001-s-tac-bbb", Content: "# Socket reuse on restart\n\nThe socket stays."},
	{ID: "20260101-100002-s-tac-ccc", Title: "Generated lock title", Content: "# Lock file cleanup step\n\nThe lock goes."},
	{ID: "20260101-100003-s-tac-ddd", Content: "An untitled body."},
	{ID: "20260101-100004-d-tac-eee", Content: "# Cache eviction policy\n\nThe cache evicts."},
	{ID: "20260101-100005-d-tac-fff", Supersedes: []string{"20260101-100004-d-tac-eee"}, Content: "# Cache eviction by age\n\nThe cache evicts by age."},
	{ID: "20260101-100006-d-tac-ggg", Content: "# Retry budget per call\n\nA call retries."},
}

func TestRepeatedTitle(t *testing.T) {
	graph := model.NewGraph(repeatTitleEntries)
	cases := []struct {
		name       string
		title      string
		id         string
		supersedes []string
		wantID     string
	}{
		{name: "another entry's frontmatter title, in other case and spacing", title: " daemon SHUTDOWN order ", id: "20260101-100009-s-tac-new", wantID: "20260101-100000-s-tac-aaa"},
		{name: "the title heading of an entry without a frontmatter title", title: "socket reuse on restart", id: "20260101-100009-s-tac-new", wantID: "20260101-100001-s-tac-bbb"},
		{name: "the heading of an entry whose frontmatter title names it", title: "Lock file cleanup step", id: "20260101-100009-s-tac-new"},
		{name: "the entry's own title", title: "Daemon shutdown order", id: "20260101-100000-s-tac-aaa"},
		{name: "the entry's own heading", title: "Socket reuse on restart", id: "20260101-100001-s-tac-bbb"},
		{name: "a title no entry holds", title: "Daemon stop sequence", id: "20260101-100009-s-tac-new"},
		{name: "an empty title", title: " ", id: "20260101-100009-s-tac-new"},
		{name: "a superseded entry's title", title: "Cache eviction policy", id: "20260101-100009-s-tac-new"},
		{name: "a superseded title in its successor", title: "Cache eviction policy", id: "20260101-100005-d-tac-fff"},
		{name: "the title of the entry the new entry supersedes", title: "Retry budget per call", id: "20260101-100009-d-tac-new", supersedes: []string{"20260101-100006-d-tac-ggg"}},
		{name: "a live title the new entry does not supersede", title: "Retry budget per call", id: "20260101-100009-d-tac-new", supersedes: []string{"20260101-100000-s-tac-aaa"}, wantID: "20260101-100006-d-tac-ggg"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotID string
			if got := graph.RepeatedTitle(tc.title, tc.id, tc.supersedes); got != nil {
				gotID = got.ID
			}
			if gotID != tc.wantID {
				t.Errorf("only another live entry's given title should count as repeated, got %q", gotID)
			}
		})
	}
}

func TestRepeatedTitleFindings(t *testing.T) {
	graph := model.NewGraph(repeatTitleEntries)
	cases := []struct {
		name       string
		id         string
		supersedes []string
		body       string
		want       []string
	}{
		{name: "a heading repeating a frontmatter title", body: "# Daemon Shutdown Order\n\nA new body.", want: []string{"20260101-100000-s-tac-aaa", `"Daemon shutdown order"`}},
		{name: "a heading repeating a heading", body: "# Socket reuse on restart\n\nA new body.", want: []string{"20260101-100001-s-tac-bbb", `"Socket reuse on restart"`}},
		{name: "the entry against itself", id: "20260101-100001-s-tac-bbb", body: "# Socket reuse on restart\n\nThe socket stays."},
		{name: "a heading apart from every title", body: "# Daemon restart backoff\n\nA new body."},
		{name: "a body without a heading", body: "Daemon shutdown order"},
		{name: "a heading repeating a superseded title", body: "# Cache eviction policy\n\nA new body."},
		{name: "a heading repeating the title it supersedes", supersedes: []string{"20260101-100006-d-tac-ggg"}, body: "# Retry budget per call\n\nA new body."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			construction := &model.EntryConstruction{ID: tc.id, Supersedes: tc.supersedes, Body: tc.body}
			findings := construction.RepeatedTitleFindings(graph)
			if tc.want == nil {
				if len(findings) != 0 {
					t.Errorf("no repeat should be found, got %+v", findings)
				}
				return
			}
			if len(findings) != 1 || !findings[0].WriteOnly || !strings.Contains(findings[0].Message, model.ErrRepeatedTitle.Error()) {
				t.Fatalf("one write-only repeat finding should be returned, got %+v", findings)
			}
			for _, want := range tc.want {
				if !strings.Contains(findings[0].Message, want) {
					t.Errorf("the finding should name the clashing entry and its title, got %q", findings[0].Message)
				}
			}
		})
	}
}

// ValidateForWrite refuses a repeated title heading; reading the same entry
// back raises no warning for it.
func TestValidateForWriteRefusesARepeatedTitle(t *testing.T) {
	entry := &model.Entry{ID: "20260101-100009-s-tac-new", Type: model.TypeSignal, Kind: model.KindGap, Layer: model.LayerTactical, Confidence: "high", Content: "# Daemon shutdown order\n\nA new body."}
	graph := model.NewGraph(repeatTitleEntries)
	construction, _ := model.ConstructFromEntry(entry)
	_, findings := construction.ValidateForWrite(graph)
	if !slices.ContainsFunc(findings, func(f model.Finding) bool { return strings.Contains(f.Message, model.ErrRepeatedTitle.Error()) }) {
		t.Errorf("the write should be refused for the repeated title, got %+v", findings)
	}
	model.ValidateEntry(entry, graph)
	for _, w := range entry.Warnings {
		if strings.Contains(w.Message, model.ErrRepeatedTitle.Error()) {
			t.Errorf("reading the entry should raise no repeat warning, got %+v", w)
		}
	}
}

func TestTitleBackfill(t *testing.T) {
	entries := []*model.Entry{
		{Summary: "S."},
		{Summary: "S.", Title: "Has both"},
		{},
		{Title: "Title without summary"},
		{Embedded: true, Summary: "S."},
		{Embedded: true},
	}
	cases := []struct {
		name                                     string
		fields                                   model.DescriptionFields
		wantBoth, wantSummaryOnly, wantTitleOnly int
	}{
		{name: "both fields", fields: model.AllDescriptionFields, wantBoth: 1, wantSummaryOnly: 1, wantTitleOnly: 1},
		{name: "titles only", fields: model.DescriptionFields{Title: true}, wantTitleOnly: 2},
		{name: "summaries only", fields: model.DescriptionFields{Summary: true}, wantSummaryOnly: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			both, summaryOnly, titleOnly := model.TitleBackfill(entries, tc.fields)
			if both != tc.wantBoth || summaryOnly != tc.wantSummaryOnly || titleOnly != tc.wantTitleOnly {
				t.Errorf("each entry should be counted by the fields it gets, got %d both, %d summary-only, %d title-only", both, summaryOnly, titleOnly)
			}
		})
	}
}

func TestParseDescriptionFields(t *testing.T) {
	cases := []struct {
		in      string
		want    model.DescriptionFields
		refused bool
	}{
		{in: "title", want: model.DescriptionFields{Title: true}},
		{in: "summary", want: model.DescriptionFields{Summary: true}},
		{in: "title,summary", want: model.AllDescriptionFields},
		{in: "summary, title", want: model.AllDescriptionFields},
		{in: "body", refused: true},
		{in: "", refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := model.ParseDescriptionFields(tc.in)
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "title, summary or title,summary") {
					t.Errorf("an unknown value should be refused naming the allowed ones, got %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("the value should name its fields, got %+v, %v", got, err)
			}
		})
	}
}
