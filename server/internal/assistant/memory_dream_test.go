package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorydream"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func memoryDreamMessages(items []proto.Item, after int) ([]string, int) {
	messages, _, seq := memorydream.Messages(items, after, memoryDreamUserText)
	return messages, seq
}

func TestMemoryDreamUsesOnlyNewUserText(t *testing.T) {
	const legacyWake = "⏰（Persona 叫醒你，第 1 次）你上一轮停下时说在等「检查完成」" // i18n-ignore: legacy injected prompt
	items := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "older"},
		{Seq: 2, Role: "user", Kind: proto.KindText, Text: "first"},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "automation", Source: &proto.MessageSource{Kind: proto.SourceConversation}},
		{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "reply"},
		{Seq: 5, Role: "user", Kind: proto.KindText, Text: "tool result", ToolUseID: "tool"},
		{Seq: 6, Role: "user", Kind: proto.KindText, Text: "second"},
		{Seq: 7, Role: "user", Kind: proto.KindText, Text: "truncated", FullSize: 42},
		{Seq: 8, Role: "user", Kind: proto.KindText, Text: legacyWake, ClientMsgID: "typed-by-user"},
		{Seq: 9, Role: "user", Kind: proto.KindText, Text: "new wake-up text", Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "wake"}},
		{Seq: 10, Role: "user", Kind: proto.KindText, Text: legacyWake},
		{Seq: 11, Role: "user", Kind: proto.KindText, Text: "relayed from another chat", From: "worker"},
	}
	messages, seq := memoryDreamMessages(items, 1)
	if !reflect.DeepEqual(messages, []string{"first", "second", legacyWake}) || seq != 8 {
		t.Fatalf("messages = %q, seq = %d", messages, seq)
	}
}

type dreamTestHub struct {
	Hub        Hub
	reads      int
	writeReply func(op, id string) (json.RawMessage, error)
	writes     []struct {
		Cwd     string
		Content string
	}
}

func (h *dreamTestHub) deviceCall(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
	if p.Method != DeviceAssistantMemory {
		return h.Hub.DeviceCall(ctx, p)
	}
	var op struct {
		Op      string
		Cwd     string
		Content string
		ID      string `json:"operation_id"`
	}
	if err := json.Unmarshal(p.Params, &op); err != nil {
		return nil, err
	}
	if op.Op == "dream-read" {
		h.reads++
		return json.RawMessage(`{"note":null,"index":"","transactional":true,"revision":"initial"}`), nil
	}
	h.writes = append(h.writes, struct {
		Cwd     string
		Content string
	}{op.Cwd, op.Content})
	if h.writeReply != nil {
		return h.writeReply(op.Op, op.ID)
	}
	return json.RawMessage(`{"state":"applied"}`), nil
}

func TestMemoryDreamProcessesIdleMainOnce(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.devices = []Device{{ID: "server", Online: true, Home: "/home/example"}}
	f.sessions["server"] = []proto.Session{{SessionID: "main", Assistant: true, Status: proto.StatusDone}}
	f.items = []proto.Item{{Seq: 6, Role: "user", Kind: proto.KindText, Text: "Automated reminder", Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "wake"}}}
	f.judge = `{"body":"Prefers tea."}`
	h := &dreamTestHub{Hub: f}
	st := &memStore{}
	s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MainMachineID, v.MachineID = "main", "server", "server"
	})
	s.memoryDreams().DreamPreferencesNow(ctx)
	if f.judged != 0 {
		t.Fatal("disabled dreaming called the model")
	}
	f.mu.Lock()
	f.hello.Assistant.MemoryDreaming = true
	f.mu.Unlock()
	s.memoryDreams().DreamPreferencesNow(ctx)
	if f.judged != 0 || len(h.writes) != 0 {
		t.Fatal("a transcript with only injected text triggered memory dreaming")
	}
	f.items = append(f.items, proto.Item{Seq: 7, Role: "user", Kind: proto.KindText, Text: "I always prefer tea."})
	s.memoryDreams().DreamPreferencesNow(ctx)
	s.memoryDreams().DreamPreferencesNow(ctx)
	calls := f.judged
	if calls != 1 || len(h.writes) != 1 || h.writes[0].Content != "Prefers tea." || h.writes[0].Cwd == "" {
		t.Fatalf("model calls = %d, writes = %+v", calls, h.writes)
	}
}

