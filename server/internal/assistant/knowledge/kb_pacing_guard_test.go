package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
)

// The running engine follows a pacing changed or removed in Postgres once its cache is due, without a restart; and only
// the owner asks for a rewrite past the cooldown: an extension's PUT with refresh is refused, the extensions' update RPC
// does not know the field, and an Agent's turn only marks the project.
func TestKBPacingReloadAndRefreshGuard(t *testing.T) {
	t.Run("Reload", func(t *testing.T) {
		ctx := context.Background()
		database, err := db.Open(ctx, newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)

		f := newFakeHub()
		c := kbServiceOn(t, f, database, t.TempDir(), nil)
		expireCache := func() {
			cur := c.kb.pacing.cur.Load()
			c.kb.pacing.cur.Store(&pacingCached{pace: cur.pace, next: time.Now().Add(-time.Second)})
		}

		e, err := c.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if e.Pacing == nil || e.Pacing() != kb.DefaultPacing() {
			t.Fatalf("initial engine pacing = %+v, want DefaultPacing", e.Pacing())
		}

		// The row changes; the component and the engine keep running.
		wantCustom, _ := kb.ParsePacing([]byte(`{"chat_min_interval":"1h","project_cooldown":"30m","merge_batch":5}`))
		rawCustom, _ := json.Marshal(wantCustom)
		if err := database.PutSetting(ctx, kb.PacingSettingKey, json.RawMessage(rawCustom)); err != nil {
			t.Fatal(err)
		}
		// Within pacingFresh the cached pacing holds.
		if got := e.Pacing(); got != kb.DefaultPacing() {
			t.Fatalf("reloaded before cache window expired: %+v", got)
		}
		// Once it is due, the same engine goes by the new row.
		expireCache()
		if got := e.Pacing(); got != wantCustom {
			t.Fatalf("after cache expiry, engine pacing = %+v, want %+v", got, wantCustom)
		}

		// The row is removed: the defaults again.
		var removed json.RawMessage
		if found, err := database.TakeSetting(ctx, kb.PacingSettingKey, &removed); err != nil || !found {
			t.Fatalf("TakeSetting = (%v, %v), want found=true", found, err)
		}
		expireCache()
		if got := e.Pacing(); got != kb.DefaultPacing() {
			t.Fatalf("after deleting Postgres row, engine pacing = %+v, want DefaultPacing", got)
		}
	})

	t.Run("ExtensionPUT", func(t *testing.T) {
		ctx := context.Background()
		f := newFakeHub()
		c := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
		e, err := c.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}

		// A project rewritten just now, in its cooldown.
		now := time.Now().UTC()
		p := &kb.Project{Slug: "alpha", Name: "Alpha", Kind: "long", Status: "active", Created: now.Add(-time.Hour), Updated: now, RewrittenAt: now}
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}

		// An extension sends PUT /api/v1/kb/projects/alpha with refresh.
		req := httptest.NewRequest(http.MethodPut, "/api/v1/kb/projects/alpha", bytes.NewBufferString(`{"refresh":true}`))
		req.Header.Set(assistantwire.RoleHeader, roleExtension)
		req.Header.Set(assistantwire.ExtensionHeader, "third-party-ext")
		rec := httptest.NewRecorder()
		f.ServeHTTP(rec, req)

		got, _ := e.Store.Project("alpha")
		if rec.Code != http.StatusForbidden || got.RefreshAsked {
			t.Fatalf("an extension's PUT with refresh = %d %s; refresh_asked=%v dirty=%v",
				rec.Code, rec.Body.String(), got.RefreshAsked, got.Dirty)
		}

		// The owner's PUT with refresh is taken: the next round rewrites the project.
		req = httptest.NewRequest(http.MethodPut, "/api/v1/kb/projects/alpha", bytes.NewBufferString(`{"refresh":true}`))
		rec = httptest.NewRecorder()
		f.ServeHTTP(rec, req)
		if got, _ := e.Store.Project("alpha"); rec.Code != http.StatusOK || !got.RefreshAsked || !got.Dirty {
			t.Fatalf("the owner's PUT with refresh = %d %s; refresh_asked=%v dirty=%v", rec.Code, rec.Body.String(), got.RefreshAsked, got.Dirty)
		}
	})

	// An extension's merge_into and unmerge, through its token on the HTTP API or through kb.extension_update, are
	// made, and only mark the projects: their rewrite waits for the cooldown. The owner's own merge is rewritten at once.
	t.Run("ExtensionMergeAndUnmerge", func(t *testing.T) {
		ctx := context.Background()
		f := newFakeHub()
		c := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
		e, err := c.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		for _, slug := range []string{"alpha", "ext-tmp", "ext-rpc-tmp", "owner-tmp"} {
			if err := e.Store.PutProject(&kb.Project{Slug: slug, Name: slug, Kind: "long", Status: "active", Created: now.Add(-time.Hour), Updated: now, RewrittenAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		put := func(id, body, role string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/kb/projects/"+id, bytes.NewBufferString(body))
			if role != "" {
				req.Header.Set(assistantwire.RoleHeader, role)
				req.Header.Set(assistantwire.ExtensionHeader, "third-party-ext")
			}
			rec := httptest.NewRecorder()
			f.ServeHTTP(rec, req)
			return rec
		}
		marks := func(slug string) (bool, bool) {
			p, _ := e.Store.Project(slug)
			return p.Dirty, p.RefreshAsked
		}

		if rec := put("ext-tmp", `{"merge_into":"alpha"}`, roleExtension); rec.Code != http.StatusOK {
			t.Fatalf("an extension's PUT merge_into = %d %s", rec.Code, rec.Body.String())
		}
		if dirty, asked := marks("alpha"); !dirty || asked {
			t.Fatalf("after an extension's merge_into: alpha dirty=%v refresh_asked=%v, want true and false", dirty, asked)
		}
		if rec := put("ext-tmp", `{"unmerge":true}`, roleExtension); rec.Code != http.StatusOK {
			t.Fatalf("an extension's PUT unmerge = %d %s", rec.Code, rec.Body.String())
		}
		for _, slug := range []string{"alpha", "ext-tmp"} {
			if dirty, asked := marks(slug); !dirty || asked {
				t.Fatalf("after an extension's unmerge: %s dirty=%v refresh_asked=%v, want true and false", slug, dirty, asked)
			}
		}

		envRaw, _ := json.Marshal(assistantwire.KBExtensionUpdate{
			Extension: "ext-bg",
			Params:    json.RawMessage(`{"kind":"projects","id":"ext-rpc-tmp","merge_into":"alpha"}`),
		})
		if _, ok, err := c.RPCRequest(ctx, assistantwire.MethodKBExtensionUpdate, envRaw); !ok || err != nil {
			t.Fatalf("kb.extension_update merge_into: ok=%v err=%v", ok, err)
		}
		if p, _ := e.Store.Project("ext-rpc-tmp"); p.Live() {
			t.Fatal("kb.extension_update merge_into did not merge")
		}
		if dirty, asked := marks("alpha"); !dirty || asked {
			t.Fatalf("after kb.extension_update merge_into: alpha dirty=%v refresh_asked=%v, want true and false", dirty, asked)
		}

		if rec := put("owner-tmp", `{"merge_into":"alpha"}`, ""); rec.Code != http.StatusOK {
			t.Fatalf("the owner's PUT merge_into = %d %s", rec.Code, rec.Body.String())
		}
		if _, asked := marks("alpha"); !asked {
			t.Fatal("the owner's merge_into did not ask for a rewrite now")
		}
	})

	t.Run("ExtensionRPCAndAgentTurn", func(t *testing.T) {
		ctx := context.Background()
		f := newFakeHub()
		c := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
		e, err := c.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		p := &kb.Project{Slug: "beta", Name: "Beta", Kind: "long", Status: "active", Dirs: []string{"m1:/repo"}, Created: now.Add(-time.Hour), Updated: now, RewrittenAt: now}
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}

		// kb.extension_update does not know refresh.
		envRaw, _ := json.Marshal(assistantwire.KBExtensionUpdate{
			Extension: "ext-bg",
			Params:    json.RawMessage(`{"kind":"projects","id":"beta","refresh":true}`),
		})
		_, ok, err := c.RPCRequest(ctx, assistantwire.MethodKBExtensionUpdate, envRaw)
		if !ok || err == nil {
			t.Fatalf("kb.extension_update accepted refresh=true: ok=%v err=%v", ok, err)
		}

		// An Agent's turn logs a line: the project is marked, not asked to refresh.
		c.AgentTurn(ctx, assistantwire.KBAgentTurn{
			MachineID: "m1", SessionID: "s1", Cwd: "/repo", Title: "dev", Line: "implemented feature X",
		})
		got, _ := e.Store.Project("beta")
		if !got.Dirty {
			t.Fatal("AgentTurn did not mark project dirty")
		}
		if got.RefreshAsked {
			t.Fatal("AgentTurn set RefreshAsked=true and bypassed cooldown")
		}
	})
}
