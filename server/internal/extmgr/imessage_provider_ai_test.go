package extmgr

// Hand-to-Persona governs the official Messages package (#16271, slice T16271-7). With the stored imessage.ai
// choice off (or Inbox visibility blocking imessage) the host holds the package's registry switch off at every
// switch site (restoreSwitchesOf, commitConnectorPreferences, applyIMessageHold), so the package connector runs no
// loop, offers no imessage_* tool and feeds no Inbox / knowledge base / catalog; the nodes.call content gate answers
// imessagewire.CodeNotHanded while connector.list stays allowed; the archive fence refuses admissions; and the
// GET /api/v1/connectors row keeps showing the stored generic switch as on with the provider reader's last status
// (never "disabled" because of Hand to Persona alone). The state survives the startup switch restore, and deleting
// the stored data with AI off forgets the source exactly as for the built-in.
//
// The tests reuse the T16271-4 official-package fixture shape (imessage_provider_fixture_test.go) and the
// T16271-6 route hub / canned answers (imessage_provider_routes_test.go). The package hub program in the main hold
// hub is the test binary re-executed as PERSONA_TEST_PLUGIN=imessageai (serveIMessageAIPluginForTest below): it
// serves the connector namespace and appends every method it receives to a log file, so a round that must not reach
// the package can be asserted at the program boundary ("no inbox.collect call reaches the fake program").

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// serveIMessageAIPluginForTest is the PERSONA_TEST_PLUGIN=imessageai program: the official imessage package's hub
// connector program in the hold tests. It records every connector-namespace method to IMESSAGE_AI_CALLS_LOG (one
// method per line) and answers the status / collect / tools reads with the shapes the proc connector decodes.
func serveIMessageAIPluginForTest() {
	logPath := os.Getenv("IMESSAGE_AI_CALLS_LOG")
	var logMu sync.Mutex
	record := func(method string) {
		if logPath == "" {
			return
		}
		logMu.Lock()
		defer logMu.Unlock()
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintln(f, method)
		_ = f.Close()
	}
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{
		ID:      imessagewire.ID,
		Version: imessageTestVersion,
		// Init logs the active connector list the hub sent for this run, so a generic-switch change that restarts
		// the package can be asserted at the program boundary ("init active=imessage" vs "init active=").
		Init: func(_ context.Context, p extension.InitializeParams, _ *pserve.Hub) (map[string]any, error) {
			active := append([]string(nil), p.Active["connectors"]...)
			sort.Strings(active)
			record("init active=" + strings.Join(active, ","))
			return nil, nil
		},
		Namespaces: map[string]pserve.Handler{
			"connector": func(_ context.Context, method string, raw json.RawMessage) (any, error) {
				record(method)
				switch method {
				case "status":
					return map[string]string{"state": "ok", "via": "ssh"}, nil
				case "inbox.collect":
					return map[string]any{"things": []any{}}, nil
				case "tools.list":
					return map[string]any{"tools": []any{}}, nil
				case "archive.changes":
					var input struct{ Cursor string }
					if err := json.Unmarshal(raw, &input); err != nil {
						return nil, err
					}
					return map[string]string{"next": input.Cursor}, nil
				}
				return nil, pserve.UnknownMethod(method)
			},
		},
	})
}

// imessageAIInits returns the recorded initialize active-connector CSV lines in order ("init active=imessage").
func imessageAIInits(t *testing.T, logPath string) []string {
	t.Helper()
	var inits []string
	for _, line := range imessageAICallLines(t, logPath) {
		if strings.HasPrefix(line, "init active=") {
			inits = append(inits, strings.TrimPrefix(line, "init active="))
		}
	}
	return inits
}

// imessageAIPluginPackage writes the T16271-4-shaped official imessage package whose bin/imessage is the test
// binary running the imessageai recording plugin; every connector call the hub makes to the package is logged.
func imessageAIPluginPackage(t *testing.T, logPath string) string {
	t.Helper()
	dir := t.TempDir()
	self, _ := os.Executable()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=imessageai IMESSAGE_AI_CALLS_LOG=%q exec %q \"$@\"\n", logPath, self)
	if err := os.WriteFile(filepath.Join(dir, "bin", "imessage"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(imessageLike(imessageTestVersion))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// imessageAICallLines reads the recording plugin's method log.
func imessageAICallLines(t *testing.T, logPath string) []string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read plugin call log: %v", err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// imessageAIHoldHub builds the approved-package hold hub with the recording package program and the imessageNode
// fake Mac "mac" answering answer. It drives the production row-change callback (package connector registration
// plus applyIMessageProvider) and stops the provider bridge in cleanup.
func imessageAIHoldHub(t *testing.T, answer func(string, json.RawMessage) (any, error)) (*Manager, *Machine, string) {
	t.Helper()
	h, _ := imessageMarketHub(t)
	m, _ := imessageNode(t, h, answer)
	m.mu.Lock()
	m.online = true
	m.info.Arch = "arm64"
	m.mu.Unlock()

	logPath := filepath.Join(t.TempDir(), "plugin-calls.log")
	dir := imessageAIPluginPackage(t, logPath)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	// predecessor=true marks the row as the built-in Messages row's verified successor, as the T16271-5
	// staging helper does: loading a same-id installed row over the built-in slot without that marker is an
	// invalid identity change and the registry disables the row.
	row := officialIMessageRow(imessageTestMarket, true, `{"machines":["mac"]}`)
	if err := h.store.(extension.Store).PutExtension(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	reg := h.extensions.reg
	reg.AllowBuiltinHandoff(imessagewire.ID) // T16271-8 wires this in attachExtensions; the slice tests set it live
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry with the official imessage row: %v", err)
	}
	seedIMessageOfficialMarket(h)
	h.extensions.changed(extension.Change{ID: imessageExtensionID, Kind: "installed"})
	t.Cleanup(func() {
		if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
			h.replaceIMessageProviderLocked(nil)
			h.imessageSettingsMu.unlock()
		}
	})
	return h, m, logPath
}

// waitIMessageProviderStatus waits for the provider bridge's last check to reach want.
func waitIMessageProviderStatus(t *testing.T, h *Manager, want string) {
	t.Helper()
	waitLong(t, "provider status "+want, func() bool {
		s := h.imessageSurface()
		if s == nil {
			return false
		}
		return s.Detail(context.Background(), "zh-Hans").Status == want
	})
}

// imessagePutAI drives PUT /api/v1/imessage/settings {"ai": on} and returns the response code and body.
func imessagePutAI(t *testing.T, h *Manager, on bool) (int, map[string]any) {
	t.Helper()
	body := fmt.Sprintf(`{"ai":%t}`, on)
	return call(t, h.routes(), http.MethodPut, "/api/v1/imessage/settings", h.cfg.Token, body)
}

// imessageNotHanded asserts err is the nodes.call not_handed rpc error.
func imessageNotHanded(t *testing.T, err error) {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != imessagewire.CodeNotHanded {
		t.Fatalf("nodes.call err = %v, want *rpc.Error code %q", err, imessagewire.CodeNotHanded)
	}
}

// (a) AI off through the real route: the registry switch is held off, no imessage tool is offered, an Inbox round
// reads nothing from the package (no inbox.collect reaches its program), the archive fence refuses admissions, and
// the connectors row keeps the stored switch on with the reader's ok status.
func TestIMessageProviderAIHoldOff(t *testing.T) {
	rec := &imessageRouteRecorder{}
	h, _, logPath := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	// Precondition: Hand to Persona starts on (the stored choice is absent => on) and the generic switch is on.
	if !h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("precondition: the package connector is enabled with Hand to Persona on")
	}
	if code, out := imessagePutAI(t, h, false); code != http.StatusOK || out["ai"] != false {
		t.Fatalf("PUT ai=false: %d %v", code, out)
	}

	// The effective registry switch is off: the package connector runs no registry loop and its tools are not
	// offered (Tools only lists connectors whose status is ok).
	if h.connectors.Enabled(imessagewire.ID) {
		t.Error("the registry switch stayed enabled after Hand to Persona off")
	}
	for _, tl := range h.connectors.Tools(context.Background()) {
		if strings.HasPrefix(tl.Name, imessagewire.ID+"_") {
			t.Errorf("an imessage tool is offered while held: %s", tl.Name)
		}
	}

	// An Inbox round includes imessage as an Off source with no things, and the package hub program never receives
	// inbox.collect (the registry status gate skips Collect before the proc call).
	a := withAssistant(h)
	before := len(imessageAICallLines(t, logPath))
	if err := h.collectInbox(context.Background(), roundFull); err != nil {
		t.Fatalf("collectInbox: %v", err)
	}
	rounds := a.got(assistantwire.MethodInboxCollected)
	if len(rounds) == 0 {
		t.Fatal("the Inbox round did not reach the assistant")
	}
	var round assistantwire.InboxRound
	if err := json.Unmarshal(rounds[len(rounds)-1], &round); err != nil {
		t.Fatal(err)
	}
	src, ok := sourceIn(round, imessagewire.ID)
	if !ok {
		t.Fatalf("the round has no imessage source: %+v", round.Sources)
	}
	if !src.Off || len(src.Things) != 0 {
		t.Errorf("held imessage source = Off=%v things=%d, want Off with no things", src.Off, len(src.Things))
	}
	for _, line := range imessageAICallLines(t, logPath)[before:] {
		if strings.Contains(line, "inbox.collect") {
			t.Errorf("inbox.collect reached the held package program: %q", line)
		}
	}
	if all := imessageAICallLines(t, logPath); slicesContains(all, "inbox.collect") {
		t.Errorf("inbox.collect reached the package program at any point while AI is off: %v", all)
	}

	// The archive fence is retired with AI off: a knowledge-base archive admission is refused.
	if _, err := h.imessageArchive.snapshot(context.Background()); !errors.Is(err, errIMessageArchiveRetired) {
		t.Errorf("archive fence snapshot = %v, want %v", err, errIMessageArchiveRetired)
	}

	// The Settings › Connectors row never shows disabled because of Hand to Persona alone: the stored generic
	// switch is presented as enabled and the status is the provider reader's last ok check with the Mac name.
	code, out := call(t, h.routes(), http.MethodGet, "/api/v1/connectors", h.cfg.Token, "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/connectors: %d %v", code, out)
	}
	row := connectorRowByID(t, out, imessagewire.ID)
	if row["enabled"] != true {
		t.Errorf("row enabled = %v, want true (the stored generic switch stays on)", row["enabled"])
	}
	if row["status"] != string(imessagewire.ReaderStateOK) {
		t.Errorf("row status = %v, want the last check %q (row %v)", row["status"], imessagewire.ReaderStateOK, row)
	}
	if row["account"] != "示例 Mac" {
		t.Errorf("row account = %v, want the Mac display name 示例 Mac", row["account"])
	}
	if row["via"] != "ssh" {
		t.Errorf("row via = %v, want the last check's via ssh", row["via"])
	}
}

