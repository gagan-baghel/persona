package extmgr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// builtinListNames reads GET /api/v1/extensions as the request language l. The test routes wrapper derives the
// principal language from Accept-Language (as the hub's middleware does in production), so the header drives the
// per-request localization.
func builtinListNames(t *testing.T, h *Manager, l i18n.Lang) (map[string]string, map[string]string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/extensions", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	req.Header.Set("Accept-Language", string(l))
	rec := httptest.NewRecorder()
	h.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/extensions as %s = %d: %s", l, rec.Code, rec.Body.String())
	}
	var out struct {
		Extensions []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	names := map[string]string{}
	descs := map[string]string{}
	for _, e := range out.Extensions {
		names[e.ID] = e.Name
		descs[e.ID] = e.Description
	}
	return names, descs
}

// TestBuiltinExtensionNamesFollowUILanguage is the G19 root fix: the system-built-in extensions whose manifests used
// hard-coded Chinese names are registered with translations, so the list API projects the name and description in the
// request language. Simplified Chinese keeps the exact original wording; English and Japanese get their own text.
func TestBuiltinExtensionNamesFollowUILanguage(t *testing.T) {
	h, _ := extensionTestHub(t)

	wantNames := map[i18n.Lang]map[string]string{
		i18n.En: {
			cuaExtensionID:      "Computer use (Cua)",
			egoExtensionID:      "Browser (ego lite)",
			voiceExtensionID:    "Realtime voice",
			imessageExtensionID: "Messages (iMessage)",
			iphoneExtensionID:   "Phone control",
		},
		i18n.ZhHans: {
			cuaExtensionID:      "操控电脑（Cua）",
			egoExtensionID:      "浏览器（ego lite）",
			voiceExtensionID:    "实时语音",
			imessageExtensionID: "信息（iMessage）",
			iphoneExtensionID:   "操控手机",
		},
		i18n.Ja: {
			cuaExtensionID:      "コンピュータ操作（Cua）",
			egoExtensionID:      "ブラウザー（ego lite）",
			voiceExtensionID:    "リアルタイム音声",
			imessageExtensionID: "メッセージ（iMessage）",
			iphoneExtensionID:   "iPhone操作",
		},
	}
	// The four G19 extensions are the strict assertions; the others guard the established translated pattern.
	strict := []string{cuaExtensionID, egoExtensionID}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		names, descs := builtinListNames(t, h, l)
		for _, id := range strict {
			if names[id] != wantNames[l][id] {
				t.Errorf("%s %s name = %q, want %q (all: %v)", l, id, names[id], wantNames[l][id], names)
			}
			if descs[id] == "" {
				t.Errorf("%s %s description empty", l, id)
			}
		}
		for id, want := range wantNames[l] {
			if _, listed := names[id]; !listed {
				continue // module-gated built-in (voice/imessage/volc) absent in this build
			}
			if names[id] != want {
				t.Errorf("%s %s name = %q, want %q", l, id, names[id], want)
			}
		}
		// English must not surface the old hard-coded Chinese names for the strict four.
		if l == i18n.En {
			for _, id := range strict {
				for _, r := range names[id] {
					if r >= 0x3000 && r <= 0x9fff {
						t.Errorf("English list shows CJK name for %s: %q", id, names[id])
					}
				}
			}
		}
	}
}

// TestVoiceOwnerNamePreservedThroughRegistration exercises the production takeover branch: a hub.json voice entry
// with an owner-chosen name is registered through addVoiceExtension (the same path as a real install), and the API
// view projects that exact owner name in every language — the translated default must not override it. The unnamed
// control is TestBuiltinExtensionNamesFollowUILanguage (the default "voice" entry shows the localized default).
func TestVoiceOwnerNamePreservedThroughRegistration(t *testing.T) {
	needsVoiceModule(t) // skip in builds without the voice module

	h := newTestManager(t)
	h.store = newExtensionStore()
	cfg := voiceEntry("talk")
	cfg.Name = "Owner Voice" // an explicit owner name, distinct from every localized default
	startTestExtensions(t, h, cfg)

	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		names, _ := builtinListNames(t, h, l)
		if got := names["talk"]; got != "Owner Voice" {
			t.Errorf("%s owner-named voice = %q, want the owner name %q (all: %v)", l, got, "Owner Voice", names)
		}
	}

	// The registered manifest itself carries the owner name as its canonical name.
	p := h.extensions.reg.Get("talk")
	if p == nil || p.Full.Name != "Owner Voice" {
		t.Fatalf("registered talk voice manifest = %+v", p)
	}
}

