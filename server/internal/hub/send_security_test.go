package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExtensionSendMessagePermissionModeRefusedAndAudited(t *testing.T) {
	h := newTestHub(t)
	h.store = newSentStore()
	h.bus.idents = &memIdents{}
	var nodeSends atomic.Int32
	pipeNode(t, h, "mb", func(context.Context) error {
		nodeSends.Add(1)
		return nil
	})
	pipeNode(t, h, "mb2", func(context.Context) error {
		nodeSends.Add(1)
		return nil
	})
	m := h.byID["mb"]
	m2 := h.byID["mb2"]
	editSessions(m, func([]proto.Session) []proto.Session {
		return []proto.Session{
			{SessionID: "b1", Agent: "agy", Status: proto.StatusIdle, Cwd: "/work/project"},
			{SessionID: "b2", Agent: "agy", Status: proto.StatusIdle, Cwd: "/work/project"},
			{SessionID: "b3", Agent: "agy", Status: proto.StatusIdle, Cwd: "/work/project"},
			{SessionID: "b4", Agent: "agy", Status: proto.StatusIdle, Cwd: "/work/project"},
		}
	})
	mux := http.NewServeMux()
	h.busRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	token, err := h.createBusToken(context.Background(), assistantwire.AssistantID, "Test manager")
	if err != nil {
		t.Fatal(err)
	}
	var auditMu sync.Mutex
	var audits []extwire.Audit
	mgr := connectGuardManagerWith(t, srv.URL, assistantwire.AssistantID, token, func(method string, raw json.RawMessage) (any, error) {
		if method == extwire.MethodHubCall {
			var hc extwire.HubCall
			if json.Unmarshal(raw, &hc) == nil && hc.Method == extwire.HubAudit {
				var a extwire.Audit
				_ = json.Unmarshal(hc.Params, &a)
				auditMu.Lock()
				audits = append(audits, a)
				auditMu.Unlock()
				return map[string]any{"ok": true}, nil
			}
		}
		if method == assistantwire.MethodSendParams {
			var sp assistantwire.SendParams
			_ = json.Unmarshal(raw, &sp)
			return map[string]any{"params": sp.Params}, nil
		}
		return map[string]any{"ok": true}, nil
	})

	var res assistantwire.SnapshotResult
	if err := mgr.call(t, assistantwire.MethodSnapshot, assistantwire.Snapshot{Epoch: "b", Seq: 1, Sessions: []assistantwire.SessionView{
		{SessionID: "b1", MachineID: "mb", Origin: "extension", OriginRef: "bx", OpenedBy: "bx"},
		{SessionID: "b2", MachineID: "mb", Origin: "extension", OriginRef: "other", OpenedBy: "other"},
		{SessionID: "b3", MachineID: "mb", Origin: "user"},
		{SessionID: "b4", MachineID: "mb", Origin: "extension", OriginRef: "bx", OpenedBy: "bx"},
	}, Profile: &assistantwire.Profile{MachineID: "mb", Main: "b4"}}, &res); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "snapshot", func() bool {
		_, v := h.conversation("b1")
		return v.OpenedBy == "bx" && h.mainOf("mb", "b4")
	})

	scoped := principal{ID: "ext:scoped", Role: roleExtension, Extension: "bx", Manager: assistantwire.AssistantID,
		Scopes: []string{extension.ScopeAgentsControl, extension.ScopeAgentsPermissionMode}}
	unscoped := principal{ID: "ext:unscoped", Role: roleExtension, Extension: "bx", Manager: assistantwire.AssistantID,
		Scopes: []string{extension.ScopeAgentsControl}}
	every := principal{ID: "ext:every", Role: roleExtension, Extension: "bx", Manager: assistantwire.AssistantID,
		Scopes: extension.EveryScope()}
	otherMgr := principal{ID: "ext:other-mgr", Role: roleExtension, Extension: "bx", Manager: "m-other",
		Scopes: []string{extension.ScopeAgentsControl, extension.ScopeAgentsPermissionMode}}

	doSend := func(pr principal, mach *Machine, sid, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+mach.cfg.ID+"/"+sid+"/messages", strings.NewReader(body))
		req.SetPathValue("mid", mach.cfg.ID)
		req.SetPathValue("sid", sid)
		req = req.WithContext(context.WithValue(req.Context(), principalKey{}, pr))
		w := httptest.NewRecorder()
		h.sendMessage(w, req, mach)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	refusals := 0
	for _, tc := range []struct {
		name   string
		pr     principal
		mach   *Machine
		sid    string
		body   string
		reason string
		mode   string
	}{
		{"unscoped send with bypassPermissions on own session", unscoped, m, "b1", `{"text":"hi","permission_mode":"bypassPermissions"}`, modeRefusedScope, "bypassPermissions"},
		{"unscoped send with mixed-case Permission_Mode on own session", unscoped, m, "b1", `{"text":"hi","Permission_Mode":"bypassPermissions"}`, modeRefusedScope, "bypassPermissions"},
		{"unscoped send with bypassPermissions on other session", unscoped, m, "b2", `{"text":"hi","permission_mode":"bypassPermissions"}`, modeRefusedScope, "bypassPermissions"},
		{"every-scope send with plan on own session", every, m, "b1", `{"text":"hi","permission_mode":"plan"}`, modeRefusedScope, "plan"},
		{"scoped send with bypassPermissions on other extension session", scoped, m, "b2", `{"text":"hi","permission_mode":"bypassPermissions"}`, modeRefusedNotOpened, "bypassPermissions"},
		{"scoped send with bypassPermissions on user session", scoped, m, "b3", `{"text":"hi","permission_mode":"bypassPermissions"}`, modeRefusedNotOpened, "bypassPermissions"},
		{"scoped send with bypassPermissions on unknown session", scoped, m, "b9", `{"text":"hi","permission_mode":"bypassPermissions"}`, modeRefusedNotOpened, "bypassPermissions"},
		{"scoped send with plan on main session it opened", scoped, m, "b4", `{"text":"hi","permission_mode":"plan"}`, modeRefusedNotOpened, "plan"},
		{"scoped send with plan on wrong machine", scoped, m2, "b1", `{"text":"hi","permission_mode":"plan"}`, modeRefusedNotOpened, "plan"},
		{"scoped send with non-string permission_mode on own session", scoped, m, "b1", `{"text":"hi","permission_mode":123}`, modeRefusedFields, ""},
	} {
		code, out := doSend(tc.pr, tc.mach, tc.sid, tc.body)
		if code != http.StatusForbidden || out["code"] != codeModeRefused || out["reason"] != tc.reason {
			t.Fatalf("%s: got %d %v, want 403 %s (%s)", tc.name, code, out, codeModeRefused, tc.reason)
		}
		refusals++
		auditMu.Lock()
		n := len(audits)
		var last extwire.Audit
		if n > 0 {
			last = audits[n-1]
		}
		auditMu.Unlock()
		if n != refusals || last.Extension != "bx" || last.Action != extwire.AuditPermissionModeRefused ||
			last.Detail["reason"] != tc.reason || last.Detail["mode"] != tc.mode {
			t.Fatalf("%s: audits=%d (want %d) last=%+v", tc.name, n, refusals, last)
		}
	}
	// Extension of same ID on another manager must also be refused.
	if code, out := doSend(otherMgr, m, "b1", `{"text":"hi","permission_mode":"plan"}`); code != http.StatusForbidden || out["code"] != codeModeRefused || out["reason"] != modeRefusedNotOpened {
		t.Fatalf("other manager extension send: got %d %v, want 403 %s (%s)", code, out, codeModeRefused, modeRefusedNotOpened)
	}
	if got := nodeSends.Load(); got != 0 {
		t.Fatalf("refused extension sends reached node %d times", got)
	}

	// Allowed: scoped extension sending permission_mode on its own non-main session, and unscoped sending without permission_mode.
	for _, tc := range []struct {
		name string
		pr   principal
		body string
	}{
		{"scoped own session with permission_mode", scoped, `{"text":"hi","permission_mode":"plan"}`},
		{"unscoped own session without permission_mode", unscoped, `{"text":"hi"}`},
		{"unscoped own session with empty permission_mode", unscoped, `{"text":"hi","permission_mode":""}`},
		{"unscoped own session with null permission_mode", unscoped, `{"text":"hi","permission_mode":null}`},
	} {
		code, out := doSend(tc.pr, m, "b1", tc.body)
		if code != http.StatusOK {
			t.Fatalf("%s: got %d %v, want 200", tc.name, code, out)
		}
	}
	auditMu.Lock()
	afterAudits := len(audits)
	auditMu.Unlock()
	if afterAudits != refusals {
		t.Fatalf("allowed sends produced %d extra audits", afterAudits-refusals)
	}
	if got := nodeSends.Load(); got != 4 {
		t.Fatalf("allowed sends reached node %d times, want 4", got)
	}
}

