package reviewshares

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
)

type digestDelivery struct {
	steps      []string
	failNotify error
}

func (delivery *digestDelivery) BeginDigest(context.Context) (func(), bool) {
	delivery.steps = append(delivery.steps, "begin")
	return func() { delivery.steps = append(delivery.steps, "release") }, true
}

func (*digestDelivery) EnrichComments(comments []db.ReviewComment, _ string) []db.ReviewComment {
	return comments
}

func (delivery *digestDelivery) Notify(request extwire.NotifyRequest) (string, bool, error) {
	delivery.steps = append(delivery.steps, "notify:"+request.Link)
	if request.Link == "/review-center/first" {
		return "", false, delivery.failNotify
	}
	return request.Body, true, nil
}

func (*digestDelivery) Manager(context.Context, string, string) string { return "manager" }

func (delivery *digestDelivery) Inbox(_ context.Context, _ string, round assistantwire.InboxRound) error {
	delivery.steps = append(delivery.steps, "inbox:"+round.Sources[0].Things[0].Last)
	return errors.New("inbox unavailable")
}

func (delivery *digestDelivery) QuietMessage(_ context.Context, _, session string, message assistantwire.QuietMessageRequest) {
	delivery.steps = append(delivery.steps, session+":"+message.IdempotencyKey)
}

func (*digestDelivery) Logf(string, ...any) {}

type digestQueue struct {
	Store
	read func(time.Time, int) ([]db.ReviewCommentDigestBatch, error)
	mark func([]string) error
}

func (queue digestQueue) PendingReviewCommentDigests(_ context.Context, before time.Time, limit int) ([]db.ReviewCommentDigestBatch, error) {
	return queue.read(before, limit)
}

func (queue digestQueue) MarkReviewCommentsDigested(_ context.Context, ids []string, _ time.Time) error {
	return queue.mark(ids)
}

func TestDigestQuietWindowAndSafetyTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var digests Digests
		digests.Wake()
		digests.Wake()
		if len(digests.wakeup()) != 1 {
			t.Fatal("expected one coalesced wakeup")
		}
		cutoffs := make(chan time.Time, 2)
		queue := digestQueue{read: func(before time.Time, limit int) ([]db.ReviewCommentDigestBatch, error) {
			if limit != 32 {
				t.Errorf("batch limit = %d", limit)
			}
			cutoffs <- before
			return nil, nil
		}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go digests.Run(ctx, queue, new(digestDelivery))
		synctest.Wait()
		<-time.After(10 * time.Second)
		digests.Wake()
		synctest.Wait()
		for _, elapsed := range []time.Duration{25 * time.Second, 2 * time.Minute} {
			select {
			case before := <-cutoffs:
				if time.Since(start) != elapsed || !before.Equal(start.Add(elapsed-15*time.Second)) {
					t.Fatalf("flush at %v with cutoff %v; want %v with a 15s quiet window", time.Since(start), before.Sub(start), elapsed)
				}
			case <-time.After(3 * time.Minute):
				t.Fatal("no digest flush")
			}
		}
	})
}

func TestDigestPartialFailureKeepsDeliveryOrderAndFirstError(t *testing.T) {
	delivery := &digestDelivery{failNotify: errors.New("push unavailable")}
	queue := digestQueue{
		read: func(time.Time, int) ([]db.ReviewCommentDigestBatch, error) {
			batches := []db.ReviewCommentDigestBatch{{}}
			for _, id := range []string{"first", "second", "third"} {
				batches = append(batches, db.ReviewCommentDigestBatch{
					Snapshot: db.ReviewSnapshot{ID: id, SourceSession: "session"},
					Comments: []db.ReviewComment{{ID: id + "-a"}, {ID: id + "-b"}},
				})
			}
			return batches, nil
		},
		mark: func(ids []string) error {
			delivery.steps = append(delivery.steps, "mark:"+strings.Join(ids, ","))
			if ids[0] == "second-a" {
				return errors.New("write failed")
			}
			return nil
		},
	}
	count, err := new(Digests).Flush(t.Context(), queue, delivery, 0)
	want := []string{
		"begin", "notify:/review-center/first",
		"notify:/review-center/second", "inbox:second-b", "session:review-digest-second-second-b", "mark:second-a,second-b",
		"notify:/review-center/third", "inbox:third-b", "session:review-digest-third-third-b", "mark:third-a,third-b", "release",
	}
	if count != 2 || !errors.Is(err, delivery.failNotify) || !slices.Equal(delivery.steps, want) {
		t.Fatalf("digested %d, error %v, steps %v", count, err, delivery.steps)
	}
}

type snapshotFailure struct {
	Store
	snapshot db.ReviewSnapshot
}

func (store snapshotFailure) ReviewSnapshotByID(context.Context, string) (*db.ReviewSnapshot, []db.ReviewSnapshotAsset, []db.ReviewComment, error) {
	return &store.snapshot, nil, []db.ReviewComment{{Body: "private content"}}, nil
}

func (snapshotFailure) ListReviewInvites(context.Context, string) ([]db.ReviewSnapshotInvite, error) {
	return nil, context.DeadlineExceeded
}

func TestOwnerDetailNeverReturnsPartialDataAndInactiveDigestsStayClosed(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	for _, snapshot := range []db.ReviewSnapshot{{RevokedAt: &past}, {ExpiresAt: &past}} {
		owner := NewOwner(snapshotFailure{snapshot: snapshot}, nil, new(Digests), "owner")
		request := httptest.NewRequest(http.MethodGet, "/api/v1/review-shares/snapshot", nil)
		request.SetPathValue("id", "snapshot")
		detail := httptest.NewRecorder()
		owner.Get(detail, request)
		if detail.Code != 500 || !strings.Contains(detail.Body.String(), "failed to load review invites") || strings.Contains(detail.Body.String(), "private content") {
			t.Fatalf("partial detail: %d %s", detail.Code, detail.Body)
		}
		flush := httptest.NewRecorder()
		post := httptest.NewRequest(http.MethodPost, "/api/v1/review-shares/snapshot/digest", nil)
		post.SetPathValue("id", "snapshot")
		owner.FlushDigest(flush, post)
		if flush.Code != 200 || strings.TrimSpace(flush.Body.String()) != `{"digested_count":0,"total_comments":1,"summary":"","notified":false}` {
			t.Fatalf("inactive digest: %d %s", flush.Code, flush.Body)
		}
	}
}
