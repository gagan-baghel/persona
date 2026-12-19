package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExtmgrTextSettingLateEditAndStaleRejectionPast120Chars(t *testing.T) {
	h := newTestManager(t)
	h.store = newMemStore()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	prefix := strings.Repeat("常规收件箱分拣规则说明行。\n", 18)
	initial := prefix + "尾条规则：版本一"
	proposed := prefix + "尾条规则：版本二"
	concurrent := prefix + "中段并发修改\n尾条规则：版本一"
	if err := h.store.PutSetting(ctx, "inbox.rules", initial); err != nil {
		t.Fatal(err)
	}

	var seen proto.Interaction
	th := hubOf(h)
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		seen = ix
		// Mutate stored rules past char 120 before approving.
		_ = h.store.PutSetting(ctx, "inbox.rules", concurrent)
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()

	args, _ := json.Marshal(map[string]any{"action": "set", "key": "inbox.rules", "value": proposed})
	_, err := h.toolPersonaSettings(ctx, "server", "s1", args)
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("expected ErrStale after concurrent inbox.rules edit past 120 chars, got %v", err)
	}
	if got := h.inboxRules(ctx); got != concurrent {
		t.Fatalf("concurrent inbox.rules change was overwritten: got %q, want %q", got, concurrent)
	}
	if !strings.Contains(seen.Summary, "版本一") || !strings.Contains(seen.Summary, "版本二") {
		t.Fatalf("summary clipped away late edit: %q", seen.Summary)
	}
	var raw map[string]any
	if err := json.Unmarshal(seen.ToolInput, &raw); err != nil {
		t.Fatalf("decode tool_input: %v", err)
	}
	if raw["key"] != "inbox.rules" || raw["before"] != initial || raw["after"] != proposed {
		t.Fatalf("tool_input missing full before/after: %+v", raw)
	}
}

func TestExtmgrMailAccountCardStrictlyRedactsSecrets(t *testing.T) {
	h := newTestManager(t)
	h.mail = &selfSettingsMail{}
	registerMailFixture(t, h)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	no := false
	hubOf(h).answer = func(proto.Interaction) proto.Resolution { return proto.Resolution{Allow: &no} }
	_, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(
		`{"action":"add","key":"mail.accounts","value":{"email":"me@example.com","password":"example-leaked-password"}}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	asked := hubOf(h).asked()
	if len(asked) != 1 {
		t.Fatalf("expected 1 card, got %d", len(asked))
	}
	ix := asked[0]
	if strings.Contains(ix.Summary, "example-leaked-password") || strings.Contains(string(ix.ToolInput), "example-leaked-password") {
		t.Fatalf("password leaked into mail account card: summary=%q input=%s", ix.Summary, string(ix.ToolInput))
	}
	var raw map[string]any
	if err := json.Unmarshal(ix.ToolInput, &raw); err != nil {
		t.Fatalf("decode tool_input: %v", err)
	}
	if raw["redacted"] != true || raw["key"] != "mail.accounts" {
		t.Fatalf("mail account tool_input must be redacted: %+v", raw)
	}
	for _, forbidden := range []string{"before", "after", "value"} {
		if _, exists := raw[forbidden]; exists {
			t.Fatalf("mail account tool_input must not contain %q: %+v", forbidden, raw)
		}
	}
}

func TestExtmgrExtensionSecretFieldRedactedAndLongFieldHasPreview(t *testing.T) {
	h := newTestManager(t)
	reg := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	manifest := &extension.Manifest{
		ManifestVersion: extension.ManifestVersion,
		ID:              "demo-ext",
		Name:            "示例扩展",
		Version:         "1.0.0",
		Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
		Configuration: json.RawMessage(`{
			"type":"object",
			"properties":{
				"notes":{"type":"string","title":"规则文本"},
				"webhook_url":{"type":"string","title":"Webhook"}
			}
		}`),
	}
	if err := reg.AddBuiltin(manifest, "/opt/example", true); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.extensions = newExtensions(t.TempDir(), nil, h.logf)
	h.extensions.reg = reg
	if err := reg.SetConfig(context.Background(), "demo-ext", json.RawMessage(`{"notes":"第一行\n第二行旧内容","webhook_url":"https://old.example/secret-1"}`), "test"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	no := false
	hubOf(h).answer = func(proto.Interaction) proto.Resolution { return proto.Resolution{Allow: &no} }

	// 1. Secret-named field must be redacted in both Summary and ToolInput.
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(
		`{"action":"set","key":"extension.demo-ext","value":{"webhook_url":"https://new.example/secret-2"}}`,
	)); err != nil {
		t.Fatal(err)
	}
	asked := hubOf(h).asked()
	if len(asked) != 1 {
		t.Fatalf("expected 1 card, got %d", len(asked))
	}
	for _, secret := range []string{"secret-1", "secret-2"} {
		if strings.Contains(asked[0].Summary, secret) || strings.Contains(string(asked[0].ToolInput), secret) {
			t.Fatalf("extension secret field %q leaked: summary=%q input=%s", secret, asked[0].Summary, string(asked[0].ToolInput))
		}
	}
	var secretInput map[string]any
	if err := json.Unmarshal(asked[0].ToolInput, &secretInput); err != nil {
		t.Fatal(err)
	}
	if secretInput["redacted"] != true {
		t.Fatalf("secret-only extension change must be redacted: %+v", secretInput)
	}

	// 2. Non-secret multi-line string field carries full before/after preview in ToolInput.
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(
		`{"action":"set","key":"extension.demo-ext","value":{"notes":"第一行\n第二行新内容"}}`,
	)); err != nil {
		t.Fatal(err)
	}
	asked = hubOf(h).asked()
	if len(asked) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(asked))
	}
	var textInput map[string]any
	if err := json.Unmarshal(asked[1].ToolInput, &textInput); err != nil {
		t.Fatal(err)
	}
	if textInput["before"] != "第一行\n第二行旧内容" || textInput["after"] != "第一行\n第二行新内容" {
		t.Fatalf("multi-line extension field missing before/after preview: %+v", textInput)
	}
}
