package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	"github.com/nwverse/persona/server/internal/subscriptionsui"
)

type healthTestMail struct {
	*pagedMail
	accountsErr, foldersErr, inboxErr error
	bodyErr                           error
	empty                             bool
}

func (*healthTestMail) Handler() http.Handler { return http.NotFoundHandler() }

func (m *healthTestMail) ListAccounts() ([]mailwire.MailAccount, error) {
	if m.accountsErr != nil || m.empty {
		return nil, m.accountsErr
	}
	return m.pagedMail.ListAccounts()
}

func (m *healthTestMail) IntakeMailboxes(context.Context, string) ([]string, error) {
	if m.foldersErr != nil {
		return nil, m.foldersErr
	}
	return []string{"INBOX", "Archive"}, nil
}

func (m *healthTestMail) GetMessage(ctx context.Context, account string, uid uint32, box string) (*mailwire.MailMessage, error) {
	if m.bodyErr != nil {
		return nil, m.bodyErr
	}
	return m.pagedMail.GetMessage(ctx, account, uid, box)
}

func (m *healthTestMail) ListMessages(ctx context.Context, opts mailwire.ListOptions) (*mailwire.ListResult, error) {
	if opts.Mailbox == "INBOX" && m.inboxErr != nil {
		return nil, m.inboxErr
	}
	return m.pagedMail.ListMessages(ctx, opts)
}

func healthReadJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSourceSyncMailEnumeration(t *testing.T) {
	ctx := context.Background()
	m := &healthTestMail{pagedMail: &pagedMail{}, accountsErr: errors.New("private provider detail")}
	h := newBrokenMailHub(t, m)
	round := h.readInbox(ctx, roundFull)
	if got := healthReadJSON(t, round); round.Mail != nil || !strings.Contains(got, `"mail_read_error":"failed"`) {
		t.Errorf("account discovery failure was lost or became an empty account list: %s", got)
	}
	if _, _, _, err := (mailFixture{h: h}).Changes(ctx, "", 20); err == nil || strings.Contains(err.Error(), "private provider detail") {
		t.Errorf("archive discovery error = %v", err)
	}
	m.accountsErr, m.empty = nil, true
	if round := h.readInbox(ctx, roundFull); round.Mail == nil || len(round.Mail.Accounts) != 0 {
		t.Errorf("a successful empty list must be a complete round: %+v", round)
	}
	if _, _, _, err := (mailFixture{h: h}).Changes(ctx, "", 20); err != nil {
		t.Errorf("empty mail archive: %v", err)
	}
}

func TestSourceSyncMailArchivePartial(t *testing.T) {
	ctx := context.Background()
	for _, phase := range []string{"folders", "first_page", "gap_page"} {
		t.Run(phase, func(t *testing.T) {
			m := &healthTestMail{pagedMail: &pagedMail{validity: 1}}
			m.add(1, 220)
			before := `{"acc":100,"acc#v":1}`
			switch phase {
			case "folders":
				m.foldersErr = errors.New("private provider detail")
			case "first_page":
				m.inboxErr = errors.New("private provider detail")
			case "gap_page":
				m.failOld = true
			}
			h := newBrokenMailHub(t, m)
			archive := mailFixture{h: h}
			batches, next, _, err := archive.Changes(ctx, before, 20)
			if err == nil || strings.Contains(err.Error(), "private provider detail") {
				t.Errorf("archive %s error = %v", phase, err)
			}
			if len(batches) == 0 {
				t.Fatal("healthy pages did not advance")
			}
			cur := cursorOf(t, next)
			switch phase {
			case "first_page":
				if cur["acc"] != 100 || len(cur) <= 2 {
					t.Fatalf("failed folder advanced or healthy folder was lost: %s", next)
				}
			case "gap_page":
				if cur["acc"] != 220 || cur["acc#h"] != 181 || cur["acc#f"] != 100 {
					t.Fatalf("unread gap was lost: %s", next)
				}
			}
			params, err := json.Marshal(map[string]string{"id": "mail", "cursor": before})
			if err != nil {
				t.Fatal(err)
			}
			raw, _, err := h.kbSourcesCall(ctx, assistantwire.AppCall{AppID: assistantwire.AppConnectors, Method: assistantwire.ConnectorsChanges, Params: params})
			if err != nil || !strings.Contains(string(raw), `"read_error":"failed"`) || !strings.Contains(string(raw), `"batches":[{`) {
				t.Errorf("wire did not preserve both progress and the read failure: %d bytes, %v", len(raw), err)
			}
			m.inboxErr, m.foldersErr, m.failOld = nil, nil, false
			if batches, _, _, err := archive.Changes(ctx, next, 20); err != nil || (phase == "gap_page" && len(batches) == 0) {
				t.Errorf("recovery did not fill missed data: %d batches, %v", len(batches), err)
			}
		})
	}
}

