package extmgr

// Drive both installations through the owner routes against the same synthetic Mac.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	standard "github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// imessageProviderMessagesPage is the canned connector.older answer for the messages route; its chat id passes
// imessagewire.ValidChat.
const imessageProviderMessagesPage = `{"chat":{"id":"imessage-0123456789ab","name":"张三","members":[{"handle":"+15550100","name":"张三"}],"services":["SMS","iMessage"],"last":"2026-10-30T08:00:00Z"},"messages":[{"id":"1","at":"2026-10-30T07:59:00Z","kind":"message","from_me":false,"sender":{"handle":"+15550100","name":"张三"},"text":"示例消息"}],"more":false}`

// callIMessageLang is call with an explicit Accept-Language (the route wrapper turns it into the request language).
func callIMessageLang(t *testing.T, h http.Handler, method, path, token, body, lang string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func imessageMustMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("bad canned JSON %q: %v", raw, err)
	}
	return m
}

// imessageWirePage decodes a route response map back through the imessagewire page type, so omitempty zero values
// (for example "from_me": false or "more": false) do not make a byte-shape comparison flaky; the page data itself
// must be identical to the canned reader answer.
func imessageWireChats(t *testing.T, out map[string]any) imessagewire.ChatsPage {
	t.Helper()
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var page imessagewire.ChatsPage
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatalf("route chats response is not a ChatsPage: %v", err)
	}
	return page
}

func imessageWireMessages(t *testing.T, out map[string]any) imessagewire.MessagesPage {
	t.Helper()
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var page imessagewire.MessagesPage
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatalf("route messages response is not a MessagesPage: %v", err)
	}
	return page
}

func imessageCannedChats(t *testing.T, raw string) imessagewire.ChatsPage {
	t.Helper()
	var page imessagewire.ChatsPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatalf("bad canned chats: %v", err)
	}
	return page
}

func imessageCannedMessages(t *testing.T, raw string) imessagewire.MessagesPage {
	t.Helper()
	var page imessagewire.MessagesPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatalf("bad canned messages: %v", err)
	}
	return page
}

func imessageJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// imessageStatusAnswer answers connector.list with one canned status scenario; every other method is unexpected.
func imessageStatusAnswer(scenario string) func(string, json.RawMessage) (any, error) {
	return func(method string, _ json.RawMessage) (any, error) {
		if method != imessagewire.MethodList {
			return nil, fmt.Errorf("unexpected method %s for status scenario %s", method, scenario)
		}
		switch scenario {
		case "ok":
			return json.RawMessage(`{"connectors":[{"id":"imessage","status":"ok","via":"ssh"}]}`), nil
		case "no_permission":
			return json.RawMessage(`{"connectors":[{"id":"imessage","status":"no_permission","error":"macOS 不让 Persona 读","guide":["一","二","三"],"via":"ssh"}]}`), nil
		case "not_a_mac":
			return json.RawMessage(`{"connectors":[]}`), nil
		case "old_node":
			return nil, &rpc.Error{Message: "unknown method connector.list"}
		case "not_running":
			return nil, &rpc.Error{Code: imessagewire.CodeReaderNotRunning, Message: "plugin imessage is not running on this computer"}
		default:
			return nil, fmt.Errorf("unknown status scenario %q", scenario)
		}
	}
}

// imessagePageRPCError is the node RPC failure a page read answers with for a page-error scenario.
func imessagePageRPCError(scenario string) error {
	switch scenario {
	case "no_permission":
		return &rpc.Error{Code: proto.CodeNoPermission, Message: "denied"}
	case "no_chat":
		return &rpc.Error{Code: proto.CodeNoChat, Message: "no such conversation"}
	case "old_node":
		return &rpc.Error{Message: "unknown method connector.chats"}
	case "not_running":
		return &rpc.Error{Code: imessagewire.CodeReaderNotRunning, Message: "plugin imessage is not running on this computer"}
	default:
		return fmt.Errorf("unknown page error scenario %q", scenario)
	}
}

