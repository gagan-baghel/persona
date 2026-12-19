package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// extensionSettingsHub is a manager with an extension of every kind of field, one without a form and one set in
// manager.json.
func extensionSettingsHub(t *testing.T) *Manager {
	t.Helper()
	h := newTestManager(t)
	reg := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	add := func(id, name, schema string) {
		m := &extension.Manifest{ManifestVersion: extension.ManifestVersion, ID: id, Name: name, Version: "1.0.0",
			Engines: extension.Engines{ExtensionProtocol: extension.Protocol}, Configuration: json.RawMessage(schema)}
		if err := reg.AddBuiltin(m, "/opt/example", true); err != nil {
			t.Fatal(err)
		}
	}
	add("example-chat", "示例聊天", `{"type":"object","properties":{
		"agent":{"type":"boolean","title":"聊天里的 /agent","default":false,"description":"发 /agent 交给助手","x-confirm":"会以你的身份回复"},
		"agent_machine":{"type":"string","format":"machine","title":"在哪台电脑上跑"},
		"agent_launcher":{"type":"string","format":"launcher","title":"用的启动器"},
		"reply_mode":{"type":"string","title":"回复方式","default":"quote","oneOf":[{"const":"quote","title":"引用回复"},{"const":"thread","title":"回复到话题"}]},
		"hours":{"type":"integer","title":"接着多久","minimum":1,"maximum":72,"default":4},
		"allow":{"type":"array","title":"白名单","items":{"type":"string","maxLength":200},"uniqueItems":true},
		"proxy":{"type":"object","title":"代理","properties":{"host":{"type":"string","title":"主机"},"port":{"type":"integer","title":"端口","default":8080}}}}}`)
	add("example-bare", "示例无设置", `{"type":"object","properties":{}}`)
	if err := reg.AddHubJSON(&extension.Manifest{ManifestVersion: extension.ManifestVersion, ID: "example-fixed", Name: "示例固定", Version: "1.0.0",
		Engines: extension.Engines{ExtensionProtocol: extension.Protocol}}, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.extensions = newExtensions(t.TempDir(), nil, h.logf)
	h.extensions.reg = reg
	if err := reg.SetConfig(context.Background(), "example-chat", json.RawMessage(`{"hours":8,"allow":["产品群"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	return h
}

// Every configurable extension with a form is extension.<id> in persona_settings; get reads each field with its kind,
// value and default for the model.
func TestSelfSettingsExtensionList(t *testing.T) {
	h := extensionSettingsHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := h.hubCall(ctx, extwire.HubSettingsList, nil)
	raw, _ := json.Marshal(out)
	list := string(raw)
	if err != nil || !strings.Contains(list, `"key":"extension.example-chat","title":"示例聊天的设置"`) || !strings.Contains(list, `"actions":["get","set"]`) {
		t.Fatalf("list: %v\n%s", err, list)
	}
	if strings.Contains(list, `"key":"extension.example-bare"`) || strings.Contains(list, "example-fixed") {
		t.Fatalf("an extension without a form has a form entry, or one set in manager.json is listed:\n%s", list)
	}
	if !strings.Contains(list, `"key":"extension.example-chat.enabled"`) || !strings.Contains(list, `"key":"extension.example-bare.enabled"`) {
		t.Fatalf("switchable extensions lack enabled entry:\n%s", list)
	}
	got, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.example-chat"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`- agent ("聊天里的 /agent"): true or false; now false (the default)`,
		`  发 /agent 交给助手`,
		`- agent_machine ("在哪台电脑上跑"): a machine id (machines_list); now not set`,
		`- agent_launcher ("用的启动器"): a launcher name of this hub; now not set`,
		`- reply_mode ("回复方式"): one of "quote" (引用回复), "thread" (回复到话题); now "quote" (the default)`,
		`- hours ("接着多久"): a whole number from 1 up to 72; now 8`,
		`- allow ("白名单"): a list, each text of at most 200 characters; now ["产品群"]`,
		`- proxy ("代理"): a group of these fields`,
		`  - port ("端口"): a whole number; now 8080 (the default)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("get lacks %q:\n%s", want, got)
		}
	}
	// manager.json's is not reachable by key either.
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.example-fixed"}`)); err == nil {
		t.Fatal("manager.json's extension read through persona_settings")
	}
}

