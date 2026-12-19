package subscriptions

import (
	"context"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
)

func TestReadAllowedDeniesGenerateBeforeModelOrConnectorRead(t *testing.T) {
	e := newEnv(t)
	sub := e.create(itemsRecipe())
	m := e.withModel("English", goodPick, goodMap)
	conns := &review12ReadConnectors{Connectors: e.conns}
	e.svc.o.Connectors = conns
	e.svc.o.ReadAllowed = func(_ context.Context, got Subscription) bool {
		return got.ID != sub.ID
	}
	callsBefore := e.conn.callCount()

	_, err := e.svc.Generate(e.ctx, GenerateRequest{ID: sub.ID}, Actor{ID: "device:phone"})
	se := errOf(t, err)
	if se.Status != http.StatusServiceUnavailable || se.Code != CodeNotConnected || se.Message != "The source is paused by private-chat visibility." {
		t.Fatalf("denied Generate error = %+v, want 503 %s private-chat visibility pause", se, CodeNotConnected)
	}
	if n := len(m.asked()); n != 0 {
		t.Errorf("denied Generate called drafting model %d time(s), want 0", n)
	}
	if conns.findReads != 0 {
		t.Errorf("denied Generate discovered connector %d time(s), want 0", conns.findReads)
	}
	if got := e.conn.callCount() - callsBefore; got != 0 {
		t.Errorf("denied Generate called connector %d time(s), want 0", got)
	}

	// Positive control: an allowed subscription on the same connector still drafts normally.
	allowedSub := e.create(itemsRecipe())
	out, err := e.svc.Generate(e.ctx, GenerateRequest{ID: allowedSub.ID}, Actor{ID: "device:phone"})
	if err != nil || !out.DryRun.OK || out.Subscription == nil {
		t.Fatalf("allowed Generate = (%+v, %v), want passing draft", out, err)
	}
}

func TestReadAllowedDeniesRecentBeforeStoredContentRead(t *testing.T) {
	e, _, sub := replyEnv(t, true)
	got, err := e.svc.Recent(e.ctx, sub.ID, 5)
	if err != nil || len(got) == 0 {
		t.Fatalf("Recent positive control = (%+v, %v), want stored items", got, err)
	}

	store := &review12ReadStore{Store: e.store}
	e.svc.o.Store = store
	e.svc.o.ReadAllowed = func(context.Context, Subscription) bool { return false }

	got, err = e.svc.Recent(e.ctx, sub.ID, 5)
	if err != nil || len(got) != 0 {
		t.Errorf("denied Recent = (%+v, %v), want empty slice and nil error", got, err)
	}
	if store.heldItemsReads != 0 || store.heldItemReads != 0 {
		t.Errorf("denied Recent read stored content: heldItems=%d heldItem=%d, want 0", store.heldItemsReads, store.heldItemReads)
	}
}

func TestReadAllowedDeniesDryRunBeforeConnectorDiscovery(t *testing.T) {
	e, _, sub := replyEnv(t, true)
	dr, err := e.svc.DryRun(e.ctx, DryRunRequest{ID: sub.ID})
	if err != nil || !dr.OK {
		t.Fatalf("DryRun positive control = (%+v, %v), want OK", dr, err)
	}

	conns := &review12ReadConnectors{Connectors: e.conns}
	e.svc.o.Connectors = conns
	e.svc.o.ReadAllowed = func(context.Context, Subscription) bool { return false }
	callsBefore := e.conn.callCount()

	dr, err = e.svc.DryRun(e.ctx, DryRunRequest{ID: sub.ID, Unknown: []string{"extra"}})
	if err != nil {
		t.Fatalf("denied DryRun returned unexpected error: %v", err)
	}
	if dr.OK || dr.Error == nil || dr.Error.Code != CodeNotConnected || dr.Error.Message != "The source is paused by private-chat visibility." {
		t.Errorf("denied DryRun = %+v, want private-chat visibility pause", dr)
	}
	if len(dr.Warnings) != 1 {
		t.Errorf("denied DryRun warnings = %+v, want unknown-field warning preserved", dr.Warnings)
	}
	if conns.findReads != 0 {
		t.Errorf("denied DryRun discovered connector %d time(s), want 0", conns.findReads)
	}
	if got := e.conn.callCount() - callsBefore; got != 0 {
		t.Errorf("denied DryRun called connector %d time(s), want 0", got)
	}
}

func TestReadAllowedDeniesUpdateRecipeBeforeConnectorDiscovery(t *testing.T) {
	e, _, sub := replyEnv(t, true)
	conns := &review12ReadConnectors{Connectors: e.conns}
	e.svc.o.Connectors = conns
	e.svc.o.ReadAllowed = func(context.Context, Subscription) bool { return false }
	callsBefore := e.conn.callCount()

	r := itemsRecipe()
	_, err := e.svc.Update(e.ctx, sub.ID, Patch{Revision: sub.Revision, Recipe: &r}, Actor{ID: "device:phone"})
	se := errOf(t, err)
	if se.Status != http.StatusServiceUnavailable || se.Code != CodeNotConnected || se.Message != "The source is paused by private-chat visibility." {
		t.Fatalf("denied Update error = %+v, want 503 %s private-chat visibility pause", se, CodeNotConnected)
	}
	if se.DryRun == nil || se.DryRun.OK {
		t.Errorf("denied Update DryRun = %+v, want non-OK DryRun", se.DryRun)
	}
	if conns.findReads != 0 {
		t.Errorf("denied Update discovered connector %d time(s), want 0", conns.findReads)
	}
	if got := e.conn.callCount() - callsBefore; got != 0 {
		t.Errorf("denied Update called connector %d time(s), want 0", got)
	}

	// check itself must also report private-chat visibility ahead of connector readiness.
	dr, _ := e.svc.check(e.ctx, ConnectorInfo{ID: sub.Connector, Status: connector.StateNotSignedIn}, sub.Source, &r, &sub, -1, "")
	if dr.OK || dr.Error == nil || dr.Error.Code != CodeNotConnected || dr.Error.Message != "The source is paused by private-chat visibility." {
		t.Errorf("denied check with unready connector = %+v, want private-chat visibility pause", dr)
	}
}