// imessageRouteRecorder records the reader methods and params the host bridge sends to the fake Mac.
type imessageRouteRecorder struct {
	mu      sync.Mutex
	methods []string
	params  []map[string]any
}

func (r *imessageRouteRecorder) answer(listOK bool, pageScenario, chatsJSON, olderJSON string) func(string, json.RawMessage) (any, error) {
	return func(method string, raw json.RawMessage) (any, error) {
		r.mu.Lock()
		r.methods = append(r.methods, method)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		r.params = append(r.params, p)
		r.mu.Unlock()
		switch method {
		case imessagewire.MethodList:
			if listOK {
				return json.RawMessage(`{"connectors":[{"id":"imessage","status":"ok","via":"ssh"}]}`), nil
			}
			return json.RawMessage(`{"connectors":[]}`), nil
		case imessagewire.MethodChats:
			if pageScenario != "" {
				return nil, imessagePageRPCError(pageScenario)
			}
			return json.RawMessage(chatsJSON), nil
		case imessagewire.MethodOlder:
			if pageScenario != "" {
				return nil, imessagePageRPCError(pageScenario)
			}
			return json.RawMessage(olderJSON), nil
		default:
			return nil, fmt.Errorf("unexpected reader method %s", method)
		}
	}
}

func (r *imessageRouteRecorder) snapshot() ([]string, []map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slicesClone(r.methods), slicesCloneMaps(r.params)
}

func slicesClone(s []string) []string { return append([]string(nil), s...) }

func slicesCloneMaps(in []map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, m := range in {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	return out
}

// imessageProviderRouteHub builds the approved-package route hub: the T16271-4 official row with machines ["mac"],
// the imessageNode fake Mac "mac" (display name 示例 Mac) answering answer, and the production row-change callback
// that registers the package connector and fills h.imessageProvider. The test cleanup stops the bridge's loop.
func imessageProviderRouteHub(t *testing.T, answer func(string, json.RawMessage) (any, error)) (*Manager, *Machine) {
	t.Helper()
	h, _ := imessageMarketHub(t)
	m, _ := imessageNode(t, h, answer)
	installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	t.Cleanup(func() {
		if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
			h.replaceIMessageProviderLocked(nil)
			h.imessageSettingsMu.unlock()
		}
	})
	return h, m
}

// imessageBuiltinRouteHub builds the built-in route hub with the same canned answer and the built-in imessage
// row configured with machines ["mac"] and enabled, as builtinIMessageConnectorHub does. It skips on a build
// without the iMessage module.
func imessageBuiltinRouteHub(t *testing.T, answer func(string, json.RawMessage) (any, error)) *Manager {
	t.Helper()
	needsIMessageModule(t)
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, answer)
	reg := h.extensions.reg
	p := reg.Snapshot(imessageExtensionID)
	if p == nil || p.Record.Source != extension.SourceBuiltin {
		t.Skip("the built-in imessage row is absent on this build")
	}
	ctx := context.Background()
	_, revision := reg.ConfigSnapshot(p)
	if _, err := reg.SaveConfig(ctx, imessageExtensionID, json.RawMessage(`{"machines":["mac"]}`), "test", false, revision); err != nil {
		t.Fatalf("save built-in imessage config: %v", err)
	}
	if err := reg.SetEnabled(ctx, imessageExtensionID, true, "test"); err != nil {
		t.Fatalf("enable built-in imessage row: %v", err)
	}
	return h
}

// setFakeMacOffline drops the fake node's peer so the manager's call fails with the local offline sentinel, as
// TestIMessageOldOrOfflineMac does; returns a restore function.
func setFakeMacOffline(m *Machine) func() {
	m.mu.Lock()
	peer := m.peer
	m.peer = nil
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.peer = peer
		m.mu.Unlock()
	}
}