func TestSourceSyncMailPersists(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		store := newMemStore()
		exerciseSourceSyncMail(t, func() connectorSettingsStore { return store })
	})
	t.Run("postgres", func(t *testing.T) {
		url := os.Getenv(dbtest.Env)
		if url == "" {
			t.Skip(dbtest.Env + " not set")
		}
		open := func() *db.DB {
			d, err := db.Open(t.Context(), url, db.ManagerSet)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			return d
		}
		d := open()
		if _, err := d.TakeSetting(t.Context(), "source_sync_health.v1.mail", new(json.RawMessage)); err != nil {
			t.Fatal(err)
		}
		exerciseSourceSyncMail(t, func() connectorSettingsStore { return open() })
		t.Cleanup(func() {
			if _, err := d.TakeSetting(context.Background(), "source_sync_health.v1.mail", new(json.RawMessage)); err != nil {
				t.Error(err)
			}
		})
	})
}

func exerciseSourceSyncMail(t *testing.T, open func() connectorSettingsStore) {
	ctx := t.Context()
	providerErr := errors.New("private provider detail")
	m := &healthTestMail{pagedMail: &pagedMail{validity: 1}, inboxErr: providerErr}
	m.add(1, 2)
	first := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	now := first
	h := newBrokenMailHub(t, m)
	h.store = open()
	h.sourceSyncNow = func() time.Time { return now }
	projection := func(h *Manager) string {
		return healthReadJSON(t, testMailSource(t, h))
	}
	h.readInbox(ctx, roundFull)
	now = first.Add(3 * time.Minute)
	h.readInbox(ctx, roundFull)
	restarted := newBrokenMailHub(t, m)
	restarted.store = open()
	restarted.sourceSyncNow = h.sourceSyncNow
	if got := projection(restarted); !strings.Contains(got, "\"failures\":2") || strings.Contains(got, "\"sustained\":true") {
		t.Errorf("restart lost the preceding reads or surfaced a transient failure: %s", got)
	}
	now = first.Add(9 * time.Minute)
	short := restarted.readInbox(ctx, roundFull)
	if short.Mail == nil || len(short.Mail.Failed) != 1 || short.Mail.Failed[0].Notice != assistantwire.MailReadPending {
		t.Errorf("three short attempts must stay pending: %+v", short.Mail)
	}
	if got := projection(restarted); !strings.Contains(got, "\"failures\":3") || strings.Contains(got, "\"sustained\":true") {
		t.Errorf("three quick failures must still observe the time threshold: %s", got)
	}
	now = first.Add(10 * time.Minute)
	long := restarted.readInbox(ctx, roundFull)
	if long.Mail == nil || len(long.Mail.Failed) != 1 || long.Mail.Failed[0].Notice != assistantwire.MailReadVisible {
		t.Errorf("a sustained failure must surface in the source hint: %+v", long.Mail)
	}
	if got := projection(restarted); !strings.Contains(got, "\"sustained\":true") || strings.Contains(got, providerErr.Error()) {
		t.Errorf("durable sustained outage was lost or included raw details: %s", got)
	}
	if _, err := restarted.store.(connectorSettingsStore).UpdateSetting(ctx, mailSyncHealthKey, func(raw json.RawMessage) (json.RawMessage, error) {
		if strings.Contains(string(raw), "me@example.com") || strings.Contains(string(raw), providerErr.Error()) {
			t.Errorf("stored a mailbox address or upstream error: %s", raw)
		}
		var state mailSyncState
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, err
		}
		record := state.Stages[connectorwire.SyncInboxAccount]["acc"]
		record.LastP1At = now
		state.Stages[connectorwire.SyncInboxAccount]["acc"] = record
		return json.Marshal(state)
	}); err != nil {
		t.Fatal(err)
	}

	if err := restarted.connectors.SetFeed("mail", connector.FeedInbox, false); err != nil {
		t.Fatal(err)
	}
	if got := projection(restarted); !strings.Contains(got, "\"state\":\"disabled\"") || strings.Contains(got, "\"sustained\":true") {
		t.Errorf("a disabled feed still contributed an outage: %s", got)
	}
	if err := restarted.connectors.SetFeed("mail", connector.FeedInbox, true); err != nil {
		t.Fatal(err)
	}
	m.inboxErr = nil
	now = now.Add(time.Minute)
	restarted.readInbox(ctx, roundFull)
	if got := projection(restarted); !strings.Contains(got, "\"state\":\"healthy\"") || !strings.Contains(got, "\"last_p1_at\":") || strings.Contains(got, "\"failures\":") || strings.Contains(got, "\"sustained\":true") {
		t.Errorf("complete success did not clear the outage: %s", got)
	}
}

func testMailSource(t *testing.T, h *Manager) subscriptionsui.Builtin {
	t.Helper()
	for _, src := range (builtinSources{h}).List(t.Context()) {
		if src.ID == "mail" {
			return src
		}
	}
	t.Fatal("mail source missing")
	return subscriptionsui.Builtin{}
}

