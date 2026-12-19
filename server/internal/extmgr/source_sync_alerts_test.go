package extmgr

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/mailwire"
)

func TestSourceSyncNoticePostgresRestart(t *testing.T) {
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	url, cleanup, err := dbtest.Own(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	ctx := t.Context()
	now := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	mail := &healthTestMail{pagedMail: &pagedMail{}, inboxErr: mailwire.ErrLoginRefused}
	start := func() (*Manager, *db.DB) {
		t.Helper()
		st, err := db.Open(ctx, url, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(st.Close)
		h := newBrokenMailHub(t, mail)
		h.store, h.sourceSyncNow = st, func() time.Time { return now }
		select {
		case <-h.started:
		default:
			close(h.started)
		}
		return h, st
	}
	queue := func(h *Manager) {
		t.Helper()
		if err := h.QueueSourceSyncNotices(ctx, now, func(n connectorwire.SyncNotice) assistantwire.Notification {
			return assistantwire.Notification{ID: n.ID(), Kind: assistantwire.NotifyPush, Level: string(n.Level), Body: "Mail sync"}
		}); err != nil {
			t.Fatal(err)
		}
	}
	items := func(st *db.DB) []db.OutboxItem {
		t.Helper()
		got, err := st.OutboxItems(ctx, 20)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	h, st := start()
	h.readInbox(ctx, roundFull)
	queue(h)
	queued := items(st)
	if len(queued) != 1 || !strings.Contains(string(queued[0].Body), `"level":"P0"`) || strings.Contains(string(queued[0].Body), "example.com") {
		t.Fatalf("first notification = %v", queued)
	}
	restarted, nextStore := start()
	queue(restarted)
	if got := items(nextStore); len(got) != 1 || got[0].ID != queued[0].ID {
		t.Fatalf("restart duplicated the pending push: %v", got)
	}
	mail.inboxErr = nil
	now = now.Add(time.Minute)
	restarted.readInbox(ctx, roundFull)
	health, err := restarted.SourceSyncIncidents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if valid := connectorwire.SyncNotices(health, now, false); len(valid) != 0 {
		t.Fatalf("recovered notice is still current: %v", valid)
	}
	if err := nextStore.OutboxDropSourcePushes(ctx, connectorwire.SyncNoticePrefix, now, nil); err != nil {
		t.Fatal(err)
	}
	mail.inboxErr = mailwire.ErrLoginRefused
	now = now.Add(time.Hour)
	restarted.readInbox(ctx, roundFull)
	queue(restarted)
	if got := items(nextStore); len(got) != 0 {
		t.Fatalf("cooldown did not survive recovery: %v", got)
	}
	now = now.Add(11 * time.Hour)
	queue(restarted)
	if got := items(nextStore); len(got) != 2 {
		t.Fatalf("after cooldown, new incident should queue P1 and P0: %v", got)
	}
}

func TestSourceSyncMailCriticalEntryIsTheInboxPage(t *testing.T) {
	at := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	for _, entry := range []bool{false, true} {
		t.Run(map[bool]string{false: "other-folder", true: "inbox"}[entry], func(t *testing.T) {
			mail := &healthTestMail{pagedMail: &pagedMail{}}
			if entry {
				mail.inboxErr = context.DeadlineExceeded
			} else {
				mail.foldersErr = context.DeadlineExceeded
			}
			h := newBrokenMailHub(t, mail)
			h.store = newMemStore()
			now := at
			h.sourceSyncNow = func() time.Time { return now }
			for _, after := range []time.Duration{0, 6 * time.Minute, 12 * time.Minute} {
				now = at.Add(after)
				h.readInbox(t.Context(), roundFull)
			}
			var state mailSyncState
			if _, err := h.store.Setting(t.Context(), mailSyncHealthKey, &state); err != nil {
				t.Fatal(err)
			}
			var p0 bool
			for _, n := range connectorwire.SyncNotices(h.mailIncidents(state), at.Add(24*time.Hour), true) {
				p0 = p0 || n.Level == connectorwire.SyncNoticeUrgent
			}
			if p0 != entry {
				t.Fatalf("P0 = %v, want %v", p0, entry)
			}
			if err := h.connectors.SetFeed("mail", connector.FeedInbox, false); err != nil {
				t.Fatal(err)
			}
			if got := connectorwire.SyncNotices(h.mailIncidents(state), at.Add(25*time.Hour), true); len(got) != 0 {
				t.Fatalf("disabled feed issued a push: %v", got)
			}
		})
	}
}

func TestSourceSyncMailOverlappingStagesAcrossRestarts(t *testing.T) {
	st := newMemStore()
	mail := &healthTestMail{pagedMail: &pagedMail{}}
	h := newBrokenMailHub(t, mail)
	h.store = st
	at := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	state := func() mailSyncState {
		t.Helper()
		var saved mailSyncState
		if _, err := st.Setting(t.Context(), mailSyncHealthKey, &saved); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	observe := func(stage connectorwire.SyncStage, elapsed time.Duration, code connectorwire.SyncReadCode) {
		t.Helper()
		h.sourceSyncNow = func() time.Time { return at.Add(elapsed) }
		round := h.startMailSync(0)
		round.note(stage, mailwire.MailAccountID("example"), code)
		if got := h.saveMailSync(t.Context(), round); got == nil {
			t.Fatal("health was not persisted")
		}
	}
	observe(connectorwire.SyncInboxAccount, 0, connectorwire.SyncReadFailed)
	initial := state()
	rows := h.mailIncidents(initial)
	notices := connectorwire.SyncNotices(rows, at.Add(time.Hour), true)
	if len(notices) != 1 {
		t.Fatalf("first incident: %v", notices)
	}
	for _, i := range rows {
		initial.Stages[i.Health.Stage][i.Health.Subject] = i.Health
	}
	if err := st.PutSetting(t.Context(), mailSyncHealthKey, initial); err != nil {
		t.Fatal(err)
	}
	h.sourceSyncNow = func() time.Time { return at.Add(75 * time.Minute) }
	slowInbox := h.startMailSync(0)
	slowInbox.note(connectorwire.SyncInboxAccount, mailwire.MailAccountID("example"), "")
	observe(connectorwire.SyncArchiveAccount, 90*time.Minute, connectorwire.SyncReadFailed)
	h.sourceSyncNow = func() time.Time { return at.Add(2 * time.Hour) }
	if got := h.saveMailSync(t.Context(), slowInbox); got == nil {
		t.Fatal("the slow Inbox read did not commit")
	}
	if got := connectorwire.SyncNotices(h.mailIncidents(state()), at.Add(2*time.Hour), false); len(got) != 1 || got[0].ID() != notices[0].ID() {
		t.Fatalf("the Archive failure committed before Inbox recovery must keep the queued P1: %v", got)
	}
	h = newBrokenMailHub(t, mail)
	h.store = st
	observe(connectorwire.SyncInboxAccount, 3*time.Hour, connectorwire.SyncReadFailed)
	observe(connectorwire.SyncArchiveAccount, 4*time.Hour, "")
	observe(connectorwire.SyncArchiveAccount, 5*time.Hour, connectorwire.SyncReadFailed)
	observe(connectorwire.SyncInboxAccount, 6*time.Hour, "")
	if got := connectorwire.SyncNotices(h.mailIncidents(state()), at.Add(13*time.Hour), true); len(got) != 0 {
		t.Fatalf("continuous outage reissued after restart: %v", got)
	}
	observe(connectorwire.SyncArchiveAccount, 14*time.Hour, "")
	observe(connectorwire.SyncInboxAccount, 15*time.Hour, connectorwire.SyncReadFailed)
	if got := connectorwire.SyncNotices(h.mailIncidents(state()), at.Add(16*time.Hour), true); len(got) != 1 {
		t.Fatalf("next outage after full recovery: %v", got)
	}
}