// Both installations keep the original owner status and error explanations.
func TestIMessageProviderRoutesStatusParity(t *testing.T) {
	scenarios := []struct {
		name    string
		answer  func(string, json.RawMessage) (any, error)
		offline bool
		status  string
	}{
		{name: "ok", answer: imessageStatusAnswer("ok"), status: "ok"},
		{name: "no_permission_guide_via_ssh", answer: imessageStatusAnswer("no_permission"), status: "no_permission"},
		{name: "empty_list_not_a_mac", answer: imessageStatusAnswer("not_a_mac"), status: "not_configured"},
		{name: "offline_machine", answer: imessageStatusAnswer("ok"), offline: true, status: "error"},
		{name: "unknown_method_old_node", answer: imessageStatusAnswer("old_node"), status: "error"},
	}
	for _, tc := range scenarios {
		t.Run(tc.name, func(t *testing.T) {
			// Provider (approved package row) half, on every build tag.
			hp, mp := imessageProviderRouteHub(t, tc.answer)
			if tc.offline {
				restore := setFakeMacOffline(mp)
				defer restore()
			}
			codeP, outP := callIMessageLang(t, hp.routes(), http.MethodGet, "/api/v1/imessage", hp.cfg.Token, "", string(i18n.ZhHans))
			if codeP != http.StatusOK {
				t.Fatalf("provider GET /imessage: %d %v", codeP, outP)
			}
			if outP["status"] != tc.status {
				t.Fatalf("provider status = %v, want %q (body %s)", outP["status"], tc.status, imessageJSON(t, outP))
			}

			// Compare the embedded program when it is available.
			hm := imessageBuiltinRouteHub(t, tc.answer)
			if tc.offline {
				// The built-in hub's fake Mac is the one imessageNode added under the same id; find it.
				if mm := hm.localMachine("mac"); mm != nil {
					restore := setFakeMacOffline(mm)
					defer restore()
				}
			}
			codeM, outM := callIMessageLang(t, hm.routes(), http.MethodGet, "/api/v1/imessage", hm.cfg.Token, "", string(i18n.ZhHans))
			if codeM != http.StatusOK {
				t.Fatalf("builtin GET /imessage: %d %v", codeM, outM)
			}
			if !reflect.DeepEqual(outP, outM) {
				t.Errorf("Detail JSON differs between provider bridge and built-in connector:\nprovider: %s\nbuiltin: %s",
					imessageJSON(t, outP), imessageJSON(t, outM))
			}
		})
	}

	// Compare the four original explanations with the real standard program.
	t.Run("explain_languages", func(t *testing.T) {
		p := &providerReader{name: "示例 Mac"}
		remote := standard.NewRemote("mac", p.name, nil)
		parityCases := []struct {
			err       error
			key, code string
		}{
			{imessagewire.ErrOffline, "hub-imessage.offline", "offline"},
			{imessagewire.ErrNodeTooOld, "hub-imessage.node_too_old", "node_too_old"},
			{imessagewire.ErrNoPermission, "hub-imessage.no_permission", "no_permission"},
			{imessagewire.ErrNoChat, "hub-imessage.no_chat", "no_chat"},
		}
		for _, tc := range parityCases {
			if got, want := p.Explain(tc.err, i18n.ZhHans), remote.Explain(&ext.Error{Code: tc.code}); got != want {
				t.Errorf("owner explanation %q differs from program %q", got, want)
			}
			for _, lang := range []i18n.Lang{i18n.ZhHans, i18n.En, i18n.Ja} {
				want := i18n.T(lang, tc.key, i18n.Args{"name": "示例 Mac", "error": tc.err.Error()})
				if got := p.Explain(tc.err, lang); got != want {
					t.Errorf("%s %s = %q, want catalog %q", lang, tc.key, got, want)
				}
			}
		}
		// The new reader-starting key exists in all three languages and is not claimed as built-in parity.
		for _, lang := range []i18n.Lang{i18n.ZhHans, i18n.En, i18n.Ja} {
			want := i18n.T(lang, "hub-imessage.reader_starting", i18n.Args{"name": "示例 Mac"})
			if got := p.Explain(imessagewire.ErrReaderNotRunning, lang); got != want {
				t.Errorf("%s reader_starting = %q, want %q", lang, got, want)
			}
		}
		// The generic failure uses read_failed with the underlying error.
		generic := fmt.Errorf("sqlite locked")
		for _, lang := range []i18n.Lang{i18n.ZhHans, i18n.En, i18n.Ja} {
			want := i18n.T(lang, "hub-imessage.read_failed", i18n.Args{"name": "示例 Mac", "error": generic.Error()})
			if got := p.Explain(generic, lang); got != want {
				t.Errorf("%s read_failed = %q, want %q", lang, got, want)
			}
		}
		// The not-a-Mac state text is re-rendered per request language in Detail.
		notMac := &providerReader{name: "示例 Mac", status: string(imessagewire.ReaderStateNotConfigured), noEntry: true}
		for _, lang := range []i18n.Lang{i18n.ZhHans, i18n.En, i18n.Ja} {
			want := i18n.T(lang, "hub-imessage.not_a_mac", i18n.Args{"name": "示例 Mac"})
			if got := notMac.Detail(context.Background(), lang).Error; got != want {
				t.Errorf("%s not_a_mac Detail = %q, want %q", lang, got, want)
			}
		}
	})
}

