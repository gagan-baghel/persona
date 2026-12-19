package knowledge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// An existing approval predates the mention window and bot filter fields. Keep
// both the provider's approval token and the durable counters across switches.
func TestHistoryLegacyApprovalAcrossModuleSwitch(t *testing.T) {
	h := newKBCheckpointHarness(t)
	dir := filepath.Join(h.data, "history")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const legacy = `{
		"source":"example", "generated_at":"2026-11-08T10:00:00Z", "approved_at":"2026-11-08T10:01:00Z",
		"chats":[{"id":"thread","kind":"dm","name":"Example","estimate":12}],
		"approved":{"thread":{"read":true,"whole":true,"days":7}},
		"approved_unlisted":{"read":true,"personal":true,"mine":true,"mentions":true,"context":50,"days":7}
	}`
	path := filepath.Join(dir, "plan-example.json")
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	sel := kb.Defaults()
	sel.History = map[string]kb.HistorySelection{"example": {BackDays: intPtr(7)}}
	if _, err := h.s.PutKBSelection(t.Context(), sel); err != nil {
		t.Fatal(err)
	}
	st := kb.HistoryState{Connector: "example", Source: "example", SourceID: "thread", State: kb.HistoryPaused,
		Read: 12, Written: 9, Plan: &kb.ReadPlan{Read: true, Whole: true, Days: 7}}
	if err := h.e.Store.PutHistoryState("example-thread", st); err != nil {
		t.Fatal(err)
	}
	want := wire.KBImportCheckpointResult{State: "paused", Read: 12, Written: 9, Approval: "f76821eec8ad18e9eaa611f572d161aa27fc5fc734e2f502627a0906a01296dc"}
	check := func(allowed bool) {
		t.Helper()
		for _, on := range []bool{true, false} {
			h.s.ui = nil
			if on {
				h.s.ui = stubUI{}
			}
			got, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
			if !allowed {
				requireKBProviderRPCError(t, got, err, "permission_denied", "knowledge import selection unavailable")
			} else if err != nil || got != want {
				t.Fatalf("module on=%v, checkpoint %+v, err %v", on, got, err)
			}
		}
	}
	check(true)
	stop := filepath.Join(dir, "STOP")
	if err := os.WriteFile(stop, []byte("please stop"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.Remove(stop); err != nil {
		t.Fatal(err)
	}
	check(true)
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != legacy {
		t.Fatalf("checkpoint rewrote a legacy decision: %v", err)
	}
}

// The bound chat's scope stays fixed. Widening only the unlisted group must
// still withhold the checkpoint and require a new approval for the source.
func TestHistoryCheckpointAndDriverShareConsent(t *testing.T) {
	h := newKBCheckpointHarness(t)
	at := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	setDays := func(days int) {
		t.Helper()
		s := kb.Defaults()
		s.History = map[string]kb.HistorySelection{"example": {BackDays: intPtr(days)}}
		s.SetItem(kb.SelectionItem{Source: "example", Kind: kb.ItemChat, ID: "thread", Read: true, Store: true, Days: intPtr(3)})
		if _, err := h.s.PutKBSelection(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	checkpoint := func(allowed bool) string {
		t.Helper()
		out, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
		if !allowed {
			requireKBProviderRPCError(t, out, err, "permission_denied", "knowledge import selection unavailable")
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return out.(wire.KBImportCheckpointResult).Approval
	}
	load := func() *kb.HistoryPlan {
		t.Helper()
		p, ok, err := kb.LoadHistoryPlan(h.data, "example")
		if err != nil || !ok {
			t.Fatalf("read plan: found %v, err %v", ok, err)
		}
		return p
	}
	setDays(7)
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Kind: "dm"}}, at)
	original := checkpoint(true)
	setDays(5)
	p := load()
	sel, ret := h.e.HistorySelection()
	if n, err := p.RevokeIfWidened(h.data, sel, ret); err != nil || n != 0 || checkpoint(true) != original {
		t.Fatalf("narrowing changed the approval: revoked %d, err %v", n, err)
	}
	setDays(8)
	checkpoint(false)
	p = load()
	sel, ret = h.e.HistorySelection()
	if w, err := p.Check(sel, ret); err != nil || !w.Changed || !w.Unlisted || w.Count != 0 {
		t.Fatalf("checkpoint must leave revocation to the writer: %+v, err %v", w, err)
	}
	// Concurrent readers must reject both the widened old approval and
	// the replacement record without approval.
	cfg := h.f.hello.KB.History
	var readers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			if cp, ok := lookupHistoryCheckpoint(h.e, cfg, h.b, "", at); ok {
				t.Errorf("checkpoint during revocation: %+v", cp)
			}
		})
	}
	n, err := p.RevokeIfWidened(h.data, sel, ret)
	readers.Wait()
	if err != nil || n != 1 {
		t.Fatalf("unlisted widening revoked %d, err %v", n, err)
	}
	raw, err := os.ReadFile(filepath.Join(h.data, "history", "plan-example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"approved_at", "approved", "approved_unlisted"} {
		if _, ok := record[field]; ok {
			t.Errorf("retained %s after revocation", field)
		}
	}
	setDays(7)
	checkpoint(false)
	p = load()
	if _, _, err := h.e.ApproveHistory(p, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if checkpoint(true) == original {
		t.Fatal("new approval reused the revoked token")
	}
}

func TestHistoryStopgapPreservesConsentAndStop(t *testing.T) {
	h := newKBCheckpointHarness(t)
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Kind: "group"}}, time.Now().UTC())
	stop := assistantwire.KBHistoryStop{By: "driver", Source: "example", Code: "call_timeout"}
	if err := kb.WriteHistoryStop(h.data, stop); err != nil {
		t.Fatal(err)
	}
	p, ok, err := kb.LoadHistoryPlan(h.data, "example")
	if !ok || err != nil {
		t.Fatal(err)
	}
	approved := p.ApprovedAt()
	sel := kb.KeepEverything()
	h.e.Selection = func() *kb.Selection { return &sel }
	if _, _, err := h.e.ApproveHistory(p, time.Now()); !errors.Is(err, kb.ErrHistorySelectionUnavailable) {
		t.Fatalf("approval under stopgap: %v", err)
	}
	if _, err := p.RevokeIfWidened(h.data, &sel, h.e.Retention()); !errors.Is(err, kb.ErrHistorySelectionUnavailable) {
		t.Fatalf("revocation under stopgap: %v", err)
	}
	if got, ok := kb.ReadHistoryStop(h.data); !ok || got.Source != stop.Source || got.By != stop.By || got.Code != stop.Code {
		t.Fatalf("lost STOP: %+v", got)
	}
	again, ok, err := kb.LoadHistoryPlan(h.data, "example")
	if err != nil || !ok || again.ApprovedAt() == nil || !again.ApprovedAt().Equal(*approved) {
		t.Fatalf("lost approval: %v", err)
	}
}