// slicesContains is a small local helper (the package already imports slices in other files; this keeps the test
// file self-contained for the log-line check).
func slicesContains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// (b) Hand to Persona on (the default with no stored choice) leaves the package connector's registry switch on.
func TestIMessageProviderAIHoldOn(t *testing.T) {
	h, _ := imessageProviderRouteHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	if !h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the package connector must be enabled with Hand to Persona on")
	}
	if held := h.imessageHeld(imessagewire.ID); held {
		t.Fatal("imessageHeld = true with AI on and no visibility block")
	}
	// The generic row reports the stored switch on; its status is the package connector's own (the sleep fixture
	// program does not speak the protocol, so this assertion only pins the switch, not the program status).
	code, out := call(t, h.routes(), http.MethodGet, "/api/v1/connectors", h.cfg.Token, "")
	if code != http.StatusOK {
		t.Fatalf("GET /connectors: %d %v", code, out)
	}
	row := connectorRowByID(t, out, imessagewire.ID)
	if row["enabled"] != true {
		t.Errorf("on-state row enabled = %v, want true", row["enabled"])
	}
}

// (c) The generic Settings › Connectors switch keeps its meaning while Hand to Persona is on: off persists and
// switches the registry off; back on restores it. The Hand-to-Persona hold only adds a further condition. The
// PUT /api/v1/connectors/{id}/settings response is the single updated row (not the list envelope).
func TestIMessageProviderAIGenericSwitch(t *testing.T) {
	h, _ := imessageProviderRouteHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	mux := h.routes()

	code, rowOff := call(t, mux, http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":false}`)
	if code != http.StatusOK {
		t.Fatalf("generic off: %d %v", code, rowOff)
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the generic switch off did not disable the connector")
	}
	if rowOff["enabled"] != false || rowOff["status"] != connector.StateDisabled {
		t.Errorf("generic-off row: enabled=%v status=%v, want false/disabled", rowOff["enabled"], rowOff["status"])
	}

	code, rowOn := call(t, mux, http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":true}`)
	if code != http.StatusOK {
		t.Fatalf("generic on: %d %v", code, rowOn)
	}
	if !h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the generic switch back on did not enable the connector")
	}
	if rowOn["enabled"] != true {
		t.Errorf("generic-on row enabled = %v, want true", rowOn["enabled"])
	}
}

// (d) The nodes.call content gate: with Hand to Persona off, connector.chats with keep=contacts answers
// not_handed (and the other content methods too); connector.list stays allowed; with AI back on the content read
// is forwarded to the Mac. The hub is the race-clean T16271-7 hold hub (no extension restart, market state seeded
// before the row-change callback); fakeNodesBuiltin makes the imessageNode fake unwrap plugin.node.call.
func TestIMessageProviderAINodesCallGate(t *testing.T) {
	ctx := context.Background()
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })
	rec := &imessageRouteRecorder{}
	h, _, _ := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	callNodes := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": method, "params": params})
		return h.nodesCall(ctx, imessagewire.ID, raw)
	}
	// AI on by default (empty stored choice): list and contact-scoped content reads are allowed and forwarded.
	if _, err := callNodes(imessagewire.MethodList, map[string]any{}); err != nil {
		t.Fatalf("connector.list while on: %v", err)
	}
	if _, err := callNodes(imessagewire.MethodChats, map[string]string{"keep": imessagewire.KeepContacts}); err != nil {
		t.Fatalf("connector.chats keep=contacts while on: %v", err)
	}

	if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
		t.Fatalf("PUT ai=false: %d %v", code, out)
	}
	for _, method := range []string{imessagewire.MethodChats, imessagewire.MethodOlder, imessagewire.MethodChanges, imessagewire.MethodSearch} {
		_, err := callNodes(method, map[string]string{"keep": imessagewire.KeepContacts})
		imessageNotHanded(t, err)
	}
	// Status reads are not content: connector.list remains allowed while held.
	if _, err := callNodes(imessagewire.MethodList, map[string]any{}); err != nil {
		t.Fatalf("connector.list while held must stay allowed: %v", err)
	}
	// Re-enabling Hand to Persona releases the gate.
	if code, out := imessagePutAI(t, h, true); code != http.StatusOK {
		t.Fatalf("PUT ai=true: %d %v", code, out)
	}
	if _, err := callNodes(imessagewire.MethodChats, map[string]string{"keep": imessagewire.KeepContacts}); err != nil {
		t.Fatalf("connector.chats after re-enable: %v", err)
	}
}

// The Mac's status can arrive while the package is still reading the initial
// visibility configuration. Wait for its own handshake before changing it.
func blockIMessageVisibility(t *testing.T, h *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := h.extensions.get(imessagewire.ID).proc.Wait(ctx); err != nil {
		t.Fatalf("initialize Messages package: %v", err)
	}
	h.cfg.Inbox.Visibility = &assistantwire.InboxVisibilityConfig{
		Sources:     []string{imessagewire.ID},
		DirectChats: true,
	}
}