func TestSettingsV2ExtensionCatalog(t *testing.T) {
	h := extensionSettingsHub(t)
	for _, tc := range []struct {
		filter assistantwire.SettingsFilter
		key    string
	}{
		{assistantwire.SettingsFilter{Category: " EXTENSION ", Query: "EXAMPLE-BARE"}, "extension.example-bare.enabled"},
		{assistantwire.SettingsFilter{Category: "inbox", Query: "agent_rules"}, "inbox.agent_rules"},
		{assistantwire.SettingsFilter{Category: "inbox", Query: "example-bare"}, ""},
		{assistantwire.SettingsFilter{Category: "extension", Query: "example-fixed"}, ""},
	} {
		catalog, err := h.ListExtensionSettings(t.Context(), tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		if tc.key == "" {
			if len(catalog.Settings) != 0 {
				t.Fatalf("filter %+v unexpectedly matched %+v", tc.filter, catalog)
			}
		} else if len(catalog.Settings) != 1 || catalog.Settings[0].Key != tc.key ||
			catalog.Settings[0].Category != strings.ToLower(strings.TrimSpace(tc.filter.Category)) {
			t.Fatalf("filter %+v yielded %+v, want %s", tc.filter, catalog, tc.key)
		}
	}
	t.Log("extension manager matched its own category and query across inbox and extension settings")
}

// set is held to the schema before any card, shows each changed field before → after (with the sentence a switch
// asks before it is turned on), and only approved saves exactly those fields; null puts one back to its default.
func TestSelfSettingsExtensionSet(t *testing.T) {
	h := extensionSettingsHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	th := hubOf(h)
	var asked []proto.Interaction
	allow := true
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		asked = append(asked, ix)
		a := allow
		return proto.Resolution{Allow: &a}
	}
	th.mu.Unlock()
	set := func(value string) (string, error) {
		return h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.example-chat","value":`+value+`}`))
	}
	config := func() map[string]any {
		var c map[string]any
		_ = json.Unmarshal(h.extensions.reg.SavedConfig(h.extensions.reg.Get("example-chat")), &c)
		return c
	}

	// Refused before a card: not an object, a field it doesn't have, a value outside the schema.
	for _, bad := range []string{`true`, `{"agnet":true}`, `{"hours":100}`, `{"reply_mode":"email"}`, `{"agent_launcher":""}`,
		`{"proxy":{"user":"me"}}`, `{"proxy":"host"}`} {
		if _, err := set(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	if _, err := set(`{"hours":100}`); err == nil || !strings.Contains(err.Error(), "hours") {
		t.Errorf("the refusal says which field: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("a card for a refused value: %+v", asked)
	}
	// The same values: no card.
	if out, err := set(`{"hours":8}`); err != nil || !strings.Contains(out, "没有变化") || len(asked) != 0 {
		t.Fatalf("unchanged: %q %v %d", out, err, len(asked))
	}

	// Declined: nothing changes.
	allow = false
	out, err := set(`{"agent":true,"reply_mode":"thread"}`)
	if err != nil || !strings.Contains(out, "declined") || len(asked) != 1 || config()["agent"] != nil {
		t.Fatalf("declined: %q %v %v", out, err, config())
	}
	ix := asked[0]
	if ix.ToolName != "persona_settings" || ix.Kind != proto.IxPermission || ix.MachineID != "server" || ix.SessionID != "s1" ||
		!strings.Contains(string(ix.ToolInput), "示例聊天的设置") {
		t.Fatalf("the card: %+v", ix)
	}
	if want := "改聊天里的 /agent：关（默认） → 开\n会以你的身份回复\n改回复方式：引用回复（默认） → 回复到话题"; ix.Summary != want {
		t.Fatalf("the card says\n%s\nnot\n%s", ix.Summary, want)
	}

	// Approved: only those fields change, the others are kept.
	allow = true
	out, err = set(`{"agent":true,"agent_launcher":"work_gw","agent_machine":"studio","proxy":{"host":"proxy.example.com"}}`)
	if err != nil || !strings.Contains(out, "updated") {
		t.Fatalf("approved: %q %v", out, err)
	}
	if want := "改聊天里的 /agent：关（默认） → 开\n会以你的身份回复\n改在哪台电脑上跑：（无） → studio\n改用的启动器：（无） → work_gw\n改代理 · 主机：（无） → proxy.example.com"; asked[1].Summary != want {
		t.Fatalf("the card says\n%s\nnot\n%s", asked[1].Summary, want)
	}
	c := config()
	if c["agent"] != true || c["agent_launcher"] != "work_gw" || c["agent_machine"] != "studio" || c["hours"] != float64(8) ||
		c["proxy"].(map[string]any)["host"] != "proxy.example.com" || len(c["allow"].([]any)) != 1 {
		t.Fatalf("saved: %v", c)
	}
	// What the extension gets has the defaults filled in.
	var eff map[string]any
	_ = json.Unmarshal(h.extensions.reg.Config(h.extensions.reg.Get("example-chat")), &eff)
	if eff["agent"] != true || eff["reply_mode"] != "quote" || eff["proxy"].(map[string]any)["port"] != float64(8080) {
		t.Fatalf("effective: %v", eff)
	}

	// null puts a field back to its default; a list joined; turning a switch off asks nothing more.
	out, err = set(`{"agent":null,"hours":null,"allow":["产品群","值班群"]}`)
	if err != nil || !strings.Contains(out, "updated") {
		t.Fatalf("reset: %q %v", out, err)
	}
	if want := "改聊天里的 /agent：开 → 关（默认）\n改接着多久：8 → 4（默认）\n改白名单：产品群 → 产品群、值班群"; asked[2].Summary != want {
		t.Fatalf("the card says\n%s\nnot\n%s", asked[2].Summary, want)
	}
	if c := config(); c["agent"] != nil || c["hours"] != nil || len(c["allow"].([]any)) != 2 || c["agent_launcher"] != "work_gw" {
		t.Fatalf("after reset: %v", c)
	}
}

// A field changed elsewhere while the card waited is not overwritten with a value the user didn't see beside it.
func TestSelfSettingsExtensionChangedMeanwhile(t *testing.T) {
	h := extensionSettingsHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	th := hubOf(h)
	userHours := 12
	th.mu.Lock()
	th.answer = func(proto.Interaction) proto.Resolution {
		// The phone's settings page saved hours while the card was open.
		cfg := fmt.Sprintf(`{"hours":%d,"allow":["产品群"]}`, userHours)
		if err := h.extensions.reg.SetConfig(ctx, "example-chat", json.RawMessage(cfg), "device:phone"); err != nil {
			t.Error(err)
		}
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()
	_, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.example-chat","value":{"hours":24}}`))
	if err == nil || !strings.Contains(err.Error(), "changed since the card") {
		t.Fatalf("err: %v", err)
	}
	var c map[string]any
	_ = json.Unmarshal(h.extensions.reg.SavedConfig(h.extensions.reg.Get("example-chat")), &c)
	if c["hours"] != float64(12) {
		t.Fatalf("overwritten: %v", c)
	}
	userHours = 18
	_, err = h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.example-chat","value":{"reply_mode":"thread"}}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(h.extensions.reg.SavedConfig(h.extensions.reg.Get("example-chat")), &c)
	if c["hours"] != float64(18) || c["reply_mode"] != "thread" {
		t.Fatalf("disjoint edits were not both kept: %v", c)
	}
}

func TestSelfSettingsExtensionChecksRevisionAtCommit(t *testing.T) {
	h, _ := extensionTestHub(t)
	const id = "example-config"
	const path = "/api/v1/extensions/" + id + "/-/"
	reg := h.extensions.reg
	if err := reg.AddBuiltin(&extension.Manifest{ID: id, Name: "Example Config", Version: "1.0.0", SettingsCheck: true,
		Configuration: json.RawMessage(`{"type":"object","properties":{"first":{"type":"string"},"second":{"type":"string"}}}`)}, "", false); err != nil {
		t.Fatal(err)
	}
	change, err := h.setExtensionSettings(id, "Example Config", json.RawMessage(`{"first":"assistant draft"}`))
	if err != nil || change == nil || change.apply == nil {
		t.Fatalf("prepare approval: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	checking, resume := make(chan struct{}), make(chan struct{})
	reg.SettingsCheck = func(_ context.Context, _ *extension.Extension, cfg json.RawMessage, _ map[string]string) error {
		if !strings.Contains(string(cfg), "assistant draft") {
			return nil
		}
		close(checking)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	pending := make(chan error, 1)
	go func() {
		_, err := change.apply(ctx, nil)
		pending <- err
	}()
	select {
	case <-checking:
	case <-ctx.Done():
		t.Fatal("the approved edit did not reach its settings check")
	}
	mux := h.routes()
	token := deviceToken("settings-device", roleFull)
	_, base := call(t, mux, http.MethodGet, path, token, "")
	save := func(config string, revision any) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"config":%s,"expected_revision":%q}`, config, revision)
		code, out := call(t, mux, http.MethodPut, path+"config", token, body)
		if code != http.StatusOK || out["revision"] == revision {
			t.Fatalf("user save: %d %v", code, out)
		}
		return out
	}
	changed := save(`{"second":"user edit"}`, base["revision"])
	restored := save(`{}`, changed["revision"])
	// The saved fields match the original snapshot again, but two user commits have advanced the revision.
	close(resume)
	if err := <-pending; !errors.Is(err, extension.ErrSettingsMoved) {
		t.Fatalf("assistant apply after the user edits: %v", err)
	}
	code, out := call(t, mux, http.MethodGet, path, token, "")
	if code != http.StatusOK || out["revision"] != restored["revision"] || len(out["config"].(map[string]any)) != 0 {
		t.Fatalf("assistant changed the user's configuration: %d %v", code, out)
	}
}
