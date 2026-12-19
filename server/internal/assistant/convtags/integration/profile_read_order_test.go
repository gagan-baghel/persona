package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Hold just the reply to one request, after the production SELECT has returned its snapshot.
// Other requests and the other manager use the database without waiting on the fixture.
type profileReplyKey bool // false: profile and digest; true: those rows with membership

type heldProfileStore struct {
	convtags.GroupStore
	settings.DigestStore
	database *db.DB
}

func (s heldProfileStore) SettingsWithAttentionDigest(ctx context.Context, key string, out any) (*int, error) {
	d, err := s.DigestStore.SettingsWithAttentionDigest(ctx, key, out)
	if held, _ := ctx.Value(profileReplyKey(false)).(func()); err == nil && held != nil {
		held()
	}
	return d, err
}

func (s heldProfileStore) SettingsPairWithAttentionDigest(ctx context.Context, p, b string, profile, book any) (*int, error) {
	d, err := s.database.SettingsPairWithAttentionDigest(ctx, p, b, profile, book)
	if held, _ := ctx.Value(profileReplyKey(true)).(func()); err == nil && held != nil {
		held()
	}
	return d, err
}

// Return only after the real route has read the rows; releasing the reply also joins the request.
func holdProfileGET(t *testing.T, s *assistant.Service, pair bool) func() *httptest.ResponseRecorder {
	t.Helper()
	path := g.Attention
	if pair {
		path = g.Root + "?tag=planning"
	}
	finish := holdProfileRoute(t, s, http.MethodGet, path, "", profileReplyKey(pair))
	return func() *httptest.ResponseRecorder { t.Helper(); return finish(http.StatusOK) }
}

func holdProfileRoute(t *testing.T, s *assistant.Service, method, path, body string, hook any) func(int) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	ready, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	armed := sync.OnceFunc(func() {
		close(ready)
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	var res *httptest.ResponseRecorder
	go func() {
		defer close(done)
		res = g.HTTP(context.WithValue(ctx, hook, armed), s, "full", method, path, body)
	}()
	t.Cleanup(func() { cancel(); unblock(); <-done })
	select {
	case <-ready:
	case <-done:
		t.Fatalf("%s returned HTTP %d before the store barrier", path, res.Code)
	case <-ctx.Done():
		t.Fatalf("%s did not reach the store barrier: %v", path, ctx.Err())
	}
	return func(status int) *httptest.ResponseRecorder {
		t.Helper()
		unblock()
		select {
		case <-done:
			if res.Code != status {
				t.Fatalf("%s: HTTP %d, want %d: %s", path, res.Code, status, res.Body)
			}
			return res
		case <-ctx.Done():
			t.Fatalf("%s did not finish: %v", path, ctx.Err())
			return nil
		}
	}
}

func TestConversationGroupsProfileReadOrder(t *testing.T) {
	if !workspaceCompiled() || !slices.ContainsFunc(kernel.Builtin(), func(m modapi.Module) bool { return m.Info().ID == "recording" }) {
		t.Skip("recording and task-workspace routes not compiled")
	}
	for _, tc := range []struct {
		name                                  string
		pairFirst, returnNewFirst, invalidate bool
	}{
		{"older profile returns first", false, false, false},
		{"older profile returns last", false, true, false},
		{"older pair returns first", true, false, false},
		{"older pair returns last", true, true, false},
		{"profile changed while pair was in flight", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, observer, url := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
			repo := repositorystore.New(database)
			st := heldProfileStore{repo, repo, database}
			g.Seed(t, repo, "mac")
			g.Put(t, repo, db.ModulesSettingKey, map[string]any{"enabled": []string{"task-workspace", "recording"}})
			n := recordingNode{g.Inventory("mac", g.Main, g.Other)}
			s := assistant.New(assistant.Options{Hub: g.ObservedHub{Hub: n}, Store: func() assistant.Store { return st }, KB: &knowledge.Options{Dir: t.TempDir()}, ModulesOff: assistant.ReadModuleSwitch(t.Context(), st, t.Logf)})
			peer, _, _ := pooltest.OpenObserved(t, url)
			writer := manager(repositorystore.New(peer), n.Node, nil)
			retention := func(want int) {
				t.Helper()
				r := new(g.Trace).Do(t, s, http.MethodGet, "/api/v1/recordings", "", http.StatusOK)
				var v struct {
					Days  int
					Audio int `json:"audio_days"`
				}
				if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil || v.Days != want || v.Audio != want {
					t.Errorf("recordings: days=%d audio_days=%d, want %d (decode: %v)", v.Days, v.Audio, want, err)
				}
			}
			retention(14)
			s.ProfileChanged(t.Context()) // expire the same cache without sleeping through its five-second lifetime
			older := holdProfileGET(t, s, tc.pairFirst)
			new(g.Trace).Do(t, writer, http.MethodPut, g.Root, `{"recording_audio_days":365}`, http.StatusOK)
			committed := g.ObservedPair(t, observer)
			if got := profile(t, repo).RecordingAudioDays; got == nil || *got != 365 {
				t.Fatal("the peer did not commit the new retention")
			}
			if tc.invalidate {
				s.ProfileChanged(t.Context())
				older()
			} else {
				newer := holdProfileGET(t, s, !tc.pairFirst)
				var latest *httptest.ResponseRecorder
				if tc.returnNewFirst {
					latest = newer()
					older()
				} else {
					older()
					latest = newer()
				}
				if !tc.pairFirst {
					var v struct {
						Days int `json:"recording_audio_days"`
					}
					if err := json.Unmarshal(latest.Body.Bytes(), &v); err != nil || v.Days != 365 {
						t.Fatalf("paired GET returned %d days, want 365 (decode: %v)", v.Days, err)
					}
				}
			}
			retention(365)
			// Force an actual read outage; a client may keep getting the last good value past the cache lifetime.
			if _, err := observer.Exec(t.Context(), `ALTER TABLE tw_attention_prefs RENAME TO held_attention_prefs`); err != nil {
				t.Fatal(err)
			}
			s.ProfileChanged(t.Context())
			retention(365)
			if g.ObservedPair(t, observer) != committed {
				t.Fatal("a read changed the peer's commit")
			}
		})
	}
}

func TestMenuSaveAcrossProfileReadsPostgres(t *testing.T) {
	s, observer, peer := publicationManager(t)
	wantPlanningList(t, holdProfileGET(t, s, true)(), 60, g.Main, g.Other)
	s.ProfileChanged(t.Context())
	late := holdProfileGET(t, s, false)
	before := removePlanningMember(t, peer, observer)
	trace := new(g.Trace)
	trace.Do(t, s, "PATCH", g.Root, `{"main_context_menu":true}`, 200)
	trace.WantEvents(t, 0, "assistant")
	committed := g.ObservedPair(t, observer)
	if committed[0].Rev != before[0].Rev+1 || committed[1] != before[1] {
		t.Fatal("menu edit must write just the profile")
	}
	wantDigestReply(t, late(), 60)
	// The old scalar must not resurrect its previous pair or renew the
	// membership lease. A fresh joint read sees the peer's tag removal.
	reply := g.HTTP(t.Context(), s, "full", http.MethodGet, planningList, "")
	wantPlanningList(t, reply, 60, g.Main)
	var fields map[string]json.RawMessage
	if json.Unmarshal(reply.Body.Bytes(), &fields) != nil || string(fields["main_context_menu"]) != "true" {
		t.Fatal("late read replaced the committed menu")
	}
	wantPublicationRows(t, observer, committed, 60)
}
