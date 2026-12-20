package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

type healthTrackStore struct {
	*platformtest.MemStore
	mu           sync.Mutex
	tracks       []db.Track
	kinds        []db.TrackKind
	tells        []db.HealthTell
	tellResultCh chan db.HealthTell
}

func newHealthTrackStore() *healthTrackStore {
	return &healthTrackStore{
		MemStore:     &platformtest.MemStore{},
		tellResultCh: make(chan db.HealthTell, 16),
	}
}

func (st *healthTrackStore) Tracks(context.Context) ([]db.Track, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.tracks), nil
}

func (st *healthTrackStore) InsertTrack(_ context.Context, t db.Track) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range st.tracks {
		if r.Slug == t.Slug {
			return db.ErrTrackExists
		}
	}
	t.Revision = 1
	st.tracks = append(st.tracks, t)
	return nil
}

func (st *healthTrackStore) UpdateTrack(_ context.Context, t db.Track, revision int64) (int64, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, r := range st.tracks {
		if r.Slug != t.Slug {
			continue
		}
		if r.Revision != revision {
			return 0, db.ErrTrackRevision
		}
		r.Title, r.Icon, r.Description = t.Title, t.Icon, t.Description
		r.DefaultCategories, r.Template, r.ConfigOverride, r.ArchivedAt = t.DefaultCategories, t.Template, t.ConfigOverride, t.ArchivedAt
		r.Revision++
		st.tracks[i] = r
		return r.Revision, nil
	}
	return 0, db.ErrTrackNotFound
}

func (st *healthTrackStore) TrackKinds(context.Context) ([]db.TrackKind, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.kinds), nil
}

func (st *healthTrackStore) InsertTrackKind(_ context.Context, k db.TrackKind) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	k.Revision = 1
	st.kinds = append(st.kinds, k)
	return nil
}

func (st *healthTrackStore) UpdateTrackKind(_ context.Context, k db.TrackKind, revision int64) (int64, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, r := range st.kinds {
		if r.Slug != k.Slug {
			continue
		}
		if r.Revision != revision {
			return 0, db.ErrTrackRevision
		}
		r.Title, r.Config = k.Title, k.Config
		r.Revision++
		st.kinds[i] = r
		return r.Revision, nil
	}
	return 0, db.ErrTrackNotFound
}

func (st *healthTrackStore) InsertHealthTell(_ context.Context, row db.HealthTell) (db.HealthTell, bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, existing := range st.tells {
		if existing.ClientID == row.ClientID {
			return existing, false, nil
		}
	}
	now := time.Now().UTC()
	row.Status = assistantwire.HealthTellReceived
	row.CreatedAt = now
	row.UpdatedAt = now
	st.tells = append(st.tells, row)
	return row, true, nil
}

