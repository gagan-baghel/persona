package grouptest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
)

// The manager adapter owns the private Service fields. The test kit controls the interleaving and checks
// committed state through a separate database session and the production HTTP handler.
type StartChannelManager func(t *testing.T, gate *AdmissionGate, aliases bool) ChannelManager
type ChannelManager struct {
	Handler         http.Handler
	Configure       func([]assistantwire.ConversationGroup)
	Admit           func(id, thread string, tags ...string) PendingTurn
	Release         chan struct{}
	Entered         <-chan struct{}
	Starts          *atomic.Int32
	Cached          func() (convtags.Records, bool)
	ProfileLocked   func() bool
	RetryCause      func(error) error
	Changed         error
	CheckCheckpoint func(before, after, payload string)
	Deletion        func(machine, id string) any
	SeedThread      func()
	CheckRuns       func(fold bool, check func(*channel.Run))
}
type PendingTurn struct {
	Sequence int64
	Settle   func() error
	Dispatch func()
}
type storedPreferences struct {
	Threads      map[string]*assistantwire.ChannelThreadBinding `json:"threads"`
	ThreadTopics *assistantwire.ChannelTopics                   `json:"thread_topics"`
}
type storedChannelState struct {
	Runs          []*channel.Run       `json:"runs"`
	Seen          map[string][]string  `json:"seen"`
	ChannelAnchor channelroute.Anchors `json:"channel_anchor"`
}

func managerDatabase(t *testing.T, dsn string) *db.DB {
	t.Helper()
	store, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}
func waitChannelTestSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("the channel worker did not reach its checkpoint")
	}
}

// The barriers delay only calls to/from the real repository. Neither writes nor revision checks are mocked.
type AdmissionGate struct {
	*repositorystore.Store
	beforeSet, afterSet, beforeRename func()
	loseReply                         bool
	loseRead                          atomic.Int64 // one reconciliation read, for this committed sequence only
}

func (g *AdmissionGate) ChannelAdmission(ctx context.Context, seq int64) (db.ChannelAdmission, error) {
	if g.loseRead.CompareAndSwap(seq, 0) {
		return db.ChannelAdmission{}, io.ErrUnexpectedEOF
	}
	return g.Store.ChannelAdmission(ctx, seq)
}

func (g *AdmissionGate) UpdateChannelAdmission(ctx context.Context, r db.ChannelAdmission, values map[string]any, expected map[string]int64) (bool, error) {
	if r.State != assistantwire.ChannelDelivered {
		return g.Store.UpdateChannelAdmission(ctx, r, values, expected)
	}
	if g.beforeSet != nil {
		g.beforeSet()
	}
	saved, err := g.Store.UpdateChannelAdmission(ctx, r, values, expected)
	if saved && err == nil && g.afterSet != nil {
		g.afterSet()
		if g.loseReply {
			return false, io.ErrUnexpectedEOF
		}
	}
	return saved, err
}

func (g *AdmissionGate) CompareSettingsWithPendingAdmissions(ctx context.Context, expected map[string]int64, values map[string]any, edit func([]byte, []byte) ([]byte, []byte, error)) (map[string]int64, bool, error) {
	if g.beforeRename != nil {
		g.beforeRename()
	}
	return g.Store.CompareSettingsWithPendingAdmissions(ctx, expected, values, edit)
}

func defaultsBarrier(t *testing.T) (stop, wait, release func()) {
	t.Helper()
	at, goOn := make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(goOn) })
	t.Cleanup(release)
	return sync.OnceFunc(func() { close(at); <-goOn }), func() { t.Helper(); waitChannelTestSignal(t, at) }, release
}

// One SQL statement on an independent connection observes a single committed snapshot of all five rows.
type defaultRows struct {
	profile, book, receipt, prefsRevision, stateRevision             int64
	profileJSON, bookJSON, prefsJSON, stateJSON, payload, checkpoint string
	state                                                            assistantwire.ChannelAdmissionState
	topic                                                            assistantwire.ChannelTopicID
}