func TestMemoryDreamSettingsPrecedenceAndMidFlightAbort(t *testing.T) {
	ctx := t.Context()
	setup := func(t *testing.T, on bool, init func(*fakeHub, *memStore)) (*Service, *fakeHub, *dreamTestHub, *memStore) {
		t.Helper()
		f := newFakeHub().withMachine()
		f.devices = []Device{{ID: "server", Online: true, Home: "/home/example"}}
		f.sessions["server"] = []proto.Session{{SessionID: "main", Assistant: true, Status: proto.StatusDone}}
		f.items = []proto.Item{{Seq: 7, Role: "user", Kind: proto.KindText, Text: "I always prefer tea."}}
		h, st := &dreamTestHub{Hub: f}, &memStore{}
		if init != nil {
			init(f, st)
		}
		s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
		setSettings(t, s, func(v *Settings) {
			v.Main, v.MainMachineID, v.MachineID, v.MemoryDreaming = "main", "server", "server", &on
		})
		return s, f, h, st
	}
	disableOnJudge := func(t *testing.T, s *Service, reply string) func(string) string {
		return func(string) string {
			if _, err := s.updateSettings(context.Background(), func(v *Settings) error { off := false; v.MemoryDreaming = &off; return nil }); err != nil {
				t.Errorf("updateSettings: %v", err)
			}
			return reply
		}
	}
	progressSeq := func(t *testing.T, st *memStore) int {
		var progress memorydream.Progress
		if _, err := st.Setting(ctx, memorydream.ProgressKey, &progress); err != nil {
			t.Fatal(err)
		}
		return progress.Seq
	}

	t.Run("saved setting true enables dreaming without manager.json", func(t *testing.T) {
		s, f, h, _ := setup(t, true, func(f *fakeHub, _ *memStore) { f.judge = `{"body":"Prefers tea."}` })
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 1 || len(h.writes) != 1 || h.writes[0].Content != "Prefers tea." {
			t.Fatalf("model calls = %d, writes = %+v", f.judged, h.writes)
		}
	})
	t.Run("saved setting false overrides manager.json true", func(t *testing.T) {
		s, f, h, _ := setup(t, false, func(f *fakeHub, _ *memStore) {
			f.hello.Assistant.MemoryDreaming = true
			f.judge = `{"body":"Prefers tea."}`
		})
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 0 || len(h.writes) != 0 {
			t.Fatalf("saved false still ran dreaming: model calls = %d, writes = %+v", f.judged, h.writes)
		}
	})
	t.Run("turning off mid-flight aborts dream-write and skips checkpoint", func(t *testing.T) {
		s, f, h, st := setup(t, true, nil)
		f.judgeBy = disableOnJudge(t, s, `{"body":"Prefers tea."}`)
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 1 || len(h.writes) != 0 {
			t.Fatalf("aborted pass wrote memory: model calls = %d, writes = %+v", f.judged, h.writes)
		}
		if seq := progressSeq(t, st); seq != 0 {
			t.Fatalf("aborted pass advanced checkpoint to %d", seq)
		}
	})
	t.Run("turning off mid-flight with empty body still skips checkpoint", func(t *testing.T) {
		s, f, h, st := setup(t, true, func(_ *fakeHub, st *memStore) {
			if err := st.PutSetting(ctx, memorydream.ProgressKey, memorydream.Progress{Machine: "server", Session: "main", Seq: 3}); err != nil {
				t.Fatal(err)
			}
		})
		f.judgeBy = disableOnJudge(t, s, `{"body":""}`)
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 1 || len(h.writes) != 0 {
			t.Fatalf("aborted empty-body pass unexpected: model calls = %d, writes = %+v", f.judged, h.writes)
		}
		if seq := progressSeq(t, st); seq != 3 {
			t.Fatalf("aborted empty-body pass advanced checkpoint from 3 to %d", seq)
		}
	})
	t.Run("mid-flight standby skips write and checkpoint", func(t *testing.T) {
		s, f, h, st := setup(t, true, nil)
		f.judgeBy = func(string) string {
			f.setHello(func(h *Hello) { h.Assistant.Standby = true })
			return `{"body":"Prefers tea."}`
		}
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 1 || len(h.writes) != 0 {
			t.Fatalf("mid-flight standby wrote memory: model calls = %d, writes = %+v", f.judged, h.writes)
		}
		if seq := progressSeq(t, st); seq != 0 {
			t.Fatalf("mid-flight standby advanced checkpoint to %d", seq)
		}
	})
	t.Run("standby instance stays off even when saved setting is true", func(t *testing.T) {
		s, f, h, _ := setup(t, true, func(f *fakeHub, _ *memStore) {
			f.hello.Assistant.Standby = true
			f.judge = `{"body":"Prefers tea."}`
		})
		s.memoryDreams().DreamPreferencesNow(ctx)
		if f.judged != 0 || len(h.writes) != 0 {
			t.Fatalf("standby ran dreaming: model calls = %d, writes = %+v", f.judged, h.writes)
		}
	})
}

