package extmgr

// Shared fixture for the official imessage package's manager-side node scope (#16271, slice T16271-4). It mirrors
// the voice / volc hand-off fixtures (voice_handoff_test.go, module_dormant_test.go) and is reused by the later
// imessage manager slices (T16271-5..8): a manifest with the official package's shape (the hub runtime on every
// platform, the darwin-only node reader with the machines field and the files / macOS privacy permission rows, the
// imessage connector contribution and the machines.read hub scope), executable shell programs in a package directory,
// an installed official-market row, and a test hub whose market state answers the official spec.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// imessageTestMarket is the market id the fixture's official row claims; the hub's in-memory market state is seeded
// with it and the test's pinned official spec, so h.marketSpec answers exactly as it does for the real official
// market.
const imessageTestMarket = "imessage-official-test"

// imessageTestVersion is the fixture package version.
const imessageTestVersion = "1.0.0"

// imessageLike is the official imessage package's manifest shape for the node-scope tests: the hub connector program
// has a command for linux and darwin on both architectures; the Mac reader is a darwin-only node program with args
// ["node"], picked through the single-machine machines field; it asks for file access and macOS privacy; the connector
// contributes the same id, capabilities and kinds as the shipped package; and the only configuration property is
// machines.
func imessageLike(version string) *extension.Manifest {
	connector, _ := json.Marshal([]extension.ConnectorItem{{
		ID:           imessagewire.ID,
		Name:         "信息",
		Capabilities: []string{"status", "tools", "events", "inbox", "archive", "machines", "catalog"},
		Kinds:        []string{"dm", "group"},
	}})
	allPlatforms := map[string]string{
		"linux-amd64":  "bin/imessage",
		"linux-arm64":  "bin/imessage",
		"darwin-amd64": "bin/imessage",
		"darwin-arm64": "bin/imessage",
	}
	return &extension.Manifest{
		ManifestVersion: extension.ManifestVersion,
		ID:              imessagewire.ID,
		Name:            "信息",
		Version:         version,
		Engines:         extension.Engines{ExtensionProtocol: extension.Protocol},
		Runtime:         &extension.Runtime{Command: extension.Command{ByPlatform: allPlatforms}},
		Node: &extension.NodeRuntime{
			Command: extension.Command{ByPlatform: map[string]string{
				"darwin-amd64": "bin/imessage",
				"darwin-arm64": "bin/imessage",
			}},
			Args:        []string{"node"},
			Machines:    "machines",
			Permissions: extension.NodePermissions{Files: true, MacOSPrivacy: true},
		},
		Contributes: map[string]json.RawMessage{"connectors": connector},
		Configuration: json.RawMessage(`{"type":"object","properties":{` +
			`"machines":{"type":"array","title":"读哪台 Mac","description":"只读读取一台 Mac 上的「信息」（只能开一台）。",` +
			`"items":{"type":"string","format":"machine","x-os":["darwin"]},"uniqueItems":true,"maxItems":1}}}`),
		Permissions: extension.Permissions{Hub: []string{extwire.ScopeMachinesRead}},
	}
}

