package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/extensions/github/internal/wire"
)

// RecallOptions carries the host's timeout and error classifications.
type RecallOptions = wire.RecallOptions

// CanRecall: the comments, at any age (whoever wrote a comment can delete it at any time); never a review.
func CanRecall(action string) bool { return action == "github_comment" }

// Recall deletes the comment (DELETE /repos/{owner}/{repo}/issues/comments/{id}) that the row says github_comment made:
// the id is its message ref and the repository the one in its target. Only a 204 is a success: the client follows a
// redirect (a repository that moved answers 301) and sends it on as a GET, which answers 200 and deletes nothing, so a
// repository renamed or transferred since the write cannot be recalled (the outcome is unknown). A 404 says the comment
// is not there, or that the token cannot see it, or cannot delete it: recallGone looks.
func (request Request) Recall(ctx context.Context, action, ref string, target json.RawMessage, opts RecallOptions) error {
	if !CanRecall(action) {
		return fmt.Errorf("%w: GitHub deletes a comment, not a submitted review (%s)", opts.ErrCannotRecall, action)
	}
	repo, number, err := RecallTarget(target, opts.ValidRepo)
	if err != nil {
		return fmt.Errorf("%w: %v", opts.ErrCannotRecall, err)
	}
	// The ref goes into the request's path: only the whole number GitHub gave (wholeID), as it wrote it.
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != ref {
		return fmt.Errorf("%w: the ledger row has no comment id that GitHub could have given", opts.ErrCannotRecall)
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	code, _, err := request(ctx, http.MethodDelete, commentPath(repo, id), nil, nil)
	switch {
	case err == nil && code == http.StatusNoContent:
		return nil
	case err == nil: // a 2xx that is not the 204 the documentation gives, or a 304: it does not say the comment is gone
		return fmt.Errorf("%w: GitHub answered %d, not 204", opts.ErrRecallUnknown, code)
	case code == http.StatusNotFound:
		return request.recallGone(ctx, repo, number, id, err, opts.ProbeTimeout)
	case code >= 500: // the request got to GitHub, which may have deleted the comment before it failed
		return fmt.Errorf("%w: %v", opts.ErrRecallUnknown, err)
	case code == http.StatusUnauthorized: // the token was refused: nothing was deleted
		return fmt.Errorf("%w: %w", opts.ErrRecallUnavailable, err)
	case code != 0: // refused: 403 (the token may not delete it), 422, a redirect that was not followed
		return err
	case opts.BeforeSending(err): // no request went out: no token, no machine, a bad proxy
		return fmt.Errorf("%w: %w", opts.ErrRecallUnavailable, err)
	}
	// No answer at all (a timeout, a connection that broke): the comment may be gone.
	return fmt.Errorf("%w: %v", opts.ErrRecallUnknown, err)
}

func commentPath(repo string, id int64) string {
	return fmt.Sprintf("/repos/%s/issues/comments/%d", repo, id)
}

// recallGone is what a 404 on the delete means. GitHub answers 404 for a comment that is not there, but also for one the
// token can read and may not delete (a public repository) and for a repository the token cannot see, so it looks: the
// comment itself can still be read, so it is there and the delete was refused; it cannot be read and the issue it was on
// can (or was deleted, which takes its comments), so the token sees the repository and the comment is gone, which is
// what was asked for, and a repeat after a lost answer succeeds too; anything else leaves nothing known. Nothing was
// deleted by the 404, so what it cannot tell is a plain error, not an unknown outcome.
func (request Request) recallGone(ctx context.Context, repo string, number int, id int64, notFound error, timeout time.Duration) error {
	unknown := func(why string, err error) error {
		return fmt.Errorf("GitHub says the comment is not there, but %s (%v): %w", why, err, notFound)
	}
	look := func(path string) (int, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		code, _, err := request(ctx, http.MethodGet, path, nil, nil)
		return code, err
	}
	code, err := look(commentPath(repo, id))
	switch {
	case err == nil && code == http.StatusOK:
		return fmt.Errorf("GitHub would not delete the comment and it is still there: %w", notFound)
	case code != http.StatusNotFound:
		return unknown("it could not be looked up to tell", err)
	}
	code, err = look(fmt.Sprintf("/repos/%s/issues/%d", repo, number))
	if (err != nil || code != http.StatusOK) && code != http.StatusGone {
		return unknown(fmt.Sprintf("%s#%d cannot be read to tell whether the comment was deleted", repo, number), err)
	}
	return nil
}

// RecallTarget is the repository and the issue number a row's target {"ref": "owner/name#12"} names.
func RecallTarget(raw json.RawMessage, validRepo func(string) bool) (string, int, error) {
	var t struct {
		Ref string `json:"ref"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&t) == nil && dec.Decode(&struct{}{}) == io.EOF {
		if repo, n, ok := CanonicalThread(t.Ref, validRepo); ok {
			return repo, n, nil
		}
	}
	return "", 0, errors.New("the ledger row does not say which repository and issue the comment is on")
}