// (b) The app's page routes pass the canned pages through unchanged, refuse bad ids locally, and map every reader
// failure to the same HTTP code and error code as the built-in. The host's own reads are only connector.list and
// connector.chats/older with id/limit/before and no keep.
func TestIMessageProviderRoutesPages(t *testing.T) {
	t.Run("chats_pass_through", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _ := imessageProviderRouteHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		code, out := callIMessageLang(t, h.routes(), http.MethodGet,
			"/api/v1/imessage/chats?limit=20&before=9.imessage-0123456789ab", h.cfg.Token, "", string(i18n.ZhHans))
		if code != http.StatusOK {
			t.Fatalf("chats: %d %v", code, out)
		}
		if got, want := imessageWireChats(t, out), imessageCannedChats(t, imessageChatsPage); !reflect.DeepEqual(got, want) {
			t.Fatalf("chats page not passed through unchanged:\n got %#v\nwant %#v", got, want)
		}
		methods, params := rec.snapshot()
		for _, m := range methods {
			if m != imessagewire.MethodList && m != imessagewire.MethodChats {
				t.Errorf("the host bridge made an unexpected read %q (only list/chats/older)", m)
			}
		}
		var chatsParam map[string]any
		for _, p := range params {
			if _, ok := p["keep"]; ok {
				t.Errorf("the host's own chats read must not send keep: %v", p)
			}
			if p["method"] == nil && p["id"] == imessagewire.ID && p["limit"] != nil && p["before"] != nil {
				chatsParam = p
			}
		}
		if chatsParam == nil {
			t.Fatalf("no connector.chats params recorded: %v / %v", methods, params)
		}
		if chatsParam["limit"] != float64(20) || chatsParam["before"] != "9.imessage-0123456789ab" || chatsParam["id"] != imessagewire.ID {
			t.Errorf("chats params = %v, want id/limit=20/before", chatsParam)
		}
	})

	t.Run("messages_pass_through", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _ := imessageProviderRouteHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		code, out := callIMessageLang(t, h.routes(), http.MethodGet,
			"/api/v1/imessage/chats/imessage-0123456789ab/messages?limit=5", h.cfg.Token, "", string(i18n.ZhHans))
		if code != http.StatusOK {
			t.Fatalf("messages: %d %v", code, out)
		}
		if got, want := imessageWireMessages(t, out), imessageCannedMessages(t, imessageProviderMessagesPage); !reflect.DeepEqual(got, want) {
			t.Fatalf("messages page not passed through unchanged:\n got %#v\nwant %#v", got, want)
		}
		_, params := rec.snapshot()
		var olderParam map[string]any
		for _, p := range params {
			if _, ok := p["keep"]; ok {
				t.Errorf("the host's own older read must not send keep: %v", p)
			}
			if p["chat"] != nil {
				olderParam = p
			}
		}
		if olderParam == nil {
			t.Fatalf("no connector.older params recorded: %v", params)
		}
		if olderParam["id"] != imessagewire.ID || olderParam["chat"] != "imessage-0123456789ab" ||
			olderParam["limit"] != float64(5) || olderParam["before"] != "" {
			t.Errorf("older params = %v, want id/chat/limit=5/before empty", olderParam)
		}
	})

	t.Run("invalid_chat_id_404_no_chat_and_no_mac_call", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/imessage/chats/not-a-chat/messages",
			"/api/v1/imessage/chats/imessage-0123456789a/messages", // 11 hex, not 12
			"/api/v1/imessage/chats/%2B15550100/messages",
		} {
			rec := &imessageRouteRecorder{}
			h, _ := imessageProviderRouteHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
			code, out := callIMessageLang(t, h.routes(), http.MethodGet, path, h.cfg.Token, "", string(i18n.ZhHans))
			if code != http.StatusNotFound || out["code"] != proto.CodeNoChat {
				t.Errorf("%s: code=%d out=%v, want 404 %s", path, code, out, proto.CodeNoChat)
			}
			methods, _ := rec.snapshot()
			for _, m := range methods {
				if m == imessagewire.MethodOlder {
					t.Errorf("%s: an invalid chat id reached the Mac as connector.older", path)
				}
			}
		}
	})

	// Error mapping for the chats route, in zh-Hans (byte-parity wording) and en (new catalog strings).
	errorCases := []struct {
		name       string
		scenario   string
		offline    bool
		wantCode   int
		wantCode2  string // body "code" for writeCode branches; empty for the 502 writeErr branch
		key        string
		zhContains string
	}{
		{name: "no_permission_403", scenario: "no_permission", wantCode: http.StatusForbidden, wantCode2: proto.CodeNoPermission,
			key: "hub-imessage.no_permission", zhContains: "完全磁盘访问权限"},
		{name: "old_node_409", scenario: "old_node", wantCode: http.StatusConflict, wantCode2: proto.CodeNodeOutdated,
			key: "hub-imessage.node_too_old", zhContains: "太旧"},
		{name: "offline_503", scenario: "", offline: true, wantCode: http.StatusServiceUnavailable, wantCode2: "offline",
			key: "hub-imessage.offline", zhContains: "不在线"},
		{name: "not_running_502", scenario: "not_running", wantCode: http.StatusBadGateway, wantCode2: imessagewire.CodeReaderNotRunning,
			key: "hub-imessage.reader_starting", zhContains: "还没运行"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &imessageRouteRecorder{}
			h, m := imessageProviderRouteHub(t, rec.answer(true, tc.scenario, imessageChatsPage, imessageProviderMessagesPage))
			if tc.offline {
				restore := setFakeMacOffline(m)
				defer restore()
			}
			code, out := callIMessageLang(t, h.routes(), http.MethodGet, "/api/v1/imessage/chats", h.cfg.Token, "", string(i18n.ZhHans))
			if code != tc.wantCode {
				t.Fatalf("zh request: code=%d out=%v, want %d", code, out, tc.wantCode)
			}
			if tc.wantCode2 != "" && out["code"] != tc.wantCode2 {
				t.Errorf("code = %v, want %q (body %v)", out["code"], tc.wantCode2, out)
			}
			msg, _ := out["error"].(string)
			if !strings.Contains(msg, tc.zhContains) {
				t.Errorf("zh error %q does not contain %q", msg, tc.zhContains)
			}
			wantZh := i18n.T(i18n.ZhHans, tc.key, i18n.Args{"name": "示例 Mac", "error": ""})
			// The page failure explains the mapped sentinel; for the keys without an {error} placeholder the catalog
			// text is the whole message. Compare the rendered key with the name argument only.
			if tc.key != "hub-imessage.read_failed" && msg != wantZh {
				t.Errorf("zh error = %q, want catalog %q", msg, wantZh)
			}
			codeEn, outEn := callIMessageLang(t, h.routes(), http.MethodGet, "/api/v1/imessage/chats", h.cfg.Token, "", string(i18n.En))
			if codeEn != tc.wantCode {
				t.Fatalf("en request: code=%d out=%v, want %d", codeEn, outEn, tc.wantCode)
			}
			wantEn := i18n.T(i18n.En, tc.key, i18n.Args{"name": "示例 Mac"})
			if got, _ := outEn["error"].(string); got != wantEn {
				t.Errorf("en error = %q, want %q", got, wantEn)
			}
		})
	}
}