func (st *healthTrackStore) HealthTellsPending(_ context.Context, limit int) ([]db.HealthTell, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.HealthTell
	for _, r := range st.tells {
		if r.Status == assistantwire.HealthTellReceived {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (st *healthTrackStore) ReserveHealthTellTarget(_ context.Context, id, machine, session string) (db.HealthTell, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.tells {
		if st.tells[i].ID == id {
			st.tells[i].MachineID, st.tells[i].SessionID = machine, session
			return st.tells[i], nil
		}
	}
	return db.HealthTell{}, db.ErrTrackNotFound
}

func (st *healthTrackStore) ReserveHealthTellSession(_ context.Context, id, sid string) (string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.tells {
		if st.tells[i].ID == id {
			if st.tells[i].NewSessionID == "" {
				st.tells[i].NewSessionID = sid
			}
			return st.tells[i].NewSessionID, nil
		}
	}
	return "", db.ErrTrackNotFound
}

func (st *healthTrackStore) SetHealthTellResult(_ context.Context, id, status, machine, session, reason string, tried bool) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.tells {
		if st.tells[i].ID != id {
			continue
		}
		changed := st.tells[i].Status != status
		st.tells[i].Status = status
		st.tells[i].MachineID = machine
		st.tells[i].SessionID = session
		st.tells[i].Error = reason
		if status == assistantwire.HealthTellDelivered {
			st.tells[i].Text = ""
		}
		if tried {
			st.tells[i].Attempts++
		}
		st.tells[i].UpdatedAt = time.Now().UTC()
		updated := st.tells[i]
		select {
		case st.tellResultCh <- updated:
		default:
		}
		return changed, nil
	}
	return false, nil
}

func (st *healthTrackStore) tellRow(id string) db.HealthTell {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range st.tells {
		if r.ID == id {
			return r
		}
	}
	return db.HealthTell{}
}

type dispatchSpyHub struct {
	mu          sync.Mutex
	sends       []map[string]any
	sendCh      chan map[string]any
	sendErr     error
	pushes      []assistantwire.Notification
	sessions    []proto.Session
	nextSession int
}

func newDispatchSpyHub() *dispatchSpyHub {
	return &dispatchSpyHub{
		sendCh: make(chan map[string]any, 16),
		sessions: []proto.Session{
			{MachineID: "server", SessionID: "main-0000-0000", Cwd: "/home/me/.persona/assistant", Assistant: true, Launcher: "claude", Model: "claude-default"},
			{MachineID: "server", SessionID: "health-existing", Cwd: "/home/me/.persona/health", Assistant: true, Space: identity.SpaceHealth, Launcher: "claude", Model: "claude-existing", Effort: "low"},
		},
	}
}

func (h *dispatchSpyHub) Hello(context.Context) (assistantwire.Hello, error) {
	return assistantwire.Hello{
		Owner:     "owner",
		Assistant: assistantwire.Placement{MachineID: "server"},
	}, nil
}

func (h *dispatchSpyHub) DeviceCall(_ context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case assistantwire.DeviceDevicesList:
		raw, _ := json.Marshal(map[string]any{
			"devices": []assistantwire.Device{{
				ID: "server", Name: "Example server", Home: "/home/me", Online: true, Reachable: true,
			}},
		})
		return raw, nil
	case assistantwire.DeviceSessionsList:
		h.mu.Lock()
		list := slices.Clone(h.sessions)
		h.mu.Unlock()
		raw, _ := json.Marshal(map[string]any{"sessions": list})
		return raw, nil
	case assistantwire.DeviceSessionGet:
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Params, &req)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, sess := range h.sessions {
			if sess.SessionID == req.SessionID {
				raw, _ := json.Marshal(map[string]any{"ok": true, "session": sess})
				return raw, nil
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case assistantwire.DeviceLaunchersList:
		raw, _ := json.Marshal(map[string]any{
			"launchers": []proto.Launcher{
				{Name: "claude", Agent: "claude"},
				{Name: "codex", Agent: "codex"},
			},
		})
		return raw, nil
	case assistantwire.DeviceLaunchersModels:
		var req struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(p.Params, &req)
		modelsByLauncher := map[string][]proto.AgentModel{
			"claude": {{ID: "claude-default"}, {ID: "claude-explicit"}, {ID: "claude-existing"}},
			"codex":  {{ID: "gpt-5"}, {ID: "gpt-5-mini"}},
		}
		raw, _ := json.Marshal(proto.LauncherModels{Agent: req.Name, Models: modelsByLauncher[req.Name]})
		return raw, nil
	case assistantwire.DeviceAssistantPrepare:
		var req struct {
			Dir string `json:"dir"`
		}
		_ = json.Unmarshal(p.Params, &req)
		raw, _ := json.Marshal(map[string]any{"cwd": "/home/me/" + req.Dir})
		return raw, nil
	case assistantwire.DeviceAssistantSend:
		var req map[string]any
		_ = json.Unmarshal(p.Params, &req)
		h.mu.Lock()
		errToReturn := h.sendErr
		if errToReturn != nil {
			h.sends = append(h.sends, req)
			h.mu.Unlock()
			select {
			case h.sendCh <- req:
			default:
			}
			return nil, errToReturn
		}
		h.nextSession++
		sid, _ := req["new_session_id"].(string)
		if sid == "" {
			sid = fmt.Sprintf("health-new-%d", h.nextSession)
		}
		launcher, _ := req["launcher"].(string)
		model, _ := req["model"].(string)
		effort, _ := req["effort"].(string)
		cwd, _ := req["cwd"].(string)
		space := ""
		if strings.HasSuffix(cwd, "/health") {
			space = identity.SpaceHealth
		}
		h.sends = append(h.sends, req)
		h.sessions = append(h.sessions, proto.Session{
			MachineID: "server", SessionID: sid, Cwd: cwd, Space: space,
			Assistant: true, Launcher: launcher, Model: model, Effort: effort,
		})
		h.mu.Unlock()
		select {
		case h.sendCh <- req:
		default:
		}
		raw, _ := json.Marshal(map[string]any{"session_id": sid})
		return raw, nil
	}
	return json.RawMessage(`{}`), nil
}

func (h *dispatchSpyHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *dispatchSpyHub) AppCall(context.Context, assistantwire.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *dispatchSpyHub) NotifyRequest(_ context.Context, p assistantwire.NotifyRequest) (assistantwire.NotifyResult, error) {
	h.mu.Lock()
	h.pushes = append(h.pushes, p.Notification)
	h.mu.Unlock()
	return assistantwire.NotifyResult{OK: true}, nil
}
func (h *dispatchSpyHub) Broadcast(context.Context, assistantwire.Broadcast) {}
func (h *dispatchSpyHub) Snapshot(context.Context, assistantwire.Snapshot) (assistantwire.SnapshotResult, error) {
	return assistantwire.SnapshotResult{}, nil
}
func (h *dispatchSpyHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *dispatchSpyHub) Tell(string, any) error                                   { return nil }

func (h *dispatchSpyHub) lastSend(t *testing.T) map[string]any {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.sends) == 0 {
		t.Fatal("no assistant.send calls recorded")
	}
	return h.sends[len(h.sends)-1]
}

func newTestAssistant(t *testing.T, h *dispatchSpyHub, st *healthTrackStore) *assistant.Service {
	t.Helper()
	s := assistant.New(assistant.Options{
		Hub:   h,
		Store: func() assistant.Store { return st },
		Logf:  func(string, ...any) {},
	})
	return s
}

func seedDefaults(t *testing.T, st *healthTrackStore) {
	t.Helper()
	ctx := t.Context()
	if err := st.PutSetting(ctx, "assistant", assistant.Settings{
		MachineID: "server",
		Main:      "main-0000-0000",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.ModelRecordKey("assistant"), models.ModelRecord{
		Revision: 1,
		Binding: assistantwire.ModelBinding{
			Provider: "launcher.claude",
			Model:    "claude-default",
			Effort:   "low",
		},
	}); err != nil {
		t.Fatal(err)
	}
}

func serveReq(s http.Handler, role, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		r.Header.Set(assistant.RoleHeader, role)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func findTrack(t *testing.T, s http.Handler, slug string) assistantwire.Track {
	t.Helper()
	w := serveReq(s, "full", http.MethodGet, "/api/v1/assistant/tracks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET tracks: %d %s", w.Code, w.Body)
	}
	var out assistantwire.Tracks
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, tr := range out.Tracks {
		if tr.Slug == slug {
			return tr
		}
	}
	t.Fatalf("track %q not found in %+v", slug, out.Tracks)
	return assistantwire.Track{}
}

func TestHealthTrackDispatchAPIAndPersistence(t *testing.T) {
	st := newHealthTrackStore()
	seedDefaults(t, st)
	h := newDispatchSpyHub()
	s := newTestAssistant(t, h, st)

	health := findTrack(t, s, identity.SpaceHealth)
	if !health.Builtin || !health.DispatchEditable || health.Revision != 1 || health.Config.Dispatch != nil {
		t.Fatalf("initial health track: %+v", health)
	}

	// Scoped role cannot write built-in health track.
	if w := serveReq(s, "scoped", http.MethodPut, "/api/v1/assistant/tracks/health", `{"revision":1,"config_override":{"dispatch":{"launcher":"codex"}}}`); w.Code != http.StatusForbidden {
		t.Fatalf("scoped write: %d, want 403", w.Code)
	}

	// Forbidden metadata and non-dispatch config_override keys return 403.
	for _, body := range []string{
		`{"revision":1,"title":"Renamed"}`,
		`{"revision":1,"icon":"heart"}`,
		`{"revision":1,"description":"desc"}`,
		`{"revision":1,"default_categories":["finance"]}`,
		`{"revision":1,"template":"space"}`,
		`{"revision":1,"archived":true}`,
		`{"revision":1,"config_override":{"usage":[]}}`,
		`{"revision":1,"config_override":{"attention":{"push_cap":"P2"}}}`,
		`{"revision":1,"config_override":{"dispatch":{"launcher":"codex"},"capture_target":true}}`,
	} {
		if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health", body); w.Code != http.StatusForbidden {
			t.Errorf("body %s: %d, want 403", body, w.Code)
		}
	}

	// Invalid dispatch subset fields return 400.
	for _, body := range []string{
		`{"revision":1,"config_override":{"dispatch":{"allow_external_adapters":true}}}`,
		`{"revision":1,"config_override":{"dispatch":{"launcher":"` + proto.ExternalLauncherPrefix + `0123456789abcdef0123456789abcdef"}}}`,
		`{"revision":1,"config_override":{"dispatch":{"model":"bad model"}}}`,
		`{"revision":1,"config_override":{"dispatch":{"effort":"maxplus"}}}`,
		`{"revision":1,"config_override":{"dispatch":{"unknown_key":"x"}}}`,
	} {
		if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health", body); w.Code != http.StatusBadRequest {
			t.Errorf("body %s: %d, want 400", body, w.Code)
		}
	}

	// Save dispatch override.
	w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":1,"config_override":{"dispatch":{"launcher":"codex","model":"gpt-5","effort":"high"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("save health dispatch: %d %s", w.Code, w.Body)
	}
	var updated assistantwire.Track
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || !updated.DispatchEditable || updated.Config.Dispatch == nil ||
		updated.Config.Dispatch.Launcher != "codex" || updated.Config.Dispatch.Model != "gpt-5" || updated.Config.Dispatch.Effort != "high" {
		t.Fatalf("unexpected updated track: %+v", updated)
	}

	// Stale revision returns 409.
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":1,"config_override":{"dispatch":{"launcher":"claude"}}}`); w.Code != http.StatusConflict {
		t.Fatalf("stale revision: %d, want 409", w.Code)
	}

	// Whole-block replace clears stale model and effort.
	w = serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":2,"config_override":{"dispatch":{"launcher":"claude"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("whole-block replace: %d %s", w.Code, w.Body)
	}
	updated = findTrack(t, s, identity.SpaceHealth)
	if updated.Revision != 3 || updated.Config.Dispatch == nil ||
		updated.Config.Dispatch.Launcher != "claude" || updated.Config.Dispatch.Model != "" || updated.Config.Dispatch.Effort != "" {
		t.Fatalf("stale model/effort leaked on replace: %+v", updated.Config.Dispatch)
	}

	// Restart persistence: a new Service instance on the same store retains health dispatch and revision.
	restarted := newTestAssistant(t, h, st)
	afterRestart := findTrack(t, restarted, identity.SpaceHealth)
	if afterRestart.Revision != 3 || !afterRestart.DispatchEditable || afterRestart.Config.Dispatch == nil ||
		afterRestart.Config.Dispatch.Launcher != "claude" || afterRestart.Config.Dispatch.Model != "" {
		t.Fatalf("after restart: %+v", afterRestart)
	}

	// Clear via {"dispatch": null}.
	w = serveReq(restarted, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":3,"config_override":{"dispatch":null}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear health dispatch: %d %s", w.Code, w.Body)
	}
	cleared := findTrack(t, restarted, identity.SpaceHealth)
	if cleared.Revision != 4 || cleared.Config.Dispatch != nil {
		t.Fatalf("after clear: %+v", cleared)
	}
}

