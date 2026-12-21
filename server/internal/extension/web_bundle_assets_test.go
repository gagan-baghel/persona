package extension

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestWebBundleModernBuild(t *testing.T) {
	files := map[string]string{
		"index.html":          `<a href="#chart">Chart</a><link rel="stylesheet" href="./assets/style-42.css"><img src="assets/icon.svg"><script type="module" src="./assets/index-42.js"></script>`,
		"assets/index-42.js":  `import {chart} from "./chart-12.mjs";chart()`,
		"assets/chart-12.mjs": `import data from "./chart.json";export function chart(){return "` + strings.Repeat("abcdefgh", 96<<10) + `"}`,
		"assets/style-42.css": `@import "./fonts.css";main{background:url(icon.webp);filter:url(#shadow)}`,
		"assets/fonts.css":    `@font-face{font-family:Local;src:url(./ui.woff2)}`,
	}
	media := map[string]struct{ kind, body string }{
		"icon.svg":   {"image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><path id="shape" fill="url(#sky)" d="M0 0"/><use href="#shape"/></svg>`},
		"icon.png":   {"image/png", "\x89PNG\r\n\x1a\n"},
		"icon.jpg":   {"image/jpeg", "\xff\xd8\xff\xe0"},
		"icon.jpeg":  {"image/jpeg", "\xff\xd8\xff\xe1"},
		"icon.webp":  {"image/webp", "RIFF\x06\x00\x00\x00WEBPVP8L"},
		"icon.gif":   {"image/gif", "GIF89a"},
		"icon.avif":  {"image/avif", "\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00mif1avif"},
		"ui.woff2":   {"font/woff2", "wOF2\x00\x01\x00\x00"},
		"ui.woff":    {"font/woff", "wOFF\x00\x01\x00\x00"},
		"chart.json": {"application/json", `{"series":[4,8,15]}`},
	}
	for name, resource := range media {
		files["assets/"+name] = resource.body
	}
	registry, _, _ := newTestRegistry(t)
	installed, preview := installWebFixture(t, registry, webPackageFixture(t, "1.0.0", "static", files))
	snapshot := installed.WebBundleSnapshot("page")
	writeWebTestFile(t, installed.Dir, "web/static/page/assets/ui.woff2", "changed after sealing")
	intent := extwire.WebBundleIntent{Digest: extwire.PageDigest(preview.WebBundleSnapshot("page").Digest()), PageRevision: "revision"}
	payload := snapshot.Payload(extwire.WebBundleInstance{WebBundleIntent: intent})
	if len(snapshot.Files()) != len(files) || string(payload.Digest) != snapshot.Digest() || payload.Revision != intent.PageRevision || payload.HTML != files["index.html"] {
		t.Fatal("installed payload lost sealed contents or identity")
	}
	for _, file := range snapshot.Files() {
		if file.Sha256 != fmt.Sprintf("%x", sha256.Sum256([]byte(files[file.Path]))) {
			t.Fatalf("digest changed for %s", file.Path)
		}
	}
	if payload.Resources.Scripts["assets/index-42.js"] != files["assets/index-42.js"] || payload.Resources.Scripts["assets/chart-12.mjs"] != files["assets/chart-12.mjs"] ||
		payload.Resources.Styles["assets/style-42.css"] != files["assets/style-42.css"] || payload.Resources.Styles["assets/fonts.css"] != files["assets/fonts.css"] {
		t.Fatal("lost a script or stylesheet chunk")
	}
	for name, resource := range media {
		if payload.Assets["assets/"+name] != "data:"+resource.kind+";base64,"+base64.StdEncoding.EncodeToString([]byte(resource.body)) {
			t.Errorf("missing or mistyped resource %s", name)
		}
	}
}

func TestWebBundleListedReferences(t *testing.T) {
	raw, err := os.ReadFile("../../../spec/fixtures/web-bundle-references.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Ref, Path string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	listed := map[string]int{"escape.js": 0, "chunks/app.js": 1, "chunks/style.css": 2, "chunks/assets/icon.svg": 3}
	for _, test := range cases {
		scan := webFileScan{dir: "web/static/page", name: "chunks/index.js", listed: listed, found: map[string]bool{}}
		scan.reference(test.Ref)
		if rejected := scan.found[StaticCrossBundle] || scan.found[StaticExternalURL]; rejected != (test.Path == "") {
			t.Errorf("reference %q: findings %v, want relative path %q", test.Ref, scan.found, test.Path)
		}
	}
}

func TestWebBundleRejectsUnsafeResources(t *testing.T) {
	for _, test := range []struct{ name, body string }{
		{"bad.woff2", "\x7fELF\x02\x01"}, {"bad.png", "alert(1)"}, {"bad.jpg", "GIF89a"},
		{"bad.avif", "\x00\x00\x00\x10ftypmp42\x00\x00\x00\x00"}, {"bad.json", `console.log(1)`},
		{"bad.js", "\x00asm\x01\x00\x00\x00"}, {"bad.wasm", "\x00asm"}, {"bad.bin", "\x7fELF"},
		{"bad.js", "\x7fELF"}, {"bad.css", "\x00asm"}, {"bad.png", "\x00asm"}, {"bad.woff", "wOF2"},
		{"bad.svg", `<svg><script>alert(1)</script></svg>`}, {"bad.svg", `<svg onload="alert(1)"/>`},
		{"bad.svg", `<svg><use href="&#x68;ttps://example.com/i.svg#icon"/></svg>`},
		{"bad.svg", `<svg><foreignObject><div/></foreignObject></svg>`}, {"bad.svg", `<html/>`},
		{"bad.svg", `<svg><style>@import 'remote.css';</style></svg>`},
		{"bad.svg", `<svg><path fill="url(//example.com/ink)"/></svg>`},
		{"bad.css", `@import "https://example.com/theme.css";`}, {"bad.js", `fetch("https://example.com/data")`},
		{"index.html", `<img src="//example.com/icon.png">`}, {"index.html", `<script src="/absolute.js"></script>`},
		{"index.html", `<script src="missing.js"></script>`}, {"assets/app.js", `import "../main.js"`},
		{"index.html", `<script src="app.js?v=1"></script>`}, {"index.html", `<link rel="stylesheet" href="style.css#frag">`},
		{"main.js", `import "./app.js?v=1"`}, {"main.css", `@import "style.css#frag";`},
		{"main.css", `main{background:url(icon.svg#icon)}`},
		{"main.css", `@import url(#frag);`}, {"index.html", `<script src="#frag"></script>`},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{"index.html": "<main>Example</main>", "main.js": "", "app.js": "", "style.css": "", "icon.svg": "<svg/>"}
			files[test.name] = test.body
			registry, _, _ := newTestRegistry(t)
			if _, err := registry.Preview(t.Context(), webPackageFixture(t, "1.0.0", "static", files), ""); err == nil {
				t.Fatalf("accepted unsafe %s", test.name)
			}
		})
	}
}

func TestWebBundlePageBudget(t *testing.T) {
	files := []wire.WebBundleFile{{Path: "app.js", Bytes: wire.WebBundlePageBytesMost - 1}, {Path: "index.html", Bytes: 1}}
	for index := range files {
		files[index].Sha256 = strings.Repeat("a", 64)
	}
	for _, valid := range []bool{true, false} {
		raw, err := json.Marshal(wire.WebBundle{Tier: wire.WebBundleTierStatic, Entry: "index.html", Files: files})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse([]byte(webTestManifest("1.0.0", webUIItem("nav_page", string(raw)), false))); (err == nil) != valid {
			t.Fatalf("combined page budget: %v, want valid=%t", err, valid)
		}
		files[1].Bytes++
	}
}

func TestInstalledWebBundleLimits(t *testing.T) {
	for _, test := range []struct {
		name       string
		entryBytes int
		scripts    int
	}{
		{"large file", wire.WebBundleFileBytesMost + 1, 0},
		{"many files", 1, wire.WebBundleFilesMost},
		{"combined size", wire.WebBundlePageBytesMost, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry, store, _ := newTestRegistry(t)
			row := Record{ID: "example-web", Version: "1.0.0", Source: SourceInstalled, Enabled: true}
			root := registry.installedDir(row.ID, row.Version)
			var files []string
			add := func(name, body string) {
				writeWebTestFile(t, root, "web/static/page/"+name, body)
				files = append(files, webFileDeclaration(name, body))
			}
			add("index.html", strings.Repeat("a", test.entryBytes))
			for index := range test.scripts {
				add(fmt.Sprintf("scripts/%03d.js", index), "0")
			}
			writeWebTestFile(t, root, "web/static/other/index.html", "ok")
			items := fmt.Sprintf(`{"id":"page","placement":"nav_page","title":"Page","fallback_ui":"details","web_bundle":%s},
				{"id":"details","placement":"extension_page","title":"Details"},
				{"id":"other","placement":"nav_page","title":"Other","web_bundle":%s}`,
				webBundleDeclaration("static", "index.html", strings.Join(files, ",")),
				webBundleDeclaration("static", "index.html", webFileDeclaration("index.html", "ok")))
			row.Manifest = []byte(webTestManifest(row.Version, items, true))
			writeWebTestFile(t, root, ManifestFile, string(row.Manifest))
			if err := os.Chmod(writeWebTestFile(t, root, "example", "#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			store.rows[row.ID] = row
			if err := registry.Load(t.Context()); err != nil {
				t.Fatal(err)
			}
			loaded := registry.Snapshot(row.ID)
			if loaded == nil {
				t.Fatal("registry dropped the installed extension")
			}
			if loaded.Problem != "" || !slices.Equal(loaded.Manifest.Items("ui"), []string{"page", "details", "other"}) {
				t.Fatalf("legacy page broke unrelated contributions: %s", loaded.Problem)
			}
			if loaded.ActiveWebBundle("page") != nil || loaded.ActiveWebBundle("other") == nil || len(loaded.Warnings) == 0 {
				t.Fatalf("expected only the over-budget page to be unavailable: %v", loaded.Warnings)
			}
			pages := loaded.Manifest.UIs()
			if fallback, ok := loaded.Manifest.DeclarativeUIFor(pages, pages[0], "web"); !ok || fallback.ID != "details" {
				t.Fatal("lost the declared fallback page")
			}
			_, err := sealWebBundle(t.Context(), root, pages[0])
			requireWebError(t, err, "page_limit", "web/static/page")
			if _, err := verifyWebPackage(t.Context(), loaded.Full, root, registry.platform); err == nil {
				t.Fatal("package verification accepted an over-budget page")
			}
			if _, err := Parse(row.Manifest); err == nil {
				t.Fatal("admitted legacy manifest as a new package")
			}
			if _, err := registry.Preview(t.Context(), root, row.ID); err == nil || !strings.Contains(err.Error(), "web/static/page") {
				t.Fatalf("expected a page limit failure at preview, got %v", err)
			}
			for _, enabled := range []bool{false, true} {
				if err := registry.SetEnabled(t.Context(), row.ID, enabled, "test"); err != nil {
					t.Fatal(err)
				}
			}
			reenabled := registry.Snapshot(row.ID)
			if reenabled.ActiveWebBundle("page") != nil || reenabled.ActiveWebBundle("other") == nil {
				t.Fatal("re-enabling changed the set of eligible pages")
			}
		})
	}
}
