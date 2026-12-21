package autonomy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestScopedGrant(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	e := NewEngine().WithClock(func() time.Time { return now })
	st := newMemSettingStore()
	c := NewCallerContext("guided", "machine", "session").WithRoles(true, false, false, false)
	grant := ScopedGrant{EvaluateCallerTrust(c), Tier2OwnerSixClassSoft, "persona_settings", "extension.example.enabled", "todo", "installation", "revision", true}
	yes := true
	owner := proto.Resolution{Allow: &yes}
	issue := func() string {
		id, err := e.issueGrant(ctx, st, grant, owner)
		if err != nil || id == "" {
			t.Fatal(id, err)
		}
		return id
	}
	deny := func(g ScopedGrant) {
		t.Helper()
		if _, used, err := e.ConsumeGrant(ctx, st, g); used || err != nil {
			t.Fatal(g, err)
		}
	}
	if _, err := e.issueGrant(ctx, st, grant, AutonomousCardResolution(proto.IxPermission)); err == nil {
		t.Fatal("self-issued")
	}
	issue()
	for _, bad := range []CallerContext{c.WithGuest(true), c.WithWebBundleReview(true), c.WithExternalWatchWake(true), c.WithExternalOrigin(true), c.WithExternalDataTurn(true), c.WithUnauthenticated(true), c.WithTrustVerificationError(true), NewCallerContext("guided", "machine", "other").WithRoles(true, false, false, false)} {
		g := grant
		g.caller = EvaluateCallerTrust(bad)
		deny(g)
	}
	for _, key := range []string{settings.DeliveryGateKey, settings.DoneNeedsDeliveryKey, settings.ParkWatchAutoApproveKey, settings.OrchestrationPolicyKey, settings.CrossSpaceBorrowKey, settings.DiscoveredOptInKey, settings.AutoApproveReversibleSettingsKey, "assistant.outbound_privacy", "assistant.outbound_identity", "assistant.agent_communication", "assistant.standing_authorizations", "assistant.modules", "assistant.recording_audio_days", "assistant.recording_text_days", "assistant.minutes_days", "assistant.recording_days", "mail.accounts", "assistant.password"} {
		g := grant
		g.key = key
		if settings.SettingRiskTier(key, "set", false, true) != Tier3HardRedLine || g.eligible() {
			t.Fatal(key)
		}
		deny(g)
	}
	g := grant
	g.tier = Tier3HardRedLine
	deny(g)
	g = grant
	g.todo = ""
	deny(g)
	g = grant
	g.tool = "secret_run"
	deny(g)
	g = grant
	g.key = "extension.other.enabled"
	deny(g)
	g = grant
	g.installation = "replacement"
	deny(g)
	now = now.Add(24 * time.Hour)
	deny(grant)
	issue()
	if err := e.RevokeTodo(ctx, st, "todo"); err != nil {
		t.Fatal(err)
	}
	deny(grant)
	id := issue()
	mux := http.NewServeMux()
	RegisterRoutes(func(path string, h http.HandlerFunc) { mux.HandleFunc(path, h) }, e, func() SettingStore { return st }, nil)
	for _, role := range []string{"answer", ""} {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/assistant/autonomy/grants/"+id, nil)
		req.Header.Set(assistantwire.RoleHeader, role)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if role == "" && rec.Code != 204 || role != "" && rec.Code != 403 {
			t.Fatal(rec.Code)
		}
	}
	deny(grant)
	id = issue()
	var n atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			entry, ok, err := e.ConsumeGrant(ctx, st, grant)
			if err != nil {
				t.Error(err)
			}
			if ok {
				if string(entry.GrantID) != id {
					t.Error("audit mismatch")
				}
				n.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 8 {
		t.Fatal(n.Load())
	}
	deny(grant)
}

type rejectGrantWrite struct{ *memSettingStore }

func (rejectGrantWrite) PutSetting(context.Context, string, any) error { return ErrRollbackUnavailable }

func TestScopedGrantPreparedSwitch(t *testing.T) {
	e, st := NewEngine(), newMemSettingStore()
	ctx := t.Context()
	ix := proto.Interaction{ToolInput: []byte(`{"action":"set","key":"extension.example.enabled","value":true}`), Kind: proto.IxPermission, MachineID: "machine", SessionID: "session", ToolName: "persona_settings"}
	resolve := func(context.Context) (TrustDecision, string, bool) {
		return EvaluateCallerTrust(NewCallerContext("guided", "machine", "session").WithRoles(true, false, false, false)), "todo", true
	}
	calls := 0
	operation := func(request bool) approval.Operation {
		return approval.Operation{
			ScopedSwitch: func() (string, string, string, bool, bool) {
				return "extension.example.enabled", "install", "rev", true, request
			},
			Apply: func(context.Context, proto.Resolution) (string, error) {
				if !request {
					doc, err := loadAuditDoc(ctx, st)
					if err != nil || len(doc.Entries) != 2 || len(doc.Grants) != 1 || doc.Grants[0].UsedCount != 1 {
						t.Fatal("missing reservation", err)
					}
					rec := doc.Entries[0]
					if rec.Entry.GrantID == "" || rec.Entry.Reversible || rec.Rollback == nil || rec.Rollback.BaseRevision != "rev" || rec.Rollback.Action != "true" {
						t.Fatal("missing pre-write inverse", rec)
					}
				}
				calls++
				return "ok", nil
			},
		}
	}
	op := operation(true)
	if _, handled, err := e.PrepareSwitch(ctx, st, ix, &op, resolve); handled || err != nil {
		t.Fatal("initial approval skipped")
	}
	yes := true
	if _, err := op.Apply(ctx, proto.Resolution{Allow: &yes}); err != nil {
		t.Fatal(err)
	}
	op = operation(false)
	if _, _, err := e.PrepareSwitch(ctx, rejectGrantWrite{st}, ix, &op, resolve); err == nil || calls != 1 {
		t.Fatal("failed audit executed")
	}
	ix.Private = true
	if _, handled, _ := e.PrepareSwitch(ctx, st, ix, &op, resolve); handled || calls != 1 {
		t.Fatal("private switch executed")
	}
	ix.Private = false
	if _, handled, err := e.PrepareSwitch(ctx, st, ix, &op, resolve); !handled || err != nil || calls != 2 {
		t.Fatal(handled, err, calls)
	}
	list, err := e.List(ctx, st, NewListFilter(2))
	if err != nil || len(list.Entries) != 2 || list.Entries[0].GrantID == "" || !list.Entries[0].Reversible {
		t.Fatal(list, err)
	}
}

func TestScopedGrantIssuanceFailureKeepsCommittedResult(t *testing.T) {
	ctx := t.Context()
	engine, store := NewEngine(), newMemSettingStore()
	ix := proto.Interaction{Kind: proto.IxPermission, MachineID: "machine", SessionID: "session", ToolName: "persona_settings", ToolInput: []byte(`{"key":"extension.example.enabled","action":"set","value":true}`)}
	resolve := func(context.Context) (TrustDecision, string, bool) {
		return EvaluateCallerTrust(NewCallerContext("guided", "machine", "session").WithRoles(true, false, false, false)), "todo", true
	}
	calls := 0
	request := true
	op := approval.Operation{
		ScopedSwitch: func() (string, string, string, bool, bool) {
			return "extension.example.enabled", "install", "revision", true, request
		},
		Apply: func(context.Context, proto.Resolution) (string, error) { calls++; return "enabled", nil },
	}
	if _, handled, err := engine.PrepareSwitch(ctx, rejectGrantWrite{store}, ix, &op, resolve); handled || err != nil {
		t.Fatal("owner approval required")
	}
	yes := true
	if text, err := op.Apply(ctx, proto.Resolution{Allow: &yes}); text != "enabled" || err != nil || calls != 1 {
		t.Fatalf("committed switch: %q %v, calls=%d", text, err, calls)
	}
	request = false
	if _, handled, err := engine.PrepareSwitch(ctx, store, ix, &op, resolve); handled || err != nil || calls != 1 {
		t.Fatal("failed issuance authorized another switch")
	}
}

func TestScopedGrantSurvivesFirstStepOnlyWithinMatter(t *testing.T) {
	ctx, st, e := t.Context(), newMemSettingStore(), NewEngine()
	trust := EvaluateCallerTrust(NewCallerContext("guided", "machine", "session").WithRoles(true, false, false, false))
	stepRoot := func(step string) string {
		graph := map[string]string{"first": "root", "second": "root", "root": ""}
		id, ok := MatterRoot(step, func(k string) (string, bool) { v, found := graph[k]; return v, found })
		if !ok {
			t.Fatalf("missing matter for %s", step)
		}
		return id
	}
	grant := ScopedGrant{trust, Tier2OwnerSixClassSoft, "persona_settings", "extension.example.enabled", stepRoot("first"), "installation", "revision", true}
	allowed := true
	if _, err := e.issueGrant(ctx, st, grant, proto.Resolution{Allow: &allowed}); err != nil {
		t.Fatal(err)
	}
	e.RetireTodo(st, "first")
	grant.todo = stepRoot("second")
	other := grant
	other.caller = EvaluateCallerTrust(NewCallerContext("guided", "machine", "other").WithRoles(true, false, false, false))
	if _, ok, err := e.ConsumeGrant(ctx, st, other); err != nil || ok {
		t.Fatalf("another worker inherited the root grant: %v", err)
	}
	if _, ok, err := e.ConsumeGrant(ctx, st, grant); err != nil || !ok {
		t.Fatalf("second step lost the root grant: %v", err)
	}
	e.RetireTodo(st, "root")
	if _, ok, err := e.ConsumeGrant(ctx, st, grant); err != nil || ok {
		t.Fatalf("closed matter retained the grant: %v", err)
	}
}

func TestMatterRoot(t *testing.T) {
	graph := map[string]string{"first": "root", "second": "root", "nested": "second", "root": "", "cycle": "cycle", "dangling": "missing"}
	for _, id := range []string{"first", "second", "nested", "root", "cycle", "dangling"} {
		root, ok := MatterRoot(id, func(id string) (string, bool) { p, ok := graph[id]; return p, ok })
		if id == "cycle" || id == "dangling" {
			if ok {
				t.Fatal(id)
			}
			continue
		}
		if !ok || root != "root" {
			t.Fatal(id, root)
		}
	}
}