func TestMemoryDreamSettingHTTP(t *testing.T) {
	ctx := t.Context()
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, &memStore{})
	get := func() assistantView {
		t.Helper()
		w, v := permissionSettingsRequest(t, s, http.MethodGet, "/api/v1/assistant", s.managerIdentity(), "full", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET: %d %s", w.Code, w.Body.String())
		}
		return v
	}
	if get().MemoryDreaming {
		t.Fatal("default memory_dreaming = true, want false")
	}

	// manager.json fallback applies while Settings.MemoryDreaming is nil.
	f.setHello(func(h *Hello) { h.Assistant.MemoryDreaming = true })
	if !get().MemoryDreaming {
		t.Fatal("manager.json fallback did not surface in GET")
	}

	// Explicit manager target required and read-only rejected.
	if w := putAssistantSettingsReq(s, `{"memory_dreaming":false}`, false); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT without manager: %d, want 400", w.Code)
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", "other-manager", "full", `{"memory_dreaming":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("PUT wrong manager: %d, want 403", w.Code)
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "answer", `{"memory_dreaming":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("PUT read-only role: %d, want 403", w.Code)
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "full", `{"memory_dreaming":"yes"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT non-bool: %d, want 400", w.Code)
	}
	if !get().MemoryDreaming {
		t.Fatal("rejected PUT mutated memory_dreaming")
	}

	// Saved false overrides manager.json true, and saved true overrides manager.json false.
	for _, want := range []bool{false, true} {
		if !want {
			f.mu.Lock()
			f.hello.Assistant.MemoryDreaming = true
			f.mu.Unlock()
		} else {
			f.mu.Lock()
			f.hello.Assistant.MemoryDreaming = false
			f.mu.Unlock()
		}
		w, view := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "full",
			map[bool]string{false: `{"memory_dreaming":false}`, true: `{"memory_dreaming":true}`}[want])
		if w.Code != http.StatusOK || view.MemoryDreaming != want || get().MemoryDreaming != want || s.memoryDreaming(ctx) != want {
			t.Fatalf("PUT %v: code=%d view=%v get=%v effective=%v", want, w.Code, view.MemoryDreaming, get().MemoryDreaming, s.memoryDreaming(ctx))
		}
	}

	// Null or unrelated PUT leaves the saved setting untouched.
	for _, body := range []string{`{"memory_dreaming":null}`, `{"recent_task_chats":true}`} {
		w, view := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "full", body)
		if w.Code != http.StatusOK || !view.MemoryDreaming {
			t.Fatalf("PUT %s cleared memory_dreaming: %d %+v", body, w.Code, view.MemoryDreaming)
		}
	}

	// Extension role and conflicting header/query targets are rejected; ?manager= query succeeds and reload preserves saved &false.
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "extension", `{"memory_dreaming":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("PUT extension role: %d, want 403", w.Code)
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant?manager=other", s.managerIdentity(), "full", `{"memory_dreaming":false}`); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT conflicting target: %d, want 400", w.Code)
	}

	st := &memStore{}
	f2 := newFakeHub().withMachine()
	f2.hello.Assistant.MemoryDreaming = true
	s2 := newServiceOn(t, f2, st)
	r := httptest.NewRequest(http.MethodPut, "/api/v1/assistant?manager="+s2.managerIdentity(), strings.NewReader(`{"memory_dreaming":false}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	s2.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT ?manager=: %d %s", w.Code, w.Body.String())
	}
	reloaded := newServiceOn(t, f2, st)
	wr, vr := permissionSettingsRequest(t, reloaded, http.MethodGet, "/api/v1/assistant", reloaded.managerIdentity(), "full", "")
	if wr.Code != http.StatusOK || vr.MemoryDreaming {
		t.Fatalf("reloaded GET after saved false over manager.json true: code=%d got=%v, want false", wr.Code, vr.MemoryDreaming)
	}
}