// (e) Inbox visibility naming imessage blocks the source: imessageHeld is true even with the AI atomic on,
// enforceIMessageVisibility turns the surface AI off and applies the registry hold, and nodes.call answers
// not_handed.
func TestIMessageProviderAIVisibilityBlocks(t *testing.T) {
	ctx := context.Background()
	h, _, _ := imessageAIHoldHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	blockIMessageVisibility(t, h)
	if !h.inboxVisibilityBlocksSource(imessagewire.ID) {
		t.Fatal("precondition: visibility config must block imessage")
	}
	if !h.imessageHeld(imessagewire.ID) {
		t.Fatal("imessageHeld must be true while visibility blocks the source")
	}
	h.enforceIMessageVisibility()
	if p := h.imessageProvider.Load(); p == nil || p.AI() {
		t.Error("enforceIMessageVisibility must set the provider surface AI off")
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Error("the visibility block must hold the registry switch off")
	}
	raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodChats,
		"params": map[string]string{"keep": imessagewire.KeepContacts}})
	_, err := h.nodesCall(ctx, imessagewire.ID, raw)
	imessageNotHanded(t, err)
}

// (f) A restart with imessage.ai=false stored restores the hold from restoreConnectorSwitches: the startup order
// runs applyIMessage (which builds the bridge with the stored choice and applies the hold) and then
// restoreConnectorSwitches -> restoreSwitchesOf, whose effective value is the stored generic switch AND the hold.
func TestIMessageProviderAIRestoreSwitches(t *testing.T) {
	ctx := context.Background()
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, imessageStatusAnswer("ok"))
	if err := h.store.PutSetting(ctx, imessageAIKey, false); err != nil {
		t.Fatal(err)
	}
	installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the install reconciliation with stored ai=false must already hold the switch off")
	}
	// A restart's switch restore starts from the registered default (the generic switch was applied at connector
	// registration before applyIMessage); re-run the exact startup restore and require the hold to win.
	if err := h.connectors.SetEnabled(imessagewire.ID, true); err != nil {
		t.Fatal(err)
	}
	h.restoreConnectorSwitches(ctx)
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("restoreConnectorSwitches restored the connector on despite stored imessage.ai=false")
	}
	if !h.imessageHeld(imessagewire.ID) {
		t.Fatal("the restored state must report imessageHeld")
	}
}

// (g) DELETE /api/v1/imessage/data with Hand to Persona off forgets the source through the same surface and
// assistant calls as the built-in: the KB and Inbox forget calls name source imessage and the route returns the
// counts.
func TestIMessageProviderAIDeleteForgets(t *testing.T) {
	h, _ := imessageProviderRouteHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	a := withAssistant(h)
	a.on(assistantwire.MethodKBForget, func(json.RawMessage) (any, error) {
		return assistantwire.KBForgotten{Chats: 1, People: 1}, nil
	})
	a.on(assistantwire.MethodInboxForget, func(json.RawMessage) (any, error) {
		return map[string]any{"deleted": 1}, nil
	})
	mux := h.routes()

	if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
		t.Fatalf("PUT ai=false: %d %v", code, out)
	}
	code, out := call(t, mux, http.MethodDelete, "/api/v1/imessage/data", h.cfg.Token, "")
	if code != http.StatusOK || out["chats"] != float64(1) || out["people"] != float64(1) || out["inbox"] != float64(1) {
		t.Fatalf("DELETE data with AI off: %d %v", code, out)
	}
	for _, method := range []string{assistantwire.MethodKBForget, assistantwire.MethodInboxForget} {
		got := a.got(method)
		if len(got) != 1 || !strings.Contains(string(got[0]), `"source":"imessage"`) {
			t.Errorf("%s calls = %v, want one call naming source imessage", method, got)
		}
	}
}

// The positive control for the recording plugin: with Hand to Persona on, a full Inbox round does call
// inbox.collect on the package program and the imessage source is read (not Off), proving the negative assertion
// in TestIMessageProviderAIHoldOff observes a real boundary rather than a broken fixture.
func TestIMessageProviderAIInboxCollectsWhenOn(t *testing.T) {
	h, _, logPath := imessageAIHoldHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	waitLong(t, "package connector status ok", func() bool {
		c := h.connectors.Get(imessagewire.ID)
		return c != nil && connector.StatusOf(context.Background(), c).State == connector.StateOK
	})
	withAssistant(h)
	if err := h.collectInbox(context.Background(), roundFull); err != nil {
		t.Fatalf("collectInbox with AI on: %v", err)
	}
	waitLong(t, "inbox.collect recorded", func() bool {
		return slicesContains(imessageAICallLines(t, logPath), "inbox.collect")
	})
}

// --- Fail-closed transitions, synchronized hand-offs and the atomic bridge race ---
//
// The regressions below are the Round-1 GPT verifier findings for PR #23067 (slice T16271-7), folded into this
// feature's test file per docs/operations/testing.md ("Test files by feature", #22918). They guard the same
// Hand-to-Persona hold as the cases above:
//
//   - the hold is applied immediately after every SetAI(false), before a fallible store write or archive fence
//     operation can return early (fail-closed);
//   - the built-in -> package forward hand-off registers the package off until the archive fence and the provider
//     bridge are reconciled (synchronized intermediate observation);
//   - the AI-off package -> built-in rollback must not inherit the registry hold and leave the built-in connector
//     falsely disabled;
//   - the provider bridge pointer is published atomically and a race overlaps nodes.call / settings reads with
//     provider replacement and shutdown.
//
// imessageFailureStore wraps the in-memory test store and injects failures for one settings key's write or read.
// Embedding *marketTestStore keeps every other Store / extension.Store / connectorSettingsStore method available.
// readCounts counts Setting reads per key (atomic); failSettingNext fails the next N reads of failSettingKey and
// failSettingAlways fails every read of that key until the test ends.
type imessageFailureStore struct {
	*marketTestStore
	failPutKey     string
	putErr         error
	failSettingKey string
	settingErr     error

	readCounts        sync.Map // key -> *atomic.Int64
	failSettingNext   atomic.Int32
	failSettingAlways atomic.Bool
}

func (s *imessageFailureStore) readCount(key string) int64 {
	v, _ := s.readCounts.LoadOrStore(key, &atomic.Int64{})
	return v.(*atomic.Int64).Load()
}

func (s *imessageFailureStore) PutSetting(ctx context.Context, key string, v any) error {
	if s.failPutKey != "" && key == s.failPutKey {
		return s.putErr
	}
	return s.marketTestStore.PutSetting(ctx, key, v)
}

func (s *imessageFailureStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == s.failSettingKey && s.failSettingKey != "" {
		c, _ := s.readCounts.LoadOrStore(key, &atomic.Int64{})
		c.(*atomic.Int64).Add(1)
		if s.failSettingAlways.Load() {
			return false, s.settingErr
		}
		if n := s.failSettingNext.Load(); n > 0 {
			s.failSettingNext.Add(-1)
			return false, s.settingErr
		}
	}
	return s.marketTestStore.Setting(ctx, key, out)
}

// imessageStopProviderCleanup stops the bridge a test published so its status loop does not outlive the test.
func imessageStopProviderCleanup(t *testing.T, h *Manager) {
	t.Helper()
	t.Cleanup(func() {
		if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
			h.replaceIMessageProviderLocked(nil)
			h.imessageSettingsMu.unlock()
		}
	})
}

// imessageCollectAndAssertNoPackageCalls runs one Inbox round and fails if the recording package program receives
// an inbox.collect after the captured log position.
func imessageCollectAndAssertNoPackageCalls(t *testing.T, h *Manager, logPath string, before int) {
	t.Helper()
	withAssistant(h)
	if err := h.collectInbox(context.Background(), roundFull); err != nil {
		t.Fatalf("collectInbox: %v", err)
	}
	for _, line := range imessageAICallLines(t, logPath)[before:] {
		if strings.Contains(line, "inbox.collect") {
			t.Errorf("inbox.collect reached the package after a fail-closed transition: %q", line)
		}
	}
}

