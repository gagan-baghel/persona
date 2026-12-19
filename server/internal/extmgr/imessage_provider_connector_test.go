package extmgr

// Both handoff directions replace a drained connector atomically.
import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// imessageConnectorAnswer is the fake Mac's answer for the connector protocol: an ok status for connector.list and a
// synthetic error for every other method (these tests never read pages).
func imessageConnectorAnswer(method string, _ json.RawMessage) (any, error) {
	if method == "connector.list" {
		return json.RawMessage(`{"connectors":[{"id":"imessage","status":"ok","via":"ssh"}]}`), nil
	}
	return nil, fmt.Errorf("synthetic fake Mac: no answer for %s", method)
}

// imessageConnectors returns every registered connector with id imessage.
func imessageConnectors(h *Manager) []connector.Connector {
	var out []connector.Connector
	for _, c := range h.connectors.All() {
		if c.ID() == imessagewire.ID {
			out = append(out, c)
		}
	}
	return out
}

// requireOneIMessage asserts the registry holds exactly one connector of id imessage and returns it.
func requireOneIMessage(t *testing.T, h *Manager) connector.Connector {
	t.Helper()
	cs := imessageConnectors(h)
	if len(cs) != 1 {
		all := make([]string, 0, len(h.connectors.All()))
		for _, c := range h.connectors.All() {
			all = append(all, c.ID())
		}
		t.Fatalf("want exactly one connector of id %q, got %d (all registered: %v)", imessagewire.ID, len(cs), all)
	}
	return cs[0]
}

