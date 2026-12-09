package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/networkteam/sdd/internal/mdcompose"
)

// ListingTitle names the entry on a one-line listing: its GivenTitle, else
// its first summary sentence.
func (e *Entry) ListingTitle() string {
	if title := e.GivenTitle(); title != "" {
		return title
	}
	return e.FirstSummarySentence()
}

// GivenTitle is the title the entry carries: its frontmatter title, else its
// title heading; empty for neither.
func (e *Entry) GivenTitle() string {
	if e.Title != "" {
		return e.Title
	}
	return e.HeadingTitle()
}

// BodyTitle splits an entry body's title heading off: the text of its opening
// level-1 ATX heading, `# <title>`, and the body after it. ok reports whether
// the body opens with one; otherwise rest is the body unchanged.
func BodyTitle(body string) (title, rest string, ok bool) {
	return mdcompose.SplitTitle(body)
}

// HeadingTitle is the text of the entry's title heading, empty for a body
// opening with none.
func (e *Entry) HeadingTitle() string {
	title, _, _ := BodyTitle(e.Content)
	return title
}

// Prose is the entry's body after its title heading, the whole body when it
// opens with none.
func (e *Entry) Prose() string {
	_, rest, _ := BodyTitle(e.Content)
	return rest
}

// MirrorHeadingTitle stores the entry's title heading as its frontmatter
// title, which takes precedence wherever an entry is named. The write path
// calls it on every new entry once the heading passed CheckBodyTitle. No entry
// written before that check had its heading checked, so an older entry's
// heading is not trusted: `sdd summarize --all` fills exactly the entries
// lacking a frontmatter title, whatever their heading says, and needs no
// cutoff date.
func (e *Entry) MirrorHeadingTitle() {
	if title, _, ok := BodyTitle(e.Content); ok {
		e.Title = title
	}
}

// TitleWritable reports whether a generated title may be stored on the
// entry: always where it has none, and with regenerate set unless its title
// mirrors its title heading (MirrorHeadingTitle), which was checked on write.
func (e *Entry) TitleWritable(regenerate bool) bool {
	return e.Title == "" || regenerate && e.Title != e.HeadingTitle()
}

// The mechanical bounds of a title, stated in TitleRule and enforced by
// CheckTitle.
const (
	TitleMinWords  = 3
	TitleMaxWords  = 8
	TitleMaxLength = 50
)

// TitleRule is the guidance every title writer follows, the title model and
// an agent writing a title alike, rendered from here into each surface that
// states it.
var TitleRule = fmt.Sprintf("A title names the entry's subject for a reader scanning a list of entries: a noun phrase of %d to %d plain words, at most %d characters, starting with a capital letter, like \"Daemon project removal\". Write code terms (a command, identifier, file or package name) and proper nouns (a product, tool, service or company name) as backtick code spans in their own casing wherever they appear; a title naming one first opens with the code span, like \"`sdd` info JSON output\", \"`macOS` signing failure\" or \"`GitHub` token rotation\". A title uses no quotation marks: a code term or proper noun is a code span instead.", TitleMinWords, TitleMaxWords, TitleMaxLength)

// titleTrailers are trimmed from a title's end: a title names a subject and
// closes on none of them. A question mark stays, as do a closing code span or
// bracket.
const titleTrailers = ".,;:!…-–—"

// titleQuotes are removed wherever they stand (TitleRule). Single quotes stay:
// they double as apostrophes.
const titleQuotes = "\"“”„«»"

// NormalizeTitle is the form every stored title takes, whatever wrote it:
// double quotes removed, whitespace trimmed from both ends, trailing
// punctuation but a question mark trimmed from the end, and the first letter
// capitalized, since listings show titles in a column and a mix of cases reads
// as noise there. A title opening with a code span keeps its casing, a
// backtick having no capital; a quoted word opening it is a code term quoted
// rather than set as a code span, and becomes one. Normalizing a normalized
// title changes nothing.
func NormalizeTitle(title string) string {
	title = quotedOpenerAsCodeSpan(strings.TrimSpace(title))
	title = strings.Map(func(r rune) rune {
		if strings.ContainsRune(titleQuotes, r) {
			return -1
		}
		return r
	}, title)
	for strings.Contains(title, "  ") {
		title = strings.ReplaceAll(title, "  ", " ")
	}
	title = strings.TrimRightFunc(strings.TrimSpace(title), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(titleTrailers, r)
	})
	first, size := utf8.DecodeRuneInString(title)
	if size == 0 {
		return title
	}
	return string(unicode.ToTitle(first)) + title[size:]
}