// TestIMessageProviderAIHoldFailClosedStoreFailure: when the off PUT's persisted write fails, the AI atomic is
// already false and the registry hold must already be applied (the route returns 500), so the package stays off and
// receives no Inbox collect.
func TestIMessageProviderAIHoldFailClosedStoreFailure(t *testing.T) {
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })

	rec := &imessageRouteRecorder{}
	h, _, logPath := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	base := h.store.(*marketTestStore)
	h.store = &imessageFailureStore{
		marketTestStore: base,
		failPutKey:      imessageAIKey,
		putErr:          errors.New("injected settings write failure"),
	}
	before := len(imessageAICallLines(t, logPath))

	code, out := imessagePutAI(t, h, false)
	if code != http.StatusInternalServerError {
		t.Fatalf("PUT ai=false with a failing store: code=%d body=%v, want 500", code, out)
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the registry stayed enabled after SetAI(false) even though the settings write failed")
	}
	for _, tl := range h.connectors.Tools(context.Background()) {
		if strings.HasPrefix(tl.Name, imessagewire.ID+"_") {
			t.Errorf("an imessage tool is offered after the failed off transition: %s", tl.Name)
		}
	}
	raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodChats,
		"params": map[string]string{"keep": imessagewire.KeepContacts}})
	_, err := h.nodesCall(context.Background(), imessagewire.ID, raw)
	imessageNotHanded(t, err)
	imessageCollectAndAssertNoPackageCalls(t, h, logPath, before)
}

// TestIMessageProviderAIHoldFailClosedFenceFailure: when the archive fence cannot load its reservations on retire,
// the off PUT answers 503 but the registry is already held off and the package gets no collect.
func TestIMessageProviderAIHoldFailClosedFenceFailure(t *testing.T) {
	rec := &imessageRouteRecorder{}
	h, _, logPath := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	fs := &imessageFailureStore{
		marketTestStore: h.store.(*marketTestStore),
		failSettingKey:  imessageArchiveReservationsKey,
		settingErr:      errors.New("injected fence read failure"),
	}
	fs.failSettingAlways.Store(true)
	h.imessageArchive.store = fs
	before := len(imessageAICallLines(t, logPath))

	code, out := imessagePutAI(t, h, false)
	if code != http.StatusServiceUnavailable || out["code"] != "imessage_archive_pending" {
		t.Fatalf("PUT ai=false with a failing fence: code=%d body=%v, want 503 imessage_archive_pending", code, out)
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the registry stayed enabled after SetAI(false) despite the fence failure")
	}
	imessageCollectAndAssertNoPackageCalls(t, h, logPath, before)
}

// TestIMessageProviderAIDeleteFailClosedFenceFailure: DELETE /api/v1/imessage/data with the stored choice off hits a
// fence disable failure; the hold must already be applied before that fallible fence call returns 503.
func TestIMessageProviderAIDeleteFailClosedFenceFailure(t *testing.T) {
	h, _, _ := imessageAIHoldHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
	if err := h.store.PutSetting(context.Background(), imessageAIKey, false); err != nil {
		t.Fatal(err)
	}
	fs := &imessageFailureStore{
		marketTestStore: h.store.(*marketTestStore),
		failSettingKey:  imessageArchiveReservationsKey,
		settingErr:      errors.New("injected fence read failure"),
	}
	fs.failSettingAlways.Store(true)
	h.imessageArchive.store = fs

	code, out := call(t, h.routes(), http.MethodDelete, "/api/v1/imessage/data", h.cfg.Token, "")
	if code != http.StatusServiceUnavailable || out["code"] != "imessage_archive_pending" {
		t.Fatalf("DELETE data with a failing fence: code=%d body=%v, want 503 imessage_archive_pending", code, out)
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the registry stayed enabled after delete's SetAI(false) despite the fence failure")
	}
}

// traceIMessageSwitch installs the switch-record trace seam and returns a collector of every derived record. The
// trace is invoked under connectorChange(imessage).mu, so the collector mutex only guards the test's reads.
func traceIMessageSwitch(t *testing.T, h *Manager) func() []imessageSwitchRecord {
	t.Helper()
	var mu sync.Mutex
	var recs []imessageSwitchRecord
	h.imessageSwitchTrace = func(r imessageSwitchRecord) {
		mu.Lock()
		defer mu.Unlock()
		recs = append(recs, r)
	}
	t.Cleanup(func() { h.imessageSwitchTrace = nil })
	return func() []imessageSwitchRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]imessageSwitchRecord(nil), recs...)
	}
}

// imessageRestartCounter installs the connector-switch restart seam and returns a function reading the number of
// times the Messages owning extension was restarted through connectorSwitched.
func imessageRestartCounter(t *testing.T, h *Manager) func() int {
	t.Helper()
	var n atomic.Int64
	h.imessageRestartTrace = func(string) { n.Add(1) }
	t.Cleanup(func() { h.imessageRestartTrace = nil })
	return func() int { return int(n.Load()) }
}

// imessageContent calls the nodes.call content gate for connector.chats with keep=contacts on the fake Mac "mac".
// Every not_handed assertion must be unconditional: a nil error is a test failure at the call site.
func imessageContent(t *testing.T, h *Manager) error {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodChats,
		"params": map[string]string{"keep": imessagewire.KeepContacts}})
	_, err := h.nodesCall(context.Background(), imessagewire.ID, raw)
	return err
}

// imessagePluginMethods returns the recording plugin's logged connector-namespace methods, excluding Init lines.
func imessagePluginMethods(t *testing.T, logPath string) []string {
	t.Helper()
	var out []string
	for _, line := range imessageAICallLines(t, logPath) {
		if !strings.HasPrefix(line, "init active=") {
			out = append(out, line)
		}
	}
	return out
}

// Both installations must agree with the registry and the content gate.
func assertIMessageSwitchConsistent(t *testing.T, h *Manager) {
	t.Helper()
	rec := h.imessageSwitch.Load()
	if rec == nil {
		return
	}
	c := h.connectors.Get(imessagewire.ID)
	regime, _ := h.imessageRegimeOf(c)
	p := h.imessageProvider.Load()
	ai := p != nil && p.AI()
	blocked := h.inboxVisibilityBlocksSource(imessagewire.ID)
	// The lock-free reader must agree with the authoritative Registry-backed V in every steady state the
	// consistency helper runs in (the published capability bit plus the live config predicate).
	if got := h.imessageVisibilityBlockedLockFree(); got != blocked {
		t.Errorf("lock-free visibility block=%v want authoritative %v (rec=%+v)", got, blocked, *rec)
	}
	handed := h.imessageContentHanded()
	if handed {
		if rec.regime != imessageRegimePackage || !rec.effective || !h.connectors.Enabled(imessagewire.ID) ||
			p == nil || !ai || blocked {
			t.Errorf("content gate handed without all I5 conditions: rec=%+v regime=%v registryOn=%v B=%v AI=%v V=%v",
				*rec, regime, h.connectors.Enabled(imessagewire.ID), p != nil, ai, blocked)
		}
	}
	if rec.regime != imessageRegimePackage {
		return
	}
	G := rec.generic
	if !rec.known {
		G = true
	}
	wantE := !rec.unread && G && p != nil && ai && !blocked
	if rec.effective != wantE {
		t.Errorf("Package record effective=%v want derived E=%v (G=%v U=%v B=%v AI=%v V=%v)",
			rec.effective, wantE, G, rec.unread, p != nil, ai, blocked)
	}
	if h.connectors.Enabled(imessagewire.ID) != rec.effective {
		t.Errorf("registry Enabled=%v != Package record effective=%v", h.connectors.Enabled(imessagewire.ID), rec.effective)
	}
	wantHanded := rec.effective && h.connectors.Enabled(imessagewire.ID) && p != nil && ai && !blocked
	if handed != wantHanded {
		t.Errorf("imessageContentHanded=%v want %v", handed, wantHanded)
	}
}

// imessageAIStagedHub is the recording-package hub with the approved official row staged but the row-change
// callback NOT fired, so a test drives applyRuntime (registration half) and applyIMessage (fence+bridge+release
// tail) separately to observe the pre-bridge interval. It is the Round-3 successor of the Round-2 staged helper.
func imessageAIStagedHub(t *testing.T, answer func(string, json.RawMessage) (any, error)) (*Manager, *Machine, string) {
	t.Helper()
	return imessageAIStagedHubWithStore(t, answer, &marketTestStore{extensionStore: newExtensionStore()})
}

