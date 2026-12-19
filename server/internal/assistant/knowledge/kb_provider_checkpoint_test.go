package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// The installed import provider's checkpoint and sent markers (kb_provider.go), moved from the root package
// (#22701). Which archived lines were sent from Persona is the root's (DaySent: its sent-as-user ledger, which
// kb_sent_test.go reads on rootDayHub); here the host marks the first line of the day.

// kbCheckpointHarness wires the component on a fake host and a bound provider to a real plan on disk.
type kbCheckpointHarness struct {
	t      *testing.T
	s      *Component
	f      *fakeHub
	data   string
	e      *kb.Engine
	b      assistantwire.KBImportProvider
	caller assistantwire.KBProviderRequest
	asked  []assistantwire.KBDayParams // what DaySent was asked
}

func newKBCheckpointHarness(t *testing.T) *kbCheckpointHarness {
	t.Helper()
	f := newFakeHub()
	data := t.TempDir()
	s := kbServiceOn(t, f, newKBStore(), data, nil)
	b := assistantwire.KBImportProvider{
		Extension: "knowledge-provider", StorageID: "old-install",
		InstalledAt: time.Date(2026, 11, 1, 12, 1, 2, 123000, time.UTC),
		Connector:   "example", SourceID: "thread", FiledAs: "example",
	}
	f.mu.Lock()
	f.hello.KB = &assistantwire.KBSettings{ImportProvider: &b, History: &assistantwire.KBHistory{
		Enabled: true, Sources: []assistantwire.KBHistorySource{{Name: b.Connector.String()}},
	}}
	f.mu.Unlock()
	e := kbEng(t, s)
	caller := assistantwire.KBProviderRequest{
		Extension: b.Extension, StorageID: b.StorageID, InstalledAt: b.InstalledAt.Format(time.RFC3339Nano),
	}
	h := &kbCheckpointHarness{t: t, s: s, f: f, data: data, e: e, b: b, caller: caller}
	f.daySent = func(p assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
		h.asked = append(h.asked, p)
		msgs, _, _, err := e.Day(string(p.ID), p.Day)
		if err != nil {
			return assistantwire.KBDayResult{}, err
		}
		out := assistantwire.KBDayResult{Day: p.Day, SentOrigin: "available", Messages: msgs}
		if len(out.Messages) > 0 {
			out.Messages[0].SentBy, out.Messages[0].SentLedgerID = "assistant", 7
		}
		return out, nil
	}
	return h
}

// archiveSentDay archives two lines of yesterday in the bound chat (example-thread) and gives the day.
func (h *kbCheckpointHarness) archiveSentDay() string {
	h.t.Helper()
	chat := &kb.Chat{ID: "example-thread", Source: "example", SourceID: "thread", Name: "Example"}
	if err := h.e.Store.PutChat(chat); err != nil {
		h.t.Fatal(err)
	}
	y := time.Now().In(h.e.Store.Zone()).AddDate(0, 0, -1)
	at := time.Date(y.Year(), y.Month(), y.Day(), 12, 0, 0, 0, h.e.Store.Zone())
	// i18n-ignore: the archive's canonical owner label
	owner := "我"
	if err := h.e.Store.AppendMessages(chat, []kb.Line{{At: at, Sender: owner, Text: "sent from Persona"}, {At: at.Add(time.Minute), Sender: owner, Text: "typed by hand"}}); err != nil {
		h.t.Fatal(err)
	}
	return at.Format(time.DateOnly)
}

// writeApprovedPlan writes an approved plan listing the bound chat with the selection's current reads.
func (h *kbCheckpointHarness) writeApprovedPlan(chats []connectorwire.HistoryChat, at time.Time) {
	h.t.Helper()
	p := kb.NewHistoryPlan(h.b.Connector.String())
	if err := p.Regenerate(chats, at); err != nil {
		h.t.Fatal(err)
	}
	if _, _, err := h.e.ApproveHistory(p, at); err != nil {
		h.t.Fatal(err)
	}
}