// quotedOpenerAsCodeSpan sets a single quoted word that opens title and holds
// a letter or digit but no backtick as a code span; any other title is
// returned as it is.
func quotedOpenerAsCodeSpan(title string) string {
	isQuote := func(r rune) bool { return strings.ContainsRune(titleQuotes, r) }
	first, size := utf8.DecodeRuneInString(title)
	if size == 0 || !isQuote(first) {
		return title
	}
	rest := title[size:]
	end := strings.IndexFunc(rest, isQuote)
	word := rest[:max(end, 0)]
	if strings.ContainsFunc(word, unicode.IsSpace) || strings.Contains(word, "`") || !strings.ContainsFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return title
	}
	_, closing := utf8.DecodeRuneInString(rest[end:])
	return "`" + word + "`" + rest[end+closing:]
}

// The mechanical parts of TitleRule a title can fail, an error each.
var (
	ErrMultiLineTitle = errors.New("the title spans more than one line")
	ErrEmptyTitle     = errors.New("the title is empty once whitespace, quotes and trailing punctuation are removed")
	ErrTitleWords     = fmt.Errorf("a title has %d to %d words", TitleMinWords, TitleMaxWords)
	ErrTitleLength    = fmt.Errorf("a title has at most %d characters", TitleMaxLength)
	ErrTitleOpening   = errors.New("a title starts with a capital letter or a backtick code span")
	ErrTitleQuotes    = errors.New("a title uses no quotation marks")
	ErrTitleTrailer   = errors.New("a title ends on no punctuation but a question mark")
)

// CheckTitle refuses a title failing a mechanical part of TitleRule, joining
// an error per part it fails. Whether it names the subject as a noun phrase
// with its code terms in code spans stays the writer's judgment.
func CheckTitle(title string) error {
	if strings.TrimSpace(title) == "" {
		return ErrEmptyTitle
	}
	var errs []error
	if strings.ContainsAny(title, "\r\n\v\f\u0085\u2028\u2029") {
		errs = append(errs, fmt.Errorf("%w: %q", ErrMultiLineTitle, title))
	}
	if words := TitleWords(title); words < TitleMinWords || words > TitleMaxWords {
		errs = append(errs, fmt.Errorf("%w, %q has %d", ErrTitleWords, title, words))
	}
	if length := utf8.RuneCountInString(title); length > TitleMaxLength {
		errs = append(errs, fmt.Errorf("%w, %q has %d", ErrTitleLength, title, length))
	}
	if first, _ := utf8.DecodeRuneInString(title); first != '`' && (!unicode.IsLetter(first) || unicode.IsLower(first)) {
		errs = append(errs, fmt.Errorf("%w: %q", ErrTitleOpening, title))
	}
	if strings.ContainsAny(title, titleQuotes) {
		errs = append(errs, fmt.Errorf("%w: %q", ErrTitleQuotes, title))
	}
	if last, _ := utf8.DecodeLastRuneInString(title); strings.ContainsRune(titleTrailers, last) {
		errs = append(errs, fmt.Errorf("%w: %q", ErrTitleTrailer, title))
	}
	return errors.Join(errs...)
}

// TitleWords counts a title's words: its whitespace-separated runs holding a
// letter or digit. A code span counts as the words it holds.
func TitleWords(title string) int {
	words := 0
	for _, field := range strings.Fields(title) {
		if strings.ContainsFunc(field, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			words++
		}
	}
	return words
}

// BodyTitleRule is the rule a new entry's body opens by, named by every
// refusal of a body breaking it.
const BodyTitleRule = "a new entry's body opens with its title as a level-1 heading, `# <title>`, written to the title rule"

// ErrNoBodyTitle refuses a new entry's body opening with no level-1 heading.
var ErrNoBodyTitle = errors.New("the body opens with no level-1 heading")

// CheckBodyTitle refuses a body breaking BodyTitleRule, naming the rule and
// what failed.
func CheckBodyTitle(body string) error {
	title, _, ok := BodyTitle(body)
	if !ok {
		return fmt.Errorf("%s: %w", BodyTitleRule, ErrNoBodyTitle)
	}
	if err := CheckTitle(title); err != nil {
		return fmt.Errorf("%s: %s", BodyTitleRule, joinedMessage(err))
	}
	return nil
}