func observedDefaults(t *testing.T, c *pgx.Conn, seq int64) (r defaultRows) {
	t.Helper()
	err := c.QueryRow(t.Context(), `SELECT p.revision,p.value::text,b.revision,b.value::text,a.revision,a.state,a.topic_id,
		COALESCE(convert_from(a.payload,'UTF8'),''),COALESCE(convert_from(a.checkpoint,'UTF8'),''),c.revision,c.value::text,s.revision,s.value::text
		FROM plugin_channel_admissions a, settings p, settings b, settings c, settings s
		WHERE a.seq=$1 AND p.key=$2 AND b.key=$3 AND c.key=$4 AND s.key=$5`, seq, settings.ProfileKey, convtags.BookKey, "channels", "channels.state").
		Scan(&r.profile, &r.profileJSON, &r.book, &r.bookJSON, &r.receipt, &r.state, &r.topic, &r.payload, &r.checkpoint, &r.prefsRevision, &r.prefsJSON, &r.stateRevision, &r.stateJSON)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// An admission reserves a topic ID before dispatch. The canonical binding and the legacy
// projection must agree about the conversation, not just the existence of that reservation.
func (r defaultRows) checkThread(t *testing.T, key, machine, session string) {
	t.Helper()
	var prefs map[string]*storedPreferences
	if err := json.Unmarshal([]byte(r.prefsJSON), &prefs); err != nil {
		t.Fatal(err)
	}
	p := prefs["examplechat"]
	if p == nil || p.ThreadTopics == nil || r.topic == "" || p.ThreadTopics.Aliases[key] != r.topic {
		t.Fatalf("thread %q does not resolve to the receipt's reserved topic %q", key, r.topic)
	}
	topic, ok := p.ThreadTopics.Entities[r.topic]
	if !ok || string(topic.Binding.MachineID) != machine || string(topic.Binding.SessionID) != session {
		t.Errorf("thread %q canonical binding = %+v (entity present: %t), want %q/%q", key, topic.Binding, ok, machine, session)
	}
	legacy := p.Threads[key]
	if session == "" && legacy != nil || session != "" && (legacy == nil || string(legacy.MachineID) != machine || string(legacy.SessionID) != session) {
		t.Errorf("thread %q legacy binding = %+v, want %q/%q", key, legacy, machine, session)
	}
}

func (r defaultRows) channelState(t *testing.T) (state storedChannelState) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.stateJSON), &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func (r defaultRows) check(t *testing.T, group string, assigned bool) {
	t.Helper()
	var p struct {
		ConversationGroups     []assistantwire.ConversationGroup `json:"conversation_groups"`
		ConversationTagFilters []string                          `json:"conversation_tag_filters"`
		Main                   string                            `json:"main"`
	}
	var b convtags.Records
	state := r.channelState(t)
	for _, part := range []struct {
		raw string
		dst any
	}{{r.profileJSON, &p}, {r.bookJSON, &b}} {
		if err := json.Unmarshal([]byte(part.raw), part.dst); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.ConversationGroups) != 2 || p.ConversationGroups[0].Tag != group || p.ConversationGroups[1].Tag != "other" || !slices.Equal(p.ConversationTagFilters, []string{group}) || p.Main != "m1" {
		t.Fatalf("wrong durable group/filter/main: %v %v %s", p.ConversationGroups, p.ConversationTagFilters, p.Main)
	}
	if b["prior"] == nil || !slices.Equal(b["prior"].Tags, []string{"untouched", group}) {
		t.Fatal("preexisting member was lost or not renamed")
	}
	if !assigned {
		r.checkThread(t, "topic", "", "")
		if b["s1"] != nil || r.state != assistantwire.ChannelAccepted || r.payload == "" || r.checkpoint == "" || len(state.Runs) != 0 {
			t.Fatal("accepted receipt has a partial assignment")
		}
		return
	}
	if b["s1"] == nil || b["s1"].MachineID != "server" || !slices.Equal(b["s1"].Tags, []string{group, "ordinary"}) {
		t.Fatalf("wrong durable new member: %+v", b["s1"])
	}
	r.checkThread(t, "topic", "server", "s1")
	if r.state != assistantwire.ChannelDelivered || r.payload != "" || r.checkpoint != "" || len(state.Runs) != 1 || state.Runs[0].SessionID != "s1" {
		t.Fatal("delivered receipt, cleared payload, channel run and thread binding did not commit together")
	}
}

// Exercise the manager's registered route on a loopback socket, including its wire answer on a lost CAS or failed save.
func postDefaultRename(t *testing.T, srv *httptest.Server, body []byte, status int, code string) error {
	t.Helper()
	const path = "/api/v1/assistant/conversation-groups/rename"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistantwire.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	res, err := srv.Client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var answer struct {
		assistantwire.ConversationGroupAnswer
		Code string `json:"code"`
	}
	if err := json.NewDecoder(res.Body).Decode(&answer); err != nil {
		return fmt.Errorf("POST %s: HTTP %d: %w", path, res.StatusCode, err)
	}
	t.Logf("POST %s: HTTP %d ok=%t changed=%t code=%q", path, res.StatusCode, answer.OK, answer.Changed, answer.Code)
	changed := status == http.StatusOK
	if res.StatusCode != status || answer.Code != code || answer.OK != changed || answer.Changed != changed {
		return fmt.Errorf("rename returned HTTP %d %+v, want HTTP %d changed=%t code=%q", res.StatusCode, answer, status, changed, code)
	}
	return nil
}

