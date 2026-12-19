package extension

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func surfaceManifest(item string) []byte {
	return []byte(`{"manifest_version":1,"id":"sample","name":"Sample","version":"1.0.0","contributes":{"web_surfaces":[` + item + `]}}`)
}

func TestWebSurfacesManifest(t *testing.T) {
	raw := surfaceManifest(`{"id":"summary","name":"Summary","description":"Read the report","dir":"report/dist"}`)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.ValidateJSON("Manifest", raw); err != nil {
		t.Fatal(err)
	}
	if got := m.WebSurfaces(); len(got) != 1 || got[0].ID != "summary" || got[0].Dir != "report/dist" {
		t.Fatalf("surfaces: %+v", got)
	}
	for _, item := range []string{
		`{"id":"summary","name":"Summary","dir":"dist","actions":["approve"]}`,
		`{"id":"summary","name":"Summary","dir":"dist","placement":"approval_card"}`,
		`{"id":"summary","name":"Summary","dir":"dist","permissions":{"hub_api":true}}`,
		`{"id":"summary","name":"Summary","dir":"../dist"}`,
		`{"id":"summary","name":"Summary","dir":"report/../dist"}`,
		`{"id":"summary","name":"Summary","dir":"report/.."}`,
		`{"id":"summary","name":"Summary","dir":"report/%2e%2e"}`,
		`{"id":"summary","name":"Summary","dir":"report\dist"}`,
		`{"id":"summary","name":"Summary","dir":"/dist"}`,
		`{"id":"summary","name":"Summary","dir":"C:/dist"}`,
		`{"id":"summary","name":"Summary","dir":"web/privileged/page"}`,
	} {
		if _, err := Parse(surfaceManifest(item)); err == nil {
			t.Errorf("accepted %s", item)
		}
	}
}

func TestWebSurfaceUnpackedDirectory(t *testing.T) {
	root := t.TempDir()
	surface := WebSurfaceItem{ID: "summary", Name: "Summary", Dir: "report/dist"}
	if err := CheckWebSurfaceFiles(surface, root); err == nil {
		t.Fatal("accepted a missing surface")
	}
	dist := filepath.Join(root, "report", "dist")
	writeSurfaceFixture(t, dist, "assets/view.css", "main { color: #222 }")
	if err := CheckWebSurfaceFiles(surface, root); err == nil {
		t.Fatal("accepted a surface without index.html")
	}
	writeSurfaceFixture(t, dist, "index.html", "<main>Summary</main>")
	files, err := ReadWebSurfaceFiles(surface, root)
	if err != nil || len(files) != 2 || string(files["index.html"]) != "<main>Summary</main>" {
		t.Fatalf("surface files: %v, %v", files, err)
	}

	f, err := os.OpenFile(filepath.Join(dist, "assets", "view.css"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(WebShellMaxFile + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CheckWebSurfaceFiles(surface, root); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize file: %v", err)
	}
}

func TestWebSurfaceRejectsSymlinks(t *testing.T) {
	for _, tc := range []struct{ name, link, target, dir string }{
		{"bundle within package", "bundle", "real/dist", "bundle"},
		{"parent within package", "report", "real", "report/dist"},
		{"entry within package", "real/dist/index-link.html", "real/dist/index.html", "real/dist"},
		{"asset directory", "real/dist/assets", "real", "real/dist"},
		{"bundle outside package", "bundle", "", "bundle"},
		{"package root", "", "real", "dist"},
		{"package root with trailing separator", "", "real", "dist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			area := t.TempDir()
			root := filepath.Join(area, "package")
			writeSurfaceFixture(t, root, "real/dist/index.html", "<p>Local report</p>")
			link := filepath.Join(root, tc.link)
			target := filepath.Join(root, tc.target)
			switch tc.name {
			case "bundle outside package":
				target = filepath.Join(area, "outside")
				writeSurfaceFixture(t, target, "index.html", "<p>Outside report</p>")
			case "package root", "package root with trailing separator":
				root = filepath.Join(area, "alias")
				link = root
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if tc.name == "package root with trailing separator" {
				root += string(os.PathSeparator)
			}
			surface := WebSurfaceItem{ID: "summary", Name: "Summary", Dir: tc.dir}
			if err := CheckWebSurfaceFiles(surface, root); err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("discovery accepted symlink or gave the wrong error: %v", err)
			}
			if files, err := ReadWebSurfaceFiles(surface, root); err == nil || files != nil {
				t.Fatalf("load accepted symlink: %v, %v", files, err)
			}
		})
	}
}

func TestWebSurfacePayloadUsesStaticResources(t *testing.T) {
	root := t.TempDir()
	item := WebSurfaceItem{ID: "summary", Name: "Summary", Dir: "dist"}
	writeSurfaceFixture(t, root, "dist/index.html", `<main>Summary</main><script src="app.js"></script>`)
	writeSurfaceFixture(t, root, "dist/app.js", `document.querySelector("main").className = "ready"`)
	writeSurfaceFixture(t, root, "dist/private.txt", "plain unreferenced bytes")
	payload, err := ReadWebSurfacePayload(item, root)
	if err != nil || payload.Entry != "index.html" || len(payload.Resources.Scripts) != 1 || len(payload.Assets) != 0 {
		t.Fatalf("payload: %+v, %v", payload, err)
	}
	writeSurfaceFixture(t, root, "dist/app.js", `persona.actions.approve()`)
	_, err = ReadWebSurfacePayload(item, root)
	requireWebError(t, err, "static_bridge", "dist/app.js")
	writeSurfaceFixture(t, root, "dist/app.js", `import "../shared/app.js";`)
	_, err = ReadWebSurfacePayload(item, root)
	requireWebError(t, err, "cross_bundle", "dist/app.js")
}

func TestWebSurfaceRejectsPathTraversal(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "package")
	writeSurfaceFixture(t, root, "reports/index.html", "<p>Local report</p>")
	writeSurfaceFixture(t, area, "outside/index.html", "<p>Outside report</p>")
	for _, dir := range []string{"../outside", "reports/../reports", "reports/../../outside", filepath.Join(area, "outside")} {
		item := WebSurfaceItem{ID: "summary", Name: "Summary", Dir: dir}
		if _, err := ReadWebSurfaceFiles(item, root); err == nil {
			t.Errorf("read path %q", dir)
		}
	}
}

func writeSurfaceFixture(t *testing.T, dir, name, body string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
