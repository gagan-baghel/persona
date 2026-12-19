package reviewshares

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
)

const (
	reviewDigestQuietWindow = 15 * time.Second
	reviewDigestSafetyTick  = 2 * time.Minute
	reviewDigestBatchLimit  = 32
)

type DigestStore interface {
	PendingReviewCommentDigests(ctx context.Context, createdBefore time.Time, limit int) ([]db.ReviewCommentDigestBatch, error)
	MarkReviewCommentsDigested(ctx context.Context, commentIDs []string, at time.Time) error
}

type Delivery interface {
	BeginDigest(context.Context) (release func(), ok bool)
	EnrichComments([]db.ReviewComment, string) []db.ReviewComment
	Notify(extwire.NotifyRequest) (body string, sent bool, err error)
	Manager(ctx context.Context, machine, session string) string
	Inbox(context.Context, string, assistantwire.InboxRound) error
	QuietMessage(ctx context.Context, target, session string, message assistantwire.QuietMessageRequest)
	Logf(string, ...any)
}

type Digests struct {
	once sync.Once
	wake chan struct{}
	mu   sync.Mutex
}

func (digests *Digests) wakeup() chan struct{} {
	digests.once.Do(func() {
		digests.wake = make(chan struct{}, 1)
	})
	return digests.wake
}

func (digests *Digests) Wake() {
	select {
	case digests.wakeup() <- struct{}{}:
	default:
	}
}

type reviewDigestResponse struct {
	DigestedCount int    `json:"digested_count"`
	TotalComments int    `json:"total_comments"`
	Summary       string `json:"summary"`
	Notified      bool   `json:"notified"`
}

func (owner Owner) FlushDigest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	owner.digests.mu.Lock()
	defer owner.digests.mu.Unlock()
	snap, _, comments, err := owner.store.ReviewSnapshotByID(r.Context(), id)
	if errors.Is(err, db.ErrReviewNotFound) {
		apierr.WriteCode(w, http.StatusNotFound, "not_found", errors.New("review snapshot not found"))
		return
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load review snapshot"))
		return
	}
	now := time.Now().UTC()
	if snap.RevokedAt != nil || (snap.ExpiresAt != nil && !now.Before(*snap.ExpiresAt)) {
		apierr.WriteJSON(w, reviewDigestResponse{
			TotalComments: len(comments),
		})
		return
	}
	batches, err := owner.store.PendingReviewCommentDigests(r.Context(), now, 500)
	if err != nil {
		apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to load pending review comments"))
		return
	}
	for _, batch := range batches {
		if batch.Snapshot.ID != id || len(batch.Comments) == 0 {
			continue
		}
		summary, notified, err := deliverAndMark(r.Context(), owner.store, owner.host, batch, now)
		if err != nil {
			apierr.WriteCode(w, http.StatusInternalServerError, "internal", errors.New("failed to flush review comment digest"))
			return
		}
		apierr.WriteJSON(w, reviewDigestResponse{
			DigestedCount: len(batch.Comments),
			TotalComments: len(comments),
			Summary:       summary,
			Notified:      notified,
		})
		return
	}
	apierr.WriteJSON(w, reviewDigestResponse{
		TotalComments: len(comments),
	})
}

func (digests *Digests) Run(ctx context.Context, store DigestStore, host Delivery) {
	wake := digests.wakeup()
	debounce := time.NewTimer(0)
	if !debounce.Stop() {
		select {
		case <-debounce.C:
		default:
		}
	}
	defer debounce.Stop()
	safety := time.NewTicker(reviewDigestSafetyTick)
	defer safety.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			debounce.Reset(reviewDigestQuietWindow)
		case <-debounce.C:
			if _, err := digests.Flush(ctx, store, host, reviewDigestQuietWindow); err != nil && ctx.Err() == nil {
				host.Logf("review digest flush: %v", err)
			}
		case <-safety.C:
			if _, err := digests.Flush(ctx, store, host, reviewDigestQuietWindow); err != nil && ctx.Err() == nil {
				host.Logf("review digest safety flush: %v", err)
			}
		}
	}
}