func defaultsPostgres(t *testing.T) (*AdmissionGate, *db.DB, *pgx.Conn) {
	t.Helper()
	dsn := pooltest.Migrated(t, db.ManagerSet, true)
	c, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	worker := &AdmissionGate{Store: repositorystore.New(managerDatabase(t, dsn))}
	if err := worker.PutSetting(t.Context(), convtags.BookKey, map[string]any{"prior": map[string]any{"machine_id": "server", "tags": []string{"untouched", "old"}}}); err != nil {
		t.Fatal(err)
	}
	return worker, managerDatabase(t, dsn), c
}

func CheckDefaultsRename(t *testing.T, startManager StartChannelManager) {
	for _, order := range []string{"rename-first", "settle-first", "rollback", "lost-commit-reply"} {
		t.Run(order, func(t *testing.T) {
			worker, otherDB, c := defaultsPostgres(t)
			writer := &AdmissionGate{Store: repositorystore.New(otherDB)}
			s := startManager(t, worker, false)
			other := startManager(t, writer, false)
			groups := []assistantwire.ConversationGroup{{Tag: "old", Color: "blue"}, {Tag: "other", Color: "green"}}
			s.Configure(groups)
			turn := s.Admit("group-default", "topic", "old", "ordinary", "other")
			settle := turn.Settle
			srv := httptest.NewServer(other.Handler)
			t.Cleanup(srv.Close)
			body, err := json.Marshal(assistantwire.ConversationGroupRename{From: "old", To: "new", ExpectedConversationGroups: groups})
			if err != nil {
				t.Fatal(err)
			}
			rename := func() error { return postDefaultRename(t, srv, body, http.StatusOK, "") }
			snapshot := func() defaultRows { return observedDefaults(t, c, turn.Sequence) }
			start := func(fn func() error) <-chan error {
				done := make(chan error, 1)
				go func() { done <- fn() }()
				return done
			}
			join := func(done <-chan error) error {
				t.Helper()
				select {
				case err := <-done:
					return err
				case <-time.After(12 * time.Second):
					t.Fatal("transaction did not finish")
				}
				return nil
			}
			stop, wait, release := defaultsBarrier(t)
			releaseNode := sync.OnceFunc(func() { close(s.Release) })
			t.Cleanup(releaseNode)
			var before defaultRows
			switch order {
			case "rename-first", "rollback":
				worker.beforeSet = stop
				releaseNode()
				done := start(settle)
				wait()
				before = snapshot()
				before.check(t, "old", false)
				if !s.ProfileLocked() {
					t.Fatal("default writer reached the receipt before taking the profile lock")
				}
				if order == "rollback" {
					// NOT VALID leaves existing tags readable but rejects either transaction's book write.
					if _, err := c.Exec(t.Context(), `ALTER TABLE settings ADD CONSTRAINT hold_membership CHECK (key <> 'assistant.conversation_tags') NOT VALID`); err != nil {
						t.Fatal(err)
					}
					if err := postDefaultRename(t, srv, body, http.StatusInternalServerError, "internal"); err != nil {
						t.Fatal(err)
					}
					if snapshot() != before {
						t.Fatal("failed rename changed a durable row")
					}
					release()

					var constraint *pgconn.PgError
					if err := join(done); !errors.As(s.RetryCause(err), &constraint) || constraint.Code != "23514" || constraint.ConstraintName != "hold_membership" {
						t.Fatalf("expected the settlement's tag write to fail its check constraint, got %v", err)
					}
					if snapshot() != before {
						t.Fatal("failed settlement changed a durable row")
					}
					if _, err := c.Exec(t.Context(), `ALTER TABLE settings DROP CONSTRAINT hold_membership`); err != nil {
						t.Fatal(err)
					}
				}
				if err := rename(); err != nil {
					t.Fatal(err)
				}
				mid := snapshot()
				mid.check(t, "new", false)
				s.CheckCheckpoint(before.checkpoint, mid.checkpoint, mid.payload)
				if mid.receipt != before.receipt+1 || mid.book != before.book+1 || mid.profile != before.profile+1 {
					t.Fatal("rename did not fence the pending receipt, membership and profile together")
				}
				if order == "rename-first" {
					release()
					if err := join(done); !errors.Is(err, s.Changed) {
						t.Fatalf("stale receipt accepted: %v", err)
					}
					if snapshot() != mid {
						t.Fatal("stale delivery partially committed")
					}
				}
				if err := settle(); err != nil {
					t.Fatal(err)
				}
			case "settle-first":
				writer.beforeRename = stop
				delivery := start(settle)
				waitChannelTestSignal(t, s.Entered)
				before = snapshot()
				before.check(t, "old", false)
				renameDone := start(func() error { return postDefaultRename(t, srv, body, http.StatusConflict, "conflict") })
				wait()
				releaseNode()
				if err := join(delivery); err != nil {
					t.Fatal(err)
				}
				mid := snapshot()
				mid.check(t, "old", true)
				release()
				if err := join(renameDone); err != nil {
					t.Fatal(err)
				}
				if snapshot() != mid {
					t.Fatal("stale rename changed a committed row")
				}
				if err := rename(); err != nil {
					t.Fatal(err)
				}
			case "lost-commit-reply":
				worker.afterSet, worker.loseReply = stop, true
				delivery := start(settle)
				waitChannelTestSignal(t, s.Entered)
				before = snapshot()
				before.check(t, "old", false)
				releaseNode()
				wait()
				snapshot().check(t, "old", true)
				if err := rename(); err != nil {
					t.Fatal(err)
				}
				snapshot().check(t, "new", true)
				release()
				if err := join(delivery); err != nil {
					t.Fatal(err)
				}
				if cached, ok := s.Cached(); ok && (cached["s1"] == nil || !slices.Equal(cached["s1"].Tags, []string{"new", "ordinary"})) {
					t.Fatal("lost COMMIT response installed the pre-rename tag cache")
				}
			}
			final := snapshot()
			final.check(t, "new", true)
			wantReceipt := before.receipt + 1
			if order == "rename-first" || order == "rollback" {
				wantReceipt++
			}
			if final.profile != before.profile+1 || final.book != before.book+2 || final.receipt != wantReceipt || s.Starts.Load() != 1 {
				t.Fatalf("wrong revisions or repeated node start: before %d/%d/%d after %d/%d/%d starts %d", before.profile, before.book, before.receipt, final.profile, final.book, final.receipt, s.Starts.Load())
			}
			if err := settle(); err != nil || !reflect.DeepEqual(final, snapshot()) {
				t.Fatal("terminal receipt replay was not a durable no-op")
			}
		})
	}
}

