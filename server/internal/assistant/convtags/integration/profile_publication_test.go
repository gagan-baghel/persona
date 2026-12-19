package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Keep the production revision-aware editor on the same database as the held SELECTs.
type publicationStore struct{ heldProfileStore }

func (s publicationStore) SettingsWithAttentionDigestRevision(ctx context.Context, key string, out any) (int64, *int, error) {
	return s.database.SettingsWithAttentionDigestRevision(ctx, key, out)
}

type digestCommitKey struct{}

func (s publicationStore) CompareSettingsWithAttentionDigest(ctx context.Context, expected map[string]int64, values map[string]any, minutes int) (bool, error) {
	saved, err := s.database.CompareSettingsWithAttentionDigest(ctx, expected, values, minutes)
	if held, _ := ctx.Value(digestCommitKey{}).(func()); held != nil && saved && err == nil && len(values) == 0 {
		held() // only a confirmed, standalone digest commit
	}
	return saved, err
}

type publicationNode struct{ recordingNode }
type snapshotObserverKey struct{}

func (n publicationNode) Snapshot(ctx context.Context, s w.Snapshot) (w.SnapshotResult, error) {
	if observe, _ := ctx.Value(snapshotObserverKey{}).(func(w.Snapshot)); observe != nil {
		observe(s)
	}
	return n.recordingNode.Snapshot(ctx, s)
}

func publicationManager(t *testing.T) (*assistant.Service, *pgx.Conn, *assistant.Service) {
	t.Helper()
	if !workspaceCompiled() {
		t.Skip("task-workspace not compiled")
	}
	database, observer, address := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	repo := repositorystore.New(database)
	g.Seed(t, repo, "mac")
	if err := database.PutAttentionDigest(t.Context(), 60); err != nil {
		t.Fatal(err)
	}
	modules := []string{"task-workspace", "recording"}
	g.Put(t, repo, db.ModulesSettingKey, map[string]any{"enabled": modules})
	n := publicationNode{recordingNode{g.Inventory("mac", g.Main, g.Other)}}
	st := publicationStore{heldProfileStore{repo, repo, database}}
	s := assistant.New(assistant.Options{Hub: g.ObservedHub{Hub: n}, KB: &knowledge.Options{Dir: t.TempDir()}, Store: func() assistant.Store { return st }, ModulesOff: assistant.ReadModuleSwitch(t.Context(), st, t.Logf)})
	peer, _, _ := pooltest.OpenObserved(t, address)
	digestHTTP(t, t.Context(), s, http.MethodGet, 60, http.StatusOK)
	s.ProfileChanged(t.Context())
	return s, observer, manager(repositorystore.New(peer), n.Node, nil)
}

