package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// fakeEntrySettings is an extension program's entry settings: two accounts with a level, a switch, a name and a
// credential-like field the hub must never offer.
type fakeEntrySettings struct {
	mu      sync.Mutex
	rev     int
	level   string
	inbox   bool
	updates []wire.EntrySettingsUpdateParams
	refuse  *rpc.Error
}

const fakeEntrySchema = `{"type":"object","properties":{
	"assistant_control":{"type":"string","title":"助手指挥","oneOf":[{"const":"off","title":"关闭"},{"const":"read","title":"只读"},{"const":"confirm","title":"每次确认"}]},
	"inbox":{"type":"boolean","title":"进收件箱"},
	"display_name":{"type":"string","title":"名称","maxLength":80},
	"api_token":{"type":"string","title":"令牌"},
	"model_host":{"type":"string","format":"uri","title":"地址"}}}`

func (f *fakeEntrySettings) call(_ context.Context, ext, method string, params, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ext != "example-agents" {
		return fmt.Errorf("unexpected extension %s", ext)
	}
	entry := func(id, title string) map[string]any {
		return map[string]any{"id": id, "title": title, "revision": fmt.Sprint(f.rev), "schema": json.RawMessage(fakeEntrySchema),
			"values": map[string]any{"assistant_control": f.level, "inbox": f.inbox, "display_name": title, "api_token": "never"}}
	}
	var res any
	switch method {
	case entrySettingsListMethod:
		if p := params.(wire.EntrySettingsListParams); p.Contribution != "accounts" {
			return fmt.Errorf("contribution %q", p.Contribution)
		}
		res = map[string]any{"entries": []any{entry("a1", "工作号"), map[string]any{"id": "enabled", "title": "x", "revision": "1",
			"schema": json.RawMessage(fakeEntrySchema), "values": map[string]any{}}, entry("bad.id", "坏的")}}
	case entrySettingsSetMethod:
		p := params.(wire.EntrySettingsUpdateParams)
		f.updates = append(f.updates, p)
		if f.refuse != nil {
			return f.refuse
		}
		if p.Revision != fmt.Sprint(f.rev) {
			return &rpc.Error{Code: wire.EntrySettingsErrorCodeStaleRevision, Message: "stale"}
		}
		if v, ok := p.Values["assistant_control"]; ok {
			_ = json.Unmarshal(v, &f.level)
		}
		if v, ok := p.Values["inbox"]; ok {
			_ = json.Unmarshal(v, &f.inbox)
		}
		f.rev++
		res = map[string]any{"entry": entry("a1", "工作号")}
	default:
		return fmt.Errorf("unexpected method %s", method)
	}
	raw, _ := json.Marshal(res)
	return json.Unmarshal(raw, out)
}

func entrySettingsHub(t *testing.T) (*Manager, *fakeEntrySettings) {
	t.Helper()
	h := newTestManager(t)
	reg := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	m := &extension.Manifest{ManifestVersion: extension.ManifestVersion, ID: "example-agents", Name: "示例助手", Version: "1.0.0",
		Engines:     extension.Engines{ExtensionProtocol: extension.Protocol},
		Contributes: map[string]json.RawMessage{"entry_settings": json.RawMessage(`[{"id":"accounts","title":"账号"}]`)}}
	if err := reg.AddBuiltin(m, "/opt/example", true); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.extensions = newExtensions(t.TempDir(), nil, h.logf)
	h.extensions.reg = reg
	f := &fakeEntrySettings{rev: 1, level: "off"}
	h.entrySettingsCallHook = f.call
	return h, f
}

