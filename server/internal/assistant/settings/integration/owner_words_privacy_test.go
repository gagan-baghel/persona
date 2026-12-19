package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/modruntime"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/progresstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type wordsHost struct {
	*progresstest.Host
	store  *db.DB
	models atomic.Int32
}

func (h *wordsHost) Store() platform.Store { return h.store }

func (h *wordsHost) PurposeModel(string) *ai.Client {
	h.models.Add(1)
	return nil
}

func newWordsHost(t *testing.T) *wordsHost {
	t.Helper()
	h := progresstest.New(platformtest.NewBase(t), &ownerwordstest.Store{})
	h.SetTriageSetting("true")
	return &wordsHost{Host: h, store: moduleSettingsStore(t)}
}

// The index and backfill both consult the manager's origin and guest books.
// A meeting room is the owner's conversation, unlike a guest answering for them.
func TestOwnerWordsSourcePrivacy(t *testing.T) {
	h := newWordsHost(t)
	ctx, st := t.Context(), h.store
	if err := st.PutSetting(ctx, "assistant.origins", map[string]db.ConversationOrigin{
		"relay": {Origin: "extension"}, "opened": {Origin: "user", Ext: "example"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.guests", json.RawMessage(`{"guest":{},"group":{"kind":"bot_group"},"room":{"kind":"meeting"}}`)); err != nil {
		t.Fatal(err)
	}
	words := ownerwords.New(h)
	at := time.Now().UTC().Truncate(time.Second)
	q := modapi.OwnerUtteranceQuery{Since: at, Until: at.Add(time.Hour), Limit: 10}
	for _, id := range []string{"owner", "relay", "opened", "guest", "group", "room"} {
		rows := []db.SearchItemRow{{Seq: 1, ItemID: "message", Role: "user", TS: at, Body: "Check the itinerary", Folded: "check the itinerary"}}
		if err := st.PutSearchItems(ctx, "hub", id, "history", 1, rows, false); err != nil {
			t.Fatal(err)
		}
		words.ConversationLines(ctx, proto.Session{MachineID: "hub", SessionID: id}, func() string { return id }, rows, nil, at)
	}
	check := func(want ...string) {
		t.Helper()
		page, err := words.Port().OwnerUtterances(ctx, q)
		var got []string
		for _, line := range page.Utterances {
			got = append(got, string(line.Session))
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("queued sessions %v, %v, want %v", got, err, want)
		}
	}
	check("owner", "room")
	if err := st.PutConversationDeletion(ctx, "hub", "owner", json.RawMessage(`{"session_id":"owner"}`)); err != nil {
		t.Fatal(err)
	}
	if err := words.DropConversation(ctx, "hub", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := ownerwords.Backfill(ctx, st, q.Since, q.Until, false, 0, io.Discard); err != nil {
		t.Fatal(err)
	}
	check("room")
}

func workspaceModules() []modapi.Module {
	mods := []modapi.Module{}
	for _, m := range kernel.Builtin() {
		if m.Info().ID == "task-workspace" {
			mods = append(mods, m)
		}
	}
	return mods
}

// Run this in the default build and both builds without Task Workspace.
// Keep a real pending line and the opt-in on, so an accidental round has work.
func TestOwnerWordsWorkspaceOff(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	h := newWordsHost(t)
	port := ownerwords.NewPort(h, nil)
	mods := workspaceModules()
	var r modruntime.Runtime
	r.Load(mods, nil, modapi.Ports{OwnerUtterances: port, Prompts: workspacePrompts{}}, nil,
		func(_ string, handler http.HandlerFunc) http.HandlerFunc { return handler }, t.Logf)
	stop := r.StartJobs(ctx, make(chan struct{}), func(context.Context) {})
	defer stop()
	if len(mods) != 0 {
		k := r.Current().Kernel()
		tool, ok := k.MCPTool("workspace_progress")
		if !ok || len(k.BackgroundJobs()) != 2 {
			t.Fatal("missing workspace tools or jobs before unload")
		}
		// Wait for an actual main-chat start so refusals below cannot
		// pass just because the job has not started yet.
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			_, err := tool.Run(ctx, modapi.ToolCall{Machine: "mac-hub", Session: "main-1"})
			if err == nil {
				break
			}
			if !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
				t.Fatal(err)
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatal("progress loop did not start")
			}
		}
		// The full-device route and the main conversation are separate authorities.
		for _, caller := range []modapi.ToolCall{{}, {Machine: "mac-hub", Session: "other-space"}, {Machine: "other", Session: "main-1"}} {
			if result, err := tool.Run(ctx, caller); err == nil || result.Text != "" {
				t.Fatalf("start allowed for %+v", caller)
			}
		}
		if err := r.Publish(settings.ModuleSwitch{Disabled: []string{"task-workspace"}}, func(bool) {}); err != nil {
			t.Fatal(err)
		}
	}
	k := r.Current().Kernel()
	if len(k.BackgroundJobs()) != 0 || len(k.MCPTools()) != 0 || len(r.Current().Routes()) != 0 {
		t.Fatal("unloaded workspace contributed jobs, tools or routes")
	}
	state := func() string {
		t.Helper()
		var raw json.RawMessage
		if _, err := h.store.Setting(ctx, "assistant.owner_words_progress", &raw); err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	before, models := state(), h.models.Load()
	at := time.Now().UTC().Truncate(time.Second)
	if ok, err := h.store.PutOwnerUtterance(ctx, db.OwnerUtteranceRow{MachineID: "hub", SessionID: "owner", ItemID: "line", Text: "Check the itinerary",
		Channel: db.UtteranceChannelPersona, Source: db.UtteranceSourceOwnerApp, At: at}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	p := k.OwnerWordsProgress()
	p.Presence(at, modapi.OwnerPresenceOffline)
	p.Presence(at.Add(3*time.Hour), modapi.OwnerPresenceOnline)
	if _, err := p.Start(ctx, nil); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
		t.Errorf("progress: %v", err)
	}
	if _, err := port.TriageOwnerUtterances(ctx); !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
		t.Errorf("triage: %v", err)
	}
	if _, err := port.TriageOwnerUtteranceWindow(ctx, modapi.OwnerUtteranceWindow{Since: at, Until: at.Add(time.Hour)}); !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
		t.Errorf("window: %v", err)
	}
	if n, err := h.store.PendingOwnerUtteranceCount(ctx, at); n != 1 || err != nil {
		t.Errorf("pending: %d, %v", n, err)
	}
	if state() != before || h.models.Load() != models || len(h.Conversations()) != 0 {
		t.Errorf("progress activity after unload: models=%d conversations=%d", h.models.Load(), len(h.Conversations()))
	}
}