// builtinIMessageConnectorHub is an imessageMarketHub with the imessageNode fake Mac "mac" and the built-in imessage
// row configured with machines ["mac"] and enabled, so the row-change callback has registered the built-in connector.
// hubJSON, when non-empty, sets manager.json's imessage.machine before the row is configured.
func builtinIMessageConnectorHub(t *testing.T, hubJSON string) *Manager {
	t.Helper()
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, imessageConnectorAnswer)
	if hubJSON != "" {
		h.cfg.IMessage = &imessagewire.Config{Machine: hubJSON}
	}
	reg := h.extensions.reg
	p := reg.Snapshot(imessageExtensionID)
	if p == nil || p.Record.Source != extension.SourceBuiltin {
		t.Fatalf("the built-in imessage row is absent on this build: %+v", p)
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

// stageOfficialIMessageRow writes the approved official imessage package row and package, lets the registry load it
// over the built-in slot (the T16271-8 hand-off allowance is set on the registry as production attachExtensions
// will), and seeds the official market spec the approval predicate reads. It does not fire ps.changed: the caller
// chooses the reconciliation order.
func stageOfficialIMessageRow(t *testing.T, h *Manager, config string) *extension.Registry {
	t.Helper()
	ctx := context.Background()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	dir := imessagePackageDir(t, imessageTestVersion)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	row := officialIMessageRow(imessageTestMarket, true, config)
	if err := h.store.(extension.Store).PutExtension(ctx, row); err != nil {
		t.Fatalf("put official imessage row: %v", err)
	}
	reg := h.extensions.reg
	reg.AllowBuiltinHandoff(imessagewire.ID) // T16271-8 adds this in attachExtensions for the imessage id
	if err := reg.Load(ctx); err != nil {
		t.Fatalf("reload registry with the official row: %v", err)
	}
	seedIMessageOfficialMarket(h)
	return reg
}

// installOfficialIMessageRow stages the approved row and drives the row-change callback as the registry commit does.
func installOfficialIMessageRow(t *testing.T, h *Manager, config string) *extension.Registry {
	t.Helper()
	reg := stageOfficialIMessageRow(t, h, config)
	h.extensions.changed(extension.Change{ID: imessageExtensionID, Kind: "installed"})
	return reg
}

func TestIMessageProviderConnectorOneAtATime(t *testing.T) {
	needsIMessageModule(t) // the built-in connector does not exist in persona_without_imessage / persona_core_only
	ctx := context.Background()

	h := builtinIMessageConnectorHub(t, "")
	builtin := requireOneIMessage(t, h)
	if !imessageOneConnectorIs(h, false) || imessageMacOf(h) != "mac" {
		t.Fatal("built-in did not own the selected Mac")
	}
	if fromExtension(imessagewire.ID) {
		t.Fatal("the built-in connector must not be marked as an extension-triage source")
	}

	// (a) The approved official package with the same Mac takes the id: exactly one connector, a *proc.Conn, and the
	// built-in connector is gone.
	reg := installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	c := requireOneIMessage(t, h)
	if c == builtin || !imessageOneConnectorIs(h, true) {
		t.Fatal("market handoff kept the old connector")
	}
	if fromExtension(imessagewire.ID) {
		t.Fatal("the approved provider's connector must be admitted like the built-in (fromExtension false)")
	}
	if owner := h.extensions.ownerOf(c); owner == nil || owner.id != imessageExtensionID {
		t.Fatalf("the package proc.Conn is not owned by the imessage extension: %+v", owner)
	}

	// The reverse swap replaces the stopped package in the same slot.
	back, err := reg.Rollback(ctx, imessageExtensionID, "test")
	if err != nil {
		t.Fatalf("rollback to the built-in: %v", err)
	}
	if back.Record.Source != extension.SourceBuiltin {
		t.Fatalf("rollback row source = %q, want builtin", back.Record.Source)
	}
	if requireOneIMessage(t, h) == c || !imessageOneConnectorIs(h, false) || imessageMacOf(h) != "mac" {
		t.Fatal("rollback did not restore the built-in")
	}
	if fromExtension(imessagewire.ID) {
		t.Fatal("the restored built-in row must clear the extension-connector marker")
	}
}

func TestIMessageProviderConnectorBothOrders(t *testing.T) {
	needsIMessageModule(t)
	for _, early := range []bool{true, false} {
		h := builtinIMessageConnectorHub(t, "")
		old := requireOneIMessage(t, h)
		stageOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
		if early {
			h.applyIMessage()
			if requireOneIMessage(t, h) != old || h.imessageSurface() != nil {
				t.Fatal("staged reader displaced the incumbent or exposed its pages")
			}
		}
		h.extensions.changed(extension.Change{ID: imessageExtensionID, Kind: "installed"})
		if !imessageOneConnectorIs(h, true) || requireOneIMessage(t, h) == old || imessageMacOf(h) != "mac" {
			t.Fatal("missing package owner after handoff")
		}
	}
}

func TestIMessageProviderConnectorHandoffNeverZeroOrTwo(t *testing.T) {
	needsIMessageModule(t)
	h := builtinIMessageConnectorHub(t, "")
	stageOfficialIMessageRow(t, h, `{"machines":["mac"]}`)

	stop := make(chan struct{})
	done := make(chan struct{})
	var violations atomic.Int32
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			n := 0
			for _, c := range h.connectors.All() {
				if c.ID() == imessagewire.ID {
					n++
				}
			}
			if n != 1 {
				violations.Add(1)
				t.Errorf("concurrent reader observed %d imessage connectors (want exactly 1)", n)
				return
			}
		}
	}()

	h.extensions.changed(extension.Change{ID: imessageExtensionID, Kind: "installed"})
	close(stop)
	<-done

	if v := violations.Load(); v != 0 {
		t.Fatalf("the hand-off produced %d reader snapshots without exactly one imessage connector", v)
	}
	c := requireOneIMessage(t, h)
	if _, ok := c.(*proc.Conn); !ok {
		t.Fatalf("after the hand-off connector is %T, want *proc.Conn", c)
	}
}

func TestIMessageProviderConnectorRollbackNeverZeroOrTwo(t *testing.T) {
	needsIMessageModule(t)
	ctx := context.Background()
	h := builtinIMessageConnectorHub(t, "")
	reg := installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)

	// Precondition: the approved package's proc.Conn is the single imessage connector and the built-in connector is out.
	c := requireOneIMessage(t, h)
	if _, ok := c.(*proc.Conn); !ok {
		t.Fatalf("precondition: package-state connector is %T, want *proc.Conn", c)
	}
	if !imessageOneConnectorIs(h, true) {
		t.Fatal("not the installed connector")
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	var violations atomic.Int32
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			n := 0
			for _, c := range h.connectors.All() {
				if c.ID() == imessagewire.ID {
					n++
				}
			}
			if n != 1 {
				violations.Add(1)
				t.Errorf("concurrent rollback reader observed %d imessage connectors (want exactly 1)", n)
				return
			}
		}
	}()

	back, err := reg.Rollback(ctx, imessageExtensionID, "test")
	if err != nil {
		close(stop)
		<-done
		t.Fatalf("rollback to the built-in: %v", err)
	}
	close(stop)
	<-done

	if back.Record.Source != extension.SourceBuiltin {
		t.Fatalf("rollback row source = %q, want builtin", back.Record.Source)
	}
	if v := violations.Load(); v != 0 {
		t.Fatalf("the rollback produced %d reader snapshots without exactly one imessage connector", v)
	}
	if !imessageOneConnectorIs(h, false) || imessageMacOf(h) != "mac" || requireOneIMessage(t, h) == c {
		t.Fatal("rollback did not replace the package")
	}

}

