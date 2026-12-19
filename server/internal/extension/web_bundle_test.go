package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestWebBundleManifestContract(t *testing.T) {
	file := webFileDeclaration("index.html", "<main>Example</main>")
	queries := func(tier, names string) string {
		return strings.TrimSuffix(webBundleDeclaration(tier, "index.html", file), "}") + `,"allowed_queries":` + names + `}`
	}
	for _, tc := range []struct {
		name, placement, bundle string
		rpc, badSchema, badGo   bool
	}{
		{name: "static without RPC", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", file)},
		{name: "read only", placement: "nav_page", bundle: queries("privileged", `["items.list"]`), rpc: true},
		{name: "static queries", placement: "nav_page", bundle: queries("static", `[]`), badSchema: true, badGo: true},
		{name: "query wildcard", placement: "nav_page", bundle: queries("privileged", `["items.*"]`), rpc: true, badSchema: true, badGo: true},
		{name: "duplicate queries", placement: "nav_page", bundle: queries("privileged", `["items","items"]`), rpc: true, badSchema: true, badGo: true},
		{name: "legacy full page placement", placement: "plugin_page", bundle: webBundleDeclaration("static", "index.html", file)},
		{name: "privileged with RPC", placement: "extension_page", bundle: webBundleDeclaration("privileged", "index.html", file, "open", "save"), rpc: true},
		{name: "privileged without RPC", placement: "extension_page", bundle: webBundleDeclaration("privileged", "index.html", file), badGo: true},
		{name: "declarative without RPC", placement: "nav_page", badGo: true},
		{name: "compact placement", placement: "overview_card", bundle: webBundleDeclaration("static", "index.html", file), badSchema: true, badGo: true},
		{name: "null bundle", placement: "nav_page", bundle: "null", badSchema: true, badGo: true},
		{name: "empty files", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", ""), badSchema: true, badGo: true},
		{name: "static with empty actions", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", file, []string{}...), badSchema: true, badGo: true},
		{name: "static with actions", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", file, "save"), badSchema: true, badGo: true},
		{name: "duplicate actions", placement: "nav_page", bundle: webBundleDeclaration("privileged", "index.html", file, "open", "open"), rpc: true, badSchema: true, badGo: true},
		{name: "entry traversal", placement: "nav_page", bundle: webBundleDeclaration("static", "../index.html", file), badSchema: true, badGo: true},
		{name: "entry unlisted", placement: "nav_page", bundle: webBundleDeclaration("static", "other.html", file), badGo: true},
		{name: "entry must be HTML", placement: "nav_page", bundle: webBundleDeclaration("static", "app.js", webFileDeclaration("app.js", "")), badSchema: true, badGo: true},
		{name: "missing bytes", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", fmt.Sprintf(`{"path":"index.html","sha256":"%x"}`, sha256.Sum256(nil))), badSchema: true, badGo: true},
		{name: "duplicate path", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", file+","+webFileDeclaration("index.html", "")), badGo: true},
		{name: "unsorted", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", file+","+webFileDeclaration("app.js", "")), badGo: true},
		{name: "aliases by case", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", webFileDeclaration("Assets/a.js", "")+","+webFileDeclaration("assets/b.js", "")+","+file), badGo: true},
		{name: "aliases by URL escape", placement: "nav_page", bundle: webBundleDeclaration("static", "index.html", webFileDeclaration("%69ndex.html", "")+","+file), badSchema: true, badGo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := webUIItem(tc.placement, tc.bundle)
			if err := wire.ValidateJSON("UIItem", []byte(item)); (err != nil) != tc.badSchema {
				t.Errorf("schema error = %v, want error %t", err, tc.badSchema)
			}
			if _, err := Parse([]byte(webTestManifest("1.0.0", item, tc.rpc))); (err != nil) != tc.badGo {
				t.Errorf("manifest error = %v, want error %t", err, tc.badGo)
			}
		})
	}
}

func webFileDeclaration(path, content string) string {
	return fmt.Sprintf(`{"path":%q,"sha256":"%x","bytes":%d}`, path, sha256.Sum256([]byte(content)), len(content))
}

func webBundleDeclaration(tier, entry, files string, actions ...string) string {
	actionField := ""
	if actions != nil {
		encoded, _ := json.Marshal(actions)
		actionField = `,"allowed_actions":` + string(encoded)
	}
	return fmt.Sprintf(`{"tier":%q,"entry":%q,"files":[%s]%s}`, tier, entry, files, actionField)
}

func webUIItem(placement, bundle string) string {
	field := ""
	if bundle != "" {
		field = `,"web_bundle":` + bundle
	}
	return fmt.Sprintf(`{"id":"page","title":"Example","placement":%q%s}`, placement, field)
}

func webTestManifest(version, item string, rpc bool) string {
	runtime := ""
	if rpc {
		runtime = fmt.Sprintf(`,"engines":{"extension_protocol":%d},"runtime":{"command":"example"}`, Protocol)
	}
	return fmt.Sprintf(`{"id":"example-web","name":"Example Web","manifest_version":1,"version":%q,"contributes":{"ui":[%s]}%s}`, version, item, runtime)
}

func writeWebTestFile(t *testing.T, root, name, body string) string {
	t.Helper()
	dst := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

func webPackageFixture(t *testing.T, version, tier string, files map[string]string, actions ...string) string {
	t.Helper()
	root := t.TempDir()
	var entries []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		body := files[name]
		entries = append(entries, webFileDeclaration(name, body))
		writeWebTestFile(t, root, "web/"+tier+"/page/"+name, body)
	}
	rpc := tier == "privileged"
	if rpc {
		file := writeWebTestFile(t, root, "example", "#!/bin/sh\n")
		if err := os.Chmod(file, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	item := webUIItem("nav_page", webBundleDeclaration(tier, "index.html", strings.Join(entries, ","), actions...))
	writeWebTestFile(t, root, ManifestFile, webTestManifest(version, item, rpc))
	return root
}

func requireWebError(t *testing.T, err error, key, path string) {
	t.Helper()
	var msg *i18n.Message
	if !errors.As(err, &msg) || msg.Key != "extension-web."+key || !strings.Contains(err.Error(), path) {
		t.Fatalf("error = %v, want %s for %s", err, key, path)
	}
}

func installWebFixture(t *testing.T, r *Registry, dir string) (*Extension, *Preview) {
	t.Helper()
	pv, err := r.Preview(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	ext, err := r.Install(t.Context(), pv.ID, pv.Digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	return ext, pv
}

func TestWebBundleSnapshotInstallEnableAndReload(t *testing.T) {
	reg, store, _ := newTestRegistry(t)
	const original = "<main>One</main>"
	root := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": original})
	ext, pv := installWebFixture(t, reg, root)
	snapshot := ext.WebBundleSnapshot("page")
	if snapshot == nil || snapshot != pv.WebBundleSnapshot("page") || snapshot.Entry() != "index.html" || !ValidSHA256(snapshot.Digest()) {
		t.Fatalf("install lost the verified preview snapshot: %+v", snapshot)
	}
	if _, err := snapshot.WithBackendArtifactDigest(strings.Repeat("a", 64)); err == nil {
		t.Fatal("static page accepted a backend artifact binding")
	}
	if len(ext.Manifest.UIs()) != 1 || len(ext.Full.UIs()) != 1 || ext.Manifest.Runtime != nil || !ext.Record.Enabled {
		t.Fatal("static pages should remain discoverable without an RPC runtime")
	}
	for _, miss := range []string{"", ".", "index.htm", "INDEX.HTML", "missing/path", "./index.html", "a/../index.html", "%69ndex.html"} {
		if _, ok := snapshot.Open(miss); ok {
			t.Fatalf("resolved path alias or fallback %q", miss)
		}
	}
	snapshot.Files()[0].Path = "mutated"
	writeWebTestFile(t, ext.Dir, "web/static/page/index.html", "<main>Two</main>")
	reader, ok := snapshot.Open("index.html")
	if !ok {
		t.Fatal("sealed path went missing")
	}
	if body, err := io.ReadAll(reader); err != nil || string(body) != original {
		t.Fatalf("sealed bytes changed: %q, %v", body, err)
	}
	if err := reg.SetEnabled(t.Context(), ext.Record.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	requireWebError(t, reg.CheckEnable(t.Context(), ext.Record.ID, true), "file_integrity", "index.html")
	requireWebError(t, reg.SetEnabled(t.Context(), ext.Record.ID, true, "test"), "file_integrity", "index.html")
	if reg.Snapshot(ext.Record.ID).Record.Enabled {
		t.Fatal("tampered extension was enabled")
	}
	writeWebTestFile(t, ext.Dir, "web/static/page/index.html", original)
	if err := reg.SetEnabled(t.Context(), ext.Record.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	restarted := NewRegistry(reg.dir, store, rot13{}, reg.build)
	if err := restarted.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	loaded := restarted.Snapshot(ext.Record.ID)
	if loaded == nil || loaded.WebBundleSnapshot("page") == nil || loaded.WebBundleSnapshot("page").Digest() != snapshot.Digest() || len(loaded.Manifest.UIs()) != 1 {
		t.Fatal("reload lost snapshot identity or the custom page declaration")
	}
}

func TestWebBundleIsolation(t *testing.T) {
	const entry = "<main>Example</main>"
	for _, tc := range []struct {
		name, key string
		change    func(*testing.T, string, string)
	}{
		{"single-byte edit", "file_integrity", func(t *testing.T, root, _ string) {
			writeWebTestFile(t, root, "web/static/page/index.html", "<main>example</main>")
		}},
		{"unlisted file", "unlisted_file", func(t *testing.T, root, _ string) {
			writeWebTestFile(t, root, "web/static/page/extra.css", "")
		}},
		{"undeclared other tier", "unlisted_file", func(t *testing.T, root, _ string) {
			writeWebTestFile(t, root, "web/privileged/page/extra.css", "")
		}},
		{"wrong tier placement", "missing_file", func(t *testing.T, root, _ string) {
			if err := os.Rename(filepath.Join(root, "web", "static"), filepath.Join(root, "web", "privileged")); err != nil {
				t.Fatal(err)
			}
		}},
		{"case alias", "unlisted_file", func(t *testing.T, _, file string) {
			if err := os.Rename(file, filepath.Join(filepath.Dir(file), "INDEX.HTML")); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink file", "invalid_path", func(t *testing.T, root, file string) {
			writeWebTestFile(t, root, "assets/copy.txt", entry)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../../assets/copy.txt", file); err != nil {
				t.Skipf("symbolic links unavailable: %v", err)
			}
		}},
		{"symlink tier", "invalid_path", func(t *testing.T, root, _ string) {
			tier := filepath.Join(root, "web", "static")
			if err := os.Rename(tier, filepath.Join(root, "web", "alternate")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("alternate", tier); err != nil {
				t.Skipf("symbolic links unavailable: %v", err)
			}
		}},
		{"hardlink from a directory install", "invalid_path", func(t *testing.T, root, file string) {
			other := writeWebTestFile(t, root, "assets/copy.txt", entry)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(other, file); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, _, _ := newTestRegistry(t)
			root := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": entry})
			tc.change(t, root, filepath.Join(root, "web", "static", "page", "index.html"))
			_, err := reg.Preview(t.Context(), root, "")
			requireWebError(t, err, tc.key, "web/")
		})
	}
}

func TestWebBundleCommitRejectsStagedHardlink(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	dir := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": entry})
	pv, err := reg.Preview(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(pv.root, "web", "static", "page", "index.html")
	if err := os.Remove(staged); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(writeWebTestFile(t, t.TempDir(), "alias", entry), staged); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	_, err = reg.Install(t.Context(), pv.ID, pv.Digest, "test")
	requireWebError(t, err, "invalid_path", "index.html")
	if reg.Snapshot(pv.Manifest.ID) != nil {
		t.Fatal("staged hard link was committed")
	}
}

func TestWebBundleRejectsUndeclaredAssetsFromUpload(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"manual/page.html", "plain text with an executable extension"},
		{"manual/extra.HTM", ""},
		{"assets/app.js", ""},
		{"assets/app.mjs", ""},
		{"assets/app.cjs", ""},
		{"extras/module.wasm", ""},
		{"extras/module.data", "\x00asm\x01\x00\x00\x00"},
		{"assets/icon.png", "\ufeff<!-- gallery --><!DOCTYPE html><main>Example</main>"},
		{"misc/extensionless", "\n\nconst example = () => 1;"},
		{"misc/program.dat", "/* example */ window.example = true;"},
		{"assets/scripted.svg", `<svg><script>void 0</script></svg>`},
		{"assets/disguised.data", `<?xml version="1.0"?><svg ONload="void 0"/>`},
		{"assets/uri.svg", `<svg><a xlink:href="java&#x09;script:0"/></svg>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, _, _ := newTestRegistry(t)
			dir := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": "<main>Example</main>"})
			manifest, err := os.ReadFile(filepath.Join(dir, ManifestFile))
			if err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			z := zip.NewWriter(&data)
			for name, body := range map[string]string{ManifestFile: string(manifest), "web/static/page/index.html": "<main>Example</main>", tc.name: tc.body} {
				entry, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(entry, body); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			_, err = reg.PreviewUpload(t.Context(), "fixture.zip", &data, "")
			requireWebError(t, err, "undeclared_asset", tc.name)
		})
	}
}

func TestWebBundleScanFindings(t *testing.T) {
	const index = `<!doctype html><html><head><script src="/app.js"></script></head>
<body onload="eval('1')"><a href="Java&#x09;Script:void 0">Example</a>
<!-- <script src="this-is-a-comment"></script> -->
<form action="//example.com"><input type=PASSWORD autocomplete="section-payment cc-number"></form></body></html>`
	const art = `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`
	const app = `new Function("return 0"); WebAssembly.validate(data); fetch("wss://example.com");`
	minified := `const alphabet="` + strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 16) + `";export const encode=n=>alphabet[n&63];`
	files := map[string]string{
		"app.js": app, "art.svg": art, "index.html": index, "min.mjs": minified,
		"module.wasm": "\x00asm\x01\x00\x00\x00", "style.css": `@import "https://example.com/default.css";`,
	}
	var snapshot WebBundleSnapshot
	for _, name := range slices.Sorted(maps.Keys(files)) {
		snapshot.scan.Findings = append(snapshot.scan.Findings, scanWebFile("web/static/page", name, files[name], nil)...)
	}
	want := []staticScanFinding{
		{"app.js", StaticDynamicCode}, {"app.js", StaticExternalURL}, {"app.js", StaticScriptFile},
		{"index.html", StaticCredentialAutocomplete}, {"index.html", StaticDynamicCode}, {"index.html", StaticEventHandler},
		{"index.html", StaticExternalURL}, {"index.html", StaticForm}, {"index.html", StaticScriptURL},
		{"index.html", StaticPasswordField}, {"index.html", StaticScriptElement},
		{"min.mjs", StaticScriptFile},
		{"module.wasm", StaticDynamicCode}, {"style.css", StaticExternalURL},
	}
	report := snapshot.staticScan()
	if !reflect.DeepEqual(report.Findings, want) {
		t.Fatalf("scan findings = %+v\nwant          = %+v", report.Findings, want)
	}
	report.Findings[0].Path = "changed"
	if got := snapshot.staticScan().Findings; !reflect.DeepEqual(got, want) {
		t.Fatalf("report can mutate snapshot: %+v", got)
	}
}

func TestWebBundleRejectsCrossPageAndStaticBridge(t *testing.T) {
	for _, tc := range []struct{ file, body, key string }{
		{"index.html", `<script src="../../privileged/page/app.js"></script>`, "cross_bundle"},
		{"index.html", `<script src="/%77eb/privileged/page/app.js"></script>`, "cross_bundle"},
		{"index.html", `<img src="/web/static/other/img.png">`, "cross_bundle"},
		{"site.css", `body{background:url(../../privileged/page/private.png)}`, "cross_bundle"},
		{"app.js", `import '../../privileged/page/app.js';`, "cross_bundle"},
		{"app.js", `window.personaBridge.callAction('save');`, "static_bridge"},
		{"index.html", `<button onclick="persona['invokeAction']('save')">Save</button>`, "static_bridge"},
		{"index.html", `<script src="data:text/javascript,persona.callAction('save')"></script>`, "static_bridge"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			reg, _, _ := newTestRegistry(t)
			files := map[string]string{"index.html": "<main>Example</main>"}
			files[tc.file] = tc.body
			_, err := reg.Preview(t.Context(), webPackageFixture(t, "1.0.0", "static", files), "")
			requireWebError(t, err, tc.key, tc.file)
		})
	}
}

func TestWebBundleDigestAndUpgradeDiff(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	original := map[string]string{"index.html": entry, "remove.js": "remove", "styles.css": "a {color:red}"}
	first, _ := installWebFixture(t, reg, webPackageFixture(t, "1.0.0", "privileged", original, "save", "open"))
	prior := first.WebBundleSnapshot("page")
	metadata := webPackageFixture(t, "1.1.0", "privileged", original, "open", "save")
	writeWebTestFile(t, metadata, "README.md", "Changed unrelated package file.\n")
	pv, err := reg.Preview(t.Context(), metadata, first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next := pv.WebBundleSnapshot("page"); next.Digest() != prior.Digest() || !reflect.DeepEqual(pv.webBundleChanges("page"), webBundleDiff{}) {
		t.Fatal("metadata or order of action declarations changed the page")
	}
	changed := map[string]string{"index.html": entry, "add.js": "add", "styles.css": "a {color:tan}"}
	style, err := reg.Preview(t.Context(), webPackageFixture(t, "1.2.0", "privileged", changed, "open", "save"), first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	styled := style.WebBundleSnapshot("page")
	if !ValidSHA256(prior.ConsentDigest()) || styled.ConsentDigest() != prior.ConsentDigest() || styled.Digest() == prior.Digest() ||
		style.Digest != first.Record.GrantedDigest || style.MorePermissions || len(style.AddedPermissions) != 0 {
		t.Fatal("changing assets should rotate only the execution digest")
	}
	nextDir := webPackageFixture(t, "2.0.0", "privileged", changed, "publish", "open")
	nextPreview, err := reg.Preview(t.Context(), nextDir, first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !nextPreview.MorePermissions || nextPreview.WebBundleSnapshot("page").ConsentDigest() == prior.ConsentDigest() {
		t.Fatal("new action did not change consent")
	}
	if _, err := reg.UpgradePlan(t.Context(), first.Record.ID, nextPreview.ID, "", nil, "test"); !errors.Is(err, errPlanDigest) {
		t.Fatalf("upgrade without consent: %v", err)
	}
	updated, err := reg.Upgrade(t.Context(), first.Record.ID, nextPreview.ID, nextPreview.Digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	next := updated.WebBundleSnapshot("page")
	want := webBundleDiff{
		Added:          []wire.WebBundleFile{{Path: "add.js", Sha256: fmt.Sprintf("%x", sha256.Sum256([]byte("add"))), Bytes: 3}},
		Modified:       []webBundleFileChange{{Before: prior.Files()[2], After: next.Files()[2]}},
		Removed:        []wire.WebBundleFile{{Path: "remove.js", Sha256: fmt.Sprintf("%x", sha256.Sum256([]byte("remove"))), Bytes: 6}},
		AddedActions:   []string{"publish"},
		RemovedActions: []string{"save"},
	}
	if next.Digest() == prior.Digest() || !reflect.DeepEqual(nextPreview.webBundleChanges("page"), want) {
		t.Fatalf("upgrade diff = %+v, want %+v", nextPreview.webBundleChanges("page"), want)
	}
	if got := diffWebBundles(nil, next); !slices.Equal(got.Added, next.Files()) || !slices.Equal(got.AddedActions, next.AllowedActions()) {
		t.Fatalf("added page diff = %+v", got)
	}
	if got := diffWebBundles(next, nil); !slices.Equal(got.Removed, next.Files()) || !slices.Equal(got.RemovedActions, next.AllowedActions()) {
		t.Fatalf("removed page diff = %+v", got)
	}
	backend := strings.Repeat("a", 64)
	a, err := next.WithBackendArtifactDigest(backend)
	if err != nil {
		t.Fatal(err)
	}
	b, err := next.WithBackendArtifactDigest(strings.Repeat("b", 64))
	if err != nil || a.Digest() == b.Digest() || a.Digest() == next.Digest() {
		t.Fatalf("backend changes were not bound: %v", err)
	}
	writeWebTestFile(t, first.Dir, "web/privileged/page/styles.css", "a {color:tan}")
	_, err = reg.Rollback(t.Context(), first.Record.ID, "test")
	requireWebError(t, err, "file_integrity", "styles.css")
	writeWebTestFile(t, first.Dir, "web/privileged/page/styles.css", original["styles.css"])
	if rolled, err := reg.Rollback(t.Context(), first.Record.ID, "test"); err != nil || rolled.WebBundleSnapshot("page").Digest() != prior.Digest() {
		t.Fatalf("rollback did not restore the verified page: %v", err)
	}
}

func TestWebBundleLineageDistinguishesInstallFromAddOnlyUpgrade(t *testing.T) {
	reg, store, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	first, _ := installWebFixture(t, reg, webPackageFixture(t, "1.0.0", "privileged",
		map[string]string{"index.html": entry}, "preview"))
	for _, invalid := range []VerifiedProvenance{{}, KeyRemoved()} {
		if first.WebBundleOwnerSnapshot("assistant", "page", invalid) != nil {
			t.Fatalf("created a snapshot with %s provenance", invalid)
		}
	}
	initial := first.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
	if initial == nil || initial.PriorDigest != "" || first.Record.WebBundleLineage.Pages["page"].PriorDigest != "" ||
		!slices.Equal(initial.UpgradeActions.Added, []string{"preview"}) {
		t.Fatal("expected a privileged first install with an added action")
	}

	root := webPackageFixture(t, "2.0.0", "privileged",
		map[string]string{"index.html": entry, "styles.css": "main { color: navy; }"}, "preview")
	preview, err := reg.Preview(t.Context(), root, first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Upgrade(t.Context(), first.Record.ID, preview.ID, preview.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	reloaded := NewRegistry(reg.dir, store, reg.seal, reg.build)
	if err := reloaded.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	current := reloaded.Snapshot(first.Record.ID)
	upgrade := current.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
	if upgrade == nil || !initial.ConsentDigest.Valid() || initial.ConsentDigest != upgrade.ConsentDigest || upgrade.Provenance != extwire.WebBundleUnsigned {
		t.Fatal("style-only update changed page consent or lost provenance")
	}
	if upgrade == nil || len(upgrade.UpgradeDiff) != 1 || upgrade.UpgradeDiff[0].Path != "styles.css" ||
		upgrade.UpgradeDiff[0].Before != "" || !upgrade.UpgradeDiff[0].After.Valid() ||
		len(upgrade.UpgradeActions.Added) != 0 || len(upgrade.UpgradeActions.Removed) != 0 {
		t.Fatal("expected a single added file and no action changes after reload")
	}
	if prior := current.Record.WebBundleLineage.Pages["page"].PriorDigest; prior != initial.Digest {
		t.Fatalf("persisted prior digest = %q, want %q", prior, initial.Digest)
	}
	if upgrade.PriorDigest != initial.Digest {
		t.Fatalf("owner snapshot prior digest = %q, want %q", upgrade.PriorDigest, initial.Digest)
	}
}

func TestWebBundleQueryConsent(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	files := map[string]string{"index.html": entry}
	first, _ := installWebFixture(t, reg, webPackageFixture(t, "1.0.0", "privileged", files))
	before := first.WebBundleSnapshot("page")
	root := webPackageFixture(t, "1.1.0", "privileged", files)
	bundle := webBundleDeclaration("privileged", "index.html", webFileDeclaration("index.html", entry))
	bundle = strings.TrimSuffix(bundle, "}") + `,"allowed_queries":["items.list","details"]}`
	writeWebTestFile(t, root, ManifestFile, webTestManifest("1.1.0", webUIItem("nav_page", bundle), true))
	preview, err := reg.Preview(t.Context(), root, first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	after := preview.WebBundleSnapshot("page")
	if !preview.MorePermissions || before.ConsentDigest() == after.ConsentDigest() || before.Digest() == after.Digest() {
		t.Fatal("adding a query must rotate both consent and execution identity")
	}
	if _, err := reg.UpgradePlan(t.Context(), first.Record.ID, preview.ID, "", nil, "test"); !errors.Is(err, errPlanDigest) {
		t.Fatalf("upgrade without consent: %v", err)
	}
	updated, err := reg.Upgrade(t.Context(), first.Record.ID, preview.ID, preview.Digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	owner := updated.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
	if !slices.Equal(owner.AllowedQueries, []string{"details", "items.list"}) || !slices.Equal(owner.UpgradeQueries.Added, owner.AllowedQueries) {
		t.Fatalf("owner snapshot: %+v", owner)
	}
	owner.AllowedQueries[0] = "items"
	sealed := updated.WebBundleSnapshot("page")
	if !sealed.AllowsQuery("details") || sealed.AllowsQuery("items") || sealed.AllowsQuery("Items.list") {
		t.Fatal("query access must use the sealed, exact names")
	}
}

func TestWebBundlePermissionChanges(t *testing.T) {
	page := func(id, tier, content, metadata string, actions ...string) string {
		bundle := webBundleDeclaration(tier, "index.html", webFileDeclaration("index.html", content), actions...)
		if metadata != "" {
			bundle = strings.TrimSuffix(bundle, "}") + `,"action_metadata":{"reset":` + metadata + `}}`
		}
		return strings.Replace(webUIItem("nav_page", bundle), `"id":"page"`, `"id":"`+id+`"`, 1)
	}
	manifest := func(items string) *Manifest {
		t.Helper()
		parsed, err := Parse([]byte(webTestManifest("1.0.0", items, true)))
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	static := page("page", "static", "v1", "")
	other := page("other", "privileged", "v1", "", "save")
	privileged := page("page", "privileged", "v1", "")
	plain := page("page", "privileged", "v1", "", "reset")
	confirm := page("page", "privileged", "v1", `{"confirm":true}`, "reset")
	destructive := page("page", "privileged", "v1", `{"destructive":true}`, "reset")
	biometric := page("page", "privileged", "v1", `{"verify":"biometric"}`, "reset")
	fallback := page("page", "privileged", "v1", `{"verify":"biometric_or_confirm"}`, "reset")
	more := page("page", "privileged", "v1", "", "save", "reset")
	reads := func(names string) string {
		return strings.Replace(plain, `"allowed_actions"`, `"allowed_queries":`+names+`,"allowed_actions"`, 1)
	}
	for _, test := range []struct {
		name, before, after string
		changed, expanded   bool
	}{
		{"new privileged page", other, other + "," + privileged, true, true},
		{"promote", static, privileged, true, true},
		{"new action", plain, more, true, true},
		{"new query", plain, reads(`["items"]`), true, true},
		{"replace query", reads(`["items"]`), reads(`["details"]`), true, true},
		{"remove query", reads(`["items"]`), plain, true, false},
		{"empty queries", plain, reads(`[]`), false, false},
		{"query order", reads(`["items","details"]`), reads(`["details","items"]`), false, false},
		{"drop confirmation", confirm, plain, true, true},
		{"drop destructive confirmation", destructive, plain, true, true},
		{"weaken destructive confirmation", destructive, confirm, true, true},
		{"ask first", plain, confirm, true, false},
		{"stronger confirmation", confirm, destructive, true, false},
		{"require verification", destructive, fallback, true, false},
		{"require biometrics", fallback, biometric, true, false},
		{"allow confirmation instead", biometric, fallback, true, true},
		{"drop biometric requirement", biometric, plain, true, true},
		{"drop verification but keep destructive", fallback, destructive, true, true},
		{"remove protected action", destructive, privileged, true, false},
		{"demote", plain, static, true, false},
		{"new static page", other, other + "," + static, true, false},
		{"only file changes", plain, page("page", "privileged", "v2", "", "reset"), false, false},
		{"explicit false", plain, page("page", "privileged", "v1", `{"confirm":false}`, "reset"), false, false},
		{"order", other + "," + more, page("page", "privileged", "v1", "", "reset", "save") + "," + other, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, after := manifest(test.before), manifest(test.after)
			current := &Extension{Full: before, Record: Record{Granted: before.Permissions, GrantedDigest: Digest(before)}}
			if changed := Digest(before) != Digest(after); changed != test.changed {
				t.Errorf("digest changed = %t, want %t", changed, test.changed)
			}
			if expanded := MorePermissions(current, after); expanded != test.expanded {
				t.Errorf("more permissions = %t, want %t", expanded, test.expanded)
			}
			for _, grant := range []string{Digest(before), digestWithWebBundles(before, nil), ""} {
				current.Record.GrantedDigest = grant
				if AutoUpgradeNeedsConsent(current, after) != test.expanded {
					t.Errorf("unexpected auto-upgrade decision for grant %q", grant)
				}
			}
			if added := Added(before, after); (len(added) > 0) != test.expanded {
				t.Errorf("added permissions = %+v, want expansion %t", added, test.expanded)
			}
		})
	}
	before, after := manifest(plain), manifest(confirm)
	current := &Extension{Full: before, Record: Record{GrantedDigest: strings.Repeat("a", 64)}}
	if !AutoUpgradeNeedsConsent(current, after) {
		t.Error("a tighter policy masked an unrelated grant mismatch")
	}
	before.Permissions.Network = []string{"example.com"}
	current.Record.Granted, current.Record.GrantedDigest = before.Permissions, Digest(before)
	if !AutoUpgradeNeedsConsent(current, after) {
		t.Error("a tighter policy bypassed the non-page digest check")
	}
	for _, test := range []struct{ item, policy string }{
		{static, "view only"}, {plain, "without asking"}, {confirm, "ask first"}, {destructive, "destructive"},
		{biometric, "biometrics required"}, {fallback, "biometrics or confirmation"}, {reads(`["items"]`), "items (read only)"},
	} {
		lines := ExplainIn(i18n.En, manifest(test.item))
		if !slices.ContainsFunc(lines, func(line PermissionLine) bool {
			return line.Key == "web_bundles" && strings.Contains(line.Detail, "page") && strings.Contains(line.Detail, test.policy) && (test.item == static || strings.Contains(line.Detail, "reset"))
		}) {
			t.Errorf("missing page policy %q in %+v", test.policy, lines)
		}
	}
}

func TestWebBundleConfirmationPolicyUpdatesRevision(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	makePackage := func(version, metadata string) string {
		root := webPackageFixture(t, version, "privileged", map[string]string{"index.html": entry}, "reset")
		if metadata != "" {
			bundle := webBundleDeclaration("privileged", "index.html", webFileDeclaration("index.html", entry), "reset")
			bundle = strings.TrimSuffix(bundle, "}") + `,"action_metadata":` + metadata + "}"
			writeWebTestFile(t, root, ManifestFile, webTestManifest(version, webUIItem("nav_page", bundle), true))
		}
		return root
	}
	first, _ := installWebFixture(t, reg, makePackage("1.0.0", ""))
	initial := first.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
	if initial.Digest != "0fb7a2998bff2f2267ca22e1dcd81f23d3f20dc382d4cf9acf7fe9b83b7b3a95" {
		t.Fatalf("the previously sealed digest without action metadata changed to %s", initial.Digest)
	}
	before := initial
	for i, tc := range []struct {
		name, metadata string
		changed        bool
	}{
		{"explicit false flags", `{"reset":{"confirm":false,"destructive":false}}`, false},
		{"add confirmation policy", `{"reset":{"confirm":true,"destructive":true}}`, true},
		{"remove confirm", `{"reset":{"destructive":true}}`, true},
		{"remove destructive", "", true},
	} {
		preview, err := reg.Preview(t.Context(), makePackage(fmt.Sprintf("1.%d.0", i+1), tc.metadata), first.Record.ID)
		if err != nil {
			t.Fatal(err)
		}
		updated, err := reg.Upgrade(t.Context(), first.Record.ID, preview.ID, preview.Digest, "test")
		if err != nil {
			t.Fatal(err)
		}
		after := updated.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
		if after.BackendArtifactDigest != before.BackendArtifactDigest || after.Identity.InstallID != before.Identity.InstallID {
			t.Fatalf("%s changed the backend or installation", tc.name)
		}
		if (after.Digest != before.Digest) != tc.changed || (after.SourceRevision != before.SourceRevision) != tc.changed {
			t.Errorf("%s: digest %s -> %s, source revision %s -> %s; want change %t", tc.name,
				before.Digest, after.Digest, before.SourceRevision, after.SourceRevision, tc.changed)
		}
		if !tc.changed {
			contract, err := json.Marshal(after.ActionContract)
			if err != nil || string(contract) != `["reset"]` {
				t.Errorf("false flags changed the action contract: %s (%v)", contract, err)
			}
		}
		before = after
	}
	if before.Digest != initial.Digest || before.SourceRevision == initial.SourceRevision {
		t.Error("restoring the original policy must restore its digest with a new revision")
	}
}

func TestWebBundleKeepsTierZeroDeclarativeExtensions(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	pkg := t.TempDir()
	writePackage(t, pkg, nil)
	writeWebTestFile(t, pkg, "README.md", "<!-- Package note -->\n# Example notes\n")
	writeWebTestFile(t, pkg, "assets/icon.png", "\x89PNG\r\n\x1a\n")
	writeWebTestFile(t, pkg, "assets/graphic.svg", `<svg xmlns="http://www.w3.org/2000/svg"><rect width="20"/></svg>`)
	writeWebTestFile(t, pkg, "bin/helper", "\x7fELF\x00\x00native data")
	ext, _ := installWebFixture(t, reg, pkg)
	if ext.Manifest.Runtime == nil || !reflect.DeepEqual(ext.Manifest.UIs(), ext.Full.UIs()) || ext.WebBundleSnapshot("page") != nil {
		t.Fatal("declarative extension behavior changed")
	}
	if err := reg.SetEnabled(t.Context(), ext.Record.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	path := writeWebTestFile(t, ext.Dir, "assets/after-install.bin", "\x00asm\x01\x00\x00\x00")
	requireWebError(t, reg.SetEnabled(t.Context(), ext.Record.ID, true, "test"), "undeclared_asset", "after-install.bin")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetEnabled(t.Context(), ext.Record.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestWebBundleBackendUpgradePreservesIndependentPage(t *testing.T) {
	reg, store, _ := newTestRegistry(t)
	const entry = "<main>Example</main>"
	makePackage := func(version, backend string) string {
		root := webPackageFixture(t, version, "privileged", map[string]string{"index.html": entry}, "open")
		writeWebTestFile(t, root, "example", backend)
		writeWebTestFile(t, root, "web/static/help/index.html", entry)
		privileged := webUIItem("nav_page", webBundleDeclaration("privileged", "index.html", webFileDeclaration("index.html", entry), "open"))
		static := webUIItem("nav_page", webBundleDeclaration("static", "index.html", webFileDeclaration("index.html", entry)))
		static = strings.Replace(static, `"id":"page"`, `"id":"help"`, 1)
		writeWebTestFile(t, root, ManifestFile, webTestManifest(version, privileged+","+static, true))
		return root
	}
	first, _ := installWebFixture(t, reg, makePackage("1.0.0", "#!/bin/sh\nexit 0\n"))
	preview, err := reg.Preview(t.Context(), makePackage("2.0.0", "#!/bin/sh\nexit 1\n"), first.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := reg.Upgrade(t.Context(), first.Record.ID, preview.ID, preview.Digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	before, after := first.WebBundleOwnerSnapshot("assistant", "page", Unsigned()), upgraded.WebBundleOwnerSnapshot("assistant", "page", Unsigned())
	if preview.MorePermissions || preview.Digest != first.Record.GrantedDigest ||
		first.WebBundleSnapshot("page").ConsentDigest() != upgraded.WebBundleSnapshot("page").ConsentDigest() {
		t.Fatal("backend-only upgrade changed consent")
	}
	if before.BackendArtifactDigest == "" || after.BackendArtifactDigest == before.BackendArtifactDigest ||
		before.Digest == after.Digest || before.SourceRevision == after.SourceRevision ||
		before.Identity.InstallID != after.Identity.InstallID {
		t.Fatal("backend-only upgrade did not replace the privileged page in the same installation")
	}
	if a, b := first.WebBundleOwnerSnapshot("assistant", "help", Unsigned()), upgraded.WebBundleOwnerSnapshot("assistant", "help", Unsigned()); a.Digest != b.Digest ||
		a.SourceRevision != b.SourceRevision || b.BackendArtifactDigest != "" {
		t.Fatal("backend-only upgrade changed the static page")
	}
	reloaded := NewRegistry(reg.dir, store, reg.seal, reg.build)
	if err := reloaded.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if actual := reloaded.Snapshot(first.Record.ID).WebBundleOwnerSnapshot("assistant", "page", Unsigned()); actual.SourceRevision != after.SourceRevision ||
		actual.Identity.InstallID != after.Identity.InstallID || actual.Digest != after.Digest {
		t.Fatal("restart changed the package's sealed activation")
	}
	rolled, err := reloaded.Rollback(t.Context(), first.Record.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if actual := rolled.WebBundleOwnerSnapshot("assistant", "page", Unsigned()); actual.Digest != before.Digest || actual.SourceRevision == before.SourceRevision {
		t.Fatal("rollback reused the original privilege activation")
	}
	if err := reloaded.SetContribution(t.Context(), rolled.Record.ID, "ui", "page", false, "test"); err != nil {
		t.Fatal(err)
	}
	off := reloaded.Snapshot(rolled.Record.ID)
	if off.WebBundleOwnerSnapshot("assistant", "page", Unsigned()) != nil || off.WebBundleOwnerSnapshot("assistant", "help", Unsigned()) == nil {
		t.Fatal("switching off the privileged contribution did not leave the other page available")
	}
}

func TestWebBundleKeepsDeclarativeUIInMixedPackage(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	const entry = `<button onclick="persona.callAction('open')">Open</button>`
	pkg := webPackageFixture(t, "1.0.0", "privileged", map[string]string{"index.html": entry}, "open")
	custom := webUIItem("nav_page", webBundleDeclaration("privileged", "index.html", webFileDeclaration("index.html", entry), "open"))
	ordinary := `{"id":"ordinary","title":"Ordinary page","placement":"nav_page"}`
	writeWebTestFile(t, pkg, ManifestFile, webTestManifest("1.0.0", custom+","+ordinary, true))
	ext, _ := installWebFixture(t, reg, pkg)
	active := ext.Manifest.UIs()
	if len(active) != 2 || active[0].ID != "page" || active[1].ID != "ordinary" || len(ext.Full.UIs()) != 2 {
		t.Fatalf("active UI = %+v, want the custom and declarative pages", active)
	}
	snapshot := ext.WebBundleSnapshot("page")
	want := staticScanFinding{Path: "index.html", Kind: StaticPrivilegedBridge}
	if snapshot == nil || !slices.Contains(snapshot.staticScan().Findings, want) {
		t.Fatal("the privileged bundle did not retain its verified bridge finding")
	}
}

func TestWebBundlePackageScanHonorsIndependentContributions(t *testing.T) {
	const legacy = `{"manifest_version":1,"id":"legacy-web","name":"Legacy Web","version":"1.0.0","contributes":{"web_shells":[{"id":"shell","name":"Example","dir":"shell"}]}}`
	reg, _, _ := newTestRegistry(t)
	pkg := t.TempDir()
	writeWebTestFile(t, pkg, ManifestFile, legacy)
	writeWebTestFile(t, pkg, "shell/index.html", `<script src="app.js"></script>`)
	writeWebTestFile(t, pkg, "shell/app.js", "console.log('example');")
	ext, _ := installWebFixture(t, reg, pkg)
	if len(ext.Manifest.WebShells()) != 1 {
		t.Fatal("legacy Web Shell was withheld")
	}
	writeWebTestFile(t, pkg, "unrelated/extra.js", "console.log('example');")
	_, err := reg.Preview(t.Context(), pkg, ext.Record.ID)
	requireWebError(t, err, "undeclared_asset", "unrelated/extra.js")

	if runtime.GOOS != "linux" {
		return
	}
	const backend = "export default {};"
	root := t.TempDir()
	writeWebTestFile(t, root, "backend/main.mjs", backend)
	deno := fmt.Sprintf(`{"manifest_version":1,"id":"deno-web","name":"Example","version":"1.0.0","engines":{"extension_protocol":%d},"runtime":{"mode":"deno","source":{"entry":"src/main.ts","bundle":"backend/main.mjs","sha256":"%x"}},"contributes":{"ui":[{"id":"page","title":"Example","placement":"nav_page"}]}}`, Protocol, sha256.Sum256([]byte(backend)))
	m, err := Parse([]byte(deno))
	if err != nil {
		t.Fatal(err)
	}
	if snapshots, err := verifyWebPackage(context.Background(), m, root, "linux-amd64"); err != nil || len(snapshots) != 0 {
		t.Fatalf("the isolated backend path was treated as Web UI: %v", err)
	}
	writeWebTestFile(t, root, "backend/extra.mjs", backend)
	_, err = verifyWebPackage(t.Context(), m, root, "linux-amd64")
	requireWebError(t, err, "undeclared_asset", "backend/extra.mjs")
}

// processProgramScripts are the code of a package's own process program: ES modules, CommonJS, a dependency and an
// extensionless script started through a node shebang.
var processProgramScripts = map[string]string{
	"src/main.mjs":                       "import { run } from \"./cap/actions.mjs\";\nrun();\n",
	"src/cap/actions.mjs":                "export function run() {\n  return 1;\n}\n",
	"lib/helper.cjs":                     "\"use strict\";\nmodule.exports = {};\n",
	"node_modules/example-dep/index.js":  "const value = 1;\nmodule.exports = value;\n",
	"node_modules/example-dep/README.md": "# Example dependency\n",
	"bin/tool":                           "#!/usr/bin/env node\nconsole.log(\"example\");\n",
}

func processProgramPackage(t *testing.T, version string) string {
	t.Helper()
	pkg := t.TempDir()
	writePackage(t, pkg, func(m map[string]any) { m["version"] = version })
	for name, body := range processProgramScripts {
		writeWebTestFile(t, pkg, name, body)
	}
	return pkg
}

func TestWebBundlePackageScanAllowsProcessProgramScripts(t *testing.T) {
	ctx := t.Context()
	reg, _, _ := newTestRegistry(t)
	ext, _ := installWebFixture(t, reg, processProgramPackage(t, "1.2.0"))
	if err := reg.SetEnabled(ctx, ext.Record.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetEnabled(ctx, ext.Record.ID, true, "test"); err != nil {
		t.Fatalf("enabling a process package with its own scripts: %v", err)
	}
	next := processProgramPackage(t, "1.3.0")
	writeWebTestFile(t, next, "src/cap/extra.mjs", "export const extra = true;\n")
	pv, err := reg.Preview(ctx, next, ext.Record.ID)
	if err != nil {
		t.Fatalf("previewing an upgrade of a process package with its own scripts: %v", err)
	}
	if _, err := reg.Upgrade(ctx, ext.Record.ID, pv.ID, "", "test"); err != nil {
		t.Fatalf("upgrading a process package with its own scripts: %v", err)
	}
	if _, err := reg.Rollback(ctx, ext.Record.ID, "test"); err != nil {
		t.Fatalf("rolling back a process package with its own scripts: %v", err)
	}

	// A process backend beside a packaged page keeps both: the page is sealed and the program's scripts pass.
	mixed := webPackageFixture(t, "1.0.0", "privileged", map[string]string{"index.html": "<main>Example</main>"})
	writeWebTestFile(t, mixed, "src/main.mjs", processProgramScripts["src/main.mjs"])
	writeWebTestFile(t, mixed, "src/cap/actions.mjs", processProgramScripts["src/cap/actions.mjs"])
	other, _, _ := newTestRegistry(t)
	page, _ := installWebFixture(t, other, mixed)
	if page.WebBundleSnapshot("page") == nil {
		t.Fatal("the packaged page was not sealed beside the process program")
	}
}

func TestWebBundleProcessPackageStillRefusesWebAssets(t *testing.T) {
	const wasm = "\x00asm\x01\x00\x00\x00"
	for _, tc := range []struct{ name, body, key, path string }{
		{"web/app.js", "console.log('example');", "undeclared_asset", "web/app.js"},
		{"Web/tools/app.mjs", "export const example = 1;", "undeclared_asset", "Web/tools/app.mjs"},
		{"web/static/extra/app.js", "console.log('example');", "unlisted_file", "web/static/extra"},
		{"web/privileged/extra/app.mjs", "export const example = 1;", "unlisted_file", "web/privileged/extra"},
		{"src/page.html", "<main>Example</main>", "undeclared_asset", "src/page.html"},
		{"src/page.HTM", "", "undeclared_asset", "src/page.HTM"},
		{"src/module.wasm", "", "undeclared_asset", "src/module.wasm"},
		{"src/module.data", wasm, "undeclared_asset", "src/module.data"},
		{"src/disguised.js", "<!DOCTYPE html><main>Example</main>", "undeclared_asset", "src/disguised.js"},
		{"src/disguised.mjs", "\x00asm\x01\x00\x00\x00", "undeclared_asset", "src/disguised.mjs"},
		{"src/vector.mjs", `<svg><script>void 0</script></svg>`, "undeclared_asset", "src/vector.mjs"},
		{"assets/scripted.svg", `<svg onload="void 0"/>`, "undeclared_asset", "assets/scripted.svg"},
		{"assets/page.data", "\ufeff<!DOCTYPE html><main>Example</main>", "undeclared_asset", "assets/page.data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, _, _ := newTestRegistry(t)
			pkg := processProgramPackage(t, "1.2.0")
			writeWebTestFile(t, pkg, tc.name, tc.body)
			_, err := reg.Preview(t.Context(), pkg, "")
			requireWebError(t, err, tc.key, tc.path)
		})
	}
}

func TestWebBundleNodeProgramScripts(t *testing.T) {
	m := &Manifest{Node: &NodeRuntime{Command: Command{ByPlatform: map[string]string{"linux-amd64": "node/run.mjs"}}, Machines: "computers"}}
	root := t.TempDir()
	writeWebTestFile(t, root, "node/run.mjs", "import \"./lib/util.js\";\n")
	writeWebTestFile(t, root, "node/lib/util.js", "export const example = 1;\n")
	if _, err := verifyWebPackage(t.Context(), m, root, "linux-amd64"); err != nil {
		t.Fatalf("the node program's scripts were treated as Web assets: %v", err)
	}
	writeWebTestFile(t, root, "node/page.html", "<main>Example</main>")
	_, err := verifyWebPackage(t.Context(), m, root, "linux-amd64")
	requireWebError(t, err, "undeclared_asset", "node/page.html")

	// A built-in node program has no package, so it carries no scripts either.
	builtin := &Manifest{Node: &NodeRuntime{Command: Command{Path: NodeBuiltin}}}
	scripts := t.TempDir()
	writeWebTestFile(t, scripts, "node/run.mjs", "export const example = 1;\n")
	_, err = verifyWebPackage(t.Context(), builtin, scripts, "linux-amd64")
	requireWebError(t, err, "undeclared_asset", "node/run.mjs")
}

func encodeUTF16WithBOM(s string, bigEndian bool) string {
	units := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(units)*2)
	if bigEndian {
		buf[0], buf[1] = 0xfe, 0xff
		for i, u := range units {
			buf[2+2*i] = byte(u >> 8)
			buf[2+2*i+1] = byte(u)
		}
	} else {
		buf[0], buf[1] = 0xff, 0xfe
		for i, u := range units {
			buf[2+2*i] = byte(u)
			buf[2+2*i+1] = byte(u >> 8)
		}
	}
	return string(buf)
}

func TestWebBundleScanRejectsUTF16AndProbeBoundaryBypasses(t *testing.T) {
	t.Run("unlisted assets", func(t *testing.T) {
		for _, tc := range []struct {
			caseName, fileName, body string
		}{
			{
				caseName: "ascii whitespace straddling probe boundary HTML",
				fileName: "assets/padded.data",
				body:     strings.Repeat(" ", webProbeBytes-1) + "<!DOCTYPE html><script>void 0</script>",
			},
			{
				caseName: "ascii whitespace straddling probe boundary JS",
				fileName: "misc/padded.dat",
				body:     strings.Repeat(" ", webProbeBytes-2) + "const example = () => 1;",
			},
			{
				caseName: "utf8 multibyte whitespace split across probe boundary",
				fileName: "assets/nbsp.data",
				body:     strings.Repeat(" ", webProbeBytes-1) + "\xc2\xa0<!DOCTYPE html><main>Example</main>",
			},
			{
				caseName: "utf16le leading whitespace past first probe chunk",
				fileName: "assets/utf16le-padded.data",
				body:     encodeUTF16WithBOM(strings.Repeat(" ", webProbeBytes)+`<svg onload="void 0"/>`, false),
			},
			{
				caseName: "utf16be leading whitespace past first probe chunk",
				fileName: "assets/utf16be-padded.data",
				body:     encodeUTF16WithBOM(strings.Repeat(" ", webProbeBytes)+"<!DOCTYPE html><main>Example</main>", true),
			},
			{
				caseName: "utf16le leading whitespace straddling first probe boundary",
				fileName: "assets/utf16le-straddle.data",
				body:     encodeUTF16WithBOM(strings.Repeat(" ", webProbeBytes/2-2)+"<!DOCTYPE html><script>void 0</script>", false),
			},
		} {
			t.Run(tc.caseName, func(t *testing.T) {
				reg, _, _ := newTestRegistry(t)
				dir := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": "<main>Example</main>"})
				writeWebTestFile(t, dir, tc.fileName, tc.body)
				_, err := reg.Preview(t.Context(), dir, "")
				requireWebError(t, err, "undeclared_asset", tc.fileName)
			})
		}
	})

	t.Run("declared static bundle", func(t *testing.T) {
		for _, tc := range []struct {
			caseName, fileName, body, key string
		}{
			{
				caseName: "utf16le padded non-html asset invoking privileged bridge",
				fileName: "payload.txt",
				body:     encodeUTF16WithBOM(strings.Repeat(" ", webProbeBytes)+"<script>persona.callAction('save')</script>", false),
				key:      "static_bridge",
			},
			{
				caseName: "utf16be padded non-html asset referencing another bundle",
				fileName: "payload.txt",
				body:     encodeUTF16WithBOM(strings.Repeat(" ", webProbeBytes)+`<script src="../../privileged/page/app.js"></script>`, true),
				key:      "cross_bundle",
			},
		} {
			t.Run(tc.caseName, func(t *testing.T) {
				reg, _, _ := newTestRegistry(t)
				files := map[string]string{"index.html": "<main>Example</main>"}
				files[tc.fileName] = tc.body
				_, err := reg.Preview(t.Context(), webPackageFixture(t, "1.0.0", "static", files), "")
				requireWebError(t, err, tc.key, tc.fileName)
			})
		}
	})
}

func TestWebBundleScanRejectsControlURLAndSrcdocBypasses(t *testing.T) {
	t.Run("unlisted svg with C0-prefixed javascript URL", func(t *testing.T) {
		reg, _, _ := newTestRegistry(t)
		dir := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": "<main>Example</main>"})
		writeWebTestFile(t, dir, "assets/icon.svg", `<svg xmlns="http://www.w3.org/2000/svg"><a xlink:href="&#x01;javascript:void 0"/></svg>`)
		_, err := reg.Preview(t.Context(), dir, "")
		requireWebError(t, err, "undeclared_asset", "assets/icon.svg")
	})

	t.Run("declared static bundle bypasses", func(t *testing.T) {
		for _, tc := range []struct{ name, body, key string }{
			{
				name: "C0-prefixed relative cross-bundle src",
				body: `<script src="&#x01;../../privileged/page/app.js"></script>`,
				key:  "cross_bundle",
			},
			{
				name: "tab-embedded relative cross-bundle src",
				body: `<script src="..&#x09;/../privileged/page/app.js"></script>`,
				key:  "cross_bundle",
			},
			{
				name: "C0-prefixed rooted cross-bundle src",
				body: `<img src="&#x01;/web/static/other/img.png">`,
				key:  "cross_bundle",
			},
			{
				name: "C0-prefixed javascript URL with entity-encoded bridge",
				body: `<a href="&#x01;javascript:&#x70;ersona.callAction('save')">Save</a>`,
				key:  "static_bridge",
			},
			{
				name: "iframe srcdoc hiding cross-bundle script",
				body: `<iframe srcdoc='<script src="../../privileged/page/app.js"></script>'></iframe>`,
				key:  "cross_bundle",
			},
			{
				name: "iframe srcdoc hiding double-encoded bridge in javascript URL",
				body: `<iframe srcdoc="&lt;a href=&quot;&amp;#x01;javascript:&amp;#x70;ersona.callAction('save')&quot;&gt;Save&lt;/a&gt;"></iframe>`,
				key:  "static_bridge",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reg, _, _ := newTestRegistry(t)
				files := map[string]string{"index.html": tc.body}
				_, err := reg.Preview(t.Context(), webPackageFixture(t, "1.0.0", "static", files), "")
				requireWebError(t, err, tc.key, "index.html")
			})
		}
	})

	t.Run("iframe srcdoc HTML findings", func(t *testing.T) {
		const htmlDoc = `<iframe srcdoc='<form><input type="password" autocomplete="current-password"></form><img src=x onerror="void 0"><a href="&#x01;javascript:void 0">x</a>'></iframe>`
		findings := scanWebFile("web/static/page", "index.html", htmlDoc, nil)
		got := map[string]bool{}
		for _, f := range findings {
			got[f.Kind] = true
		}
		for _, want := range []string{
			StaticScriptElement,
			StaticForm,
			StaticPasswordField,
			StaticCredentialAutocomplete,
			StaticEventHandler,
			StaticScriptURL,
		} {
			if !got[want] {
				t.Errorf("scanWebFile(srcdoc) missing finding %q (got %+v)", want, findings)
			}
		}
	})
}

func TestWebBundleScanRejectsCommentTagDataURLAndEscapeBypasses(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	t.Run("unlisted assets disguised past comment or unlisted tag", func(t *testing.T) {
		for _, tc := range []struct{ name, fileName, body string }{
			{
				name:     "closed comment before h1 and script",
				fileName: "assets/comment-h1.data",
				body:     `<!-- note --><h1><script>void 0</script></h1>`,
			},
			{
				name:     "closed comment before text and script",
				fileName: "assets/comment-text.data",
				body:     `<!-- note -->hello<script>void 0</script>`,
			},
			{
				name:     "details element with ontoggle handler",
				fileName: "assets/details.data",
				body:     `<details open ontoggle="void 0"></details>`,
			},
			{
				name:     "header element wrapping script",
				fileName: "assets/header.data",
				body:     `<header><script>void 0</script></header>`,
			},
			{
				name:     "custom element with event handler",
				fileName: "assets/custom.data",
				body:     `<x-widget onclick="void 0">hi</x-widget>`,
			},
			{
				name:     "unlisted svg with data HTML script link",
				fileName: "assets/data-link.svg",
				body:     `<svg xmlns="http://www.w3.org/2000/svg"><a xlink:href="data:text/html,<script>void 0</script>"/></svg>`,
			},
			{
				name:     "unlisted svg with base64 data SVG event handler",
				fileName: "assets/data-svg.svg",
				body:     `<svg xmlns="http://www.w3.org/2000/svg"><a xlink:href="data:image/svg+xml;base64,` + b64(`<svg onload="void 0"/>`) + `"/></svg>`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reg, _, _ := newTestRegistry(t)
				dir := webPackageFixture(t, "1.0.0", "static", map[string]string{"index.html": "<main>Example</main>"})
				writeWebTestFile(t, dir, tc.fileName, tc.body)
				_, err := reg.Preview(t.Context(), dir, "")
				requireWebError(t, err, "undeclared_asset", tc.fileName)
			})
		}
	})

	t.Run("declared static bundle bypasses", func(t *testing.T) {
		for _, tc := range []struct{ name, fileName, body, key string }{
			{
				name:     "comment before h1 hiding static bridge in non-html asset",
				fileName: "payload.txt",
				body:     `<!-- note --><h1><a href="javascript:&#x70;ersona.callAction('save')">x</a></h1>`,
				key:      "static_bridge",
			},
			{
				name:     "header tag hiding cross-bundle script in non-html asset",
				fileName: "payload.txt",
				body:     `<header><script src="../../privileged/page/app.js"></script></header>`,
				key:      "cross_bundle",
			},
			{
				name:     "percent-encoded javascript URL calling privileged bridge",
				fileName: "index.html",
				body:     `<a href="javascript:%70ersona.callAction('save')">Save</a>`,
				key:      "static_bridge",
			},
			{
				name:     "percent-encoded javascript URL with stray percent sign",
				fileName: "index.html",
				body:     `<a href="javascript:1%2;%70ersona.callAction('save')">Save</a>`,
				key:      "static_bridge",
			},
			{
				name:     "entity-encoded data javascript script src",
				fileName: "index.html",
				body:     `<script src="data:text/javascript,&#x70;ersona.callAction('save')"></script>`,
				key:      "static_bridge",
			},
			{
				name:     "percent-encoded data javascript script src",
				fileName: "index.html",
				body:     `<script src="data:text/javascript,%70ersona.callAction('save')"></script>`,
				key:      "static_bridge",
			},
			{
				name:     "base64 data javascript script src",
				fileName: "index.html",
				body:     `<script src="data:text/javascript;base64,` + b64(`persona.callAction('save')`) + `"></script>`,
				key:      "static_bridge",
			},
			{
				name:     "empty mediatype data URL on script src",
				fileName: "index.html",
				body:     `<script src="data:,&#x70;ersona.callAction('save')"></script>`,
				key:      "static_bridge",
			},
			{
				name:     "base64 data HTML iframe hiding cross-bundle script",
				fileName: "index.html",
				body:     `<iframe src="data:text/html;base64,` + b64(`<script src="../../privileged/page/app.js"></script>`) + `"></iframe>`,
				key:      "cross_bundle",
			},
			{
				name:     "relative cross-bundle path with malformed percent escape",
				fileName: "index.html",
				body:     `<script src="../../privileged/page/x%ZZ/../app.js"></script>`,
				key:      "cross_bundle",
			},
			{
				name:     "rooted cross-bundle path with malformed percent escape",
				fileName: "index.html",
				body:     `<img src="/%77eb/privileged/page/x%ZZ/../img.png">`,
				key:      "cross_bundle",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reg, _, _ := newTestRegistry(t)
				files := map[string]string{"index.html": "<main>Example</main>"}
				files[tc.fileName] = tc.body
				_, err := reg.Preview(t.Context(), webPackageFixture(t, "1.0.0", "static", files), "")
				requireWebError(t, err, tc.key, tc.fileName)
			})
		}
	})

	t.Run("benign XML and data URLs remain accepted", func(t *testing.T) {
		reg, _, _ := newTestRegistry(t)
		files := map[string]string{
			"index.html": `<main><img src="data:image/png;base64,iVBORw0KGgo="><img src="data:image/svg+xml,` + `<svg xmlns='http://www.w3.org/2000/svg'><path d='M0 0'/></svg>"></main>`,
		}
		dir := webPackageFixture(t, "1.0.0", "static", files)
		writeWebTestFile(t, dir, "README.md", "<!-- Package note -->\n# Example notes\n")
		writeWebTestFile(t, dir, "config/settings.xml", `<?xml version="1.0"?><configuration><item name="a">1</item></configuration>`)
		if _, err := reg.Preview(t.Context(), dir, ""); err != nil {
			t.Fatalf("benign package rejected: %v", err)
		}
	})
}