func (h *kbCheckpointHarness) rpc(method string, params string) (any, error) {
	h.t.Helper()
	who := h.caller
	if err := json.Unmarshal([]byte(params), &who.Params); err != nil {
		h.t.Fatal(err)
	}
	raw, err := json.Marshal(who)
	if err != nil {
		h.t.Fatal(err)
	}
	out, handled, err := h.s.RPCRequest(context.Background(), method, raw)
	if !handled {
		h.t.Fatalf("unhandled %s", method)
	}
	return out, err
}

// K2: kb.import_checkpoint is answered by the core consent slice with the knowledge-history module absent (UI nil,
// as persona_core_only / persona_without_knowledge_history and a switched-off module have it), for an import the host
// still holds on disk. The markers call still requires the built-in module seam and reuses the core checkpoint.
func TestKBProviderCheckpointCoreOwnedWithoutModule(t *testing.T) {
	h := newKBCheckpointHarness(t)
	day := h.archiveSentDay()
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Name: "Example", Kind: "dm"}}, time.Now().UTC())

	// Module absent: the checkpoint RPC still succeeds from the host-held plan.
	out, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
	if err != nil {
		t.Fatalf("checkpoint without module: %v", err)
	}
	cp, ok := out.(wire.KBImportCheckpointResult)
	if !ok || cp.State != "pending" || len(cp.Approval) != 64 {
		t.Fatalf("checkpoint %+v ok=%v", out, ok)
	}

	// Binding mismatches and disabled settings still deny before the projection.
	for _, tc := range []struct {
		name string
		edit func(*assistantwire.KBProviderRequest)
	}{
		{"another extension", func(r *assistantwire.KBProviderRequest) { r.Extension = "unselected" }},
		{"different storage", func(r *assistantwire.KBProviderRequest) { r.StorageID = "other" }},
		{"new installation", func(r *assistantwire.KBProviderRequest) {
			r.InstalledAt = h.b.InstalledAt.Add(time.Microsecond).Format(time.RFC3339Nano)
		}},
		{"invalid installation time", func(r *assistantwire.KBProviderRequest) { r.InstalledAt = "unknown" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := h.caller
			tc.edit(&other)
			raw, _ := json.Marshal(other)
			result, handled, err := h.s.RPCRequest(context.Background(), assistantwire.MethodKBProviderCheckpoint, raw)
			if !handled {
				t.Fatal("unhandled")
			}
			requireKBProviderRPCError(t, result, err, "permission_denied", "knowledge import selection unavailable")
		})
	}
	history := h.f.hello.KB.History
	for _, cfg := range []*assistantwire.KBSettings{
		{Off: true, ImportProvider: &h.b, History: history},
		{ImportProvider: &h.b},
		{History: history},
	} {
		h.f.mu.Lock()
		h.f.hello.KB = cfg
		h.f.mu.Unlock()
		_, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
		requireKBProviderRPCError(t, nil, err, "permission_denied", "knowledge import selection unavailable")
	}
	h.f.mu.Lock()
	h.f.hello.KB = &assistantwire.KBSettings{ImportProvider: &h.b, History: history}
	h.f.mu.Unlock()

	// Markers: without the module seam they are denied.
	params := fmt.Sprintf(`{"day":%q,"approval":%q,"after":0}`, day, cp.Approval)
	if _, err := h.rpc(assistantwire.MethodKBProviderSentMarkers, params); err == nil {
		t.Fatal("sent markers without the module")
	}
	// The module seam is present (a non-nil fake; no methods are called), the approval matches and the day has the
	// line the host marked.
	h.s.ui = stubUI{}
	out, err = h.rpc(assistantwire.MethodKBProviderSentMarkers, params)
	if err != nil {
		t.Fatalf("sent markers: %v", err)
	}
	page, ok := out.(wire.KBSentMarkersResult)
	if !ok || len(page.Markers) != 1 || page.Markers[0].SentBy != "assistant" {
		t.Fatalf("markers %+v ok=%v", out, ok)
	}
	if len(h.asked) != 1 || h.asked[0].ID != "example-thread" || h.asked[0].Day != day {
		t.Fatalf("the host was asked for %+v", h.asked)
	}
}