// TestIMessageProviderConnectorSwapFailurePreservesBuiltin ensures a rejected replacement leaves the built-in connector
// registered and serving: the hub-tool shadow check (and, below it, Registry.Replace's validation) runs before the
// incumbent is dropped. This is the failure half of the Round-1 finding ("a failed package registration can leave
// the id empty indefinitely").
func TestIMessageProviderConnectorSwapFailurePreservesBuiltin(t *testing.T) {
	needsIMessageModule(t)
	h := builtinIMessageConnectorHub(t, "")
	before := requireOneIMessage(t, h)
	if !imessageOneConnectorIs(h, false) {
		t.Fatal("not the built-in connector")
	}
	bad := toolConnector{id: imessagewire.ID, tools: []string{"phone_contacts"}}
	if err := h.replaceConnector(bad); err == nil {
		t.Fatal("replaceConnector with a hub-shadowing tool must fail")
	}
	if requireOneIMessage(t, h) != before || imessageMacOf(h) != "mac" {
		t.Fatal("shadow replacement dropped the incumbent")
	}
	invalid := &imessageBadReplaceConnector{toolConnector: toolConnector{id: imessagewire.ID, tools: nil}}
	if err := h.replaceConnector(invalid); err == nil {
		t.Fatal("replaceConnector with an invalid manifest must fail")
	}
	if requireOneIMessage(t, h) != before || imessageMacOf(h) != "mac" {
		t.Fatal("invalid replacement dropped the incumbent")
	}

}

// imessageBadReplaceConnector is a toolConnector whose manifest declares an unknown capability, so
// connector.Check rejects it even though the hub-tool shadow check passes.
type imessageBadReplaceConnector struct {
	toolConnector
}

func (c *imessageBadReplaceConnector) Manifest() connector.Manifest {
	m := c.toolConnector.Manifest()
	m.Capabilities = append(append([]connector.Capability(nil), m.Capabilities...), connector.Capability("not_a_real_capability"))
	return m
}

// TestIMessageProviderConnectorManagerJSONFallback is slice case (c): manager.json's imessage.machine builds the
// built-in connector while the row is the built-in (the fallback is unchanged there), but with an approved row that has no
// Mac of its own the manager.json fallback never applies: no built-in connector, and the package connector is the one.
func TestIMessageProviderConnectorManagerJSONFallback(t *testing.T) {
	needsIMessageModule(t)
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, imessageConnectorAnswer)
	h.cfg.IMessage = &imessagewire.Config{Machine: "mac"}

	// The built-in row is still its disabled, unconfigured AddBuiltin default: the manager.json fallback alone
	// registers the built-in connector on the fake Mac.
	h.extensions.apply(t.Context(), imessagewire.ID)
	if r := h.imessageSurface(); r == nil || r.Machine() != "mac" {
		t.Fatalf("manager.json fallback for the built-in row: owner=%v", r)
	}

	// The approved row carries no machines configuration: it owns the id, so the fallback must not select a Mac.
	installOfficialIMessageRow(t, h, `{}`)
	c := requireOneIMessage(t, h)
	if _, ok := c.(*proc.Conn); !ok {
		t.Fatalf("installed-row connector is %T, want *proc.Conn", c)
	}
	if h.imessageSurface() != nil {
		t.Fatal("the manager.json imessage.machine fallback applied to an installed row")
	}
}

