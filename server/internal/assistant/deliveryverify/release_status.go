package deliveryverify

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/repository"
)

// IssueStateReader reads an issue URL's state ("open"/"closed").
type IssueStateReader func(ctx context.Context, url string) (string, error)

// ReleaseStatus reads one delivery link's current state for the closed
// redundant-PR release rule. Issues use the issue-state reader; pull requests
// use the selected code host. A missing reader/host or an empty state fails
// closed to the caller.
func ReleaseStatus(ctx context.Context, raw string, issueState IssueStateReader, hostFor PRHostFunc) (repository.ReviewStatus, error) {
	if _, link, err := repository.ParseTaskLink(raw); err == nil && link.Kind == "issue" {
		state, err := issueState(ctx, raw)
		if err != nil || state == "" {
			return repository.ReviewStatus{}, repository.ErrReviewUnsupported
		}
		return repository.ReviewStatus{State: state}, nil
	}
	host, _ := hostFor(ctx, raw)
	if host == nil {
		return repository.ReviewStatus{}, repository.ErrReviewUnsupported
	}
	return host.ReviewStatus(ctx, raw)
}