// imessageAIStagedHubWithStore is imessageAIStagedHub with the manager store installed BEFORE startTestExtensions,
// so a failure/counting wrapper is never swapped under the background connector workers (race-free under -race).
func imessageAIStagedHubWithStore(t *testing.T, answer func(string, json.RawMessage) (any, error), store Store) (*Manager, *Machine, string) {
	t.Helper()
	h := newTestManager(t)
	h.store = store
	startTestExtensions(t, h)
	m, _ := imessageNode(t, h, answer)
	m.mu.Lock()
	m.online = true
	m.info.Arch = "arm64"
	m.mu.Unlock()

	logPath := filepath.Join(t.TempDir(), "plugin-calls.log")
	dir := imessageAIPluginPackage(t, logPath)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	row := officialIMessageRow(imessageTestMarket, true, `{"machines":["mac"]}`)
	if err := h.store.(extension.Store).PutExtension(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	reg := h.extensions.reg
	reg.AllowBuiltinHandoff(imessagewire.ID)
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry with the official imessage row: %v", err)
	}
	seedIMessageOfficialMarket(h)
	return h, m, logPath
}

// imessageAIForwardStagedHub is the same staged recording package but on the builtinIMessageConnectorHub shape:
// the built-in connector already serves Mac "mac", so applyRuntime takes the atomic replacement path.
// When aiOff the stored Hand-to-Persona choice is turned off through the built-in route before staging.
func imessageAIForwardStagedHub(t *testing.T, aiOff bool) (*Manager, string) {
	t.Helper()
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })
	h := builtinIMessageConnectorHub(t, "") // the fake Mac answers connector.list ok via imessageConnectorAnswer
	imessageStopProviderCleanup(t, h)
	if m := h.machineByID("mac"); m != nil {
		m.mu.Lock()
		m.online = true
		m.info.Arch = "arm64" // the package's darwin node program ships darwin-amd64/arm64
		m.mu.Unlock()
	}
	if aiOff {
		if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
			t.Fatalf("builtin PUT ai=false before staging: %d %v", code, out)
		}
		if h.connectors.Enabled(imessagewire.ID) || !h.connectorSwitchShown(imessagewire.ID) {
			t.Fatal("AI off must hold the producer without changing the owner switch")
		}
	}
	logPath := filepath.Join(t.TempDir(), "plugin-calls.log")
	dir := imessageAIPluginPackage(t, logPath)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	row := officialIMessageRow(imessageTestMarket, true, `{"machines":["mac"]}`)
	if err := h.store.(extension.Store).PutExtension(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	reg := h.extensions.reg
	reg.AllowBuiltinHandoff(imessagewire.ID)
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry with the official imessage row: %v", err)
	}
	seedIMessageOfficialMarket(h)
	return h, logPath
}

// TestIMessageProviderAIHandOffNeverEnabledBeforeBridge (T11) drives the two production hand-off halves with the
// switch trace installed, for AI on/off and both registration shapes (atomic swap from the built-in and a
// plain Add with no incumbent). Every trace record produced while the bridge is not ready must have effective=false;
// the registry stays off between the halves; the package program's Init still receives the owner's generic switch
// (active.connectors contains imessage by default) but no connector method runs before the tail; after the tail E
// equals the stored Hand-to-Persona choice.
func TestIMessageProviderAIHandOffNeverEnabledBeforeBridge(t *testing.T) {
	ctx := context.Background()
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true // the fake Mac announces the built-in imessage program and routes plugin.node.call
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })

	cases := []struct {
		name    string
		aiOff   bool
		forward bool
	}{
		{name: "forward_swap_ai_on", aiOff: false, forward: true},
		{name: "forward_swap_ai_off", aiOff: true, forward: true},
		{name: "plain_add_ai_on", aiOff: false, forward: false},
		{name: "plain_add_ai_off", aiOff: true, forward: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var h *Manager
			var logPath string
			if tc.forward {
				needsIMessageModule(t)
				h, logPath = imessageAIForwardStagedHub(t, tc.aiOff)
			} else {
				rec := &imessageRouteRecorder{}
				var m *Machine
				h, m, logPath = imessageAIStagedHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
				if tc.aiOff {
					if err := h.store.PutSetting(ctx, imessageAIKey, false); err != nil {
						t.Fatal(err)
					}
				}
				_ = m
			}
			imessageStopProviderCleanup(t, h)
			trace := traceIMessageSwitch(t, h)

			if _, hp := h.extensions.applyRuntime(ctx, imessageExtensionID, nil); hp == nil {
				t.Fatal("applyRuntime returned no hubExtension")
			}
			c := requireOneIMessage(t, h)
			if _, ok := c.(*proc.Conn); !ok {
				t.Fatalf("intermediate imessage connector is %T, want *proc.Conn", c)
			}
			if h.connectors.Enabled(imessagewire.ID) {
				t.Fatal("the package connector is enabled in the window before the fence/bridge reconciliation")
			}
			for _, rec := range trace() {
				if !rec.ready && rec.effective {
					t.Fatalf("trace record with ready=false derived effective=true: %+v", rec)
				}
			}
			// The connector-only package process is held by its registry Run; with the switch derived off in the
			// pre-bridge window it is not started yet, so neither an Init nor a connector-namespace call is logged.
			if inits := imessageAIInits(t, logPath); len(inits) != 0 {
				t.Fatalf("the package program initialized before the bridge tail: %v", inits)
			}
			for _, line := range imessagePluginMethods(t, logPath) {
				t.Errorf("the package program received a connector call before the bridge tail: %q", line)
			}
			// The content gate is closed in the window (no Package-effective record yet).
			if err := imessageContent(t, h); err == nil {
				t.Fatal("content gate open in the pre-bridge window")
			} else {
				imessageNotHanded(t, err)
			}

			// The changed tail: fence init, bridge publish and the reconcile that releases or keeps the hold.
			h.applyIMessage()
			wantOn := !tc.aiOff
			if got := h.connectors.Enabled(imessagewire.ID); got != wantOn {
				t.Fatalf("after the tail registry Enabled=%v, want %v (AI choice)", got, wantOn)
			}
			p := h.imessageProvider.Load()
			if p == nil {
				t.Fatal("the tail must publish the provider bridge")
			}
			if p.AI() != wantOn {
				t.Fatalf("bridge AI=%v, want %v", p.AI(), wantOn)
			}
			var sawReadyEffective bool
			for _, rec := range trace() {
				if rec.ready && rec.effective {
					sawReadyEffective = true
				}
			}
			if wantOn && !sawReadyEffective {
				t.Fatal("no trace record with ready=true and effective=true after the AI-on tail")
			}
			assertIMessageSwitchConsistent(t, h)
			if wantOn {
				// The gate decision is open; the actual forwarded content round-trip with a page-answering fake is
				// covered by TestIMessageProviderAINodesCallGate and T14 (the forward hub's fake answers status only).
				if !h.imessageContentHanded() {
					t.Fatal("content gate must be handed after the AI-on tail")
				}
			} else if err := imessageContent(t, h); err == nil {
				t.Fatal("content gate must answer not_handed after the AI-off tail")
			} else {
				imessageNotHanded(t, err)
			}
			if wantOn {
				waitLong(t, "package Init with imessage active after release", func() bool {
					inits := imessageAIInits(t, logPath)
					return len(inits) > 0 && inits[len(inits)-1] == imessagewire.ID
				})
				waitLong(t, "recording package status call after release", func() bool {
					return slicesContains(imessagePluginMethods(t, logPath), "status")
				})
			}
		})
	}
}