func TestConversationGroupsProfilePublication(t *testing.T) {
	// Only the independent preference row becomes unreadable. Profile and membership (including both
	// revisions) stay observable on a separate connection. Neither GET may rewrite them to recover.
	outage := func(t *testing.T, observer *pgx.Conn, wantDigest int) {
		t.Helper()
		var n int
		if err := observer.QueryRow(t.Context(), `SELECT digest_window_minutes FROM tw_attention_prefs WHERE singleton`).Scan(&n); err != nil || n != wantDigest {
			t.Fatalf("durable digest = %d, want %d (read: %v)", n, wantDigest, err)
		}
		if _, err := observer.Exec(t.Context(), `ALTER TABLE tw_attention_prefs RENAME TO held_attention_prefs`); err != nil {
			t.Fatal(err)
		}
	}
	checkPair := func(t *testing.T, s *assistant.Service) {
		t.Helper()
		v := view(t, s, "?tag=planning")
		if len(v.Groups) != 1 || v.Groups[0].Tag != "planning" || len(v.Conversations) != 2 {
			t.Fatalf("incomplete planning view: groups=%v, conversations=%d", v.Groups, len(v.Conversations))
		}
		for id, ordinary := range map[string]string{g.Main: "misc", g.Other: "keep"} {
			if tags := v.row(t, id).Tags; tags == nil || !slices.Equal(*tags, []string{"planning", ordinary}) {
				t.Fatalf("incorrect membership for %s: %v", id, tags)
			}
		}
	}
	t.Run("equal scalar reply retains complete pair", func(t *testing.T) {
		s, observer, _ := publicationManager(t)
		before := g.ObservedPair(t, observer)
		defer func() {
			if g.ObservedPair(t, observer) != before {
				t.Error("GETs rewrote the stored pair")
			}
		}()
		scalar := holdProfileGET(t, s, false)
		checkPair(t, s)
		scalar()
		outage(t, observer, 60)
		s.ProfileChanged(t.Context()) // require a real paired read before falling back
		checkPair(t, s)
	})
	t.Run("strict read after confirmed local save", func(t *testing.T) {
		s, observer, _ := publicationManager(t)
		before := g.ObservedPair(t, observer)
		defer func() {
			if g.ObservedPair(t, observer) != before {
				t.Error("digest save or read rewrote the stored pair")
			}
		}()
		scalar := holdProfileGET(t, s, false)
		digestHTTP(t, t.Context(), s, http.MethodPut, 120, http.StatusOK)
		outage(t, observer, 120)
		var prefs modapi.WorkspaceAttentionPrefs
		if err := json.Unmarshal(scalar().Body.Bytes(), &prefs); err != nil || prefs.DigestWindowMinutes != 120 {
			t.Fatalf("strict GET returned %d, want the confirmed 120 (decode: %v)", prefs.DigestWindowMinutes, err)
		}
	})
	t.Run("equal reply does not renew an expired read", func(t *testing.T) {
		s, observer, peer := publicationManager(t)
		before := g.ObservedPair(t, observer)
		// Concurrent scalar reads share a load. A paired read has its own
		// SELECT, so it can publish while the scalar reply is still held.
		first, late := holdProfileGET(t, s, true), holdProfileGET(t, s, false)
		wantPlanningList(t, first(), 60, g.Main, g.Other)
		digestHTTP(t, t.Context(), peer, http.MethodPut, 120, http.StatusOK)
		// Both snapshots predate the peer's commit. Let the first publication's five-second lease expire.
		select {
		case <-time.After(5100 * time.Millisecond):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
		wantDigestReply(t, late(), 120)
		digestHTTP(t, t.Context(), s, http.MethodGet, 120, http.StatusOK)
		outage(t, observer, 120)
		if g.ObservedPair(t, observer) != before {
			t.Fatal("standalone digest save or reads rewrote the stored pair")
		}
	})
	t.Run("standalone digest receipt cannot undo observed retention", func(t *testing.T) {
		if !slices.ContainsFunc(kernel.Builtin(), func(m modapi.Module) bool { return m.Info().ID == "recording" }) {
			t.Skip("recording not compiled")
		}
		s, observer, peer := publicationManager(t)
		before := g.ObservedPair(t, observer)
		local := holdProfileRoute(t, s, http.MethodPut, g.Attention, `{"digest_window_minutes":120}`, digestCommitKey{})
		new(g.Trace).Do(t, peer, http.MethodPut, g.Root, `{"recording_audio_days":365}`, http.StatusOK)
		committed := g.ObservedPair(t, observer)
		if committed[0].Rev != before[0].Rev+1 || committed[1] != before[1] {
			t.Fatal("expected only the peer to write the JSON profile")
		}
		retention := func() {
			t.Helper()
			out := new(g.Trace).Do(t, s, http.MethodGet, "/api/v1/recordings", "", http.StatusOK)
			var v struct {
				Days  int
				Audio int `json:"audio_days"`
			}
			if err := json.Unmarshal(out.Body.Bytes(), &v); err != nil || v.Days != 365 || v.Audio != 365 {
				t.Fatalf("recordings: days=%d audio_days=%d, want 365 (decode: %v)", v.Days, v.Audio, err)
			}
		}
		retention()
		var prefs modapi.WorkspaceAttentionPrefs
		if err := json.Unmarshal(local(http.StatusOK).Body.Bytes(), &prefs); err != nil || prefs.DigestWindowMinutes != 120 {
			t.Fatalf("digest receipt: %v (decode: %v)", prefs, err)
		}
		outage(t, observer, 120)
		s.ProfileChanged(t.Context())
		retention()
		if g.ObservedPair(t, observer) != committed {
			t.Fatal("the receipt or recovery rewrote the peer's commit")
		}
	})
	t.Run("rejected paired reply does not seed a manager snapshot", func(t *testing.T) {
		s, observer, peer := publicationManager(t)
		old := holdProfileRoute(t, s, http.MethodGet, g.Root+"?tag=planning", "", profileReplyKey(true))
		new(g.Trace).Edit(t, peer, http.MethodPost, g.Rename, renamePlanning, http.StatusOK, true)
		committed := g.ObservedPair(t, observer)
		digestHTTP(t, t.Context(), s, http.MethodGet, 60, http.StatusOK) // sees the renamed profile while the old read is held
		outage(t, observer, 60)
		old(http.StatusServiceUnavailable)
		var got []w.Snapshot
		s.Resync(context.WithValue(t.Context(), snapshotObserverKey{}, func(v w.Snapshot) { got = append(got, v) }))
		if len(got) != 1 {
			t.Fatalf("expected one manager snapshot, got %d", len(got))
		}
		for id, extra := range map[string]string{g.Main: "misc", g.Other: "keep"} {
			i := slices.IndexFunc(got[0].Sessions, func(row w.SessionView) bool { return row.SessionID == id && row.MachineID == "mac" })
			if i < 0 || !slices.Equal(got[0].Sessions[i].Tags, []string{"plans", extra}) {
				t.Errorf("snapshot member %s: %+v, want plans with %s", id, got[0].Sessions, extra)
			}
		}
		if g.ObservedPair(t, observer) != committed {
			t.Fatal("GET or resync rewrote the rename")
		}
	})
}