func TestHealthTrackPrivacyIsolationUnchanged(t *testing.T) {
	st := newHealthTrackStore()
	seedDefaults(t, st)
	h := newDispatchSpyHub()
	s := newTestAssistant(t, h, st)

	w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":1,"config_override":{"dispatch":{"launcher":"codex","model":"gpt-5","effort":"high"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("save health dispatch: %d %s", w.Code, w.Body)
	}

	// Metadata, category, template, and usage rules remain immutable.
	health := findTrack(t, s, identity.SpaceHealth)
	wantHealthUsage := []assistantwire.TrackUsageRule{{Scene: "kb_write", Category: "*", Rule: "deny"}}
	if !health.Builtin || health.Template != "health" || health.Config.Template != "health" ||
		!slices.Equal(health.DefaultCategories, []string{"health"}) ||
		!slices.Equal(health.Config.DefaultCategories, []string{"health"}) ||
		!slices.Equal(health.Config.Usage, wantHealthUsage) {
		t.Fatalf("health invariants mutated: %+v", health)
	}

	// HideFromExtensions: extension role cannot start a health conversation.
	if w := serveReq(s, "extension", http.MethodPost, "/api/v1/assistant/conversations",
		`{"prompt":"sneak","space":"health"}`); w.Code != http.StatusForbidden {
		t.Fatalf("extension start in health: %d %s, want 403", w.Code, w.Body)
	}

	// NoKBWrite: a health conversation cannot write to the shared knowledge base and discloses scene/rule/categories.
	kbRes := s.Tool(t.Context(), assistant.ToolCall{
		Name: "kb_update", MachineID: "server", SessionID: "health-existing",
		Arguments: json.RawMessage(`{"path":"notes.md","content":"private health note"}`),
	})
	kbBytes, _ := json.Marshal(kbRes)
	if !kbRes.IsError || !strings.Contains(string(kbBytes), "scene: kb_write") || !strings.Contains(string(kbBytes), "categories: health") {
		t.Fatalf("health kb_update was not blocked with observable categories: %+v", kbRes)
	}

	// DenyMainRead: main conversation cannot list or read health sessions.
	listRes := s.Tool(t.Context(), assistant.ToolCall{
		Name: "conversation_list", MachineID: "server", SessionID: "main-0000-0000",
		Arguments: json.RawMessage(`{}`),
	})
	listBytes, _ := json.Marshal(listRes)
	if strings.Contains(string(listBytes), "health-existing") {
		t.Fatalf("main conversation saw health session: %s", listBytes)
	}

	// Redact: notify_user from health session redacts sensitive title/body.
	notifyRes := s.Tool(t.Context(), assistant.ToolCall{
		Name: "notify_user", MachineID: "server", SessionID: "health-existing",
		Arguments: json.RawMessage(`{"title":"Synthetic notice","body":"redacted-secret-payload"}`),
	})
	if notifyRes.IsError {
		t.Fatalf("notify_user failed: %+v", notifyRes)
	}
	h.mu.Lock()
	pushes := slices.Clone(h.pushes)
	h.mu.Unlock()
	if len(pushes) == 0 || strings.Contains(pushes[len(pushes)-1].Body, "redacted-secret-payload") || strings.Contains(pushes[len(pushes)-1].Title, "Synthetic") {
		t.Fatalf("health notification not redacted: %+v", pushes)
	}

	// ConfirmOutbound: delegating a health conversation card is blocked by policy (never auto-answered).
	delRes, err := s.Delegate(t.Context(), assistant.DelegateParams{
		Interaction: proto.Interaction{
			ID: "ix-health-1", MachineID: "server", SessionID: "health-existing",
			Cwd: "/home/me/.persona/health", Kind: "permission",
		},
	})
	if err != nil {
		t.Fatalf("Delegate err: %v", err)
	}
	if delRes.Answer {
		t.Fatalf("Delegate auto-answered a health interaction: %+v", delRes)
	}
}