// Rolling back a held package preserves the saved switch without restarting sharing.
func TestIMessageProviderAIOffRollbackRestoresBuiltin(t *testing.T) {
	needsIMessageModule(t)
	ctx := context.Background()

	h := builtinIMessageConnectorHub(t, "")
	imessageStopProviderCleanup(t, h)
	reg := installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
		t.Fatalf("PUT ai=false on the package: %d %v", code, out)
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("precondition: the AI-off package is held off")
	}
	if !imessageOneConnectorIs(h, true) {
		t.Fatal("expected one connector owned by the installed package")
	}

	back, err := reg.Rollback(ctx, imessageExtensionID, "test")
	if err != nil {
		t.Fatalf("rollback to the built-in: %v", err)
	}
	if back.Record.Source != "builtin" {
		t.Fatalf("rollback row source = %q, want builtin", back.Record.Source)
	}
	assertBuiltinMessagesHeld(t, h)

	code, out := call(t, h.routes(), http.MethodGet, "/api/v1/connectors", h.cfg.Token, "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/connectors after rollback: %d %v", code, out)
	}
	row := connectorRowByID(t, out, imessagewire.ID)
	if row["enabled"] != true {
		t.Errorf("rollback connectors row enabled = %v, want true (the stored generic switch is restored)", row["enabled"])
	}
}

// TestIMessageProviderAIAtomicSnapshotRace hammers the lock-free provider reads (nodes.call content/list gate,
// imessageHeld, the /api/v1/imessage surface Detail and the connectors list projection) while another goroutine
// replaces the bridge with fresh readers (alternating AI) and clears it (removal/shutdown). Run under -race; the
// atomic.Pointer publication and single-snapshot gate must keep the detector clean.
func TestIMessageProviderAIAtomicSnapshotRace(t *testing.T) {
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })

	rec := &imessageRouteRecorder{}
	h, _, _ := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	chatsRaw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodChats,
		"params": map[string]string{"keep": imessagewire.KeepContacts}})
	listRaw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodList,
		"params": map[string]any{}})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 120 && ctx.Err() == nil; j++ {
				_, _ = h.nodesCall(ctx, imessagewire.ID, chatsRaw)
				_, _ = h.nodesCall(ctx, imessagewire.ID, listRaw)
				_ = h.imessageHeld(imessagewire.ID)
				if s := h.imessageSurface(); s != nil {
					_ = s.Detail(ctx, "zh-Hans")
				}
				_ = h.listedConnectors(ctx, false)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 24 && ctx.Err() == nil; j++ {
			if err := h.imessageSettingsMu.lock(ctx); err != nil {
				return
			}
			if j%3 == 2 {
				h.replaceIMessageProviderLocked(nil) // package removal / manager shutdown clear
			} else {
				r := newProviderReader(h, "mac", "示例 Mac")
				r.SetAI(j%2 == 0)
				h.replaceIMessageProviderLocked(r)
			}
			h.applyIMessageHold(ctx) // production order: imessageSettingsMu held -> connectorChange.mu
			h.imessageSettingsMu.unlock()
		}
	}()
	wg.Wait()

	// The shutdown path clears the bridge exactly as Manager.Run end does.
	h.stopIMessageProviderForShutdown()
}

// TestIMessageProviderAIGateClosesBeforeReconcile (T10) holds connectorChange(imessage).mu in the test goroutine so
// the off PUT's reconcile blocks after flipping the surface AI atomic. While the route is still blocked the
// lock-free content gate must already answer not_handed (I5: the off flip closes C before the reconcile acquires
// ch.mu); after releasing the lock the route succeeds and the registry switch is off.
func TestIMessageProviderAIGateClosesBeforeReconcile(t *testing.T) {
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })

	rec := &imessageRouteRecorder{}
	h, _, _ := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	ch := h.connectorChange(imessagewire.ID)
	ch.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			ch.mu.Unlock()
		}
	}()

	done := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/imessage/settings", strings.NewReader(`{"ai":false}`))
		req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
		w := httptest.NewRecorder()
		h.routes().ServeHTTP(w, req)
		done <- w.Code
	}()
	waitLong(t, "provider AI atomic flipped off", func() bool {
		p := h.imessageProvider.Load()
		return p != nil && !p.AI()
	})
	// The reconcile is blocked on ch.mu; the gate reads the live atomic and the record/registry and must be closed.
	if err := imessageContent(t, h); err == nil {
		t.Fatal("content gate stayed open while the off reconcile was blocked")
	} else {
		imessageNotHanded(t, err)
	}

	ch.mu.Unlock()
	unlocked = true
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("blocked PUT ai=false returned code %d, want 200", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the off PUT did not finish after releasing the connector lock")
	}
	if h.connectors.Enabled(imessagewire.ID) {
		t.Fatal("the registry stayed enabled after the blocked off reconcile completed")
	}
	assertIMessageSwitchConsistent(t, h)
}

// imessageStagedFailureStore wraps the hub's in-memory store with a generic-settings read failure and swaps it in.
// The connector registry's background Run/Watch workers (for example the GitHub connector's secret read) may read
// h.store concurrently, so the registry workers are stopped and waited on before the interface swap; Add/SetEnabled
// and the switch map still work afterwards. Tests that need the registry Started with the failure from birth use
// imessageAIStagedHubWithStore instead.
func imessageStagedFailureStore(t *testing.T, h *Manager, next int32, always bool) *imessageFailureStore {
	t.Helper()
	if h.connectors != nil {
		h.connectors.Stop()
	}
	fs := &imessageFailureStore{
		marketTestStore: h.store.(*marketTestStore),
		failSettingKey:  connectorSettingsKey,
		settingErr:      errors.New("injected generic connector settings read failure"),
	}
	fs.failSettingNext.Store(next)
	fs.failSettingAlways.Store(always)
	h.store = fs
	return fs
}