func TestOptionalObjectAndSendMessageRejectMixedCaseAndUnicodeFoldKeys(t *testing.T) {
	// 1. optionalObject rejects duplicate identical keys, case-folded collisions, and non-ASCII Unicode-folding keys
	//    (such as long-s U+017F and Kelvin U+212A), while canonicalizing unique mixed-case ASCII keys to lowercase.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"identical duplicate key with null overwrite", `{"permission_mode":"bypassPermissions","permission_mode":null}`},
		{"mixed-case duplicate permission_mode", `{"permission_mode":"default","Permission_Mode":"bypassPermissions"}`},
		{"mixed-case duplicate skill_owner", `{"skill_owner":"","Skill_Owner":"spoof"}`},
		{"unicode long-s folding key", "{\"text\":\"hi\",\"permi\u017fsion_mode\":\"bypassPermissions\"}"},
		{"unicode Kelvin folding key", "{\"text\":\"hi\",\"\u212aeys\":[\"1\"]}"},
		{"json null body", `null`},
	} {
		t.Run("optionalObject/reject/"+tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			p, ok := optionalObject(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)), 4096)
			if ok || p != nil || w.Code != http.StatusBadRequest {
				t.Fatalf("optionalObject(%s): ok=%v code=%d p=%v, want 400 rejection", tc.name, ok, w.Code, p)
			}
		})
	}
	t.Run("optionalObject/canonicalize-mixed-case-ascii", func(t *testing.T) {
		body := `{"Text":"hi","Permission_Mode":"bypassPermissions","Skill_Owner":"spoof","Creation_ID":"spoof","Caller":{"kind":"device"},"Submission":{"id":"s1"},"Share_Authority":{"generation":1},"Client_Msg_ID":"first-msg:spoof","Todo_ID":"todo-1","Images":[{"data":"AA=="}],"Owner_Approval_Handled":"ix-1"}`
		w := httptest.NewRecorder()
		p, ok := optionalObject(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), 4096)
		if !ok || w.Code != http.StatusOK {
			t.Fatalf("optionalObject canonicalize: ok=%v code=%d", ok, w.Code)
		}
		for _, wantKey := range []string{"text", "permission_mode", "skill_owner", "creation_id", "caller", "submission", "share_authority", "client_msg_id", "todo_id", "images", "owner_approval_handled"} {
			if _, exists := p[wantKey]; !exists {
				t.Fatalf("optionalObject did not canonicalize %q: %v", wantKey, p)
			}
		}
	})

	// 2. refuseModeScope extracts mixed-case Permission_Mode deterministically (last-key-wins matching struct decode),
	//    and caller-supplied owner_approval_handled / mixed-case Client_Msg_ID / scoped Permission_Mode are enforced.
	h, m, _ := undeliveredHub(t, func(context.Context) error { return nil })
	var auditMu sync.Mutex
	var lastAudit extwire.Audit
	h.bus.idents = &memIdents{}
	mux := http.NewServeMux()
	h.busRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tok, err := h.createBusToken(context.Background(), "m-audit", "Audit mgr")
	if err != nil {
		t.Fatal(err)
	}
	connectGuardManagerWith(t, srv.URL, "m-audit", tok, func(method string, raw json.RawMessage) (any, error) {
		if method == extwire.MethodHubCall {
			var hc extwire.HubCall
			if json.Unmarshal(raw, &hc) == nil && hc.Method == extwire.HubAudit {
				var a extwire.Audit
				_ = json.Unmarshal(hc.Params, &a)
				auditMu.Lock()
				lastAudit = a
				auditMu.Unlock()
			}
		}
		return map[string]any{"ok": true}, nil
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/box/s1/modes", strings.NewReader(`{"permission_mode":"default","Permission_Mode":"bypassPermissions"}`))
	h.refuseModeScope(w, req, principal{Role: roleExtension, Extension: "bx", Manager: "m-audit"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("refuseModeScope code = %d, want 403", w.Code)
	}
	auditMu.Lock()
	gotMode := lastAudit.Detail["mode"]
	auditMu.Unlock()
	if gotMode != "bypassPermissions" {
		t.Fatalf("refuseModeScope audit mode = %v, want %q", gotMode, "bypassPermissions")
	}

	// 3. sendMessage enforces roleScoped permission_mode even when spelled "Permission_Mode",
	//    blocks mixed-case reserved Client_Msg_ID, and strips caller-supplied owner_approval_handled.
	scopedReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/box/s1/messages", strings.NewReader(`{"text":"hi","Permission_Mode":"default"}`))
	scopedReq.SetPathValue("mid", "box")
	scopedReq.SetPathValue("sid", "s1")
	scopedReq = scopedReq.WithContext(context.WithValue(scopedReq.Context(), principalKey{}, principal{ID: "dev:1", Role: roleScoped, Scopes: []string{extension.ScopeAgentsControl}}))
	wScoped := httptest.NewRecorder()
	h.sendMessage(wScoped, scopedReq, m)
	if wScoped.Code != http.StatusForbidden || !strings.Contains(wScoped.Body.String(), `"agents.permission_mode"`) {
		t.Fatalf("roleScoped mixed-case Permission_Mode: code=%d body=%s, want 403 agents.permission_mode", wScoped.Code, wScoped.Body.String())
	}

	wReserved := sendAs(h, m, `{"text":"hello","Client_Msg_ID":"`+assistantwire.FirstMessageIDPrefix+`spoof"}`)
	if wReserved.Code != http.StatusBadRequest || !strings.Contains(wReserved.Body.String(), `"client_msg_id_reserved"`) {
		t.Fatalf("mixed-case Client_Msg_ID reserved check: code=%d body=%s, want 400 client_msg_id_reserved", wReserved.Code, wReserved.Body.String())
	}

	w2 := sendAs(h, m, `{"text":"hello","owner_approval_handled":"fake-ix"}`)
	if strings.Contains(w2.Body.String(), `"approval_reply":true`) {
		t.Fatalf("caller-supplied owner_approval_handled triggered approval_reply short-circuit: %s", w2.Body.String())
	}
}
