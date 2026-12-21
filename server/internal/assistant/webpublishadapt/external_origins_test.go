package webpublishadapt

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type memExtOriginStore struct {
	vals map[string][]byte
	err  error
}

func (m *memExtOriginStore) Setting(_ context.Context, key string, dst any) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	raw, ok := m.vals[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}

func (m *memExtOriginStore) PutSetting(_ context.Context, key string, value any) error {
	if m.err != nil {
		return m.err
	}
	if m.vals == nil {
		m.vals = map[string][]byte{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	m.vals[key] = raw
	return nil
}

func TestExternalAgentOriginStorePersistsAndFailsClosed(t *testing.T) {
	ctx := context.Background()
	st := &memExtOriginStore{}
	var book ExternalAgentOriginStore

	if err := book.Record(ctx, st, nil, "server", assistantwire.AgentExternalOriginParams{
		MachineID: "server",
		SessionID: "ag-ext-1",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext_bot",
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	// Must persist under assistant.external_agent_origins without touching assistant.origins.
	if _, polluted := st.vals["assistant.origins"]; polluted {
		t.Fatal("external agent origin must NOT pollute assistant.origins")
	}

	// Reload in a fresh store instance (simulating manager restart).
	var reloaded ExternalAgentOriginStore
	role, ext, external, err := reloaded.Lookup(ctx, st, nil, "server", "ag-ext-1", func(a, b string) bool { return a == b })
	if err != nil || !external || role != "extension" || ext != "ext_bot" {
		t.Fatalf("reloaded Lookup = (%q, %q, %v, %v), want (extension, ext_bot, true, nil)", role, ext, external, err)
	}
	if _, _, external, err := reloaded.Lookup(ctx, st, nil, "server", "ag-owner", func(a, b string) bool { return a == b }); err != nil || external {
		t.Fatalf("ordinary Agent Lookup = (%v, %v), want (false, nil)", external, err)
	}

	// Unreadable store must return an error so security gates fail closed.
	var broken ExternalAgentOriginStore
	if _, _, _, err := broken.Lookup(ctx, &memExtOriginStore{err: errors.New("db down")}, nil, "server", "ag-owner", nil); err == nil {
		t.Fatal("expected fail-closed error when external origin store cannot be read")
	}
}

func TestExternalAgentOriginStorePreservesDirectSessionOriginAndOverlaysViews(t *testing.T) {
	ctx := context.Background()
	st := &memExtOriginStore{}
	var book ExternalAgentOriginStore

	if err := book.Record(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "direct-lark-1",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "chat-bridge",
		Origin:    "lark_agent",
		OriginRef: "chat-bridge",
	}); err != nil {
		t.Fatalf("Record start: %v", err)
	}
	// A subsequent extension resume without an explicit origin must preserve the recorded origin.
	if err := book.Record(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "direct-lark-1",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "chat-bridge",
	}); err != nil {
		t.Fatalf("Record resume: %v", err)
	}

	var reloaded ExternalAgentOriginStore
	views := map[string]*assistantwire.SessionView{
		"existing-asst": {MachineID: "box", SessionID: "existing-asst", Origin: "task", OriginRef: "t1"},
	}
	if ok := reloaded.OverlaySessionViews(ctx, st, nil, views, func(a, b string) bool { return a == b }); !ok {
		t.Fatal("OverlaySessionViews failed")
	}
	v := views["direct-lark-1"]
	if v == nil || v.Origin != "lark_agent" || v.OriginRef != "chat-bridge" || v.OpenedBy != "chat-bridge" || v.MachineID != "box" {
		t.Fatalf("overlaid view = %+v", v)
	}
	if views["existing-asst"].Origin != "task" {
		t.Fatalf("existing assistant origin overwritten: %+v", views["existing-asst"])
	}
}

func TestExternalAgentOriginStoreImmutableCreatorAndWriteFailureSafety(t *testing.T) {
	ctx := context.Background()
	st := &memExtOriginStore{}
	var book ExternalAgentOriginStore

	// Extension A creates a session.
	resA, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "sess-a",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-a",
		Origin:    "lark_agent",
		OriginRef: "ext-a",
	})
	if err != nil || resA.Origin != "lark_agent" || resA.OriginRef != "ext-a" || resA.OpenedBy != "ext-a" {
		t.Fatalf("Record ext-a create = (%+v, %v)", resA, err)
	}
	// Extension B resumes the same session; immutable creator provenance MUST NOT change, and
	// authoritative result still reports Ext A.
	resB, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "sess-a",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-b",
		Origin:    "extension",
		OriginRef: "ext-b",
		Resume:    true,
	})
	if err != nil || resB.Origin != "lark_agent" || resB.OriginRef != "ext-a" || resB.OpenedBy != "ext-a" {
		t.Fatalf("Record ext-b resume = (%+v, %v), want immutable ext-a", resB, err)
	}
	// A roleScoped resume MUST NOT overwrite Role="extension" to "scoped".
	if _, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "sess-a",
		Role:      assistantwire.AgentExternalRoleScoped,
		Resume:    true,
	}); err != nil {
		t.Fatalf("Record scoped resume: %v", err)
	}
	if role, ext, external, err := book.Lookup(ctx, st, nil, "box", "sess-a", nil); err != nil || !external || role != "extension" || ext != "ext-a" {
		t.Fatalf("Lookup after scoped resume = (%q, %q, %v, %v), want (extension, ext-a, true, nil)", role, ext, external, err)
	}

	// A fresh resume of an owner session (prev == nil, Resume == true) must create NO entry at all.
	resOwner, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "owner-sess",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-b",
		Origin:    "extension",
		OriginRef: "ext-b",
		Resume:    true,
	})
	if err != nil || resOwner.Origin != "" || resOwner.OpenedBy != "" {
		t.Fatalf("Record owner resume = (%+v, %v), want empty", resOwner, err)
	}
	if role, ext, external, err := book.Lookup(ctx, st, nil, "box", "owner-sess", nil); err != nil || external || role != "" || ext != "" {
		t.Fatalf("extension resume of owner session hijacked Lookup = (%q, %q, %v, %v)", role, ext, external, err)
	}

	// Cross-machine view protection: a pre-existing title-only view on machine-a MUST NOT receive
	// OpenedBy/Origin from an external session with the same ID on machine-b, and cross-machine
	// external collisions with the same SessionID are refused.
	if err := book.Record(ctx, st, nil, "mac-b", assistantwire.AgentExternalOriginParams{
		MachineID: "mac-b",
		SessionID: "shared-id",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-b",
		Origin:    "extension",
		OriginRef: "ext-b",
	}); err != nil {
		t.Fatalf("Record mac-b shared-id: %v", err)
	}
	if err := book.Record(ctx, st, nil, "mac-a", assistantwire.AgentExternalOriginParams{
		MachineID: "mac-a",
		SessionID: "collide-id",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-a",
		Origin:    "extension",
		OriginRef: "ext-a",
	}); err != nil {
		t.Fatalf("Record mac-a collide-id: %v", err)
	}
	if err := book.Record(ctx, st, nil, "mac-b", assistantwire.AgentExternalOriginParams{
		MachineID: "mac-b",
		SessionID: "collide-id",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-b",
		Origin:    "extension",
		OriginRef: "ext-b",
	}); err != nil {
		t.Fatalf("Record mac-b collide-id: %v", err)
	}

	views := map[string]*assistantwire.SessionView{
		"shared-id": {MachineID: "mac-a", SessionID: "shared-id", Title: "Owner session"},
	}
	book.OverlaySessionViews(ctx, st, nil, views, func(a, b string) bool { return a == b })
	if got := views["sess-a"]; got == nil || got.Origin != "lark_agent" || got.OriginRef != "ext-a" || got.OpenedBy != "ext-a" {
		t.Fatalf("ext-b resume hijacked creator provenance: %+v", got)
	}
	if views["owner-sess"] != nil {
		t.Fatalf("resume of owner session must not overlay external origin: %+v", views["owner-sess"])
	}
	if got := views["shared-id"]; got.MachineID != "mac-a" || got.Origin != "" || got.OpenedBy != "" {
		t.Fatalf("machine-b provenance leaked onto machine-a view: %+v", got)
	}
	if views["collide-id"] != nil {
		t.Fatalf("ambiguous cross-machine collision should not overlay: %+v", views["collide-id"])
	}

	// PutSetting failure keeps pending fail-closed exclusion in Lookup (for web_publish denial)
	// WITHOUT granting opener/origin authority via OverlaySessionViews, and flushes on next success.
	st.err = errors.New("write failed")
	if _, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "sess-failed",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-a",
		Origin:    "extension",
		OriginRef: "ext-a",
		Create:    true,
	}); err == nil {
		t.Fatal("expected PutSetting error")
	}
	st.err = nil
	if role, ext, external, err := book.Lookup(ctx, st, nil, "box", "sess-failed", nil); err != nil || !external || role != "extension" || ext != "ext-a" {
		t.Fatalf("failed write must fail closed in Lookup: role=%q ext=%q external=%v err=%v", role, ext, external, err)
	}
	viewsAfterFail := map[string]*assistantwire.SessionView{}
	book.OverlaySessionViews(ctx, st, nil, viewsAfterFail, func(a, b string) bool { return a == b })
	if viewsAfterFail["sess-failed"] != nil {
		t.Fatalf("uncommitted pending record must not grant OverlaySessionViews opener authority: %+v", viewsAfterFail["sess-failed"])
	}
	// Next successful write flushes pending fail-closed records to durable storage.
	if _, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "sess-flush",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-a",
		Create:    true,
	}); err != nil {
		t.Fatalf("flush write: %v", err)
	}
	var reloadedAfterFlush ExternalAgentOriginStore
	if _, _, external, err := reloadedAfterFlush.Lookup(ctx, st, nil, "box", "sess-failed", nil); err != nil || !external {
		t.Fatalf("pending record was not durably flushed on next write: external=%v err=%v", external, err)
	}

	// Older Hub RPC omitting Create and Resume (with empty Origin) records fail-closed web_publish
	// exclusion without fabricating CreatorExt/OpenedBy authority.
	legacyRes, err := book.RecordWithResult(ctx, st, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box",
		SessionID: "legacy-hub-sess",
		Role:      assistantwire.AgentExternalRoleExtension,
		Extension: "ext-legacy",
	})
	if err != nil || legacyRes.OpenedBy != "" || legacyRes.Origin != "" {
		t.Fatalf("ambiguous legacy RPC should not grant OpenedBy: (%+v, %v)", legacyRes, err)
	}
	if _, _, external, err := book.Lookup(ctx, st, nil, "box", "legacy-hub-sess", nil); err != nil || !external {
		t.Fatalf("legacy RPC missing fail-closed Lookup: external=%v err=%v", external, err)
	}

	// Old live externally-created sessions (>90d) are NEVER pruned even past 2,048 entries.
	stMany := &memExtOriginStore{}
	seed := make(map[string]*externalAgentOriginEntry, 2050)
	oldAt := time.Now().UTC().Add(-120 * 24 * time.Hour)
	seed[externalAgentOriginKey("box", "ancient-live")] = &externalAgentOriginEntry{
		MachineID: "box", SessionID: "ancient-live", Role: assistantwire.AgentExternalRoleExtension,
		Ext: "ext-a", CreatorExt: "ext-a", Origin: "lark_agent", OriginRef: "ext-a", At: oldAt,
	}
	for i := range 2050 {
		sid := "bulk-" + strconv.Itoa(i)
		seed[externalAgentOriginKey("box", sid)] = &externalAgentOriginEntry{
			MachineID: "box", SessionID: sid, Role: assistantwire.AgentExternalRoleExtension, Ext: "ext-a", At: oldAt,
		}
	}
	rawSeed, _ := json.Marshal(seed)
	stMany.vals = map[string][]byte{externalAgentOriginsSettingKey: rawSeed}
	var bookMany ExternalAgentOriginStore
	if _, err := bookMany.RecordWithResult(ctx, stMany, nil, "box", assistantwire.AgentExternalOriginParams{
		MachineID: "box", SessionID: "brand-new", Role: assistantwire.AgentExternalRoleExtension, Extension: "ext-a", Create: true,
	}); err != nil {
		t.Fatalf("RecordWithResult over 2050 entries: %v", err)
	}
	if _, ext, external, err := bookMany.Lookup(ctx, stMany, nil, "box", "ancient-live", nil); err != nil || !external || ext != "ext-a" {
		t.Fatalf("120-day-old live provenance was pruned: ext=%q external=%v err=%v", ext, external, err)
	}
}