// Each entry of an entry_settings contribution is extension.<id>.<entry> and each of its scalar fields
// extension.<id>.<entry>.<field>; credential-like and formatted fields, the reserved entry "enabled" and a bad entry
// id are never offered.
func TestEntrySettingsListAndGet(t *testing.T) {
	h, _ := entrySettingsHub(t)
	if p := h.extensions.reg.Snapshot("example-agents"); p == nil || p.Problem != "" {
		t.Fatalf("the extension did not load: %+v", p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.hubCall(ctx, extwire.HubSettingsList, nil); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range h.settingsList(ctx) {
		if strings.HasPrefix(s.Key, "extension.") {
			keys = append(keys, s.Key+" "+s.Title)
		}
	}
	list := strings.Join(keys, "\n")
	for _, want := range []string{`extension.example-agents.a1 `, `extension.example-agents.a1.assistant_control `,
		`extension.example-agents.a1.inbox `, `extension.example-agents.a1.display_name `, `示例助手中「工作号」的设置`} {
		if !strings.Contains(list, want) {
			t.Errorf("list lacks %s:\n%s", want, list)
		}
	}
	for _, never := range []string{"api_token", "model_host", "example-agents.enabled.", "bad.id", "bad-id"} {
		if strings.Contains(list, never) {
			t.Errorf("list offers %s:\n%s", never, list)
		}
	}
	got, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.example-agents.a1"}`))
	if err != nil || !strings.Contains(got, `- assistant_control ("助手指挥"): one of "off" (关闭), "read" (只读), "confirm" (每次确认); now "off"`) ||
		strings.Contains(got, "never") {
		t.Fatalf("get: %v\n%s", err, got)
	}
	one, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.example-agents.a1.inbox"}`))
	if err != nil || !strings.Contains(one, "- inbox") || strings.Contains(one, "assistant_control") {
		t.Fatalf("one field: %v\n%s", err, one)
	}
}

// A set is checked against the entry's schema before any card, asks the owner with before → after, and calls the
// extension with the card's revision only once the owner allowed it.
func TestEntrySettingsSetAsksTheOwner(t *testing.T) {
	h, f := entrySettingsHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	th := hubOf(h)
	var asked []proto.Interaction
	answer := func() proto.Resolution { a := true; return proto.Resolution{Allow: &a} }
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution { asked = append(asked, ix); return answer() }
	th.mu.Unlock()
	set := func(key, value string) (string, error) {
		return h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"`+key+`","value":`+value+`}`))
	}
	for _, bad := range [][2]string{{"extension.example-agents.a1", `{"assistant_control":"auto"}`}, {"extension.example-agents.a1", `{"api_token":"x"}`},
		{"extension.example-agents.a1", `{"inbox":null}`}, {"extension.example-agents.a1", `true`}, {"extension.example-agents.a1.inbox", `"yes"`}} {
		if _, err := set(bad[0], bad[1]); err == nil {
			t.Errorf("%s = %s: no error", bad[0], bad[1])
		}
	}
	if out, err := set("extension.example-agents.a1.assistant_control", `"off"`); err != nil || !strings.Contains(out, "没有变化") {
		t.Fatalf("unchanged: %q %v", out, err)
	}
	if len(asked) != 0 || len(f.updates) != 0 {
		t.Fatalf("a refused or unchanged value asked or wrote: %d %d", len(asked), len(f.updates))
	}

	// Declined: the extension is never called.
	answer = func() proto.Resolution { a := false; return proto.Resolution{Allow: &a} }
	if out, err := set("extension.example-agents.a1.assistant_control", `"read"`); err != nil || !strings.Contains(out, "declined") || len(f.updates) != 0 {
		t.Fatalf("declined: %q %v %d", out, err, len(f.updates))
	}
	if want := "改工作号 · 助手指挥：关闭 → 只读"; asked[0].Summary != want {
		t.Fatalf("the card says %q, not %q", asked[0].Summary, want)
	}

	// An assistant's autonomous answer is not the owner's: nothing is saved.
	answer = func() proto.Resolution {
		a := true
		return proto.Resolution{Allow: &a, AnsweredBy: proto.AnsweredByAssistant, Reason: "autonomous"}
	}
	if _, err := set("extension.example-agents.a1.assistant_control", `"read"`); len(f.updates) != 0 {
		t.Fatalf("an autonomous answer applied it: %v %d", err, len(f.updates))
	}

	// Approved: only what changed goes to the extension, with the revision the card showed.
	answer = func() proto.Resolution { a := true; return proto.Resolution{Allow: &a} }
	out, err := set("extension.example-agents.a1", `{"assistant_control":"confirm","inbox":false}`)
	if err != nil || !strings.Contains(out, "updated: assistant_control") || len(f.updates) != 1 {
		t.Fatalf("approved: %q %v %d", out, err, len(f.updates))
	}
	u := f.updates[0]
	if u.Contribution != "accounts" || u.Entry != "a1" || u.Revision != "1" || len(u.Values) != 1 || string(u.Values["assistant_control"]) != `"confirm"` || f.level != "confirm" {
		t.Fatalf("update: %+v level %s", u, f.level)
	}

	// The extension's own refusal is told verbatim, and nothing else is claimed.
	f.refuse = &rpc.Error{Code: wire.EntrySettingsErrorCodeInvalid, Message: "paused accounts cannot be raised"}
	if _, err := set("extension.example-agents.a1.inbox", `true`); err == nil || !strings.Contains(err.Error(), "paused accounts cannot be raised") {
		t.Fatalf("refusal: %v", err)
	}
}

// The extension is not running or does not answer: its entries are simply not offered.
func TestEntrySettingsUnavailable(t *testing.T) {
	h, _ := entrySettingsHub(t)
	h.entrySettingsCallHook = func(context.Context, string, string, any, any) error { return errors.New("not running") }
	for _, s := range h.selfSettings(t.Context()) {
		if strings.HasPrefix(s.key, "extension.example-agents.") && s.key != "extension.example-agents.enabled" {
			t.Fatalf("offered %s while the extension does not answer", s.key)
		}
	}
}

// The change is owner-only: its prepared operation refuses autonomous approval.
func TestEntrySettingsChangeIsOwnerOnly(t *testing.T) {
	h, _ := entrySettingsHub(t)
	c, err := h.setEntrySettings(t.Context(), "example-agents", "accounts", "a1", "assistant_control", json.RawMessage(`"read"`))
	if err != nil || c == nil || c.apply == nil || !c.ownerOnly || c.runtime != nil {
		t.Fatalf("change: %+v %v", c, err)
	}
}