func TestSourceSyncMailBodyDegradesWithoutBlocking(t *testing.T) {
	ctx := t.Context()
	m := &healthTestMail{pagedMail: &pagedMail{validity: 1}}
	m.add(1, 2)
	h := newBrokenMailHub(t, m)
	h.store = newMemStore()
	batches, next, _, err := (mailFixture{h: h}).Changes(ctx, "", 20)
	if err != nil || len(batches) != 4 || cursorOf(t, next)["acc"] != 2 || !strings.Contains(batches[0].Messages[0].Text, "snippet") {
		t.Fatalf("a missing body interrupted healthy pages: %d batches, %s, %v", len(batches), next, err)
	}
	if got := healthReadJSON(t, testMailSource(t, h)); !strings.Contains(got, "\"state\":\"degraded\"") || strings.Contains(got, "\"sustained\":true") || strings.Contains(got, "not in this test") {
		t.Errorf("body-only failure was lost, promoted or leaked: %s", got)
	}
}

func TestSourceSyncArchiveWindowAndLogin(t *testing.T) {
	ctx := t.Context()
	m := &healthTestMail{pagedMail: &pagedMail{validity: 1}, inboxErr: errors.New("provider unavailable")}
	h := newBrokenMailHub(t, m)
	h.store = newMemStore()
	now := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	h.sourceSyncNow = func() time.Time { return now }
	archive := mailFixture{h: h}
	server := httptest.NewServer(h.routes())
	defer server.Close()
	check := func(want, exclude string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/connectors?all=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out json.RawMessage
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		raw := string(out)
		if res.StatusCode != http.StatusOK || !strings.Contains(raw, want) || exclude != "" && strings.Contains(raw, exclude) {
			t.Errorf("connector health projection = %d %s, want %s and omit %s", res.StatusCode, raw, want, exclude)
		}
	}
	for _, elapsed := range []time.Duration{0, 5 * time.Minute, 10 * time.Minute} {
		now = time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC).Add(elapsed)
		if _, _, _, err := archive.Changes(ctx, "", 20); err == nil {
			t.Fatal("archive read succeeded while INBOX is blocked")
		}
	}
	check("\"failures\":3", "\"sustained\":true")
	now = now.Add(2 * time.Minute)
	// The third failure is durable. Passage of time exposes it while the next poll is pending.
	check("\"sustained\":true", "provider unavailable")
	m.inboxErr = mailwire.ErrLoginRefused
	now = now.Add(time.Minute)
	round := h.readInbox(ctx, roundFull)
	if len(round.Mail.Failed) != 1 || round.Mail.Failed[0].ReadError != assistantwire.ReadLoginRefused || round.Mail.Failed[0].Notice != "visible" {
		t.Fatalf("confirmed authentication error did not bypass the grace rounds: %+v", round.Mail)
	}
	check("\"state\":\"reconnect\"", "")
	if err := h.connectors.SetEnabled("mail", false); err != nil {
		t.Fatal(err)
	}
	check("\"state\":\"disabled\"", "\"sustained\":true")
}

func TestSourceSyncBodyRejectsCredentialsImmediately(t *testing.T) {
	ctx := t.Context()
	m := &healthTestMail{pagedMail: &pagedMail{validity: 1}, bodyErr: mailwire.ErrLoginRefused}
	m.add(1, 2)
	h := newBrokenMailHub(t, m)
	h.store = newMemStore()
	c := mailFixture{h: h}
	batches, next, _, err := c.Changes(ctx, "", 20)
	if len(batches) != 4 || cursorOf(t, next)["acc"] != 2 || err == nil {
		t.Errorf("confirmed rejection must report a problem and preserve obtained summaries: %d batches, %s, %v", len(batches), next, err)
	}
	if got := healthReadJSON(t, testMailSource(t, h)); !strings.Contains(got, "\"state\":\"reconnect\"") || !strings.Contains(got, "\"sustained\":true") {
		t.Errorf("confirmed rejection was treated as a single-message diagnostic: %s", got)
	}
	m.bodyErr = nil
	if batches, _, _, err := c.Changes(ctx, next, 20); len(batches) != 0 || err != nil {
		t.Fatalf("recovered source repeated archived pages or failed: %d, %v", len(batches), err)
	}
	if got := healthReadJSON(t, testMailSource(t, h)); strings.Contains(got, "\"state\":\"reconnect\"") {
		t.Errorf("a complete read did not clear the credential failure: %s", got)
	}

	m.bodyErr = mailwire.ErrLoginRefused
	if _, err := h.inboxMailBody(ctx, assistantwire.InboxMailRef{AccountID: "acc", UID: 1}); !errors.Is(err, mailwire.ErrLoginRefused) {
		t.Fatalf("Inbox body changed the caller's error: %v", err)
	}
	if got := healthReadJSON(t, testMailSource(t, h)); !strings.Contains(got, "\"stage\":\"inbox_account\",\"state\":\"reconnect\"") {
		t.Errorf("Inbox body lost its confirmed credential failure: %s", got)
	}
	m.bodyErr = nil
	h.readInbox(ctx, roundFull)
	if got := healthReadJSON(t, testMailSource(t, h)); strings.Contains(got, "\"state\":\"reconnect\"") {
		t.Errorf("complete Inbox read did not clear the credential failure: %s", got)
	}
}
