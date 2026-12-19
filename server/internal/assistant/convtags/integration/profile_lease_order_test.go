package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

const planningList = g.Root + "?tag=planning"

func wantPlanningList(t *testing.T, r *httptest.ResponseRecorder, minutes int, ids ...string) {
	t.Helper()
	var v struct {
		wView
		Digest int `json:"todos_v2_digest_window_minutes"`
	}
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &v) != nil {
		t.Fatalf("planning list: HTTP %d, want a complete HTTP 200 view", r.Code)
	}
	if v.Digest != minutes || !slices.Equal(v.Groups, []w.ConversationGroup{{Tag: "planning", Color: "blue"}}) {
		t.Errorf("planning list: digest=%d groups=%v, want %d and the blue planning group", v.Digest, v.Groups, minutes)
	}
	var got []string
	for _, row := range v.Conversations {
		got = append(got, row.SessionID)
	}
	slices.Sort(got)
	if !slices.Equal(got, ids) {
		t.Fatalf("planning members = %v, want %v", got, ids)
	}
	ordinary := map[string]string{g.Main: "misc", g.Other: "keep"}
	for _, id := range ids {
		row := v.row(t, id)
		extra := ordinary[id]
		if row.MachineID != "mac" || row.Tags == nil || !slices.Equal(*row.Tags, []string{"planning", extra}) {
			t.Errorf("member %s: machine=%q tags=%s, want mac and [planning %s]", id, row.MachineID, g.JSON(t, row.Tags), extra)
		}
	}
}

func wantDigestReply(t *testing.T, r *httptest.ResponseRecorder, minutes int) {
	t.Helper()
	var prefs modapi.WorkspaceAttentionPrefs
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &prefs) != nil || prefs.Manager != w.AssistantID || prefs.DigestWindowMinutes != minutes {
		t.Fatalf("attention prefs: HTTP %d %s, want HTTP 200 with digest %d", r.Code, r.Body, minutes)
	}
}

func wantPublicationRows(t *testing.T, c *pgx.Conn, pair [2]g.Row, minutes int) {
	t.Helper()
	if g.ObservedPair(t, c) != pair {
		t.Error("profile or membership JSON/revision changed")
	}
	var n int
	if err := c.QueryRow(t.Context(), `SELECT digest_window_minutes FROM tw_attention_prefs WHERE singleton`).Scan(&n); err != nil || n != minutes {
		t.Fatalf("durable digest=%d, want %d (read: %v)", n, minutes, err)
	}
}

func removePlanningMember(t *testing.T, peer *assistant.Service, c *pgx.Conn) [2]g.Row {
	t.Helper()
	before := g.ObservedPair(t, c)
	new(g.Trace).Edit(t, peer, http.MethodPut, g.Tags, `{"tags":["keep"]}`, http.StatusOK, true)
	after := g.ObservedPair(t, c)
	var rows convtags.Records
	if after[0] != before[0] || after[1].Rev != before[1].Rev+1 || json.Unmarshal([]byte(after[1].JSON), &rows) != nil ||
		rows[g.Other] == nil || !slices.Equal(rows[g.Other].Tags, []string{"keep"}) || rows[g.Main] == nil || !slices.Equal(rows[g.Main].Tags, []string{"planning", "misc"}) {
		t.Fatal("peer did not remove only the other conversation's planning tag")
	}
	return after
}

// Observe the selected row even on failure: PostgreSQL sequence changes survive rollback.
func witnessDigestReads(t *testing.T, c *pgx.Conn, outage bool) func() {
	t.Helper()
	body := `PERFORM setval('selected_digest', n); RETURN n;`
	if outage {
		// Only the paired SELECT binds both settings keys. Scalar reads during response assembly
		// fail too, but must not be mistaken for the attempt to refresh the pair.
		body = `IF strpos(current_query(), '$2') > 0 THEN PERFORM setval('selected_digest', n); END IF;
			RAISE EXCEPTION 'digest read unavailable';`
	}
	_, err := c.Exec(t.Context(), `ALTER TABLE tw_attention_prefs RENAME TO stored_attention_prefs;
		CREATE SEQUENCE selected_digest;
		CREATE FUNCTION witness_digest(n smallint) RETURNS smallint LANGUAGE plpgsql VOLATILE AS $$ BEGIN `+body+` END $$;
		CREATE VIEW tw_attention_prefs AS SELECT singleton, witness_digest(digest_window_minutes) AS digest_window_minutes FROM stored_attention_prefs`)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := c.Exec(t.Context(), `DROP VIEW tw_attention_prefs; ALTER TABLE stored_attention_prefs RENAME TO tw_attention_prefs`); err != nil {
			t.Fatal(err)
		}
	}
}

func sawDigestSelect(t *testing.T, c *pgx.Conn, minutes int) bool {
	t.Helper()
	var n int
	var called bool
	if err := c.QueryRow(t.Context(), `SELECT last_value, is_called FROM selected_digest`).Scan(&n, &called); err != nil || called && n != minutes {
		t.Fatalf("digest SELECT witness: called=%t value=%d, want %d when read (query: %v)", called, n, minutes, err)
	}
	return called
}