// TestIMessageProviderAIRetryAndCommitBeforeBridge (T12) is the Round-3 finding-1 regression: a transient read
// failure during package registration leaves preferences unread; the retry and the settings commit that run before
// the applyIMessage tail (fence + bridge) must NOT release the package, because readiness is an input to the single
// derivation. Only the tail releases E to G ∧ A. The failure store is installed before the hub starts (no store
// swap under background workers) and armed after the startup switch restore consumes its own settings read.
func TestIMessageProviderAIRetryAndCommitBeforeBridge(t *testing.T) {
	ctx := context.Background()
	injected := errors.New("injected generic connector settings read failure")

	newStagedFailureHub := func(t *testing.T, answer func(string, json.RawMessage) (any, error)) (*Manager, string, *imessageFailureStore) {
		t.Helper()
		fs := &imessageFailureStore{
			marketTestStore: &marketTestStore{extensionStore: newExtensionStore()},
			failSettingKey:  connectorSettingsKey,
			settingErr:      injected,
		}
		h, _, logPath := imessageAIStagedHubWithStore(t, answer, fs)
		imessageStopProviderCleanup(t, h)
		return h, logPath, fs
	}

	t.Run("retry_after_unread", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, logPath, fs := newStagedFailureHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		trace := traceIMessageSwitch(t, h)
		startReads := fs.readCount(connectorSettingsKey)
		fs.failSettingNext.Store(1) // fail exactly the registration's settings read

		if _, hp := h.extensions.applyRuntime(ctx, imessageExtensionID, nil); hp == nil {
			t.Fatal("applyRuntime returned no hubExtension")
		}
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("the package must register off after a settings read failure")
		}
		if got := fs.readCount(connectorSettingsKey) - startReads; got != 1 {
			t.Fatalf("registration read the connectors settings %d time(s) after startup, want 1", got)
		}

		// The retry runs BEFORE the applyIMessage tail: the injected failure is consumed, so the retry reads G
		// (default on), but the bridge is still absent and the derivation must keep E=false.
		h.retryConnectorPreferences(ctx)
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("retry before the bridge published enabled the package (the Round-3 transient-read release)")
		}
		for _, r := range trace() {
			if !r.ready && r.effective {
				t.Fatalf("pre-bridge trace record effective=true: %+v", r)
			}
		}
		if lines := imessagePluginMethods(t, logPath); len(lines) != 0 {
			t.Fatalf("the package program ran connector calls during the pre-bridge retry window: %v", lines)
		}

		// The tail initializes the fence, publishes the AI-on bridge and releases the switch to G ∧ A.
		h.applyIMessage()
		if !h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("after the AI-on tail the package must be released")
		}
		assertIMessageSwitchConsistent(t, h)
		waitLong(t, "package status after tail", func() bool {
			return slicesContains(imessagePluginMethods(t, logPath), "status")
		})
	})

	t.Run("commit_enable_in_window", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _, fs := newStagedFailureHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		trace := traceIMessageSwitch(t, h)
		fs.failSettingNext.Store(1)

		if _, hp := h.extensions.applyRuntime(ctx, imessageExtensionID, nil); hp == nil {
			t.Fatal("applyRuntime returned no hubExtension")
		}
		// The owner flips the generic switch on (it is the default anyway) via the real route while the bridge is
		// still absent; the commit must persist G but must not derive E=true.
		code, out := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":true}`)
		if code != http.StatusOK {
			t.Fatalf("commit enabled in the pre-bridge window: %d %v", code, out)
		}
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("the pre-bridge settings commit enabled the package before the fence/bridge were ready")
		}
		for _, r := range trace() {
			if !r.ready && r.effective {
				t.Fatalf("pre-bridge commit trace record effective=true: %+v", r)
			}
		}
		h.applyIMessage()
		if !h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("after the tail with G=true and AI on the package must be enabled")
		}
		assertIMessageSwitchConsistent(t, h)
	})

	t.Run("commit_options_in_window", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _, fs := newStagedFailureHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		trace := traceIMessageSwitch(t, h)
		fs.failSettingNext.Store(1)

		if _, hp := h.extensions.applyRuntime(ctx, imessageExtensionID, nil); hp == nil {
			t.Fatal("applyRuntime returned no hubExtension")
		}
		// A feeds/options commit (no enabled patch) in the window must not release the hold either.
		code, out := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"inbox":true}`)
		if code != http.StatusOK {
			t.Fatalf("commit inbox feed in the pre-bridge window: %d %v", code, out)
		}
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("a feed commit in the pre-bridge window enabled the package")
		}
		for _, r := range trace() {
			if !r.ready && r.effective {
				t.Fatalf("pre-bridge options trace record effective=true: %+v", r)
			}
		}
		h.applyIMessage()
		if !h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("after the tail the package must be enabled")
		}
		assertIMessageSwitchConsistent(t, h)
	})
}

func assertBuiltinMessagesHeld(t *testing.T, h *Manager) {
	t.Helper()
	r := h.imessageSurface()
	if !imessageOneConnectorIs(h, false) || r == nil || r.AI() || h.imessageContentHanded() || h.connectors.Enabled(imessagewire.ID) || !h.connectorSwitchShown(imessagewire.ID) {
		t.Fatal("AI off must keep owner pages and the saved switch while holding the only built-in producer")
	}
	assertIMessageSwitchConsistent(t, h)
}

func TestIMessageProviderAIRollbackPreservesOwnerChoice(t *testing.T) {
	needsIMessageModule(t)
	ctx := t.Context()
	for _, staged := range []bool{true, false} {
		h := builtinIMessageConnectorHub(t, "")
		if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
			t.Fatal(code, out)
		}
		assertBuiltinMessagesHeld(t, h)
		before := requireOneIMessage(t, h)
		bad := toolConnector{id: imessagewire.ID, tools: []string{"phone_contacts"}}
		if h.replaceConnector(bad) == nil || h.replaceConnector(&imessageBadReplaceConnector{toolConnector: toolConnector{id: imessagewire.ID}}) == nil || requireOneIMessage(t, h) != before {
			t.Fatal("invalid replacement displaced a held connector")
		}
		assertBuiltinMessagesHeld(t, h)
		var reg *extension.Registry
		if staged {
			reg = stageOfficialIMessageRowWithoutConnector(t, h, `{"machines":["mac"]}`)
			h.applyIMessage()
			if requireOneIMessage(t, h) != before || h.imessageSurface() != nil || h.imessageContentHanded() {
				t.Fatal("staged row acquired reader access")
			}
		} else {
			reg = installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
			if !imessageOneConnectorIs(h, true) || h.imessageContentHanded() {
				t.Fatal("package failed to inherit hold")
			}
		}
		if _, err := reg.Rollback(ctx, imessageExtensionID, "test"); err != nil {
			t.Fatal(err)
		}
		assertBuiltinMessagesHeld(t, h)
		fs := imessageStagedFailureStore(t, h, 0, true)
		if code, out := imessagePutAI(t, h, false); code != http.StatusOK || fs.readCount(connectorSettingsKey) != 0 {
			t.Fatal("AI off did not reuse the recorded owner switch", code, out)
		}
		assertBuiltinMessagesHeld(t, h)
	}
}

func TestIMessageProviderAIGenericSwitchWhileHeld(t *testing.T) {
	wasBuiltin := fakeNodesBuiltin
	fakeNodesBuiltin = true
	t.Cleanup(func() { fakeNodesBuiltin = wasBuiltin })

	t.Run("off_while_held", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _, logPath := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
		waitLong(t, "package connector status ok", func() bool {
			c := h.connectors.Get(imessagewire.ID)
			return c != nil && connector.StatusOf(context.Background(), c).State == connector.StateOK
		})
		restarts := imessageRestartCounter(t, h)
		waitLong(t, "initial Init with imessage active", func() bool {
			inits := imessageAIInits(t, logPath)
			return len(inits) > 0 && inits[len(inits)-1] == imessagewire.ID
		})
		initialInits := len(imessageAIInits(t, logPath))

		// AI off: E closes and the owner switch S stays on; an AI transition never restarts the extension.
		if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
			t.Fatalf("PUT ai=false: %d %v", code, out)
		}
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("precondition: AI-off holds E off")
		}
		if got := restarts(); got != 0 {
			t.Fatalf("an AI flip restarted the package %d time(s), want 0", got)
		}
		if err := imessageContent(t, h); err == nil {
			t.Fatal("content must be not_handed while AI is off")
		} else {
			imessageNotHanded(t, err)
		}

		// Generic switch off WHILE held: S changes on -> off. The commit must trigger exactly one owner restart
		// even though the effective registry state was already off (the Round-3 generic-switch finding). The
		// replacement generation registers off (G=false) and does not initialize until the hold releases.
		code, rowOff := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":false}`)
		if code != http.StatusOK {
			t.Fatalf("generic off while held: %d %v", code, rowOff)
		}
		waitLong(t, "one restart after generic-off while held", func() bool { return restarts() == 1 })
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("G=false must keep E off")
		}

		// AI back on while G is still off: E stays false (the generic choice governs), no restart, gate closed and
		// the fake Mac must not have seen a content call.
		if code, out := imessagePutAI(t, h, true); code != http.StatusOK {
			t.Fatalf("PUT ai=true with G off: %d %v", code, out)
		}
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("AI on with G off must not enable the registry switch")
		}
		if got := restarts(); got != 1 {
			t.Fatalf("an AI flip with G off restarted the package %d time(s), want still 1", got)
		}
		if err := imessageContent(t, h); err == nil {
			t.Fatal("content must stay not_handed while G is off even with AI on")
		} else {
			imessageNotHanded(t, err)
		}
		if methods, _ := rec.snapshot(); slicesContains(methods, imessagewire.MethodChats) {
			t.Fatalf("the fake Mac received connector.chats while the gate was closed: %v", methods)
		}

		// Generic switch back on with AI on: S changes off -> on, one more restart, E releases and the new
		// generation's Init carries imessage active; the content gate opens and the call reaches the Mac.
		code, rowOn := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":true}`)
		if code != http.StatusOK {
			t.Fatalf("generic on: %d %v", code, rowOn)
		}
		waitLong(t, "second restart after generic-on", func() bool { return restarts() == 2 })
		if !h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("G back on with AI on must release E")
		}
		assertIMessageSwitchConsistent(t, h)
		waitLong(t, "fresh Init with imessage active after release", func() bool {
			inits := imessageAIInits(t, logPath)
			return len(inits) > initialInits && inits[len(inits)-1] == imessagewire.ID
		})
		if err := imessageContent(t, h); err != nil {
			t.Fatalf("content must be handed after G and AI are on: %v", err)
		}
	})

	t.Run("on_while_held", func(t *testing.T) {
		rec := &imessageRouteRecorder{}
		h, _, logPath := imessageAIHoldHub(t, rec.answer(true, "", imessageChatsPage, imessageProviderMessagesPage))
		waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))
		restarts := imessageRestartCounter(t, h)
		waitLong(t, "initial Init with imessage active", func() bool {
			inits := imessageAIInits(t, logPath)
			return len(inits) > 0 && inits[len(inits)-1] == imessagewire.ID
		})
		initialInits := len(imessageAIInits(t, logPath))

		// Establish G off while AI is on: the generic-off PUT restarts once (S true -> false).
		if code, out := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":false}`); code != http.StatusOK {
			t.Fatalf("generic off setup: %d %v", code, out)
		}
		waitLong(t, "restart after setup generic-off", func() bool { return restarts() == 1 })

		// AI off as well: the package is held by both G and AI; the AI flip causes no restart.
		if code, out := imessagePutAI(t, h, false); code != http.StatusOK {
			t.Fatalf("PUT ai=false setup: %d %v", code, out)
		}
		if got := restarts(); got != 1 {
			t.Fatalf("the AI-off flip restarted the package %d time(s), want 1", got)
		}

		// PUT enabled:true while AI is still off (held): S changes false -> true and the extension restarts once,
		// even though E remains off and the content gate stays closed until AI is back on.
		if code, out := call(t, h.routes(), http.MethodPut, "/api/v1/connectors/imessage/settings", h.cfg.Token, `{"enabled":true}`); code != http.StatusOK {
			t.Fatalf("generic on while AI off: %d %v", code, out)
		}
		waitLong(t, "restart after held generic-on", func() bool { return restarts() == 2 })
		if h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("E must stay off while AI is off even though G is back on")
		}
		if err := imessageContent(t, h); err == nil {
			t.Fatal("content must be not_handed while AI is off")
		} else {
			imessageNotHanded(t, err)
		}

		// AI on releases E without another restart; the restarted generation initializes with imessage active and
		// the gate opens.
		if code, out := imessagePutAI(t, h, true); code != http.StatusOK {
			t.Fatalf("PUT ai=true: %d %v", code, out)
		}
		if got := restarts(); got != 2 {
			t.Fatalf("the AI-on flip restarted the package %d time(s), want still 2", got)
		}
		if !h.connectors.Enabled(imessagewire.ID) {
			t.Fatal("AI on with G on must release E")
		}
		assertIMessageSwitchConsistent(t, h)
		waitLong(t, "fresh Init with imessage active after AI release", func() bool {
			inits := imessageAIInits(t, logPath)
			return len(inits) > initialInits && inits[len(inits)-1] == imessagewire.ID
		})
		if err := imessageContent(t, h); err != nil {
			t.Fatalf("content must be handed after AI re-enable: %v", err)
		}
	})
}

