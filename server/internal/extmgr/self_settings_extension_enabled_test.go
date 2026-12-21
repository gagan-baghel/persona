package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func extensionEnabledTestHub(t *testing.T) (*Manager, *extensionStore) {
	t.Helper()
	h, store := extensionTestHub(t)
	reg := h.extensions.reg
	addBuiltin := func(id, name, schema string, enabled bool) {
		t.Helper()
		m := &extension.Manifest{
			ManifestVersion: extension.ManifestVersion,
			ID:              id,
			Name:            name,
			Version:         "1.0.0",
			Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
			Configuration:   json.RawMessage(schema),
		}
		if err := reg.AddBuiltin(m, "/opt/sample", enabled); err != nil {
			t.Fatal(err)
		}
	}
	addBuiltin("sample-ext", "Sample Ext", `{"type":"object","properties":{"mode":{"type":"string","title":"Mode"}}}`, true)
	addBuiltin("sample-bare", "Sample Bare", `{"type":"object","properties":{}}`, false)
	addBuiltin("sample-held", "Sample Held", `{"type":"object","properties":{}}`, false)
	reg.KeepOff("sample-held", errors.New("held off in manager config"))
	if err := reg.AddHubJSON(&extension.Manifest{
		ManifestVersion: extension.ManifestVersion,
		ID:              "sample-fixed",
		Name:            "Sample Fixed",
		Version:         "1.0.0",
		Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	devDir := declarativePackage(t, `{"manifest_version":1,"id":"sample-dev","name":"Sample Dev","version":"1.0.0","contributes":{"providers":[{"id":"dev-p","name":"Dev P","base_url":"https://dev.example.com"}]}}`)
	if _, err := reg.AddDev(devDir, nil, nil); err != nil {
		t.Fatal(err)
	}
	return h, store
}

func installDeclarativeExt(t *testing.T, reg *extension.Registry, manifestJSON string) {
	t.Helper()
	dir := declarativePackage(t, manifestJSON)
	pv, err := reg.Preview(t.Context(), "dir:"+dir, "")
	if err != nil {
		t.Fatalf("preview %s: %v", manifestJSON, err)
	}
	if _, err := reg.Install(t.Context(), pv.ID, pv.Digest, "test"); err != nil {
		t.Fatalf("install %s: %v", manifestJSON, err)
	}
}

func TestSelfSettingsExtensionEnabledListAndGet(t *testing.T) {
	h, _ := extensionEnabledTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	out, err := h.hubCall(ctx, extwire.HubSettingsList, nil)
	if err != nil {
		t.Fatalf("HubSettingsList: %v", err)
	}
	raw, _ := json.Marshal(out)
	list := string(raw)
	for _, want := range []string{
		`"key":"extension.sample-ext.enabled"`,
		`"key":"extension.sample-ext"`,
		`"key":"extension.sample-bare.enabled"`,
	} {
		if !strings.Contains(list, want) {
			t.Fatalf("list missing %s:\n%s", want, list)
		}
	}
	for _, forbid := range []string{
		`"key":"extension.sample-bare"`,
		`"sample-fixed"`,
		`"sample-dev"`,
	} {
		if strings.Contains(list, forbid) {
			t.Fatalf("list unexpectedly contains %s:\n%s", forbid, list)
		}
	}

	gotOn, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-ext.enabled"}`))
	if err != nil {
		t.Fatalf("get sample-ext.enabled: %v", err)
	}
	if !strings.Contains(gotOn, "Sample Ext (sample-ext): enabled (true)") {
		t.Fatalf("unexpected get output for enabled ext:\n%s", gotOn)
	}

	gotOff, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-bare.enabled"}`))
	if err != nil {
		t.Fatalf("get sample-bare.enabled: %v", err)
	}
	if !strings.Contains(gotOff, "Sample Bare (sample-bare): disabled (false)") {
		t.Fatalf("unexpected get output for disabled ext:\n%s", gotOff)
	}

	// Unknown, read-only, and dev extensions are rejected with zero cards.
	for _, key := range []string{"extension.unknown-ext.enabled", "extension.sample-fixed.enabled", "extension.sample-dev.enabled"} {
		if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"`+key+`"}`)); err == nil {
			t.Fatalf("get %s succeeded unexpectedly", key)
		}
		if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"`+key+`","value":false}`)); err == nil {
			t.Fatalf("set %s succeeded unexpectedly", key)
		}
	}
}