func TestHealthStartAndTellHealthUseSpaceDispatch(t *testing.T) {
	st := newHealthTrackStore()
	seedDefaults(t, st)
	h := newDispatchSpyHub()
	s := newTestAssistant(t, h, st)

	// Configure Health space default dispatch to codex / gpt-5 / high.
	w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":1,"config_override":{"dispatch":{"launcher":"codex","model":"gpt-5","effort":"high"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("save health dispatch: %d %s", w.Code, w.Body)
	}

	// 1. New Health conversation uses health.config.dispatch.
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/conversations",
		`{"prompt":"morning health check","space":"health"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("start health conversation: %d %s", w.Code, w.Body)
	}
	sent := h.lastSend(t)
	if sent["launcher"] != "codex" || sent["model"] != "gpt-5" || sent["effort"] != "high" {
		t.Fatalf("new health conversation did not use health dispatch: %v", sent)
	}

	// 2. Explicit launcher/model overrides health.config.dispatch.
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/conversations",
		`{"prompt":"explicit override","space":"health","launcher":"claude","model":"claude-explicit"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("start explicit health conversation: %d %s", w.Code, w.Body)
	}
	sent = h.lastSend(t)
	if sent["launcher"] != "claude" || sent["model"] != "claude-explicit" {
		t.Fatalf("explicit start did not override health dispatch: %v", sent)
	}

	// 3. Existing Health conversation (without model_pick) stays own when health.config.dispatch changes.
	p, err := s.SendParams(t.Context(), assistant.SendParams{
		MachineID: "server", SessionID: "health-existing",
		Params: map[string]any{"session_id": "health-existing", "text": "follow up"},
	})
	if err != nil {
		t.Fatalf("SendParams on existing health conversation: %v", err)
	}
	if p["launcher"] != "claude" || p["model"] != "claude-existing" || p["effort"] != "low" {
		t.Fatalf("existing health conversation did not keep own model: %v", p)
	}

	// 4. Tell Health opening a new daily conversation uses health.config.dispatch.
	runCtx, cancel := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		s.Run(runCtx)
	}()
	defer func() {
		cancel()
		select {
		case <-runDone:
		case <-time.After(3 * time.Second):
			t.Error("Service.Run did not stop")
		}
	}()

	// Drain any earlier notifications on sendCh.
	for len(h.sendCh) > 0 {
		<-h.sendCh
	}

	w = serveReq(s, "answer", http.MethodPost, "/api/v1/assistant/health/tell",
		`{"client_id":"tell-dispatch-1","text":"sample health entry"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("Tell Health POST: %d %s", w.Code, w.Body)
	}
	var receipt assistantwire.HealthTellReceipt
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	select {
	case tellSent := <-h.sendCh:
		if tellSent["launcher"] != "codex" || tellSent["model"] != "gpt-5" || tellSent["effort"] != "high" {
			t.Fatalf("Tell Health did not use health dispatch: %v", tellSent)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for Tell Health delivery (row=%+v)", st.tellRow(receipt.ID))
	}

	// 5. Effort-only health.config.dispatch keeps global default launcher/model with health effort.
	w = serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":2,"config_override":{"dispatch":{"effort":"high"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set effort-only dispatch: %d %s", w.Code, w.Body)
	}
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/conversations",
		`{"prompt":"effort only check","space":"health"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("start effort-only health conversation: %d %s", w.Code, w.Body)
	}
	sent = h.lastSend(t)
	if sent["launcher"] != "claude" || sent["model"] != "claude-default" || sent["effort"] != "high" {
		t.Fatalf("effort-only health dispatch: %v", sent)
	}

	// 6. Clearing health.config.dispatch falls back to global assistant default.
	w = serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
		`{"revision":3,"config_override":{"dispatch":null}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear health dispatch: %d %s", w.Code, w.Body)
	}
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/conversations",
		`{"prompt":"after clear","space":"health"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("start after clear: %d %s", w.Code, w.Body)
	}
	sent = h.lastSend(t)
	if sent["launcher"] != "claude" || sent["model"] != "claude-default" || sent["effort"] != "low" {
		t.Fatalf("cleared health dispatch did not fall back to global default: %v", sent)
	}
}

