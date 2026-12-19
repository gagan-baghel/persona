package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// imessageHub is a hub with two Macs (mac "Example Mac", mac2 "Another Mac", in Chinese), hub.json's imessage.machine
// set to fromHubJSON ("" none), on store, started.
func imessageHub(t *testing.T, store *extensionStore, fromHubJSON string) *Manager {
	t.Helper()
	h := newTestManager(t)
	h.store = store
	for _, m := range []MachineConfig{{ID: "mac", Name: "示例 Mac"}, {ID: "mac2", Name: "另一台 Mac"}} {
		mm := newMachine(h, m)
		mm.info = proto.NodeInfo{OS: "darwin"}
		h.machines, h.byID[m.ID] = append(h.machines, mm), mm
	}
	if fromHubJSON != "" {
		h.cfg.IMessage = &imessagewire.Config{Machine: fromHubJSON}
	}
	startTestExtensions(t, h)
	return h
}

func imessageMacOf(h *Manager) string {
	if c := h.imessageSurface(); c != nil {
		return c.Machine()
	}
	return ""
}

// hub.json's imessage.machine moves into Settings › Extensions › Messages once (the name becomes the Mac's id, the
// extension on), and is not put back after the user turns it off.
func TestIMessageMigratesOnce(t *testing.T) {
	needsIMessageModule(t)
	ctx := context.Background()
	store := newExtensionStore()
	h := imessageHub(t, store, "示例 Mac")
	if p := h.extensions.reg.Get(imessageExtensionID); p == nil || !p.Record.Enabled || string(p.Record.Config) != `{"machines":["mac"]}` {
		t.Fatalf("moved: %+v", p)
	}
	if got := imessageMacOf(h); got != "mac" {
		t.Fatalf("reads %q", got)
	}
	var done bool
	if ok, _ := store.Setting(ctx, imessageMigratedKey, &done); !ok || !done {
		t.Fatal("not marked")
	}
	if err := h.extensions.reg.SetEnabled(ctx, imessageExtensionID, false, "app"); err != nil {
		t.Fatal(err)
	}
	if got := imessageMacOf(h); got != "" {
		t.Fatalf("disabled reader fell back to %q", got)
	}
	// Started again on the same store: not moved again, still off.
	h2 := imessageHub(t, store, "示例 Mac")
	if p := h2.extensions.reg.Get(imessageExtensionID); p.Record.Enabled {
		t.Fatal("turned on again by the move")
	}
	if got := imessageMacOf(h2); got != "" {
		t.Fatalf("again: reads %q", got)
	}
}

// A move that cannot be made leaves Messages on hub.json's: never cut off.
func TestIMessageMigrationThatFailsKeepsHubJSON(t *testing.T) {
	needsIMessageModule(t)
	ctx := context.Background()
	// A name that is no machine: nothing moved, not marked (tried at the next start), hub.json's read.
	store := newExtensionStore()
	h := imessageHub(t, store, "no such mac")
	if p := h.extensions.reg.Get(imessageExtensionID); p.Record.Enabled || len(p.Record.Config) > 0 {
		t.Fatalf("moved a name that is no machine: %+v", p.Record)
	}
	var done bool
	if ok, _ := store.Setting(ctx, imessageMigratedKey, &done); ok && done {
		t.Fatal("marked done")
	}
	if got := imessageMacOf(h); got != "no such mac" {
		t.Fatalf("reads %q", got)
	}
	// The database cannot be written: hub.json's read.
	store = newExtensionStore()
	store.failPut = true
	h = imessageHub(t, store, "示例 Mac")
	if got := imessageMacOf(h); got != "示例 Mac" {
		t.Fatalf("write failed: reads %q", got)
	}
	if ok, _ := store.Setting(ctx, imessageMigratedKey, &done); ok && done {
		t.Fatal("marked done after a failed write")
	}
	// Nothing anywhere: no connector, and the app is told where to pick a Mac.
	h = imessageHub(t, newExtensionStore(), "")
	if h.imessageSurface() != nil {
		t.Fatal("a connector with no Mac")
	}
	if code, out := call(t, h.routes(), "GET", "/api/v1/imessage", h.cfg.Token, ""); code != 404 || out["code"] != "not_configured" ||
		!strings.Contains(fmt.Sprint(out), "设置 › 扩展 › 信息") {
		t.Fatalf("not configured: %d %v", code, out)
	}
}