// The projection withholds the checkpoint while STOP is present and for an ambiguous archive identity.
func TestHistoryCheckpointProjectionGates(t *testing.T) {
	h := newKBCheckpointHarness(t)
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Name: "Example", Kind: "dm"}}, time.Now().UTC())
	cfg := h.f.hello.KB.History
	now := time.Now()
	if cp, ok := lookupHistoryCheckpoint(h.e, cfg, h.b, "", now); !ok || cp.State != "pending" || len(cp.Approval) != 64 {
		t.Fatalf("pending projection %+v ok=%v", cp, ok)
	}
	if err := kb.WriteHistoryStop(h.data, assistantwire.KBHistoryStop{Code: "asked", By: "tool"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupHistoryCheckpoint(h.e, cfg, h.b, "", now); ok {
		t.Fatal("STOP must withdraw the projection")
	}
	if err := kb.RemoveHistoryStop(h.data); err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupHistoryCheckpoint(h.e, cfg, h.b, "1900-01-01", now); ok {
		t.Fatal("a day outside retention must withhold the projection")
	}
	// A conflicting canonical archive identity withholds it.
	chatID := kb.ChatID(h.b.FiledAs, string(h.b.SourceID))
	if err := h.e.Store.PutChat(&kb.Chat{ID: chatID, Source: h.b.FiledAs, SourceID: "other-thread", Kind: "dm"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupHistoryCheckpoint(h.e, cfg, h.b, "", now); ok {
		t.Fatal("ambiguous archive identity must withhold the projection")
	}
}

// Removing the source need not change the provider's installation or turn off history.
func TestKBProviderSourceRemovedDuringCheckpoint(t *testing.T) {
	h := newKBCheckpointHarness(t)
	h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Kind: "dm"}}, time.Now().UTC())
	selection := h.e.Selection
	h.e.Selection = func() *kb.Selection {
		h.f.mu.Lock()
		h.f.hello.KB = &assistantwire.KBSettings{ImportProvider: &h.b, History: &assistantwire.KBHistory{Enabled: true}}
		h.f.mu.Unlock()
		return selection()
	}
	out, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
	requireKBProviderRPCError(t, out, err, "permission_denied", "knowledge import selection unavailable")
}