func CheckLostSettlement(t *testing.T, startManager StartChannelManager) {
	for _, kind := range []string{"first-turn", "folded-live-run"} {
		t.Run(kind, func(t *testing.T) {
			worker, _, c := defaultsPostgres(t)
			s := startManager(t, worker, false)
			close(s.Release)
			fold := kind == "folded-live-run"
			if fold {
				s.SeedThread()
			}
			turn := s.Admit("lost", "topic", "ordinary")
			var dropped bool
			worker.afterSet = func() { dropped = true; worker.loseRead.Store(turn.Sequence) }
			worker.loseReply = true
			err := turn.Settle()
			if !dropped || worker.loseRead.Load() != 0 {
				t.Fatalf("did not lose both the committed write response and its immediate receipt read: %v", err)
			}
			snapshot := func() defaultRows { return observedDefaults(t, c, turn.Sequence) }
			checkOwner := func(r *channel.Run) {
				t.Helper()
				if r == nil || r.ID != "examplechat_lost" || r.MachineID != "server" || r.SessionID != "s1" || r.ReplyTo != "lost" {
					t.Fatalf("wrong owner of the committed reply: %+v", r)
				}
				if fold && (len(r.Folded) != 1 || r.Folded[0].ReplyTo != "older" || !slices.Equal(r.MsgIDs, []string{"examplechat-older", "examplechat-lost"})) {
					t.Fatalf("committed fold lost its earlier reply or message identity: %+v", r)
				}
			}
			checkDurable := func(row defaultRows) {
				t.Helper()
				row.checkThread(t, "topic", "server", "s1")
				state := row.channelState(t)
				anchor, found := state.ChannelAnchor.Lookup("server", "s1")
				if !found || anchor.Contribution != "examplechat" || anchor.ReplyTo != "lost" || anchor.Sequence != turn.Sequence {
					t.Fatalf("wrong durable reply anchor: found=%t anchor=%+v", found, anchor)
				}
				runs := state.Runs
				if row.state != assistantwire.ChannelDelivered || row.payload != "" || row.checkpoint != "" || len(runs) != 1 {
					t.Fatalf("delivered receipt has state %q, payload=%t checkpoint=%t and %d durable reply owners, want one", row.state, row.payload != "", row.checkpoint != "", len(runs))
				}
				checkOwner(runs[0])
			}
			committed := snapshot()
			checkDurable(committed)

			// This admission writes both whole settings rows before the original worker gets another turn.
			other := s.Admit("fresh", "independent")
			after := snapshot()
			observedDefaults(t, c, other.Sequence).checkThread(t, "independent", "", "")
			if after.receipt != committed.receipt || after.prefsRevision <= committed.prefsRevision || after.stateRevision <= committed.stateRevision || !slices.Contains(after.channelState(t).Seen["examplechat"], "fresh") {
				t.Fatal("the independent admission did not advance both settings rows alongside its seen ID")
			}
			checkDurable(after)
			replay := snapshot()
			if err := turn.Settle(); err != nil {
				t.Fatalf("terminal receipt replay: %v", err)
			}
			if replay != snapshot() {
				t.Fatal("terminal replay changed a durable receipt, setting, or revision")
			}
			s.CheckRuns(fold, checkOwner)
			checkDurable(snapshot())
		})
	}
}

