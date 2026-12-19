package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/rpc"
)

// imessageNodeScopeHub builds the fixture hub for the node-scope tests: the built-in iMessage module is switched off
// so the package row owns the imessage id on every build tag (on a build with the reader the production hand-off
// allowance is wired in T16271-8), a darwin/arm64 fake Mac records the RPCs it is asked, and the Mac id "mac" is
// picked in the package configuration. official selects the approved official row or a non-official local row. The
// harness also runs applyIMessage as a real manager startup does after attaching extensions, so the providerReader
// bridge (and its Hand-to-Persona state the T16271-7 nodes.call gate reads) exists.
//
// Since T16271-8 lists imessage in modapi.ExtensionModules, the modules switch Off that models a build without the
// compiled-in reader also installs the modules-row hold that dormants the installed package row (the behaviour the
// hand-off tests cover). These node-scope tests exercise the package row itself, so activateIMessageNodeRow releases
// that one test hold, reloads the seeded row and runs the same connector reconcile the startup attach loop runs.
func imessageNodeScopeHub(t *testing.T, official bool) (*Manager, *Machine, func() []browserCallSeen) {
	t.Helper()
	h, _ := imessageMarketHub(t)
	h.SyncModules(moduleswitch.Off(imessagewire.ID))
	m, seen := extensionNodeMachine(t, h, "mac", "darwin", "arm64", false)
	cfg := `{"machines":["mac"]}`
	if official {
		withOfficialIMessage(t, h, cfg)
	} else {
		key := newMarketKey(t)
		useOfficialMarket(t, "github:example/plugins", key.text)
		dir := imessagePackageDir(t, imessageTestVersion)
		placeIMessagePackage(t, h, dir, imessageTestVersion)
		row := officialIMessageRow(imessageTestMarket, false, cfg)
		row.Origin, row.MarketKey = "", "" // a local upload of the same id: never the approved provider
		if err := h.store.(extension.Store).PutExtension(context.Background(), row); err != nil {
			t.Fatal(err)
		}
		restartExtensions(h)
	}
	activateIMessageNodeRow(t, h)
	h.applyIMessage()
	t.Cleanup(func() {
		if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
			h.replaceIMessageProviderLocked(nil)
			h.imessageSettingsMu.unlock()
		}
	})
	return h, m, seen
}

// activateIMessageNodeRow makes the fixture's seeded imessage package row the active registry row after the
// modules-off hold dormant it during the restart reload, and registers its connector through the startup reconcile.
func activateIMessageNodeRow(t *testing.T, h *Manager) {
	t.Helper()
	reg := h.extensions.reg
	reg.HoldModule(imessagewire.ID, false)
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload the imessage node row: %v", err)
	}
	h.extensions.apply(context.Background(), imessageExtensionID)
}

func setBuiltinHandoffs(m *Machine, ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.info.BuiltinHandoffs = ids
}

func permissionDenied(err error) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == extension.CodePermissionDenied
}

// (a) The approved official package starts its node program on a Mac that announces builtin_handoffs ["imessage"].
func TestIMessageProviderStartsApprovedOnHandoffNode(t *testing.T) {
	ctx := context.Background()
	h, m, seen := imessageNodeScopeHub(t, true)
	setBuiltinHandoffs(m, imessagewire.ID)

	if err := h.syncExtensionNodes(ctx, m); err != nil {
		t.Fatal(err)
	}
	var start map[string]any
	for _, c := range seen() {
		if c.Method == "plugin.node.start" && c.Params["id"] == imessagewire.ID {
			start = c.Params
		}
	}
	if start == nil {
		t.Fatalf("the approved package was not started on the hand-off node: %+v", seen())
	}
	if start["command"] != "bin/imessage" {
		t.Fatalf("start command = %v, want bin/imessage: %+v", start["command"], start)
	}
	args, _ := start["args"].([]any)
	if len(args) != 1 || args[0] != "node" {
		t.Fatalf("start args = %v, want [node]", start["args"])
	}
	views := h.extensions.nodes.views(imessagewire.ID)
	if len(views) != 1 || views[0].MachineID != "mac" || views[0].State != "running" {
		t.Fatalf("node views: %+v", views)
	}
}

