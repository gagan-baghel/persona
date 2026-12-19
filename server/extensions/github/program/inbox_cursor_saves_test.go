package program

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

// Keep just the host's secret across program restarts. Every load and save
// still goes over the SDK protocol, including failures before publication.
type checkpoints struct {
	data       []byte
	saves      int
	saveErr    error
	beforeSave func()
}

func newCheckpoints() *checkpoints {
	return &checkpoints{data: []byte(`{"account":{"login":"me","epoch":2}}`)}
}

func (s *checkpoints) start(t *testing.T, f *fakeNotifications) *connector {
	t.Helper()
	c, h := testSession(t, f.api(t))
	s.bind(h)
	if _, err := c.setAuth(t.Context(), wire.ConnectorAuthSource{Source: "device"}); err != nil {
		t.Fatal(err)
	}
	c.acct.Replace(oldToken)
	checkLogin(t, c)
	return c
}

func (s *checkpoints) bind(h *exttest.Host) {
	h.Answer("connector.secrets.load", func(json.RawMessage) (any, error) {
		return wire.ConnectorSecret{Data: base64.StdEncoding.EncodeToString(s.data)}, nil
	})
	h.Answer("connector.secrets.save", func(raw json.RawMessage) (any, error) {
		s.saves++
		if s.beforeSave != nil {
			s.beforeSave()
		}
		if s.saveErr != nil {
			return nil, s.saveErr
		}
		var p wire.ConnectorSecretSaveParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(p.Data)
		if err != nil {
			return nil, err
		}
		s.data = data
		return wire.Empty{}, nil
	})
}

func savedBytes(t *testing.T, c *connector) []byte {
	t.Helper()
	raw, err := json.Marshal(c.saved)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func cursorSaveFixture(t *testing.T) *fakeNotifications {
	t.Helper()
	f := notificationsFixture()
	f.mu.Lock()
	f.prs[api7] = `{"title":"Synthetic issue","state":"open","comments":1}`
	f.comments["/repos/example-org/example-repo/issues/12/comments"] =
		`[{"id":101,"user":{"login":"alex"},"created_at":"` + t1 + `"}]`
	f.comments[api7+"/comments"] = `[{"id":102,"user":{"login":"blair"},"created_at":"` + t1 + `"}]`
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t1) + "," +
		note("2", "author", "Issue", "https://api.github.com"+api7, t1) + "]"
	f.mu.Unlock()
	return f
}

func TestPollBatchesMessageCursorSaves(t *testing.T) {
	ctx := context.Background()
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)
	store.beforeSave = func() {
		if got := c.inbox.Collect(); len(got) != 0 {
			t.Errorf("poll published state before saving the batch: %+v", got)
		}
	}
	if _, moved, err := c.poller().Poll(ctx); err != nil || !moved || store.saves != 1 {
		t.Fatalf("poll: moved=%t, saves=%d, err=%v, want a change and one save", moved, store.saves, err)
	}
	var saved login
	if err := json.Unmarshal(store.data, &saved); err != nil {
		t.Fatal(err)
	}
	got := things(t, c)
	if len(got) != 2 || len(saved.InboxMessages) != 2 {
		t.Fatalf("published %d items and saved %d cursors, want two of each", len(got), len(saved.InboxMessages))
	}
	for thread, thing := range got {
		record := saved.InboxMessages[thread]
		if record.Last != thing.Last || gh.LastEpoch(record.Last) != 2 || !record.Seen.Equal(thing.At) {
			t.Fatalf("saved cursor for %s does not match its item and epoch: %+v", thread, record)
		}
	}
}