// joinedMessage renders an errors.Join result on one line.
func joinedMessage(err error) string {
	return strings.ReplaceAll(err.Error(), "\n", "; ")
}

// ParseTitle is the stored form of a title a caller gives: normalized, and
// refused when CheckTitle refuses the normalized form.
func ParseTitle(given string) (string, error) {
	title := NormalizeTitle(given)
	if err := CheckTitle(title); err != nil {
		return "", err
	}
	return title, nil
}

// SimilarTitleCount is how many titles of the entries nearest an entry's body
// a title call is shown, so the title it writes stands apart from them.
const SimilarTitleCount = 5

// RepeatedTitle returns the entry other than id whose GivenTitle title
// repeats, compared trimmed and case-insensitively; nil for none. A superseded
// entry's title is free again, and so is the title of each entry in
// supersedes, which the entry being titled replaces.
func (g *Graph) RepeatedTitle(title, id string, supersedes []string) *Entry {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	for _, e := range g.Entries {
		if e.ID == id || len(g.SupersededBy[e.ID]) > 0 || slices.Contains(supersedes, e.ID) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(e.GivenTitle()), title) {
			return e
		}
	}
	return nil
}

// ErrRepeatedTitle refuses a new entry's title heading repeating another
// entry's title: a title names one entry apart from every other.
var ErrRepeatedTitle = errors.New("the title heading repeats another entry's title")

// RepeatedTitleFindings refuses a body whose title heading repeats the title
// of an entry in g other than the construction itself, naming that entry and
// its title. It stays out of Validate, whose read path would compare every
// entry with every other for a finding it waives.
func (c *EntryConstruction) RepeatedTitleFindings(g *Graph) []Finding {
	title, _, ok := BodyTitle(c.Body)
	if !ok || g == nil {
		return nil
	}
	other := g.RepeatedTitle(title, c.ID, c.Supersedes)
	if other == nil {
		return nil
	}
	return []Finding{{Field: "content", Value: title, Message: fmt.Sprintf("%s: %s is titled %q", ErrRepeatedTitle, other.ID, other.GivenTitle()), WriteOnly: true}}
}

// DescriptionFields names the fields of an entry's description a summarize
// run writes (`sdd summarize --only`).
type DescriptionFields struct {
	Title, Summary bool
}

// AllDescriptionFields is a summarize run's default: title and summary.
var AllDescriptionFields = DescriptionFields{Title: true, Summary: true}

// OrAll reads the zero value as AllDescriptionFields.
func (f DescriptionFields) OrAll() DescriptionFields {
	if f == (DescriptionFields{}) {
		return AllDescriptionFields
	}
	return f
}

// ParseDescriptionFields reads an --only value: title, summary or both,
// comma-separated.
func ParseDescriptionFields(value string) (DescriptionFields, error) {
	var fields DescriptionFields
	for _, name := range strings.Split(value, ",") {
		switch strings.TrimSpace(name) {
		case "title":
			fields.Title = true
		case "summary":
			fields.Summary = true
		default:
			return DescriptionFields{}, fmt.Errorf("--only takes title, summary or title,summary, got %q", value)
		}
	}
	return fields, nil
}

// Unfilled reports whether `sdd summarize --all` makes a call for the entry:
// it lacks one of the fields and has a file to write.
func (e *Entry) Unfilled(fields DescriptionFields) bool {
	return !e.Embedded && (fields.Title && e.Title == "" || fields.Summary && e.Summary == "")
}

// TitleBackfill counts the model calls `sdd summarize --all` makes, by the
// fields each writes: an entry lacking both gets both, a field it holds is
// kept, and a field outside fields is never written. Embedded entries have no
// file to write and are not counted.
func TitleBackfill(entries []*Entry, fields DescriptionFields) (summaryAndTitle, summaryOnly, titleOnly int) {
	for _, e := range entries {
		if !e.Unfilled(fields) {
			continue
		}
		writesTitle := fields.Title && e.Title == ""
		writesSummary := fields.Summary && e.Summary == ""
		switch {
		case writesTitle && writesSummary:
			summaryAndTitle++
		case writesSummary:
			summaryOnly++
		default:
			titleOnly++
		}
	}
	return summaryAndTitle, summaryOnly, titleOnly
}
