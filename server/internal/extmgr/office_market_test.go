package extmgr

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

// Use the shipping manifest and skill. Distinct stand-ins for the builds make a stale or cross-platform
// delivery visible. The node's CLI tests build and execute the actual program offline.
func TestOfficeMarketDelivery(t *testing.T) {
	h, phone, _ := marketHub(t)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../extensions/office")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "manifest.json"), filepath.Join(dir, extension.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	platforms := []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"}
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	gh := &fakeGitHub{}
	srv := httptest.NewTLSServer(gh)
	t.Cleanup(srv.Close)
	gh.storage = srv.URL
	h.extensions.markets.client, h.extensions.markets.githubAPI = srv.Client(), srv.URL
	publish := func(version string) {
		t.Helper()
		for _, platform := range platforms {
			path := "assets/office-" + platform
			if strings.HasPrefix(platform, "windows-") {
				path += ".exe"
			}
			writePackageFile(t, dir, path, version+" "+platform)
		}
		pkg := tarDir(t, dir)
		index := key.sign(marketIndex(t, "Official", marketEntry(t, dir, "release:v"+version+"/office.tar.gz", pkg)))
		gh.mu.Lock()
		defer gh.mu.Unlock()
		gh.release = "v" + version
		gh.files = map[string][]byte{extension.IndexFile: index}
		gh.assets = map[string][]byte{"office.tar.gz": pkg}
	}
	request := func(method, path, body string) map[string]any {
		t.Helper()
		code, out := call(t, h.routes(), method, "/api/v1/extensions/"+path, phone, body)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}
	check := func(step, version string, enabled bool) {
		t.Helper()
		var want []extwire.ModuleProvider
		if version != "" {
			want = []extwire.ModuleProvider{{ID: "office", On: enabled}}
			if p := h.extensions.reg.SnapshotExact("office"); p == nil || p.Record.Version != version {
				t.Fatalf("%s: expected Office %s, got %v", step, version, p)
			}
		}
		if got := h.reportModules(); !slices.Equal(got, want) {
			t.Fatalf("%s: providers %v, want %v", step, got, want)
		}
		for _, platform := range platforms {
			assistant := h.extensions.extensionSkills(platform)
			agents := h.extensions.agentSkills(platform, h.marketSpec)
			if !enabled {
				if len(assistant) != 0 || len(agents) != 0 {
					t.Fatalf("%s: Office still offered to %s", step, platform)
				}
				continue
			}
			if len(assistant) != 1 || len(agents) != 1 {
				t.Fatalf("%s: got %d Assistant and %d Agent skills for %s", step, len(assistant), len(agents), platform)
			}
			a, b := assistant[0], agents[0].wire
			if !a.Granted || !b.Granted || a.Name != "persona-office" || b.Name != a.Name || a.Extension != "office" || b.Extension != a.Extension ||
				!slices.Equal(a.Programs, []string{"office"}) || !slices.Equal(a.Programs, b.Programs) || a.Digest != b.Digest {
				t.Fatalf("%s: inconsistent Office skills for %s: %+v %+v", step, platform, a, b)
			}
			for _, files := range []map[string][]byte{a.programFiles(), agents[0].files()} {
				if len(files) != 2 || len(files["SKILL.md"]) == 0 || string(files[extension.SkillProgramFile("office", platform)]) != version+" "+platform {
					t.Fatalf("%s: wrong build for %s: %v", step, platform, keys(files))
				}
			}
		}
	}
	publish("1.0.0")
	markets := marketList(t, h, phone)
	if len(markets) != 1 || markets[0]["official"] != true {
		t.Fatalf("expected the official market, got %v", markets)
	}
	mid := markets[0]["id"].(string)
	waitMarketsRead(t, h)
	check("offered", "", false)
	install := func(path string) {
		t.Helper()
		pv := request("POST", "-/catalog/preview", fmt.Sprintf(`{"market":%q,"extension":"office"}`, mid))
		request("POST", path, fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"]))
	}
	install("-/install")
	check("installed", "1.0.0", true)
	before := h.extensions.reg.SnapshotExact("office").Record
	request("PUT", "office/-/contributions/skills/persona-office", `{"enabled":false}`)
	check("skill off", "1.0.0", false)
	request("PUT", "office/-/contributions/skills/persona-office", `{"enabled":true}`)
	check("skill on", "1.0.0", true)
	setVersion(t, dir, "1.1.0")
	publish("1.1.0")
	request("POST", "-/markets/"+mid+"/refresh", "")
	install("office/-/upgrade")
	check("upgraded", "1.1.0", true)
	request("POST", "office/-/rollback", "{}")
	check("rolled back", "1.0.0", true)
	after := h.extensions.reg.SnapshotExact("office").Record
	if before.StorageKey() != after.StorageKey() || !before.InstalledAt.Equal(after.InstalledAt) || before.MarketKey != after.MarketKey {
		t.Fatal("rollback changed the installation identity or signer")
	}
	request("PUT", "office/-/enabled", `{"enabled":false}`)
	restartExtensions(h)
	check("disabled after restart", "1.0.0", false)
	request("PUT", "office/-/enabled", `{"enabled":true}`)
	check("enabled", "1.0.0", true)
	request("DELETE", "office/-/", "")
	check("uninstalled", "", false)
	if _, err := h.extensions.reg.AddDev(dir, nil, nil); err != nil {
		t.Fatal(err)
	}
	check("same package in development mode", "", false)
}

// A signed package can predate the Office program. Its ID alone cannot make a bare build advertise it.
func TestOfficeMarketNeedsGrantableSkill(t *testing.T) {
	h, phone, _ := marketHub(t)
	dir := declarativePackage(t, `{"manifest_version":1,"id":"office","name":"Office","version":"1.0.0",
		"contributes":{"skills":[{"id":"persona-office","dir":"skills/persona-office","agents":true}]}}`)
	writePackageFile(t, dir, "skills/persona-office/SKILL.md", "# Office")
	installOfficial(t, h, phone, dir, "office")
	if got := h.reportModules(); slices.Contains(got, extwire.ModuleProvider{ID: "office", On: true}) {
		t.Fatalf("announced Office without a grantable program: %v", got)
	}
}