func TestPollUnchangedMessageCursorsSkipSave(t *testing.T) {
	ctx := context.Background()
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)
	if _, _, err := c.poller().Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, moved, err := c.poller().Poll(ctx); err != nil || moved || store.saves != 1 {
		t.Fatalf("unchanged poll: moved=%t, saves=%d, err=%v, want one total save", moved, store.saves, err)
	}
	before := things(t, c)[newestMessageThread]
	// A notification can move without a new message. Its item is updated while the cursor stays the same.
	replaceNewestMessageData(t, f, c, func() {
		f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	})
	if got := things(t, c)[newestMessageThread]; !got.At.After(before.At) || got.Last != before.Last || store.saves != 1 {
		t.Fatalf("updated notification: at=%v, cursor=%q, saves=%d, want updated time and the original cursor", got.At, got.Last, store.saves)
	}
}

func TestPollReplayedMessageCursorsSkipSaveAfterRestart(t *testing.T) {
	ctx := context.Background()
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)

	if _, _, err := c.poller().Poll(ctx); err != nil {
		t.Fatal(err)
	}
	before := things(t, c)

	restarted := store.start(t, f)
	if _, moved, err := restarted.poller().Poll(ctx); err != nil || !moved || store.saves != 1 {
		t.Fatalf("first poll after restart: moved=%t, saves=%d, err=%v, want no additional save", moved, store.saves, err)
	}
	got := things(t, restarted)
	if len(got) != 2 {
		t.Fatalf("restart did not reconstruct both items: %+v", got)
	}
	for thread, thing := range got {
		if thing.Last != before[thread].Last || gh.LastEpoch(thing.Last) != 2 {
			t.Fatalf("restart lost the cursor for %s: %q -> %q", thread, before[thread].Last, thing.Last)
		}
	}
}

func TestPollFailedMessageCursorBatchRetries(t *testing.T) {
	ctx := context.Background()
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)
	f.mu.Lock()
	notifications := f.notifications
	f.notifications = "[]"
	f.mu.Unlock()
	if _, _, err := c.poller().Poll(ctx); err != nil {
		t.Fatal(err)
	}
	baseline := bytes.Clone(store.data)
	f.mu.Lock()
	f.notifications = notifications
	f.mu.Unlock()
	store.saveErr = errors.New("synthetic cursor batch failure")
	if _, moved, err := c.poller().Poll(ctx); err != nil || moved || store.saves != 1 {
		t.Fatalf("failed batch: moved=%t, saves=%d, err=%v, want one failed attempt", moved, store.saves, err)
	}
	if len(things(t, c)) != 0 {
		t.Fatal("failed save published inbox state")
	}
	if !bytes.Equal(store.data, baseline) || !bytes.Equal(savedBytes(t, c), baseline) {
		t.Fatal("failed save advanced the persisted baseline")
	}

	// GitHub would answer 304 if the failed round left the conditional request in place.
	f.mu.Lock()
	f.notModified = true
	f.mu.Unlock()
	store.saveErr = nil
	if _, moved, err := c.poller().Poll(ctx); err != nil || !moved || store.saves != 2 {
		t.Fatalf("recovered batch: moved=%t, saves=%d, err=%v, want one retry", moved, store.saves, err)
	}
	if len(things(t, c)) != 2 || bytes.Equal(store.data, baseline) || !bytes.Equal(savedBytes(t, c), store.data) {
		t.Fatal("retried batch did not persist and publish both items")
	}
	if len(f.sinceSeen) != 3 || f.sinceSeen[1] == "" || f.sinceSeen[2] != "" {
		t.Fatalf("expected a conditional request followed by an unconditional retry, got %q", f.sinceSeen)
	}
}

func TestPollDiscardsStagedItemsAfterAccountChange(t *testing.T) {
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)
	ctx, epoch := c.inbox.Bind(t.Context())
	// Stage the old poll, then move the inbox before its checkpoint.
	c.inbox.Reset(epoch+1, true)
	if _, moved, err := c.poller().Poll(ctx); err != nil || moved || len(c.inbox.Collect()) != 0 || store.saves != 0 {
		t.Fatalf("old poll crossed accounts: moved=%t saves=%d err=%v", moved, store.saves, err)
	}
	if err := c.checkpoint(ctx, nil, epoch+1, time.Now()); !errors.Is(err, gh.ErrAccountChanged) || store.saves != 0 {
		t.Fatalf("checkpoint accepted mismatched account: %v", err)
	}
}