// TestIMessageProviderConnectorFromExtensionAdmission is slice case (d): fromExtension("imessage") is false for the
// approved official row (its Inbox items are admitted like the built-in's) and true for a local-origin row of the
// same id (it stays an ordinary extension connector and goes through extension triage).
func TestIMessageProviderConnectorFromExtensionAdmission(t *testing.T) {
	// Approved official row: the live slot swap works on every build tag (without the module the registry loads the
	// installed row as the only imessage row).
	h, _ := imessageMarketHub(t)
	installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	if fromExtension(imessagewire.ID) {
		t.Error("the approved official imessage provider must have fromExtension false")
	}
	if !imessageOneConnectorIs(h, true) {
		t.Fatal("expected one connector owned by the installed package")
	}

	// A local upload of id imessage (T16271-4's non-official fixture hub): the generic path marks it as an
	// extension-provided connector.
	h2, _, _ := imessageNodeScopeHub(t, false)
	if !fromExtension(imessagewire.ID) {
		t.Error("a local-origin imessage row must have fromExtension true (extension triage)")
	}
	c := h2.connectors.Get(imessagewire.ID)
	if c == nil {
		t.Fatal("the local imessage row registered no connector")
	}
	if _, ok := c.(*proc.Conn); !ok {
		t.Fatalf("local row connector is %T, want *proc.Conn", c)
	}
}

// TestIMessageProviderConnectorListBuiltin is the built-in half of slice case (e): GET /api/v1/connectors marks the
// built-in connector row config_source=extension and auth_mode=none, and IntegrationConnectors attributes OwnerExtension
// to the imessage built-in.
func TestIMessageProviderConnectorListBuiltin(t *testing.T) {
	needsIMessageModule(t)
	ctx := context.Background()
	h := builtinIMessageConnectorHub(t, "")
	code, out := call(t, h.routes(), "GET", "/api/v1/connectors", h.cfg.Token, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/connectors: %d %v", code, out)
	}
	row := connectorRowByID(t, out, imessagewire.ID)
	if got := row["config_source"]; got != string(connector.ConfigSourceExtension) {
		t.Errorf("built-in config_source = %v, want %q", got, connector.ConfigSourceExtension)
	}
	if got := row["auth_mode"]; got != string(connector.AuthModeNone) {
		t.Errorf("built-in auth_mode = %v, want %q", got, connector.AuthModeNone)
	}
	assertIntegrationOwner(t, ctx, h, imessageExtensionID)
}

// TestIMessageProviderConnectorListPackage is the package half of slice case (e), run on every build tag: the
// approved package's proc.Conn row reports the same config_source/auth_mode and IntegrationConnectors owns it by the
// imessage extension.
func TestIMessageProviderConnectorListPackage(t *testing.T) {
	ctx := context.Background()
	h, _ := imessageMarketHub(t)
	installOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	code, out := call(t, h.routes(), "GET", "/api/v1/connectors", h.cfg.Token, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/connectors: %d %v", code, out)
	}
	row := connectorRowByID(t, out, imessagewire.ID)
	if got := row["config_source"]; got != string(connector.ConfigSourceExtension) {
		t.Errorf("package config_source = %v, want %q", got, connector.ConfigSourceExtension)
	}
	if got := row["auth_mode"]; got != string(connector.AuthModeNone) {
		t.Errorf("package auth_mode = %v, want %q", got, connector.AuthModeNone)
	}
	assertIntegrationOwner(t, ctx, h, imessageExtensionID)
}

// connectorRowByID finds a connector row in a GET /api/v1/connectors response.
func connectorRowByID(t *testing.T, out map[string]any, id string) map[string]any {
	t.Helper()
	raws, ok := out["connectors"].([]any)
	if !ok {
		t.Fatalf("connectors response has no list: %v", out)
	}
	for _, raw := range raws {
		m, ok := raw.(map[string]any)
		if ok && m["id"] == id {
			return m
		}
	}
	t.Fatalf("no connector row %q in %v", id, out)
	return nil
}

// assertIntegrationOwner checks IntegrationConnectors lists id imessage with OwnerExtension want.
func assertIntegrationOwner(t *testing.T, ctx context.Context, h *Manager, want string) {
	t.Helper()
	reads, err := h.IntegrationConnectors(ctx)
	if err != nil {
		t.Fatalf("IntegrationConnectors: %v", err)
	}
	for _, ic := range reads {
		if string(ic.ID) == imessagewire.ID {
			if string(ic.OwnerExtension) != want {
				t.Fatalf("IntegrationConnectors imessage OwnerExtension = %q, want %q", ic.OwnerExtension, want)
			}
			return
		}
	}
	t.Fatal("IntegrationConnectors has no imessage row")
}