// TestIMessageProviderLockFreeGateAtomic guards the Round-4 blocking finding on PR #23067 (the GPT verifier's
// lock-free predicate finding): the slice requires imessageHeld to read only atomics/config and take no lock, and
// the content gate must avoid connector.Registry.Get/Enabled. The visibility capability and the derived handed
// state are published atomically in imessageSwitchRecord; the lock-free readers combine the bridge AI atomic, the
// live config predicate and that record. The semantic half proves a fresh visibility block is observed immediately
// (before enforceIMessageVisibility reconciles); the structural half parses the reader bodies and fails if any of
// them reaches the connector Registry RWMutex or the lock-taking visibility reader (the pre-fix head called
// inboxVisibilityBlocksSource from imessageHeldBy and connectors.Enabled from imessageContentHanded).
func TestIMessageProviderLockFreeGateAtomic(t *testing.T) {
	h, _, _ := imessageAIHoldHub(t, imessageStatusAnswer("ok"))
	waitIMessageProviderStatus(t, h, string(imessagewire.ReaderStateOK))

	// Semantic half: set the visibility control directly (as the config owner would) and read the lock-free
	// predicate/gate before any enforce/reconcile. The published capability bit comes from the registered package
	// manifest (the recording plugin does not declare CapInboxVisibility), so the block is visible at once.
	blockIMessageVisibility(t, h)
	if !h.imessageVisibilityBlockedLockFree() {
		t.Fatal("imessageVisibilityBlockedLockFree must observe the fresh config and the published capability")
	}
	if !h.imessageHeld(imessagewire.ID) {
		t.Fatal("imessageHeld must be true while visibility blocks, with no reconcile having run")
	}
	if h.imessageContentHanded() {
		t.Fatal("imessageContentHanded must close on the live visibility block with no reconcile")
	}
	if err := imessageContent(t, h); err == nil {
		t.Fatal("nodes.call content must answer not_handed through the lock-free gate")
	} else {
		imessageNotHanded(t, err)
	}

	// The same lock-free readers must stay correct after the enforcement reconcile publishes E=false.
	h.enforceIMessageVisibility()
	if !h.imessageHeld(imessagewire.ID) {
		t.Fatal("imessageHeld must remain true after enforceIMessageVisibility")
	}
	if h.imessageContentHanded() {
		t.Fatal("imessageContentHanded must stay closed after the visibility reconcile")
	}
	assertIMessageSwitchConsistent(t, h)

	// Structural half: pin the no-Registry-lock property in the reader source.
	assertIMessageLockFreeReaderBodies(t)
}

// imessageProviderSourcePath locates imessage_provider.go for the structural reader check. `go test` runs the
// test binary with the package directory as its working directory, so the sibling source is reached by its base
// name. The path must not come from runtime.Caller: under the repository's required -trimpath runner it returns the
// module import path (github.com/nwverse/persona/server/internal/extmgr/...), which is not a path on disk and made
// this guard fail with "no such file or directory" in check-fast (#23067). The ancestor walk keeps the check
// working when a compiled test binary is launched from the server module or the repository root.
func imessageProviderSourcePath(t *testing.T) string {
	t.Helper()
	const name = "imessage_provider.go"
	if _, err := os.Stat(name); err == nil {
		return name
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	dir := wd
	for {
		for _, candidate := range []string{
			filepath.Join(dir, name),
			filepath.Join(dir, "internal", "extmgr", name),
			filepath.Join(dir, "server", "internal", "extmgr", name),
		} {
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("locate %s from working directory %q", name, wd)
	return ""
}

// assertIMessageLockFreeReaderBodies parses imessage_provider.go next to this test and asserts the three lock-free
// Messages readers contain no call that acquires the connector Registry lock or the lock-taking visibility reader.
// It is a regression guard for the PR #23067 blocking findings; the property is architectural (the readers run on
// RPC goroutines and must not join the Registry RWMutex / lock-order chain).
func assertIMessageLockFreeReaderBodies(t *testing.T) {
	t.Helper()
	src, err := os.ReadFile(imessageProviderSourcePath(t))
	if err != nil {
		t.Fatalf("read imessage_provider.go: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "imessage_provider.go", src, 0)
	if err != nil {
		t.Fatalf("parse imessage_provider.go: %v", err)
	}
	lockTakingSelectors := map[string]bool{
		"Get": true, "Enabled": true, "All": true, "SetEnabled": true, "StartOff": true, "Remove": true,
	}
	lockTakingCalls := map[string]bool{
		"inboxVisibilityBlocksSource": true, "InboxVisibilityProvider": true,
	}
	checked := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil {
			continue
		}
		switch fn.Name.Name {
		case "imessageHeld", "imessageHeldBy", "imessageContentHanded":
		default:
			continue
		}
		checked++
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if lockTakingSelectors[fun.Sel.Name] {
					t.Errorf("%s must not call a connector Registry method (%s); the gate reads the atomic switch record",
						fn.Name.Name, fun.Sel.Name)
				}
				if lockTakingCalls[fun.Sel.Name] {
					t.Errorf("%s must not call the lock-taking visibility reader %s; use imessageVisibilityBlockedLockFree",
						fn.Name.Name, fun.Sel.Name)
				}
			case *ast.Ident:
				if lockTakingCalls[fun.Name] {
					t.Errorf("%s must not call the lock-taking visibility reader %s", fn.Name.Name, fun.Name)
				}
			}
			return true
		})
	}
	if checked != 3 {
		t.Fatalf("found %d lock-free reader functions, want 3", checked)
	}
}
