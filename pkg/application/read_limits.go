package application

import (
	"fmt"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/pkg/application/types"
)

// Upper bounds on what one read may ask for, so an external caller cannot
// make a single request load or serialize an unbounded part of the graph.
// A request above a bound fails with ErrorInvalidArgument.
const (
	MaxShowIDs      = 100
	MaxShowDepth    = 10
	MaxShowLinkPage = 200

	DefaultListLimit = 50
	MaxListLimit     = 1000

	// MaxFilterIDs bounds EntryFilter.IDs of Search and ListEntries.
	MaxFilterIDs = 1000

	MaxSearchLimit     = 200
	MaxSearchCitations = 20

	MaxSearchTerms       = 20
	MaxSearchTermBytes   = 500
	MaxSearchPhraseBytes = 2000

	// MaxChanges bounds the IDs a Changes result lists, over all three lists
	// and the ref IDs of added entries.
	MaxChanges = 1000
)

func checkShowLimits(request ShowRequest) error {
	if err := atMost("ids", len(request.IDs), MaxShowIDs); err != nil {
		return err
	}
	if err := atMost("up depth", request.UpDepth, MaxShowDepth); err != nil {
		return err
	}
	if err := atMost("down depth", request.DownDepth, MaxShowDepth); err != nil {
		return err
	}
	for _, page := range []types.LinkPage{request.UpstreamPage, request.DownstreamPage} {
		if page.Offset < 0 || page.Limit < 0 {
			return &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: link page offset and limit cannot be negative"}
		}
		if err := atMost("link page limit", page.Limit, MaxShowLinkPage); err != nil {
			return err
		}
	}
	return nil
}

func checkListLimits(request ListEntriesRequest) error {
	if request.Offset < 0 || request.Limit < 0 {
		return &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: offset and limit cannot be negative"}
	}
	if err := atMost("limit", request.Limit, MaxListLimit); err != nil {
		return err
	}
	if err := atMost("filter ids", len(request.Filter.IDs), MaxFilterIDs); err != nil {
		return err
	}
	return checkTerms(request.Terms)
}

func checkSearchLimits(request SearchRequest) error {
	if request.Limit < 0 || request.MaxCitations < 0 {
		return &ApplicationError{Code: ErrorInvalidArgument, Message: "sdd: limit and max citations cannot be negative"}
	}
	if err := atMost("limit", request.Limit, MaxSearchLimit); err != nil {
		return err
	}
	if err := atMost("max citations", request.MaxCitations, MaxSearchCitations); err != nil {
		return err
	}
	if err := atMost("phrase bytes", len(request.Phrase), MaxSearchPhraseBytes); err != nil {
		return err
	}
	if err := atMost("filter ids", len(request.Filter.IDs), MaxFilterIDs); err != nil {
		return err
	}
	return checkTerms(request.Terms)
}

func checkChangesSize(diff model.GraphDiff) error {
	n := len(diff.Added) + len(diff.StatusChanged) + len(diff.SummaryChanged)
	for _, added := range diff.Added {
		n += len(added.RefIDs)
	}
	if n > MaxChanges {
		return &ApplicationError{Code: ErrorTooManyChanges, Message: fmt.Sprintf("sdd: %d changes exceed the maximum of %d", n, MaxChanges)}
	}
	return nil
}

func checkTerms(terms []string) error {
	if err := atMost("terms", len(terms), MaxSearchTerms); err != nil {
		return err
	}
	for _, term := range terms {
		if err := atMost("term bytes", len(term), MaxSearchTermBytes); err != nil {
			return err
		}
	}
	return nil
}

func atMost(field string, value, max int) error {
	if value > max {
		return &ApplicationError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("sdd: %s %d exceeds the maximum of %d", field, value, max)}
	}
	return nil
}