// One Mac only: a second is refused with the one already on named; switching to another is turning one off, then
// the other on; the connector follows at once.
func TestIMessageExtensionPicksTheMac(t *testing.T) {
	needsIMessageModule(t)
	h := imessageHub(t, newExtensionStore(), "")
	mux := h.routes()
	put := func(cfg string) (int, map[string]any) {
		return putTestExtensionConfig(t, mux, "/api/v1/extensions/imessage/-/config", h.cfg.Token, `{"config":`+cfg+`}`)
	}
	if code, _ := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", h.cfg.Token, `{"enabled":true}`); code != 200 {
		t.Fatalf("on: %d", code)
	}
	if v := viewOf(h, imessageExtensionID); v.Status != extensionNeedsSetup || len(v.NeedsSetup) != 1 || !strings.Contains(v.NeedsSetup[0], "选一台 Mac") {
		t.Fatalf("enabled without a Mac: %+v", v)
	}
	if got := h.extensions.reg.Get(imessageExtensionID).Full.Contributions()["connectors"]; len(got) != 1 || got[0] != imessagewire.ID {
		t.Fatalf("the settings page must link its connector: %v", got)
	}
	if code, _ := put(`{"machines":["mac"]}`); code != 200 || imessageMacOf(h) != "mac" {
		t.Fatalf("mac: %d %q", code, imessageMacOf(h))
	}
	waitLong(t, "the selected Messages program", func() bool { return viewOf(h, imessageExtensionID).Status == "running" })
	if v := viewOf(h, imessageExtensionID); v.Status != "running" || len(v.NeedsSetup) != 0 {
		t.Fatalf("a Mac picked: %+v", v)
	}
	code, out := put(`{"machines":["mac","mac2"]}`)
	if code != 400 || out["code"] != "invalid_config" || out["field"] != "machines" || out["message"] != "只能读一台 Mac，先关掉「示例 Mac」" ||
		out["error"] != "只能读一台 Mac，先关掉「示例 Mac」" {
		t.Fatalf("a second Mac: %d %v", code, out)
	}
	if imessageMacOf(h) != "mac" {
		t.Fatal("the refused one changed it")
	}
	if code, _ := put(`{"machines":[]}`); code != 200 || h.imessageSurface() != nil {
		t.Fatalf("none: %d %v", code, h.imessageSurface() != nil)
	}
	if code, _ := put(`{"machines":["mac2"]}`); code != 200 || imessageMacOf(h) != "mac2" {
		t.Fatalf("mac2: %d %q", code, imessageMacOf(h))
	}
	var cfg json.RawMessage = h.extensions.reg.Get(imessageExtensionID).Record.Config
	if string(cfg) != `{"machines":["mac2"]}` {
		t.Fatalf("config %s", cfg)
	}
}

func TestIMessageManifestAvoidsLegacyConnectorPath(t *testing.T) {
	needsIMessageModule(t)
	h := imessageHub(t, newExtensionStore(), "")
	m := h.imessageRow().Full
	if m == nil {
		t.Fatal("expected imessage manifest")
	}
	if strings.Contains(m.Description, "设置 › 连接器 › 信息") {
		t.Fatalf("manifest description still hardcodes legacy path: %q", m.Description)
	}
	// The manifest's canonical text is English (the translated-builtin pattern, as for iphone/volc); the Chinese
	// guidance stays in the zh-Hans translation and must keep the "Hand to Persona" wording.
	if !strings.Contains(m.Description, "Hand to Persona") {
		t.Fatalf("English manifest description missing Hand to Persona guidance: %q", m.Description)
	}
	zh := imessageTranslations()[i18n.ZhHans]
	if zh == nil || !strings.Contains(zh.Description, "交给 Persona") {
		t.Fatalf("zh-Hans translation missing 交给 Persona guidance: %+v", zh)
	}
	if strings.Contains(zh.Description, "设置 › 连接器 › 信息") {
		t.Fatalf("zh-Hans description still hardcodes legacy path: %q", zh.Description)
	}
	var schema struct {
		Properties struct {
			Machines struct {
				Description string `json:"description"`
			} `json:"machines"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(m.Configuration, &schema); err != nil {
		t.Fatalf("unmarshal imessage config schema: %v", err)
	}
	desc := schema.Properties.Machines.Description
	if strings.Contains(desc, "设置 › 连接器 › 信息") {
		t.Fatalf("machines description still hardcodes legacy path: %q", desc)
	}
	// The canonical schema is English; the original Chinese Full Disk Access guidance lives in the zh-Hans form text.
	if !strings.Contains(desc, "Full Disk Access") {
		t.Fatalf("English machines description missing Full Disk Access guidance: %q", desc)
	}
	zhForm := zh.Configuration["machines"]
	if zhForm == nil || !strings.Contains(zhForm.Description, "完全磁盘访问权限") {
		t.Fatalf("zh-Hans machines form text missing Full Disk Access guidance: %+v", zhForm)
	}
}
