package extmgr

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
)

func installLocalArchive(t *testing.T, reg *extension.Registry, dir string) *extension.Extension {
	t.Helper()
	ctx := context.Background()
	archive := filepath.Join(t.TempDir(), "pkg.tar.gz")
	if err := os.WriteFile(archive, tarDir(t, dir), 0o600); err != nil {
		t.Fatal(err)
	}
	pv, err := reg.Preview(ctx, "file:"+archive, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Install(ctx, pv.ID, pv.Digest, "cli")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func parsedMarketState(t *testing.T, id, spec, name, dir string, addedAt time.Time, keys []string, signPriv ed25519.PrivateKey) *marketState {
	t.Helper()
	pkg := tarDir(t, dir)
	payload := marketIndex(t, name, marketEntry(t, dir, "pkg/ext.tar.gz", pkg))
	raw := payload
	if signPriv != nil {
		var err error
		raw, err = extension.SignCatalog(payload, signPriv)
		if err != nil {
			t.Fatal(err)
		}
	}
	now := addedAt
	rec := extension.MarketRecord{
		ID:          id,
		Spec:        spec,
		Name:        name,
		AddedAt:     addedAt,
		FetchedAt:   &now,
		TrustedKeys: keys,
		Index:       raw,
	}
	rec, ix, err := signedIndex(rec, &extension.Fetched{Raw: raw}, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	return &marketState{rec: rec, index: ix}
}

func TestExtensionViewShadowedMarket(t *testing.T) {
	ctx := context.Background()
	h, _, _ := marketDevices(t)
	reg := h.extensions.reg
	dir100 := uiPackage(t)
	installed := installLocalArchive(t, reg, dir100)

	ms := h.marketsState()
	ms.mu.Lock()
	ms.loaded = true
	baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ms.byID = map[string]*marketState{
		"market-b": parsedMarketState(t, "market-b", "https://b.example.invalid/index.json", "Market B", dir100, baseTime, nil, nil),
		"market-a": parsedMarketState(t, "market-a", "https://a.example.invalid/index.json", "Market A", dir100, baseTime.Add(time.Hour), nil, nil),
	}
	ms.mu.Unlock()

	// Equal version picks deterministic ID market-a over earlier-added market-b without altering Market or AutoUpgradePaused.
	v := h.extensions.view(ctx, installed)
	if v.ShadowedMarket == nil {
		t.Fatal("expected shadowed_market for file:-installed extension present in registered market")
	}
	if *v.ShadowedMarket != (ExtensionShadowedMarket{Market: "market-a", MarketName: "Market A", Version: "1.0.0", Newer: false}) {
		t.Fatalf("unexpected shadowed_market: %+v", *v.ShadowedMarket)
	}
	if v.Market != "" || v.AutoUpgrade != nil || v.AutoUpgradePaused != "" {
		t.Fatalf("shadowed hint mutated market upgrade fields: market=%q auto=%v paused=%q", v.Market, v.AutoUpgrade, v.AutoUpgradePaused)
	}

	// Higher version sets newer=true.
	dir110 := uiPackage(t)
	editManifest(t, dir110, func(m map[string]any) { m["version"] = "1.1.0" })
	ms.mu.Lock()
	ms.byID["market-a"] = parsedMarketState(t, "market-a", "https://a.example.invalid/index.json", "Market A", dir110, baseTime, nil, nil)
	ms.mu.Unlock()
	v = h.extensions.view(ctx, installed)
	if v.ShadowedMarket == nil || v.ShadowedMarket.Version != "1.1.0" || !v.ShadowedMarket.Newer {
		t.Fatalf("expected newer=true at 1.1.0, got %+v", v.ShadowedMarket)
	}

	// Signed private market beats unsigned market even when its ID sorts later.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubStr := "ed25519:" + base64.StdEncoding.EncodeToString(pub)
	ms.mu.Lock()
	ms.byID["market-z"] = parsedMarketState(t, "market-z", "https://z.example.invalid/index.json", "Market Z", dir100, baseTime.Add(2*time.Hour), []string{pubStr}, priv)
	ms.mu.Unlock()
	v = h.extensions.view(ctx, installed)
	if v.ShadowedMarket == nil || v.ShadowedMarket.Market != "market-z" {
		t.Fatalf("expected signed market-z to outrank unsigned market-a, got %+v", v.ShadowedMarket)
	}

	// Invalid signature market is ignored.
	ms.mu.Lock()
	bad := *ms.byID["market-z"]
	bad.rec.Signature.State = extension.SigInvalid
	ms.byID["market-z"] = &bad
	ms.mu.Unlock()
	v = h.extensions.view(ctx, installed)
	if v.ShadowedMarket == nil || v.ShadowedMarket.Market != "market-a" {
		t.Fatalf("expected invalid-signature market-z to be skipped, got %+v", v.ShadowedMarket)
	}

	// Official signed market beats signed private market.
	offPub, offPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	prevOfficial := extension.Official
	extension.Official = extension.OfficialMarket{Spec: "github:example-org/example-market", SigningKey: "ed25519:" + base64.StdEncoding.EncodeToString(offPub)}
	t.Cleanup(func() { extension.Official = prevOfficial })
	ms.mu.Lock()
	ms.byID["market-z"] = parsedMarketState(t, "market-z", "https://z.example.invalid/index.json", "Market Z", dir100, baseTime, []string{pubStr}, priv)
	ms.byID["zz-official"] = parsedMarketState(t, "zz-official", extension.Official.Spec, "Official", dir100, baseTime.Add(3*time.Hour), nil, offPriv)
	ms.mu.Unlock()
	v = h.extensions.view(ctx, installed)
	if v.ShadowedMarket == nil || v.ShadowedMarket.Market != "zz-official" {
		t.Fatalf("expected official market to outrank private signed market, got %+v", v.ShadowedMarket)
	}

	// Private extension absent from all markets gets nil.
	privDir := uiPackage(t)
	editManifest(t, privDir, func(m map[string]any) {
		m["id"] = "example-private"
		delete(m["contributes"].(map[string]any), "events")
	})
	privExt := installLocalArchive(t, reg, privDir)
	if got := h.extensions.view(ctx, privExt).ShadowedMarket; got != nil {
		t.Fatalf("expected nil shadowed_market for extension absent from markets, got %+v", got)
	}

	// Market-installed extension gets nil.
	marketCopy := *installed
	marketCopy.Record.Origin = "market:market-a/example-ui"
	if got := h.extensions.view(ctx, &marketCopy).ShadowedMarket; got != nil {
		t.Fatalf("expected nil shadowed_market for market-installed extension, got %+v", got)
	}

	// Attached remote extension gets nil.
	remoteCopy := *installed
	remoteCopy.Record.Remote = &extension.Remote{RPCSocket: "/tmp/example.sock"}
	if got := h.extensions.view(ctx, &remoteCopy).ShadowedMarket; got != nil {
		t.Fatalf("expected nil shadowed_market for attached remote extension, got %+v", got)
	}
}

func TestExtensionCommandUpgradeMarketSameVersionRebind(t *testing.T) {
	ctx := context.Background()
	h, phone, _ := marketDevices(t)
	mux := h.routes()
	mk := newUpgradeMarket(t)
	h.extensions.markets.client = mk.srv.Client()
	dir := uiPackage(t)
	mk.publish(dir)

	code, out := call(t, mux, "POST", "/api/v1/extensions/-/markets", phone, fmt.Sprintf(`{"spec": %q}`, mk.srv.URL+"/plugins/"))
	if code != 200 {
		t.Fatalf("add market failed: %d %v", code, out)
	}
	mid := out["id"].(string)
	installLocalArchive(t, h.extensions.reg, dir)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_LISTEN", "")
	cfgBytes, _ := json.Marshal(map[string]any{"listen": ln.Addr().String(), "token": h.cfg.Token})
	if err := os.WriteFile(filepath.Join(home, "hub.json"), cfgBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := ExtensionCommand(ctx, []string{"upgrade", "other-ext", "market:" + mid + "/example-ui", "--yes"}, strings.NewReader(""), &stdout, &stderr); err == nil {
		t.Fatal("expected CLI upgrade with mismatched extension ID to fail")
	}
	if got := h.extensions.reg.Get("example-ui").Record.Origin; extension.FromMarket(got) != "" {
		t.Fatalf("mismatched CLI upgrade mutated origin to %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	if err := ExtensionCommand(ctx, []string{"upgrade", "example-ui", "market:" + mid + "/example-ui", "--yes"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("CLI same-version market upgrade failed: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	p := h.extensions.reg.Get("example-ui")
	if p.Record.Origin != "market:"+mid+"/example-ui" || p.Record.Version != "1.0.0" {
		t.Fatalf("unexpected record after CLI rebind: origin=%q version=%q", p.Record.Origin, p.Record.Version)
	}
	if got := h.extensions.view(ctx, p).ShadowedMarket; got != nil {
		t.Fatalf("expected shadowed_market cleared after rebind, got %+v", got)
	}
}