func CheckDeletionWins(t *testing.T, startManager StartChannelManager) {
	for _, tc := range []struct {
		name, machine    string
		during, existing bool
	}{
		{"before-settlement-alias", "old-server", false, false},
		{"during-settlement-absent-alias", "old-server", true, false},
		{"during-settlement-existing-ledger", "server", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker, deleter, c := defaultsPostgres(t)
			ctx := t.Context()
			s := startManager(t, worker, true)
			close(s.Release)
			turn := s.Admit("deleted", "topic", "ordinary")
			turn.Dispatch()
			snapshot := func() defaultRows { return observedDefaults(t, c, turn.Sequence) }
			before := snapshot()
			before.checkThread(t, "topic", "", "")
			if before.state != assistantwire.ChannelAccepted || before.payload == "" || before.checkpoint == "" || len(before.channelState(t).Runs) != 0 {
				t.Fatal("expected a checkpointed first turn with no assigned run")
			}
			putDeletion := func(machine, id string) {
				t.Helper()
				raw, err := json.Marshal(s.Deletion(machine, id))
				if err != nil {
					t.Fatal(err)
				}
				if err := deleter.PutConversationDeletion(ctx, machine, id, raw); err != nil {
					t.Fatal(err)
				}
			}
			if tc.existing {
				putDeletion("server", "another-session")
			} else if _, err := c.Exec(ctx, `DELETE FROM settings WHERE key=$1 AND value='{}'::jsonb`, db.ConversationDeletionsKey); err != nil {
				t.Fatal(err)
			}
			rev, found, err := deleter.SettingWithRevision(ctx, db.ConversationDeletionsKey, new(json.RawMessage))
			if err != nil || found != tc.existing || (rev > 0) != tc.existing {
				t.Fatalf("wrong initial deletion ledger: revision=%d found=%t err=%v", rev, found, err)
			}
			deleteTarget := func() { putDeletion(tc.machine, "s1") }
			if tc.during {
				// A separate transaction commits only the deletion. The profile and tag book have not changed,
				// so comparing just those inputs cannot protect this settlement, even when both are present.
				worker.beforeSet = sync.OnceFunc(deleteTarget)
			} else {
				deleteTarget()
			}
			err = turn.Settle()
			if errors.Is(err, s.Changed) {
				if mid := snapshot(); mid != before {
					t.Fatal("refused stale settlement changed its receipt, tags, binding or runs")
				}
				err = turn.Settle()
			}
			final := snapshot()
			final.checkThread(t, "topic", "", "")
			if err != nil || final.state != assistantwire.ChannelFailed || final.payload != "" || final.checkpoint != "" || len(final.channelState(t).Runs) != 0 || final.bookJSON != before.bookJSON {
				t.Fatalf("deleted conversation must fail terminally without restoring defaults or a run: state=%q runs=%d tags=%s err=%v", final.state, len(final.channelState(t).Runs), final.bookJSON, err)
			}
			if _, found, err := deleter.ConversationDeletion(ctx, tc.machine, "s1"); err != nil || !found {
				t.Fatalf("target tombstone did not commit: found=%t err=%v", found, err)
			}
			if tc.machine != "server" {
				if _, found, err := deleter.ConversationDeletion(ctx, "server", "s1"); err != nil || found {
					t.Fatalf("expected an alias-only tombstone: canonical found=%t err=%v", found, err)
				}
			}
			if err := turn.Settle(); err != nil || snapshot() != final || s.Starts.Load() != 1 {
				t.Fatalf("terminal deletion replay wrote or dispatched again: starts=%d err=%v", s.Starts.Load(), err)
			}
		})
	}
}