// imessagePackageDirWithTriage writes an imessage-id inbox package whose configuration declares the generic
// triage_rules string setting alongside machines. It passes the ordinary triage admission gate (and therefore does
// not consume the official hand-off exemption), so a non-official source over a dormant built-in slot reaches the
// slot identity guard and is refused with ErrIdentity rather than at the triage gate.
func imessagePackageDirWithTriage(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "imessage"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := imessageLike(version)
	var schema map[string]any
	if err := json.Unmarshal(m.Configuration, &schema); err != nil {
		t.Fatal(err)
	}
	props, _ := schema["properties"].(map[string]any)
	props[extension.TriageRulesField] = map[string]any{"type": "string", "title": "Triage rules"}
	configuration, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	m.Configuration = configuration
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// imessagePackageDir writes the imessage package at version: the manifest and one executable shell program at
// bin/imessage, which serves both the hub runtime and the darwin node reader command. The node-scope tests drive the
// manager with a fake node that records plugin.node.* calls and never extracts or executes the package; the hub-side
// runtime is started by the extension manager and stays alive until the test cleanup stops it.
func imessagePackageDir(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec sleep 3600\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "imessage"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(imessageLike(version))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// officialIMessageRow is an installed row of the official imessage package from market mid, signed with the test's
// pinned official key (set with useOfficialMarket before calling). predecessor marks the row as the built-in's
// verified successor (the hand-off shape T16271-8 commits); a fresh official install passes false. The row is
// enabled so node reconciliation considers its program.
func officialIMessageRow(mid string, predecessor bool, config string) extension.Record {
	raw, _ := json.Marshal(imessageLike(imessageTestVersion))
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	r := extension.Record{
		ID:          imessagewire.ID,
		Source:      extension.SourceInstalled,
		Origin:      extension.MarketOrigin(mid, imessagewire.ID),
		MarketKey:   extension.Official.SigningKey,
		Version:     imessageTestVersion,
		Manifest:    raw,
		Config:      json.RawMessage(config),
		Enabled:     true,
		InstalledAt: at,
		UpdatedAt:   at,
	}
	if predecessor {
		r.BuiltinPredecessor, r.PreviousOrigin, r.PreviousVersion = true, "builtin:"+imessagewire.ID, "test"
	}
	return r
}

// imessageMarketHub is a test manager with the in-memory extension/market store and a full-rights device token, as
// voiceMarketHub is for the voice hand-off tests.
func imessageMarketHub(t *testing.T) (h *Manager, phone string) {
	t.Helper()
	h = newTestManager(t)
	h.store = &marketTestStore{extensionStore: newExtensionStore()}
	startTestExtensions(t, h)
	return h, deviceToken("dev_phone", roleFull)
}

func restartWithIMessageMarket(t *testing.T, h *Manager) *extension.Registry {
	t.Helper()
	if err := h.store.PutSetting(t.Context(), officialMarketKey, map[string]string{"spec": extension.Official.Spec}); err != nil {
		t.Fatal(err)
	}
	registry := restartExtensions(h)
	seedIMessageOfficialMarket(h)
	return registry
}

// seedIMessageOfficialMarket puts the fixture's official market spec into h's in-memory market state as already read,
// so h.marketSpec(imessageTestMarket) returns the pinned official spec without a network or a store read.
func seedIMessageOfficialMarket(h *Manager) {
	ms := h.marketsState()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.loaded = true
	if ms.byID == nil {
		ms.byID = map[string]*marketState{}
	}
	ms.byID[imessageTestMarket] = &marketState{rec: extension.MarketRecord{ID: imessageTestMarket, Spec: extension.Official.Spec}}
}

// placeIMessagePackage copies the package directory dir into the registry's installed location for the imessage row
// at version (<extensions root>/installed/imessage/<version>), where fromRow resolves p.Dir and nodePackage tars it.
func placeIMessagePackage(t *testing.T, h *Manager, dir, version string) {
	t.Helper()
	to := filepath.Join(h.cfg.dir, "extensions", "installed", imessagewire.ID, version)
	if err := copyPackageTree(dir, to); err != nil {
		t.Fatal(err)
	}
}

// copyPackageTree copies a package tree, creating destination directories.
func copyPackageTree(from, to string) error {
	return filepath.Walk(from, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if fi.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mode := fi.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		return os.WriteFile(dst, b, mode)
	})
}

// withOfficialIMessage stores the approved official imessage row and its package, rebuilds the extensions as a
// restart does (restartExtensions), and seeds the official market spec the approval predicate reads. It returns the
// rebuilt registry. The node-scope tests switch the built-in iMessage module off on h before calling, so the package
// row owns the imessage id on a build that includes the built-in reader; T16271-8 wires the production hand-off
// allowance and the modapi entry.
func withOfficialIMessage(t *testing.T, h *Manager, config string) *extension.Registry {
	t.Helper()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	dir := imessagePackageDir(t, imessageTestVersion)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	row := officialIMessageRow(imessageTestMarket, false, config)
	if err := h.store.(extension.Store).PutExtension(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	reg := restartExtensions(h)
	seedIMessageOfficialMarket(h)
	return reg
}