func TestSelfSettingsExtensionEnabledApproveAndDeny(t *testing.T) {
	h, store := extensionEnabledTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var changes []extension.Change
	prevOnChange := h.extensions.reg.OnChange
	h.extensions.reg.OnChange = func(c extension.Change) {
		changes = append(changes, c)
		if prevOnChange != nil {
			prevOnChange(c)
		}
	}

	th := hubOf(h)
	var asked []proto.Interaction
	answer := func(proto.Interaction) proto.Resolution {
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		asked = append(asked, ix)
		return answer(ix)
	}
	th.mu.Unlock()

	callSet := func(key, value string) (string, error) {
		return h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"`+key+`","value":`+value+`}`))
	}

	// Malformed inputs fail before any confirmation card is created.
	for _, bad := range []string{`"true"`, `1`, `null`, `[]`, `{}`, `{"cascade":true}`, `{"enabled":false,"extra":1}`} {
		if _, err := callSet("extension.sample-ext.enabled", bad); err == nil {
			t.Errorf("bad value %s succeeded", bad)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("malformed inputs triggered %d cards", len(asked))
	}

	// No-op returns no change with zero cards.
	if out, err := callSet("extension.sample-ext.enabled", `true`); err != nil || !strings.Contains(out, "没有变化") || len(asked) != 0 {
		t.Fatalf("no-op enable: out=%q err=%v asked=%d", out, err, len(asked))
	}
	if out, err := callSet("extension.sample-bare.enabled", `false`); err != nil || !strings.Contains(out, "没有变化") || len(asked) != 0 {
		t.Fatalf("no-op disable: out=%q err=%v asked=%d", out, err, len(asked))
	}

	// CanEnable and KeepOff refusals fail before any card is created.
	h.extensions.reg.CanEnable = func(_ context.Context, _ extension.Record, m *extension.Manifest) error {
		if m.ID == "sample-bare" {
			return errors.New("triage model is not configured")
		}
		return nil
	}
	if _, err := callSet("extension.sample-bare.enabled", `true`); err == nil || !strings.Contains(err.Error(), "triage model") || len(asked) != 0 {
		t.Fatalf("CanEnable refusal: err=%v asked=%d", err, len(asked))
	}
	h.extensions.reg.CanEnable = nil
	if _, err := callSet("extension.sample-held.enabled", `true`); err == nil || !strings.Contains(err.Error(), "held off in manager config") || len(asked) != 0 {
		t.Fatalf("KeepOff refusal: err=%v asked=%d", err, len(asked))
	}

	// Declined by user: confirmation card is shown, zero state changes.
	answer = func(proto.Interaction) proto.Resolution {
		no := false
		return proto.Resolution{Allow: &no}
	}
	out, err := callSet("extension.sample-ext.enabled", `false`)
	if err != nil || !strings.Contains(out, "declined") {
		t.Fatalf("declined disable: out=%q err=%v", out, err)
	}
	if !h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext was disabled despite user decline")
	}
	if len(asked) != 1 {
		t.Fatalf("asked = %d, want 1", len(asked))
	}
	ix := asked[0]
	if ix.ToolName != "persona_settings" || ix.Kind != proto.IxPermission || ix.DecisionClass != proto.DecisionIrreversible {
		t.Fatalf("unexpected confirmation card metadata: %+v", ix)
	}
	if want := "改Sample Ext的启用状态：启用 → 停用"; ix.Summary != want {
		t.Fatalf("card summary = %q, want %q", ix.Summary, want)
	}

	// Unanswered / non-human resolutions must never toggle the extension.
	yes := true
	for name, res := range map[string]proto.Resolution{
		"dismissed":           {Dismiss: true},
		"cancelled":           {Cancel: true},
		"assistant-attempted": {Allow: &yes, AnsweredBy: proto.AnsweredByAssistant},
	} {
		answer = func(proto.Interaction) proto.Resolution { return res }
		got, err := callSet("extension.sample-ext.enabled", `false`)
		if err != nil || got != prompts.RenderSettingUnanswered() {
			t.Fatalf("%s: out=%q err=%v", name, got, err)
		}
		if !h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
			t.Fatalf("%s: sample-ext was disabled without human approval", name)
		}
	}

	// Approved disable: toggles extension off, fires OnChange, records audit.
	answer = func(proto.Interaction) proto.Resolution {
		allow := true
		return proto.Resolution{Allow: &allow}
	}
	out, err = callSet("extension.sample-ext.enabled", `false`)
	if err != nil || !strings.Contains(out, "Sample Ext (sample-ext) is now disabled.") {
		t.Fatalf("approved disable: out=%q err=%v", out, err)
	}
	if h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext stayed enabled after approval")
	}
	gotAfterDisable, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-ext.enabled"}`))
	if err != nil || !strings.Contains(gotAfterDisable, "disabled (false)") {
		t.Fatalf("get after disable: %q %v", gotAfterDisable, err)
	}

	// Approved enable via object form: toggles extension back on.
	out, err = callSet("extension.sample-ext.enabled", `{"enabled":true}`)
	if err != nil || !strings.Contains(out, "Sample Ext (sample-ext) is now enabled.") {
		t.Fatalf("approved enable: out=%q err=%v", out, err)
	}
	if !h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext stayed disabled after re-enable approval")
	}
	lastCard := asked[len(asked)-1]
	if want := "改Sample Ext的启用状态：停用 → 启用"; lastCard.Summary != want {
		t.Fatalf("re-enable card summary = %q, want %q", lastCard.Summary, want)
	}
	if lastCard.DecisionClass != proto.DecisionIrreversible {
		t.Fatalf("re-enable card DecisionClass = %q, want %q", lastCard.DecisionClass, proto.DecisionIrreversible)
	}

	// Verify registry change events and audit trail match admin_extensions semantics.
	var kinds []string
	for _, c := range changes {
		if c.ID == "sample-ext" {
			kinds = append(kinds, c.Kind)
		}
	}
	if strings.Join(kinds, ",") != "disabled,enabled" {
		t.Fatalf("sample-ext OnChange kinds = %v, want [disabled enabled]", kinds)
	}
	store.mu.Lock()
	auditEntries := append([]string(nil), store.audit...)
	store.mu.Unlock()
	joinedAudits := strings.Join(auditEntries, "\n")
	if !strings.Contains(joinedAudits, "disabled assistant") || !strings.Contains(joinedAudits, "enabled assistant") {
		t.Fatalf("audit entries = %v, want disabled/enabled by assistant", auditEntries)
	}

	// Caller canceled while waiting: approved resolution must not toggle the extension.
	cctx, ccancel := context.WithCancel(ctx)
	answer = func(proto.Interaction) proto.Resolution {
		ccancel()
		allow := true
		return proto.Resolution{Allow: &allow}
	}
	if _, err := h.toolPersonaSettings(cctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller canceled: err=%v, want context.Canceled", err)
	}
	if !h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext was disabled after caller canceled")
	}
}