func TestOwnerWordsWorkspaceRoutes(t *testing.T) {
	h := newWordsHost(t)
	mods := workspaceModules()
	s := assistant.New(assistant.Options{Hub: ownerWordsSettingsHub{}, Store: h.Store, Modules: mods, Logf: t.Logf})
	at := time.Now().UTC().Truncate(time.Second)
	if ok, err := h.store.PutOwnerUtterance(t.Context(), db.OwnerUtteranceRow{MachineID: "hub", SessionID: "owner", ItemID: "line", Text: "Check the itinerary", At: at, Channel: db.UtteranceChannelPersona, Source: db.UtteranceSourceOwnerApp}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	q := modapi.OwnerUtteranceQuery{Since: at, Until: at.Add(time.Hour), Limit: 1}
	port := ownerwords.New(h).Port()
	page, err := port.OwnerUtterances(t.Context(), q)
	if err != nil || len(page.Utterances) != 1 {
		t.Fatal(page, err)
	}
	body := `{"line":"` + string(page.Utterances[0].ID) + `","verdict":"not_task"}`
	request := func(role, manager, route string, want int) {
		t.Helper()
		method, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, modapi.TaskWorkspacePath+path, strings.NewReader(body))
		r.Header.Set(assistant.RoleHeader, role)
		r.Header.Set(assistantwire.ManagerHeader, manager)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s as %s on %s = %d %s, want %d", route, role, manager, w.Code, w.Body, want)
		}
	}
	const correct = "POST /triage/corrections"
	for _, route := range []string{"GET /triage/window?rows=1", "POST /triage/window", correct, "POST /progress"} {
		if len(mods) == 0 {
			request("full", assistantwire.AssistantID, route, http.StatusNotFound)
			continue
		}
		for _, role := range []string{"readonly", "answer", "guest", "extension"} {
			request(role, assistantwire.AssistantID, route, http.StatusForbidden)
		}
		request("full", "another-manager", route, http.StatusForbidden)
	}
	if n, err := h.store.PendingOwnerUtteranceCount(t.Context(), at); n != 1 || err != nil {
		t.Fatalf("denied request changed queue: %d, %v", n, err)
	}
	if len(mods) > 0 {
		request("full", assistantwire.AssistantID, correct, http.StatusOK)
		if n, err := h.store.PendingOwnerUtteranceCount(t.Context(), at); n != 0 || err != nil {
			t.Fatalf("owner correction: %d, %v", n, err)
		}
	}
}

// A work event can outlive its deleted conversation. It must neither appear in
// the preview nor block another machine's live session with the same name.
func TestOwnerWordsBackfillSkipsDeletedSources(t *testing.T) {
	ctx, st := t.Context(), moduleSettingsStore(t)
	at := time.Now().UTC().Truncate(time.Second)
	for i, machine := range []string{"old", "live"} {
		if err := st.AddWorkEvent(ctx, db.WorkEvent{MachineID: machine, SessionID: "shared", At: at.Add(time.Duration(i) * time.Second),
			Kind: source.OwnerInputEvent, Detail: map[string]any{"text": "Review the " + machine + " itinerary."}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutConversationDeletion(ctx, "old", "shared", json.RawMessage(`{"session_id":"shared"}`)); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false, false} {
		var out bytes.Buffer
		if err := ownerwords.Backfill(ctx, st, at, at.Add(time.Minute), dry, 10, &out); err != nil {
			t.Fatalf("dry=%t: %v", dry, err)
		}
		if strings.Contains(out.String(), "old itinerary") || !strings.Contains(out.String(), "live itinerary") {
			t.Errorf("dry=%t: unexpected backfill sample: %s", dry, out.String())
		}
		rows, err := st.OwnerUtterances(ctx, db.OwnerUtteranceQuery{Since: at, Until: at.Add(time.Minute), Limit: 10})
		if err != nil || dry && len(rows) != 0 || !dry && (len(rows) != 1 || rows[0].MachineID != "live") {
			t.Fatalf("dry=%t: queue after backfill: %+v, %v", dry, rows, err)
		}
	}
}