// The five-second lease starts no later than the completed warm GET. Age it naturally;
// holdProfileGET then requires the next request to reach its own successful PostgreSQL SELECT.
func expirePlanningLease(t *testing.T) {
	t.Helper()
	select {
	case <-time.After(5 * time.Second):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

// Hold COMMIT itself, not the goroutine about to issue a PUT. The plain SELECT can still see 60.
func commitAcrossEqualScalar(t *testing.T, s *assistant.Service, c *pgx.Conn, pair [2]g.Row) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, err := c.Exec(ctx, `CREATE FUNCTION hold_digest_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(44119); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER hold_digest_commit AFTER UPDATE ON tw_attention_prefs DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW WHEN (NEW.digest_window_minutes=120) EXECUTE FUNCTION hold_digest_commit(); SELECT pg_advisory_lock(44119)`)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var put *httptest.ResponseRecorder
	go func() {
		defer close(done)
		put = g.HTTP(ctx, s, "full", http.MethodPut, g.Attention, `{"digest_window_minutes":120}`)
	}()
	defer func() {
		_, _ = c.Exec(t.Context(), `SELECT pg_advisory_unlock_all()`)
		cancel()
		<-done
	}()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		if err := c.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
			AND lower(query)='commit' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-done:
			t.Fatalf("PUT finished before its COMMIT was held: HTTP %d", put.Code)
		case <-ctx.Done():
			t.Fatal("the digest transaction did not reach COMMIT")
		case <-tick.C:
		}
	}
	wantPublicationRows(t, c, pair, 60)
	wantDigestReply(t, holdProfileGET(t, s, false)(), 60)
	if _, err := c.Exec(ctx, `SELECT pg_advisory_unlock(44119)`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		wantDigestReply(t, put, 120)
	case <-ctx.Done():
		t.Fatal("PUT did not acknowledge the released COMMIT")
	}
}

func TestConversationGroupsProfileLeaseOrder(t *testing.T) {
	t.Run("equal scalar cannot renew membership", func(t *testing.T) {
		s, observer, peer := publicationManager(t)
		wantPlanningList(t, holdProfileGET(t, s, true)(), 60, g.Main, g.Other)
		committed := removePlanningMember(t, peer, observer)
		defer wantPublicationRows(t, observer, committed, 60)
		expirePlanningLease(t)
		wantDigestReply(t, holdProfileGET(t, s, false)(), 60)
		wantPlanningList(t, g.HTTP(t.Context(), s, "full", http.MethodGet, planningList, ""), 60, g.Main)
	})

	t.Run("rejected pair keeps previously admitted members on outage", func(t *testing.T) {
		s, observer, peer := publicationManager(t)
		wantPlanningList(t, holdProfileGET(t, s, true)(), 60, g.Main, g.Other)
		committed := removePlanningMember(t, peer, observer)
		defer wantPublicationRows(t, observer, committed, 60)
		expirePlanningLease(t)
		pair := holdProfileGET(t, s, true) // reads one member; this reply has not been admitted
		wantDigestReply(t, holdProfileGET(t, s, false)(), 60)
		defer witnessDigestReads(t, observer, true)()
		defer func() {
			if !sawDigestSelect(t, observer, 60) {
				t.Error("no failed paired SELECT after the equal scalar won")
			}
		}()
		wantPlanningList(t, pair(), 60, g.Main, g.Other)
	})

	t.Run("acknowledged digest never falls back to the precommit pair", func(t *testing.T) {
		s, observer, _ := publicationManager(t)
		wantPlanningList(t, holdProfileGET(t, s, true)(), 60, g.Main, g.Other)
		before := g.ObservedPair(t, observer)
		s.ProfileChanged(t.Context()) // the overlapping scalar must read; its cached answer is not a publication
		commitAcrossEqualScalar(t, s, observer, before)
		wantPublicationRows(t, observer, before, 120)
		defer wantPublicationRows(t, observer, before, 120)
		defer witnessDigestReads(t, observer, true)()
		r := g.HTTP(t.Context(), s, "full", http.MethodGet, planningList, "")
		attempted := sawDigestSelect(t, observer, 120)
		t.Logf("after PUT 200/120: planning list HTTP %d, paired SELECT reached outage=%t", r.Code, attempted)
		switch r.Code {
		case http.StatusOK:
			wantPlanningList(t, r, 120, g.Main, g.Other)
		case http.StatusServiceUnavailable: // refusing is safe if no complete pair can prove the new digest
			var v struct{ Code, Error string }
			if json.Unmarshal(r.Body.Bytes(), &v) != nil || v.Code == "" || v.Error == "" {
				t.Fatalf("missing unavailable response: %s", r.Body)
			}
		default:
			t.Fatalf("planning list after acknowledged PUT: HTTP %d, want 200/120 or 503", r.Code)
		}
	})

	t.Run("later strict SELECT beats delayed standalone PUT receipt", func(t *testing.T) {
		s, observer, peer := publicationManager(t)
		before := g.ObservedPair(t, observer)
		put := holdProfileRoute(t, s, http.MethodPut, g.Attention, `{"digest_window_minutes":120}`, digestCommitKey{})
		wantPublicationRows(t, observer, before, 120)
		digestHTTP(t, t.Context(), peer, http.MethodPut, 30, http.StatusOK)
		wantPublicationRows(t, observer, before, 30)
		defer wantPublicationRows(t, observer, before, 30)
		defer witnessDigestReads(t, observer, false)()
		get := holdProfileGET(t, s, false)
		if !sawDigestSelect(t, observer, 30) {
			t.Fatal("the held strict GET did not select the peer's committed 30")
		}
		wantDigestReply(t, put(http.StatusOK), 120)
		wantDigestReply(t, get(), 30)
		digestHTTP(t, t.Context(), s, http.MethodGet, 30, http.StatusOK)
	})
}