func TestSelfSettingsExtensionEnabledDependentsAndCascade(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-base","name":"Sample Base","version":"1.0.0","contributes":{"providers":[{"id":"base-p","name":"Base P","base_url":"https://base.example.com"}]}}`)
	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-addon","name":"Sample Addon","version":"1.0.0","depends":[{"id":"sample-base"}],"contributes":{"providers":[{"id":"addon-p","name":"Addon P","base_url":"https://addon.example.com"}]}}`)

	got, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-base.enabled"}`))
	if err != nil || !strings.Contains(got, "Sample Addon (sample-addon)") || !strings.Contains(got, `"cascade": true`) {
		t.Fatalf("get with dependent: %q %v", got, err)
	}

	th := hubOf(h)
	var asked []proto.Interaction
	allow := false
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		asked = append(asked, ix)
		a := allow
		return proto.Resolution{Allow: &a}
	}
	th.mu.Unlock()

	// Without cascade: refused before showing any card.
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-base.enabled","value":false}`)); err == nil || !strings.Contains(err.Error(), "sample-addon") {
		t.Fatalf("disable without cascade: err=%v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("disable without cascade showed %d cards", len(asked))
	}

	// With cascade declined: card lists dependent, neither extension changes.
	allow = false
	out, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-base.enabled","value":{"enabled":false,"cascade":true}}`))
	if err != nil || !strings.Contains(out, "declined") {
		t.Fatalf("declined cascade: out=%q err=%v", out, err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0].Summary, "同时停用依赖它的扩展：Sample Addon") {
		t.Fatalf("cascade card summary = %q", asked[0].Summary)
	}
	if !h.extensions.reg.Snapshot("sample-base").Record.Enabled || !h.extensions.reg.Snapshot("sample-addon").Record.Enabled {
		t.Fatal("extensions changed after declined cascade")
	}

	// With cascade approved: both extensions turn off.
	allow = true
	out, err = h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-base.enabled","value":{"enabled":false,"cascade":true}}`))
	if err != nil || !strings.Contains(out, "Sample Base (sample-base) is now disabled.") || !strings.Contains(out, "Sample Addon (sample-addon)") {
		t.Fatalf("approved cascade: out=%q err=%v", out, err)
	}
	if h.extensions.reg.Snapshot("sample-base").Record.Enabled || h.extensions.reg.Snapshot("sample-addon").Record.Enabled {
		t.Fatal("expected both sample-base and sample-addon to be disabled")
	}

	// Read-only dependent refuses before any card even with cascade: true.
	if err := h.extensions.reg.SetEnabled(ctx, "sample-base", true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.AddHubJSON(&extension.Manifest{
		ManifestVersion: extension.ManifestVersion,
		ID:              "sample-fixed-dep",
		Name:            "Sample Fixed Dep",
		Version:         "1.0.0",
		Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
		Depends:         []extension.Dependency{{ID: "sample-base"}},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	askedBefore := len(asked)
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-base.enabled","value":{"enabled":false,"cascade":true}}`)); err == nil || !strings.Contains(err.Error(), "sample-fixed-dep") {
		t.Fatalf("read-only dependent should fail before card: err=%v", err)
	}
	if len(asked) != askedBefore {
		t.Fatal("read-only dependent unexpectedly showed a card")
	}
}

func TestSelfSettingsExtensionEnabledPack(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-member-a","name":"Sample Member A","version":"1.0.0","contributes":{"providers":[{"id":"ma-p","name":"MA P","base_url":"https://ma.example.com"}]}}`)
	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-member-b","name":"Sample Member B","version":"1.0.0","contributes":{"providers":[{"id":"mb-p","name":"MB P","base_url":"https://mb.example.com"}]}}`)
	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-pack","name":"Sample Pack","version":"1.0.0","extension_pack":[{"id":"sample-member-a"},{"id":"sample-member-b"}]}`)

	// Turn off sample-member-b manually so the pack leaves it off when re-enabled.
	if err := h.extensions.reg.SetEnabled(ctx, "sample-member-b", false, "test"); err != nil {
		t.Fatal(err)
	}

	th := hubOf(h)
	var asked []proto.Interaction
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		asked = append(asked, ix)
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()

	out, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-pack.enabled","value":false}`))
	if err != nil || !strings.Contains(out, "Sample Pack (sample-pack) is now disabled.") {
		t.Fatalf("disable pack: %q %v", out, err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0].Summary, "同时停用扩展包成员：Sample Member A") || strings.Contains(asked[0].Summary, "Sample Member B") {
		t.Fatalf("pack disable card summary = %q", asked[0].Summary)
	}
	if h.extensions.reg.Snapshot("sample-pack").Record.Enabled || h.extensions.reg.Snapshot("sample-member-a").Record.Enabled {
		t.Fatal("pack and active member should be disabled")
	}

	out, err = h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-pack.enabled","value":true}`))
	if err != nil || !strings.Contains(out, "Sample Pack (sample-pack) is now enabled.") {
		t.Fatalf("enable pack: %q %v", out, err)
	}
	if len(asked) != 2 || !strings.Contains(asked[1].Summary, "同时重新启用扩展包成员：Sample Member A") {
		t.Fatalf("pack enable card summary = %q", asked[1].Summary)
	}
	if !h.extensions.reg.Snapshot("sample-pack").Record.Enabled || !h.extensions.reg.Snapshot("sample-member-a").Record.Enabled || h.extensions.reg.Snapshot("sample-member-b").Record.Enabled {
		t.Fatal("pack re-enable should restore sample-member-a and leave sample-member-b disabled")
	}
}

func TestSelfSettingsExtensionEnabledStaleAndConcurrency(t *testing.T) {
	h, _ := extensionEnabledTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Admin route changes sample-ext while the confirmation card is waiting: approved card must abort as stale.
	adminMux := http.NewServeMux()
	h.adminExtensionRoutes(adminMux)
	th := hubOf(h)
	th.mu.Lock()
	th.answer = func(proto.Interaction) proto.Resolution {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/extensions/sample-ext/enabled", strings.NewReader(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		adminMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("admin toggle while card waited: status=%d body=%s", rec.Code, rec.Body.String())
		}
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()

	_, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`))
	if !errors.Is(err, approval.ErrStale) {
		t.Fatalf("stale disable after admin toggle: err=%v, want approval.ErrStale", err)
	}
	if h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext should remain disabled as set by admin route")
	}

	// Re-enable via persona_settings, then verify concurrent enable/disable calls serialize cleanly without races.
	th.mu.Lock()
	th.answer = func(proto.Interaction) proto.Resolution {
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":true}`)); err != nil {
		t.Fatalf("re-enable sample-ext: %v", err)
	}

	// Enabling a dependent while a non-cascade disable card is waiting must abort without disabling either extension.
	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"sample-dep","name":"Sample Dep","version":"1.0.0","depends":[{"id":"sample-ext"}],"contributes":{"providers":[{"id":"dep-p","name":"Dep P","base_url":"https://dep.example.com"}]}}`)
	if err := h.extensions.reg.SetEnabled(ctx, "sample-dep", false, "test"); err != nil {
		t.Fatal(err)
	}
	th.mu.Lock()
	th.answer = func(proto.Interaction) proto.Resolution {
		if err := h.extensions.reg.SetEnabled(ctx, "sample-dep", true, "test"); err != nil {
			t.Errorf("enable sample-dep while card waited: %v", err)
		}
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()
	if _, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`)); err == nil || !strings.Contains(err.Error(), "sample-dep") {
		t.Fatalf("disable after dependent turned on: err=%v, want error mentioning sample-dep", err)
	}
	if !h.extensions.reg.Snapshot("sample-ext").Record.Enabled || !h.extensions.reg.Snapshot("sample-dep").Record.Enabled {
		t.Fatal("sample-ext or sample-dep should remain enabled after dependent appeared while card waited")
	}
	if err := h.extensions.reg.SetEnabled(ctx, "sample-dep", false, "test"); err != nil {
		t.Fatal(err)
	}

	th.mu.Lock()
	th.answer = func(proto.Interaction) proto.Resolution {
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()

	var wg sync.WaitGroup
	results := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, results[idx] = h.toolPersonaSettings(ctx, "server", "s-concurrent-"+string(rune('0'+idx)), json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`))
		}(i)
	}
	wg.Wait()
	if h.extensions.reg.Snapshot("sample-ext").Record.Enabled {
		t.Fatal("sample-ext should be disabled after concurrent disable attempts")
	}
	succeeded := 0
	for _, rerr := range results {
		if rerr == nil {
			succeeded++
		} else if !errors.Is(rerr, approval.ErrStale) {
			t.Fatalf("unexpected concurrent error: %v", rerr)
		}
	}
	if succeeded == 0 {
		t.Fatalf("expected at least one concurrent disable call to succeed; errors=%v", results)
	}
}

// The assistant's switch says what the settings' turn-off confirmation says: when the Lark bot gets its app's tokens
// from the extension, its get, its approval card (in the owner's language) and its answer all warn. Another extension's
// switch does not.
func TestSelfSettingsExtensionEnabledWarnsAboutTheBotTokens(t *testing.T) {
	h, _ := extensionEnabledTestHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.bots.mu.Lock()
	h.bots.set = FeishuBotSettings{AppID: "cli_test", TokenSource: botTokenSourceExtension, TokenProvider: "sample-ext/tokens"}
	h.bots.loaded = true
	h.bots.mu.Unlock()
	english := i18n.T(i18n.En, "hub-extension_lark_tokens.turn_off_bot", i18n.Args{"provider": "tokens"})
	owners := i18n.T(h.userLang(), "hub-extension_lark_tokens.turn_off_bot", i18n.Args{"provider": "tokens"})

	got, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-ext.enabled"}`))
	if err != nil || !strings.Contains(got, "Disabling it: "+english) {
		t.Fatalf("get: %q %v", got, err)
	}
	th := hubOf(h)
	var asked []proto.Interaction
	th.mu.Lock()
	th.answer = func(ix proto.Interaction) proto.Resolution {
		asked = append(asked, ix)
		yes := true
		return proto.Resolution{Allow: &yes}
	}
	th.mu.Unlock()
	out, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`))
	if err != nil || !strings.Contains(out, "is now disabled.") || !strings.Contains(out, "Warning: "+english) {
		t.Fatalf("disable: %q %v", out, err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0].Summary, owners) {
		t.Fatalf("card summary = %q", asked[0].Summary)
	}
	// Turning it back on warns of nothing; neither does another extension.
	if out, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":true}`)); err != nil || strings.Contains(out, "Warning") || strings.Contains(asked[1].Summary, owners) {
		t.Fatalf("enable: %q %v; card %q", out, err, asked[1].Summary)
	}
	h.bots.mu.Lock()
	h.bots.set.TokenProvider = "another-ext/tokens"
	h.bots.mu.Unlock()
	if got, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"get","key":"extension.sample-ext.enabled"}`)); err != nil || strings.Contains(got, "Disabling it") {
		t.Fatalf("get for an extension the bot does not use: %q %v", got, err)
	}
	if out, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.sample-ext.enabled","value":false}`)); err != nil || strings.Contains(out, "Warning") || strings.Contains(asked[2].Summary, owners) {
		t.Fatalf("disable an extension the bot does not use: %q %v; card %q", out, err, asked[2].Summary)
	}
}