// (b) A node without builtin_handoffs is older: the package is not started and the row shows the existing outdated
// state with the update-personad text; the built-in reader keeps answering there.
func TestIMessageProviderOldNodeReportsOutdated(t *testing.T) {
	ctx := context.Background()
	h, m, seen := imessageNodeScopeHub(t, true)
	// m.info carries no BuiltinHandoffs, as on a node before the hand-off.
	if err := h.syncExtensionNodes(ctx, m); err != nil {
		t.Fatal(err)
	}
	for _, c := range seen() {
		if c.Method == "plugin.node.start" && c.Params["id"] == imessagewire.ID {
			t.Fatalf("the package was started on a node without builtin_handoffs: %+v", c)
		}
	}
	views := h.extensions.nodes.views(imessagewire.ID)
	if len(views) != 1 || views[0].MachineID != "mac" || views[0].State != extensionNodeOutdated {
		t.Fatalf("node views: %+v", views)
	}
	if want := i18n.T(h.contextLang(ctx), "hub-extension_nodes.node_outdated"); views[0].Error != want {
		t.Fatalf("outdated error = %q, want %q", views[0].Error, want)
	}
}

// (c) A non-official imessage row (a local upload here; another market is the same predicate result) is never
// started even on a hand-off node; the row records the reader_not_official error text.
func TestIMessageProviderNonOfficialReportsReaderNotOfficial(t *testing.T) {
	ctx := context.Background()
	h, m, seen := imessageNodeScopeHub(t, false)
	setBuiltinHandoffs(m, imessagewire.ID)

	if err := h.syncExtensionNodes(ctx, m); err != nil {
		t.Fatal(err)
	}
	for _, c := range seen() {
		if c.Method == "plugin.node.start" && c.Params["id"] == imessagewire.ID {
			t.Fatalf("a non-official package was started: %+v", c)
		}
	}
	views := h.extensions.nodes.views(imessagewire.ID)
	if len(views) != 1 || views[0].MachineID != "mac" || views[0].State != "error" {
		t.Fatalf("node views: %+v", views)
	}
	if want := i18n.T(h.contextLang(ctx), "hub-imessage.reader_not_official"); views[0].Error != want {
		t.Fatalf("reader_not_official error = %q, want %q", views[0].Error, want)
	}
}

// (d) nodes.call for id imessage allows connector.list and the four content reads only with keep=contacts; every
// other method or keep mode is permission_denied. The approved row is required too.
func TestIMessageNodesCallScope(t *testing.T) {
	ctx := context.Background()
	h, m, _ := imessageNodeScopeHub(t, true)
	setBuiltinHandoffs(m, imessagewire.ID)

	call := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": method, "params": params})
		return h.nodesCall(ctx, imessagewire.ID, raw)
	}
	// connector.list is the status read: no keep mode needed.
	if out, err := call(imessagewire.MethodList, map[string]any{}); err != nil {
		t.Fatalf("connector.list allowed: %v", err)
	} else if _, ok := out.(json.RawMessage); !ok {
		t.Fatalf("connector.list output type %T", out)
	}
	// Every content read is allowed with keep=contacts.
	for _, method := range []string{imessagewire.MethodChats, imessagewire.MethodOlder, imessagewire.MethodChanges, imessagewire.MethodSearch} {
		if _, err := call(method, map[string]string{"keep": imessagewire.KeepContacts}); err != nil {
			t.Fatalf("%s with keep=contacts: %v", method, err)
		}
	}
	// Content reads without the contacts keep are refused.
	for _, tc := range []struct {
		method string
		keep   string
	}{
		{imessagewire.MethodChats, ""},
		{imessagewire.MethodChats, imessagewire.KeepAll},
		{imessagewire.MethodOlder, imessagewire.KeepAll},
		{imessagewire.MethodChanges, "contacts-only"},
		{imessagewire.MethodSearch, ""},
	} {
		_, err := call(tc.method, map[string]string{"keep": tc.keep})
		if !permissionDenied(err) {
			t.Fatalf("%s keep=%q: err = %v, want permission_denied", tc.method, tc.keep, err)
		}
	}
	for _, key := range []string{"source", "machine", "id"} {
		if _, err := call(imessagewire.MethodChanges, map[string]string{"keep": imessagewire.KeepContacts, key: "other"}); !permissionDenied(err) {
			t.Errorf("reader supplied %s: %v", key, err)
		}
	}
	if _, err := call("connector.send", map[string]string{"keep": imessagewire.KeepContacts}); !permissionDenied(err) {
		t.Errorf("send: %v", err)
	}
	// An unknown reader method is refused.
	if _, err := call("connector.nope", map[string]any{}); !permissionDenied(err) {
		t.Fatalf("connector.nope: err = %v, want permission_denied", err)
	}
	// The scope error names the contract.
	_, err := call(imessagewire.MethodChats, map[string]string{"keep": imessagewire.KeepAll})
	var re *rpc.Error
	if !errors.As(err, &re) || !strings.Contains(re.Message, "keep contacts") {
		t.Fatalf("scope error message: %v", err)
	}
}