func TestPollSavesMessageCursorPruneOnReplay(t *testing.T) {
	ctx := context.Background()
	f := cursorSaveFixture(t)
	store := newCheckpoints()
	c := store.start(t, f)

	if _, _, err := c.poller().Poll(ctx); err != nil {
		t.Fatal(err)
	}
	var saved login
	if err := json.Unmarshal(store.data, &saved); err != nil {
		t.Fatal(err)
	}
	const expired, fresh, oldEpoch = "example-org/example-repo#20", "example-org/example-repo#21", "example-org/example-repo#22"
	now := time.Now()
	last := saved.InboxMessages[newestMessageThread].Last
	saved.InboxMessages[expired] = gh.MessageRecord{Last: last, Seen: now.Add(-gh.ForgetAfter - time.Hour)}
	saved.InboxMessages[fresh] = gh.MessageRecord{Last: last, Seen: now.Add(-gh.ForgetAfter + time.Hour)}
	saved.InboxMessages[oldEpoch] = gh.MessageRecord{Last: gh.MarkLast(gh.UnmarkedLast(last), 1), Seen: now}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}

	store = &checkpoints{data: raw}
	restarted := store.start(t, f)
	if _, _, err := restarted.poller().Poll(ctx); err != nil || store.saves != 1 {
		t.Fatalf("pruning poll: saves=%d, err=%v, want one save", store.saves, err)
	}
	delete(saved.InboxMessages, expired)
	delete(saved.InboxMessages, oldEpoch)
	want, err := json.Marshal(saved)
	if err != nil || !bytes.Equal(store.data, want) {
		t.Fatalf("prune should remove only expired and retired cursors: %s, err=%v", store.data, err)
	}
}

func TestDeletedNewestMessageStaysConsumedAfterRestart(t *testing.T) {
	f := notificationsFixture()
	store := newCheckpoints()
	c := store.start(t, f)
	at := fixtureAt(9 * time.Hour)
	later := fixtureAt(9*time.Hour + time.Minute)
	comment := `{"id":101,"user":{"login":"alex"},"body":"Earlier synthetic comment.","created_at":"` + at + `"}`
	replaceNewestMessageData(t, f, c, func() {
		f.comments["/repos/example-org/example-repo/issues/12/comments"] = `[` + comment +
			`,{"id":102,"user":{"login":"blair"},"body":"Deleted synthetic comment.","created_at":"` + later + `"}]`
		f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	})
	before := things(t, c)[newestMessageThread]
	restarted := store.start(t, f)
	replaceNewestMessageData(t, f, restarted, func() {
		f.comments["/repos/example-org/example-repo/issues/12/comments"] = `[` + comment + `]`
		f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	})
	if after := things(t, restarted)[newestMessageThread]; after.Last != before.Last {
		t.Fatalf("restart replayed a deleted message: %q -> %q", before.Last, after.Last)
	}
}

func TestMessageCursorSaveFailureRetriesBeforePublishing(t *testing.T) {
	f := notificationsFixture()
	store := newCheckpoints()
	store.saveErr = errors.New("synthetic cursor save failure")
	c := store.start(t, f)
	replaceNewestMessageData(t, f, c, func() {
		f.comments["/repos/example-org/example-repo/issues/12/comments"] =
			`[{"id":101,"user":{"login":"alex"},"body":"Synthetic comment.","created_at":"` + fixtureAt(9*time.Hour) + `"}]`
		f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	})
	if got := things(t, c); len(got) != 0 {
		t.Fatalf("unpersisted message was published: %+v", got)
	}
	store.saveErr = nil
	replaceNewestMessageData(t, f, c, func() {})
	if got := things(t, c); got[newestMessageThread].Last == "" {
		t.Fatalf("notification was not retried after storage recovered: %+v", got)
	}
}