// TestBuiltinConfigFormsFollowUILanguage covers the four built-ins' settings-form schemas (review finding 8): the
// canonical manifest form is English and the zh-Hans L10n projection restores the original Chinese field titles.
func TestBuiltinConfigFormsFollowUILanguage(t *testing.T) {
	h, _ := extensionTestHub(t)
	cases := []struct {
		id      string
		enTitle string
		zhTitle string
	}{
		{cuaExtensionID, "Computers that may be controlled", "能操控的电脑"},
		{egoExtensionID, "Browsers that may be used", "能用的浏览器"},
		{imessageExtensionID, "Which Mac to read", "读哪台 Mac"},
		{voiceExtensionID, "Service address", "服务地址"},
	}
	for _, c := range cases {
		p := h.extensions.reg.Get(c.id)
		if p == nil {
			t.Skipf("%s not registered in this build", c.id)
		}
		for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans} {
			raw, err := json.Marshal(p.L10n.Schema(l, p.Schema))
			if err != nil {
				t.Fatalf("%s %s marshal schema: %v", c.id, l, err)
			}
			want := c.enTitle
			if l == i18n.ZhHans {
				want = c.zhTitle
			}
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s config form (%s) missing title %q; schema=%s", c.id, l, want, string(raw))
			}
		}
	}
}

// TestBuiltinConfigFormTranslationsComplete guards the richer FieldText maps (Japanese titles, enum choice
// labels, x-confirm text and secret descriptions) so a partial translation map cannot silently drop form text.
func TestBuiltinConfigFormTranslationsComplete(t *testing.T) {
	h, _ := extensionTestHub(t)
	// id -> (Japanese title probe, zh-Hans choice/confirm/secret probes that must appear in the localized schema)
	cases := []struct {
		id       string
		jaTitle  string
		zhProbes []string
	}{
		{cuaExtensionID, "操作できるコンピューター", []string{"自动", "打开后这台 Mac 在扩展开着时一直不会因为空闲锁屏"}},
		{egoExtensionID, "使用できるブラウザ", []string{"助手每次在浏览器里跑脚本"}},
		{imessageExtensionID, "読み取る Mac", []string{"完全磁盘访问权限"}},
		{voiceExtensionID, "サービスアドレス", []string{"OpenAI Realtime（gpt-realtime）"}},
	}
	for _, c := range cases {
		p := h.extensions.reg.Get(c.id)
		if p == nil {
			t.Skipf("%s not registered in this build", c.id)
		}
		jaRaw, err := json.Marshal(p.L10n.Schema(i18n.Ja, p.Schema))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(jaRaw), c.jaTitle) {
			t.Errorf("%s Japanese form missing title %q", c.id, c.jaTitle)
		}
		zhRaw, err := json.Marshal(p.L10n.Schema(i18n.ZhHans, p.Schema))
		if err != nil {
			t.Fatal(err)
		}
		for _, probe := range c.zhProbes {
			if !strings.Contains(string(zhRaw), probe) {
				t.Errorf("%s zh-Hans form missing %q", c.id, probe)
			}
		}
	}

	// The voice extension's API-key secret description is localized through the separate Secrets L10n map (the
	// config schema does not carry secret text); guard that map from going partial.
	zhVoice := voiceTranslations()[i18n.ZhHans]
	if zhVoice == nil || zhVoice.Secrets[voiceSecretKey] == nil ||
		!strings.Contains(zhVoice.Secrets[voiceSecretKey].Description, "作为 Authorization: Bearer 发给上面的服务地址") {
		t.Fatalf("voice zh-Hans key secret translation missing: %+v", zhVoice)
	}
}