func (digests *Digests) Flush(ctx context.Context, store DigestStore, host Delivery, quietWindow time.Duration) (int, error) {
	if store == nil {
		return 0, nil
	}
	digests.mu.Lock()
	defer digests.mu.Unlock()
	release, ok := host.BeginDigest(ctx)
	if !ok {
		return 0, nil
	}
	defer release()
	now := time.Now().UTC()
	batches, err := store.PendingReviewCommentDigests(ctx, now.Add(-quietWindow), reviewDigestBatchLimit)
	if err != nil {
		return 0, err
	}
	digested := 0
	var firstErr error
	for _, batch := range batches {
		if len(batch.Comments) == 0 {
			continue
		}
		if _, _, err := deliverAndMark(ctx, store, host, batch, now); err != nil {
			host.Logf("review digest batch %s failed: %v", batch.Snapshot.ID, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		digested += len(batch.Comments)
	}
	return digested, firstErr
}

func deliverAndMark(ctx context.Context, store DigestStore, host Delivery, batch db.ReviewCommentDigestBatch, now time.Time) (string, bool, error) {
	batch.Comments = host.EnrichComments(batch.Comments, batch.Snapshot.Markdown)
	title, body := formatReviewDigest(batch)
	notifyID := "review-digest-" + batch.Snapshot.ID
	if len(notifyID) > extwire.NotifyIDMost {
		sum := sha256.Sum256([]byte(batch.Snapshot.ID))
		notifyID = "review-digest-" + hex.EncodeToString(sum[:16])
	}
	reviewLink := "/review-center/" + batch.Snapshot.ID
	notifyReq := extwire.NotifyRequest{
		Title:     title,
		Body:      body,
		ID:        extwire.NotifyCollapseID(notifyID),
		Level:     extwire.LevelActive,
		PushLevel: assistantwire.LevelP1,
		Link:      reviewLink,
	}
	summary, sent, err := host.Notify(notifyReq)
	if err != nil {
		return "", false, err
	}
	echoReviewDigest(ctx, host, batch, reviewLink)
	commentIDs := make([]string, len(batch.Comments))
	for i, c := range batch.Comments {
		commentIDs[i] = c.ID
	}
	if err := store.MarkReviewCommentsDigested(ctx, commentIDs, now); err != nil {
		return "", false, err
	}
	return summary, sent, nil
}

func sectionName(comment db.ReviewComment) string {
	if label := strings.TrimSpace(comment.SectionLabel); label != "" {
		return label
	}
	return comment.SectionKey
}

func reviewDigestExcerpts(batch db.ReviewCommentDigestBatch, limit int) string {
	start := 0
	if len(batch.Comments) > limit {
		start = len(batch.Comments) - limit
	}
	lines := make([]string, 0, len(batch.Comments)-start+1)
	for _, c := range batch.Comments[start:] {
		sec := sectionName(c)
		msg := strings.Join(strings.Fields(c.Body), " ")
		msg = truncateRunes(msg, 120)
		author := strings.TrimSpace(c.AuthorName)
		if author == "" {
			author = "Reviewer"
		}
		if q := strings.TrimSpace(strings.Join(strings.Fields(c.QuoteText), " ")); q != "" {
			lines = append(lines, fmt.Sprintf("- %s (%s · quote %q): %s", author, sec, truncateRunes(q, 50), msg))
		} else {
			lines = append(lines, fmt.Sprintf("- %s (%s): %s", author, sec, msg))
		}
	}
	return strings.Join(lines, "\n")
}

func formatReviewDigest(batch db.ReviewCommentDigestBatch) (title, body string) {
	n := len(batch.Comments)
	title = truncateRunes("Review: "+batch.Snapshot.Title, extwire.NotifyTitleMost)

	authors := uniqueOrderedLabels(batch.Comments, func(c db.ReviewComment) string { return c.AuthorName }, 3)
	sections := uniqueOrderedLabels(batch.Comments, sectionName, 3)

	countLabel := fmt.Sprintf("%d new comments", n)
	if n == 1 {
		countLabel = "1 new comment"
	}
	var parts []string
	parts = append(parts, countLabel)
	if authors != "" {
		parts = append(parts, "from "+authors)
	}
	if sections != "" {
		parts = append(parts, "on "+sections)
	}
	summaryLine := strings.Join(parts, " ")
	excerpts := reviewDigestExcerpts(batch, 3)
	if excerpts != "" {
		body = truncateRunes(summaryLine+"\n"+excerpts, extwire.NotifyBodyMost)
	} else {
		body = truncateRunes(summaryLine, extwire.NotifyBodyMost)
	}
	return title, body
}

// echoReviewDigest persists an external review comment summary into the Assistant Inbox
// and (best-effort) as a quiet non-waking bookkeeping note in an originating assistant conversation.
func echoReviewDigest(ctx context.Context, host Delivery, batch db.ReviewCommentDigestBatch, reviewLink string) {
	if len(batch.Comments) == 0 {
		return
	}
	targetMgr := host.Manager(ctx, batch.Snapshot.SourceMachine, batch.Snapshot.SourceSession)
	if targetMgr == "" {
		return
	}
	latest := batch.Comments[len(batch.Comments)-1]
	authors := uniqueOrderedLabels(batch.Comments, func(c db.ReviewComment) string { return c.AuthorName }, 3)
	excerpts := reviewDigestExcerpts(batch, 5)
	previewLine := fmt.Sprintf("%s (%s): %s",
		strings.TrimSpace(latest.AuthorName),
		sectionName(latest),
		truncateRunes(strings.Join(strings.Fields(latest.Body), " "), 120),
	)
	contextLines := []string{
		fmt.Sprintf("Snapshot: %s (%d new comment(s))", batch.Snapshot.Title, len(batch.Comments)),
		fmt.Sprintf("Manage & reply: %s", reviewLink),
	}
	if excerpts != "" {
		contextLines = append(contextLines, "", excerpts)
	}
	echoCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	round := assistantwire.InboxRound{
		Round:  assistantwire.RoundPoll,
		Replay: true,
		Sources: []assistantwire.InboxSource{{
			ID:   "review",
			Name: "External Review",
			Things: []connectorwire.InboxThing{{
				Thread:  "review:" + batch.Snapshot.ID,
				Kind:    "review_comment",
				Label:   "External Review",
				Title:   batch.Snapshot.Title,
				Sender:  authors,
				Preview: previewLine,
				Context: strings.Join(contextLines, "\n"),
				At:      latest.CreatedAt,
				Last:    latest.ID,
				URL:     reviewLink,
				Tier:    connectorwire.TierAction,
				Why:     "External reviewers posted new feedback on your shared snapshot.",
			}},
		}},
	}
	if err := host.Inbox(echoCtx, targetMgr, round); err != nil {
		host.Logf("review digest inbox echo (%s): %v", targetMgr, err)
	}

	if batch.Snapshot.SourceSession != "" {
		noteText := fmt.Sprintf("External review comments on **%s**:\n%s\n\n[Manage snapshot](%s)", batch.Snapshot.Title, excerpts, reviewLink)
		host.QuietMessage(echoCtx, targetMgr, batch.Snapshot.SourceSession, assistantwire.QuietMessageRequest{
			Text:           noteText,
			FromTitle:      "External Review",
			IdempotencyKey: "review-digest-" + batch.Snapshot.ID + "-" + latest.ID,
		})
	}
}

func uniqueOrderedLabels(comments []db.ReviewComment, pick func(db.ReviewComment) string, limit int) string {
	seen := make(map[string]bool, len(comments))
	var kept []string
	extra := 0
	for _, c := range comments {
		v := strings.TrimSpace(pick(c))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		if len(kept) < limit {
			kept = append(kept, v)
		} else {
			extra++
		}
	}
	if len(kept) == 0 {
		return ""
	}
	out := strings.Join(kept, ", ")
	if extra > 0 {
		out += fmt.Sprintf(" (+%d more)", extra)
	}
	return out
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
