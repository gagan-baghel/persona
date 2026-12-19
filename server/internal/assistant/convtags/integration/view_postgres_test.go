package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

type recordingNode struct{ *g.Node }

func (n recordingNode) Hello(ctx context.Context) (w.Hello, error) {
	h, err := n.Node.Hello(ctx)
	h.KB = &w.KBSettings{ReadOnly: true}
	return h, err
}

func TestConversationGroupsPostgresConflictKeepsRetention(t *testing.T) {
	if !slices.ContainsFunc(kernel.Builtin(), func(m modapi.Module) bool { return m.Info().ID == "recording" }) {
		t.Skip("recording not compiled")
	}
	database, observer, address := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	st := repositorystore.New(database)
	g.Seed(t, st, "mac")
	v := profile(t, st)
	v.RecordingAudioDays = new(365)
	g.Put(t, st, settings.ProfileKey, v)
	n := recordingNode{g.Inventory("mac", g.Main, g.Other)}
	s := assistant.New(assistant.Options{Hub: g.ObservedHub{Hub: n}, Store: func() assistant.Store { return st }, KB: &knowledge.Options{Dir: t.TempDir()}})
	retention := func() {
		t.Helper()
		out := new(g.Trace).Do(t, s, http.MethodGet, "/api/v1/recordings", "", http.StatusOK)
		var r struct {
			Days      int
			AudioDays int `json:"audio_days"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &r); err != nil || r.Days != 365 || r.AudioDays != 365 {
			t.Errorf("recordings returned days=%d audio_days=%d, want 365 for both (decode: %v)", r.Days, r.AudioDays, err)
		}
	}
	retention()
	view(t, s, "")
	winner, result := g.BlockedMove(t, s, observer, address)
	if result.Code != http.StatusConflict {
		t.Fatalf("competing tag edit: HTTP %d", result.Code)
	}
	// Only the composite profile read fails. The settings rows and the recordings reader are still available.
	if _, err := observer.Exec(t.Context(), `ALTER TABLE tw_attention_prefs RENAME TO held_attention_prefs`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		p := new(g.Trace)
		p.Do(t, s, http.MethodGet, g.Root+"?tag=elsewhere", "", http.StatusServiceUnavailable)
		p.WantEvents(t, 0)
		retention()
	}
	if _, err := observer.Exec(t.Context(), `ALTER TABLE held_attention_prefs RENAME TO tw_attention_prefs`); err != nil {
		t.Fatal(err)
	}
	if v := view(t, s, "?tag=elsewhere"); len(v.Conversations) != 1 || v.Conversations[0].SessionID != g.Main || g.ObservedPair(t, observer) != winner {
		t.Fatal("recovery did not read the original winning pair without rewriting it")
	}
}

func TestConversationGroupsPostgresReadAcrossRename(t *testing.T) {
	address := pooltest.Migrated(t, db.ManagerSet, true)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal("invalid fixture address")
	}
	q := u.Query()
	q.Set("application_name", "group-view-reader")
	u.RawQuery = q.Encode()
	database, observer, _ := pooltest.OpenObserved(t, u.String())
	peer, _, _ := pooltest.OpenObserved(t, address)
	loser := atomicManager(t, repositorystore.New(database))
	n := g.Inventory("mac", g.Main, g.Other)
	winner := manager(repositorystore.New(peer), n, n.Fleet())
	view(t, loser, "").row(t, g.Other)
	new(g.Trace).Edit(t, winner, http.MethodPost, g.Rename, renamePlanning, http.StatusOK, true)
	new(g.Trace).Refusal(t, loser, http.MethodPut, g.Groups, g.Clear)
	before := g.ObservedPair(t, observer)
	// Hold the loser's SELECT after it has its MVCC snapshot. The peer uses its normal store and can still commit.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := peer.PutAttentionDigest(ctx, 60); err != nil {
		t.Fatal(err)
	}
	// Keep the digest column's smallint type so prepared readers use the same result descriptor.
	_, err = observer.Exec(ctx, `ALTER TABLE tw_attention_prefs RENAME TO stored_attention_prefs;
		CREATE FUNCTION pause_reader(minutes smallint) RETURNS smallint LANGUAGE plpgsql VOLATILE AS $$ BEGIN
		IF current_setting('application_name') LIKE 'group-view-reader%' THEN PERFORM pg_advisory_xact_lock_shared(44118); END IF;
		RETURN minutes; END $$;
		CREATE VIEW tw_attention_prefs AS SELECT singleton, pause_reader(digest_window_minutes) AS digest_window_minutes FROM stored_attention_prefs;
		SELECT pg_advisory_lock(44118)`)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	p := new(g.Trace)
	go func() { done <- g.HTTP(p.Context(ctx), loser, "full", http.MethodGet, g.Root+"?tag=plans", "") }()
	defer func() { _, _ = observer.Exec(context.Background(), `SELECT pg_advisory_unlock_all()`); cancel() }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND application_name LIKE 'group-view-reader%' AND query ILIKE '%tw_attention_prefs%' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case early := <-done:
			t.Fatalf("GET finished before the profile read was held: HTTP %d", early.Code)
		case <-ctx.Done():
			t.Fatal("no blocked GET")
		case <-tick.C:
		}
	}
	new(g.Trace).Edit(t, winner, http.MethodPost, g.Rename, `{"from":"plans","to":"travel","expected_conversation_groups":[{"tag":"plans","color":"blue"}]}`, http.StatusOK, true)
	after := g.ObservedPair(t, observer)
	if after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 {
		t.Fatal("peer did not advance both rows during GET")
	}
	if _, err := observer.Exec(ctx, `SELECT pg_advisory_unlock(44118)`); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		var v wView
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &v) != nil || len(v.Groups) != 1 {
			t.Fatalf("GET did not return a complete view: HTTP %d", res.Code)
		}
		switch v.Groups[0].Tag {
		case "plans":
			if len(v.Conversations) != 2 {
				t.Fatalf("GET lists plans but has %d of its two members; this pair never existed", len(v.Conversations))
			}
			for id, ordinary := range map[string]string{g.Main: "misc", g.Other: "keep"} {
				if tags := v.row(t, id).Tags; tags == nil || !slices.Equal(*tags, []string{"plans", ordinary}) {
					t.Fatalf("wrong tags for %s in plans", id)
				}
			}
		case "travel":
			if len(v.Conversations) != 0 {
				t.Fatal("GET lists travel but includes obsolete plans members")
			}
		default:
			t.Fatalf("unexpected group %q", v.Groups[0].Tag)
		}
	case <-ctx.Done():
		t.Fatal("GET did not finish after the peer committed")
	}
	p.WantEvents(t, 0)
	if g.ObservedPair(t, observer) != after {
		t.Fatal("GET rewrote the peer's commit")
	}
}