func TestMemoryDreamApprovalTitleLocalized(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	var setting ownSetting
	for _, candidate := range s.ownSettings(t.Context()) {
		if candidate.Key == "assistant.memory_dreaming" {
			setting = candidate
			break
		}
	}
	if setting.Key != "assistant.memory_dreaming" {
		t.Fatal("assistant.memory_dreaming is not an own setting")
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			f.setLocale(string(lang))
			type result struct {
				out string
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := s.ownSettingAction(ctx, ToolCall{MachineID: "server", SessionID: "c1"}, setting, "set", json.RawMessage(`true`))
				done <- result{out, err}
			}()
			card, ok := awaitCard(s)
			if !ok {
				t.Fatal("no approval card")
			}
			var shown struct{ Setting string }
			if err := json.Unmarshal(card.ToolInput, &shown); err != nil {
				t.Fatal(err)
			}
			wantTitle := i18n.T(lang, "assistant-settings_tool.title_memory_dreaming")
			wantChange := i18n.T(lang, "assistant-settings_tool.change_memory_dreaming", i18n.Args{"before": i18n.T(lang, "assistant-settings_tool.off"), "after": i18n.T(lang, "assistant-settings_tool.on")})
			if shown.Setting != wantTitle || cardChange(card.Summary) != wantChange {
				t.Fatalf("title = %q (want %q), summary = %q (want %q)", shown.Setting, wantTitle, cardChange(card.Summary), wantChange)
			}
			allow := false
			raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
			if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: raw}); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-done:
				if got.err != nil || !strings.Contains(got.out, "declined") {
					t.Fatalf("declined result = %+v", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the declined setting change did not finish")
			}
		})
	}
}