func TestHealthTellChannelOnlyUnknownStartRetry(t *testing.T) {
	cases := []struct {
		name           string
		globalProvider string
		healthChannel  string
		wantLauncher   string
		wantStatus     string
	}{
		{
			name:           "native claude channel stays retryable despite non-claude global default",
			globalProvider: "launcher.codex",
			healthChannel:  proto.NativeChannel("claude"),
			wantLauncher:   "claude",
			wantStatus:     assistantwire.HealthTellReceived,
		},
		{
			name:           "native codex channel fails fast despite claude global default",
			globalProvider: "launcher.claude",
			healthChannel:  proto.NativeChannel("codex"),
			wantLauncher:   "codex",
			wantStatus:     assistantwire.HealthTellFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newHealthTrackStore()
			seedDefaults(t, st)
			if err := st.PutSetting(t.Context(), models.ModelRecordKey("assistant"), models.ModelRecord{
				Revision: 2,
				Binding:  assistantwire.ModelBinding{Provider: tc.globalProvider},
			}); err != nil {
				t.Fatal(err)
			}
			if err := st.PutSetting(t.Context(), models.LaunchersZshrcKey, map[string][]proto.Launcher{
				"server": {
					{Name: "claude", Agent: "claude"},
					{Name: "codex", Agent: "codex"},
				},
			}); err != nil {
				t.Fatal(err)
			}

			h := newDispatchSpyHub()
			h.sendErr = context.DeadlineExceeded
			s := newTestAssistant(t, h, st)

			w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health",
				fmt.Sprintf(`{"revision":1,"config_override":{"dispatch":{"channel":%q}}}`, tc.healthChannel))
			if w.Code != http.StatusOK {
				t.Fatalf("save channel-only health dispatch: %d %s", w.Code, w.Body)
			}

			runCtx, cancel := context.WithCancel(t.Context())
			runDone := make(chan struct{})
			go func() {
				defer close(runDone)
				s.Run(runCtx)
			}()
			defer func() {
				cancel()
				select {
				case <-runDone:
				case <-time.After(3 * time.Second):
					t.Error("Service.Run did not stop")
				}
			}()

			w = serveReq(s, "answer", http.MethodPost, "/api/v1/assistant/health/tell",
				`{"client_id":"tell-channel-unknown","text":"sample health entry"}`)
			if w.Code != http.StatusAccepted {
				t.Fatalf("Tell Health POST: %d %s", w.Code, w.Body)
			}

			select {
			case sent := <-h.sendCh:
				if sent["launcher"] != tc.wantLauncher {
					t.Fatalf("projected launcher = %v, want %q (req=%v)", sent["launcher"], tc.wantLauncher, sent)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for Tell Health start attempt")
			}

			select {
			case row := <-st.tellResultCh:
				if row.Status != tc.wantStatus || row.Attempts != 1 {
					t.Fatalf("after uncertain start: status=%q attempts=%d, want status=%q attempts=1 (err=%q)",
						row.Status, row.Attempts, tc.wantStatus, row.Error)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for Tell Health result")
			}
		})
	}
}