// (c) No Mac picked in the approved row's configuration, or the row disabled: no surface, so every /api/v1/imessage
// route answers 404 not_configured exactly as when no provider exists.
func TestIMessageProviderRoutesNotConfigured(t *testing.T) {
	t.Run("approved_row_without_mac", func(t *testing.T) {
		h, _ := imessageMarketHub(t)
		imessageNode(t, h, imessageStatusAnswer("ok"))
		installOfficialIMessageRow(t, h, `{}`)
		t.Cleanup(func() {
			if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
				h.replaceIMessageProviderLocked(nil)
				h.imessageSettingsMu.unlock()
			}
		})
		if s := h.imessageSurface(); s != nil {
			t.Fatalf("surface with no picked Mac = %T, want nil", s)
		}
		mux := h.routes()
		for _, path := range []string{"/api/v1/imessage", "/api/v1/imessage/chats", "/api/v1/imessage/chats/imessage-0123456789ab/messages"} {
			code, out := call(t, mux, http.MethodGet, path, h.cfg.Token, "")
			if code != http.StatusNotFound || out["code"] != "not_configured" {
				t.Errorf("%s: %d %v, want 404 not_configured", path, code, out)
			}
		}
	})

	t.Run("approved_row_disabled", func(t *testing.T) {
		h, _ := imessageProviderRouteHub(t, imessageStatusAnswer("ok"))
		mux := h.routes()
		if code, out := call(t, mux, http.MethodGet, "/api/v1/imessage", h.cfg.Token, ""); code != http.StatusOK {
			t.Fatalf("precondition: enabled row serves: %d %v", code, out)
		}
		if err := h.extensions.reg.SetEnabled(context.Background(), imessageExtensionID, false, "test"); err != nil {
			t.Fatalf("disable row: %v", err)
		}
		if s := h.imessageSurface(); s != nil {
			t.Fatalf("surface after disable = %T, want nil", s)
		}
		for _, path := range []string{"/api/v1/imessage", "/api/v1/imessage/chats"} {
			code, out := call(t, mux, http.MethodGet, path, h.cfg.Token, "")
			if code != http.StatusNotFound || out["code"] != "not_configured" {
				t.Errorf("%s after disable: %d %v, want 404 not_configured", path, code, out)
			}
		}
	})
}

// (d) DELETE /api/v1/imessage/data while Hand to Persona is on answers 409 ai_on through the provider surface, the
// same guard the built-in route has (deletion is only allowed after the owner turns Hand to Persona off).
func TestIMessageProviderRoutesDeleteAIOn(t *testing.T) {
	h, _ := imessageProviderRouteHub(t, imessageStatusAnswer("ok"))
	mux := h.routes()
	code, out := call(t, mux, http.MethodDelete, "/api/v1/imessage/data", h.cfg.Token, "")
	if code != http.StatusConflict || out["code"] != "ai_on" {
		t.Fatalf("DELETE data with AI on: %d %v, want 409 ai_on", code, out)
	}
	if want := i18n.T(i18n.ZhHans, "hub-imessage.ai_on"); out["error"] != want {
		t.Errorf("ai_on text = %q, want %q", out["error"], want)
	}
	// The bridge still reports Hand to Persona on after the rejected delete.
	s := h.imessageSurface()
	if s == nil || !s.AI() {
		t.Fatalf("the rejected delete must leave the provider AI state on: %v", s)
	}
}