func TestKBProviderMarkerPages(t *testing.T) {
	h := newKBCheckpointHarness(t)
	h.s.ui = stubUI{}
	day := h.archiveSentDay()
	list := []connectorwire.HistoryChat{{ID: "thread", Kind: "dm"}}
	at := time.Now().UTC()
	h.writeApprovedPlan(list, at)
	checkpoint := func() wire.KBImportCheckpointResult {
		t.Helper()
		out, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		return out.(wire.KBImportCheckpointResult)
	}
	cp := checkpoint()
	sel, ret := h.e.HistorySelection()
	need := sel.HistoryNeed(ret, "example", kb.HistoryChatFacts("example", list[0]))
	st := kb.HistoryState{Source: "example", Plan: &need, State: kb.HistoryRunning, Cursor: "legacy/page+2", Read: 17, Written: 12}
	if err := h.e.Store.PutHistoryState("example-thread", st); err != nil {
		t.Fatal(err)
	}
	if got := checkpoint(); got.Approval != cp.Approval || got.Read != 17 || got.Written != 12 {
		t.Fatalf("progress changed the approval or lost legacy counters: %+v", got)
	}
	ledger := h.f.daySent
	h.f.daySent = func(p assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
		result, err := ledger(p)
		result.Messages = nil
		for n := 1; n <= 101; n++ {
			result.Messages = append(result.Messages, kb.DayMessage{N: 2 * n, SentBy: "assistant"})
		}
		return result, err
	}
	read := func(after int) wire.KBSentMarkersResult {
		t.Helper()
		out, err := h.rpc(assistantwire.MethodKBProviderSentMarkers, fmt.Sprintf(`{"day":%q,"approval":%q,"after":%d}`, day, cp.Approval, after))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(out)
		if err != nil || wire.ValidateResult("kb.sent_markers", raw) != nil {
			t.Fatalf("invalid public page: %s, %v", raw, err)
		}
		return out.(wire.KBSentMarkersResult)
	}
	first := read(0)
	if len(first.Markers) != 100 || first.Markers[0].N != 2 || first.NextAfter != 200 {
		t.Fatalf("first page %+v", first)
	}
	for range 2 {
		page := read(first.NextAfter)
		if len(page.Markers) != 1 || page.Markers[0].N != 202 || page.NextAfter != 0 {
			t.Fatalf("last page %+v", page)
		}
	}
	h.writeApprovedPlan(list, at.Add(time.Minute))
	out, err := h.rpc(assistantwire.MethodKBProviderSentMarkers, fmt.Sprintf(`{"day":%q,"approval":%q,"after":200}`, day, cp.Approval))
	requireKBProviderRPCError(t, out, err, "permission_denied", "knowledge import selection unavailable")
	if len(h.asked) != 3 || checkpoint().Approval == cp.Approval {
		t.Fatalf("stale approval reached the ledger or survived reapproval: %d calls", len(h.asked))
	}
	got, ok, err := h.e.Store.HistoryState("example-thread")
	if err != nil || !ok || got.Cursor != st.Cursor || got.Read != st.Read || got.Written != st.Written {
		t.Fatalf("provider read moved the import: %+v, %v", got, err)
	}
}

func TestKBProviderRechecksMarkerAccessAfterLedger(t *testing.T) {
	for _, change := range []string{"source removed", "read only", "shorter retention", "STOP", "new approval", "importer removed"} {
		t.Run(change, func(t *testing.T) {
			h := newKBCheckpointHarness(t)
			h.s.ui = stubUI{}
			day := h.archiveSentDay()
			at := time.Now().UTC()
			list := []connectorwire.HistoryChat{{ID: "thread", Kind: "dm"}}
			h.writeApprovedPlan(list, at)
			out, err := h.rpc(assistantwire.MethodKBProviderCheckpoint, `{}`)
			if err != nil {
				t.Fatal(err)
			}
			approval := out.(wire.KBImportCheckpointResult).Approval
			ledger := h.f.daySent
			h.f.daySent = func(p assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
				result, err := ledger(p)
				switch change {
				case "importer removed":
					h.s.ui = nil
				case "source removed", "read only", "shorter retention":
					h.f.mu.Lock()
					set := *h.f.hello.KB
					switch change {
					case "source removed":
						set.History = &assistantwire.KBHistory{Enabled: true}
					case "shorter retention":
						set.TextDays = 1
					case "read only":
						set.ReadOnly = true
					}
					h.f.hello.KB = &set
					h.f.mu.Unlock()
				case "STOP":
					if err := kb.WriteHistoryStop(h.data, assistantwire.KBHistoryStop{Code: "asked", By: "tool"}); err != nil {
						t.Fatal(err)
					}
				case "new approval":
					h.writeApprovedPlan(list, at.Add(time.Minute))
				}
				return result, err
			}
			out, err = h.rpc(assistantwire.MethodKBProviderSentMarkers, fmt.Sprintf(`{"day":%q,"approval":%q}`, day, approval))
			requireKBProviderRPCError(t, out, err, "permission_denied", "knowledge import selection unavailable")
			if len(h.asked) != 1 {
				t.Fatalf("ledger calls: %v", h.asked)
			}
		})
	}
}