func TestMemoryDreamReviewRouteRecoversLostApplyAndUndoReplies(t *testing.T) {
	ctx := t.Context()
	f := newFakeHub().withMachine()
	f.devices = []Device{{ID: "server", Online: true, Home: "/home/example"}}
	f.sessions["server"] = []proto.Session{{SessionID: "main", Assistant: true, Status: proto.StatusDone}}
	f.items = []proto.Item{{ID: "owner-message", Seq: 7, Role: "user", Kind: proto.KindText, Text: "I always prefer tea."}}
	f.judge = `{"body":"Prefers tea."}`
	st := &memStore{}
	h := &dreamTestHub{Hub: f}
	s := newServiceOnOpts(t, f, st, Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}})
	setSettings(t, s, func(v *Settings) { v.Main, v.MainMachineID, v.MachineID = "main", "server", "server" })
	read := func() map[string]any {
		t.Helper()
		code, body := serveJSON(t, s, http.MethodGet, "/api/v1/assistant/memory/dreams", "", "")
		if code != http.StatusOK {
			t.Fatalf("read: HTTP %d: %v", code, body)
		}
		return body
	}
	if got := read()["current"].(map[string]any)["state"]; got != "off" {
		t.Fatalf("initial state = %v", got)
	}
	setSettings(t, s, func(v *Settings) { on := true; v.MemoryDreaming = &on })
	var runID string
	applies, undos := 0, 0
	h.writeReply = func(op, id string) (json.RawMessage, error) {
		if runID == "" {
			runID = id
		}
		if id != runID || id == "" {
			t.Fatalf("operation ID changed on retry: %q -> %q", runID, id)
		}
		switch op {
		case "dream-apply":
			applies++
			if applies == 1 {
				return nil, errors.New("reply lost after apply")
			}
			return json.RawMessage(`{"state":"applied"}`), nil
		case "dream-undo":
			undos++
			if undos == 1 {
				return nil, errors.New("reply lost after undo")
			}
			return json.RawMessage(`{"state":"undone"}`), nil
		default:
			t.Fatalf("unexpected operation %q", op)
			return nil, nil
		}
	}
	s.memoryDreams().DreamPreferencesNow(ctx)
	if got := read()["current"].(map[string]any)["state"]; got != "running" {
		t.Fatalf("state while receipt is missing = %v", got)
	}
	var progress memorydream.Progress
	_, _ = st.Setting(ctx, memorydream.ProgressKey, &progress)
	if progress.Seq != 0 {
		t.Fatalf("checkpoint advanced before receipt: %d", progress.Seq)
	}
	s.memoryDreams().RecoverDreamRunsNow(ctx)
	s.memoryDreams().RecoverDreamRunsNow(ctx)
	last := read()["last"].(map[string]any)
	change := last["change"].(map[string]any)
	sources := change["sources"].([]any)
	href := sources[0].(map[string]any)["href"].(string)
	if last["state"] != "changed" || change["after"] != "Prefers tea." || !strings.Contains(href, "at=owner-message") {
		t.Fatalf("review = %v", last)
	}
	for _, restricted := range []struct {
		name string
		rows []proto.Session
	}{
		{"private", []proto.Session{{SessionID: "main", Assistant: true, Space: "health", Status: proto.StatusDone}}},
		{"unavailable", nil},
	} {
		f.setSessions("server", restricted.rows...)
		got := read()
		history := got["history"].([]any)
		latest := got["last"].(map[string]any)["change"].(map[string]any)
		entry := history[0].(map[string]any)["change"].(map[string]any)
		if latest["sources"] != nil || entry["sources"] != nil || latest["source_deleted"] != nil ||
			latest["after"] != "Prefers tea." || len(history) != 1 {
			t.Fatalf("%s source projection = %v", restricted.name, got)
		}
	}
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Status: proto.StatusDone})
	if restored := read()["last"].(map[string]any)["change"].(map[string]any)["sources"]; !reflect.DeepEqual(restored, sources) {
		t.Fatalf("visible source not restored: %v", restored)
	}
	_, _ = st.Setting(ctx, memorydream.ProgressKey, &progress)
	if progress.Seq != 7 || applies != 2 || f.judged != 1 {
		t.Fatalf("recovered checkpoint=%d, apply calls=%d, model calls=%d", progress.Seq, applies, f.judged)
	}
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Status: proto.StatusDone},
		proto.Session{SessionID: "new-main", Assistant: true, Status: proto.StatusDone})
	setSettings(t, s, func(v *Settings) { off := false; v.MemoryDreaming, v.Main = &off, "new-main" })
	if w := serve(s, http.MethodDelete, "/api/v1/assistant/conversations/main", `{"machine_id":"server"}`); w.Code != http.StatusOK {
		t.Fatalf("delete original conversation: HTTP %d: %s", w.Code, w.Body.String())
	}
	assertDeleted := func(body map[string]any, undo string) {
		t.Helper()
		for _, run := range []any{body["last"], body["history"].([]any)[0]} {
			change := run.(map[string]any)["change"].(map[string]any)
			want := map[string]any{"source_deleted": true, "undo": undo}
			if !reflect.DeepEqual(change, want) {
				t.Errorf("deleted source change = %v, want %v", change, want)
			}
		}
	}
	assertDeleted(read(), "available")
	undoPath := "/api/v1/assistant/memory/dreams/" + runID + "/undo"
	for _, route := range []struct{ method, path string }{{http.MethodGet, "/api/v1/assistant/memory/dreams"}, {http.MethodPost, undoPath}} {
		r := httptest.NewRequest(route.method, route.path, nil)
		r.Header.Set(RoleHeader, roleExtension)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("extension accessed %s: HTTP %d", route.path, w.Code)
		}
	}
	if code, body := serveJSON(t, s, http.MethodPost, undoPath, "", ""); code != http.StatusAccepted {
		t.Fatalf("unconfirmed undo was reported as HTTP %d", code)
	} else {
		assertDeleted(body, "pending")
	}
	s.memoryDreams().RecoverDreamRunsNow(ctx)
	if code, body := serveJSON(t, s, http.MethodPost, undoPath, "", ""); code != http.StatusOK || undos != 2 {
		t.Fatalf("settled retry: HTTP %d, undo calls=%d", code, undos)
	} else {
		assertDeleted(body, "undone")
	}
	got := read()
	if got["current"].(map[string]any)["state"] != "off" ||
		got["last"].(map[string]any)["change"].(map[string]any)["undo"] != "undone" {
		t.Fatalf("after undo: %v", got)
	}
}