// (d, continued) A non-approved row's nodes.call is refused before the method scope is even considered.
func TestIMessageNodesCallRejectsNonOfficialRow(t *testing.T) {
	ctx := context.Background()
	h, m, _ := imessageNodeScopeHub(t, false)
	setBuiltinHandoffs(m, imessagewire.ID)

	raw, _ := json.Marshal(map[string]any{"machine": "mac", "method": imessagewire.MethodList, "params": map[string]any{}})
	_, err := h.nodesCall(ctx, imessagewire.ID, raw)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied ||
		!strings.Contains(re.Message, "only the official Messages extension") {
		t.Fatalf("non-official nodes.call: %v", err)
	}
}

// (d, regression) An unrelated extension with a node program keeps nodes.call for any method and params: the imessage
// scope gate is keyed on the hand-off id.
func TestIMessageNodeScopeLeavesOtherExtensionsAlone(t *testing.T) {
	ctx := context.Background()
	h, _ := extensionTestHub(t)
	reg := h.extensions.reg
	pv, err := reg.Preview(ctx, "dir:"+helperPackage(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetConfig(ctx, "example-helper", json.RawMessage(`{"computers":["box"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	_, seen := extensionNodeMachine(t, h, "box", "darwin", "arm64", false)

	out, err := h.nodesCall(ctx, "example-helper",
		json.RawMessage(`{"machine":"box","method":"connector.nope","params":{"keep":"all"}}`))
	if err != nil {
		t.Fatalf("an unrelated extension's call was scoped: %v", err)
	}
	if _, ok := out.(json.RawMessage); !ok {
		t.Fatalf("unrelated call output type %T", out)
	}
	var reached bool
	for _, c := range seen() {
		if c.Method == "plugin.node.call" {
			reached = true
		}
	}
	if !reached {
		t.Fatal("the unrelated extension's nodes.call did not reach the fake node")
	}
}

// (e) The approval predicate with an injected market spec: the official current and retired keys and the official
// market's other spec spellings pass; private markets, local uploads, directory origins, remote plugins, the built-in
// and other ids do not.
func TestApprovedIMessageProviderPredicate(t *testing.T) {
	official, retired, private := newMarketKey(t).text, newMarketKey(t).text, newMarketKey(t).text
	was := extension.Official
	extension.Official = extension.OfficialMarket{Spec: "github:example/plugins", SigningKey: official, PreviousSigningKeys: []string{retired}}
	t.Cleanup(func() { extension.Official = was })
	specs := map[string]string{
		"off1": "github:example/plugins",
		"off2": "https://github.com/example/plugins", // the official repository under its HTTPS spelling
		"priv": "github:someone/plugins",
	}
	specOf := func(id string) (string, bool) { s, ok := specs[id]; return s, ok }
	good := extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled,
		Origin: extension.MarketOrigin("off1", imessagewire.ID), MarketKey: official, Enabled: true}
	with := func(edit func(*extension.Record)) extension.Record {
		r := good
		edit(&r)
		return r
	}
	for _, tc := range []struct {
		name string
		rec  extension.Record
		want bool
	}{
		{"official, current key", good, true},
		{"official, retired key", with(func(r *extension.Record) { r.MarketKey = retired }), true},
		{"official market under another spec spelling", with(func(r *extension.Record) {
			r.Origin = extension.MarketOrigin("off2", imessagewire.ID)
		}), true},
		{"private market", with(func(r *extension.Record) {
			r.Origin, r.MarketKey = extension.MarketOrigin("priv", imessagewire.ID), private
		}), false},
		{"local upload", with(func(r *extension.Record) { r.Origin, r.MarketKey = "", "" }), false},
		{"local directory origin", with(func(r *extension.Record) { r.Origin, r.MarketKey = "dir:/tmp/imessage", "" }), false},
		{"remote plugin without a package", with(func(r *extension.Record) { r.Remote = &extension.Remote{} }), false},
		{"built-in row", with(func(r *extension.Record) {
			r.Source, r.Origin, r.MarketKey = extension.SourceBuiltin, "builtin:"+imessagewire.ID, ""
		}), false},
		{"another id from the official market", with(func(r *extension.Record) {
			r.ID, r.Origin = "voice", extension.MarketOrigin("off1", "voice")
		}), false},
		{"origin carrying another id", with(func(r *extension.Record) {
			r.Origin = extension.MarketOrigin("off1", "voice")
		}), false},
		{"official market with a private key", with(func(r *extension.Record) { r.MarketKey = private }), false},
		{"market the manager no longer has", with(func(r *extension.Record) {
			r.Origin = extension.MarketOrigin("gone", imessagewire.ID)
		}), false},
	} {
		if got := approvedIMessageProvider(tc.rec, specOf); got != tc.want {
			t.Errorf("%s: approved = %v, want %v", tc.name, got, tc.want)
		}
	}
}
