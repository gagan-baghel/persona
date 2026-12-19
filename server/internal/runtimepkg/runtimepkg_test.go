package runtimepkg

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The same vector as integrations/runtime-sdk/test/loader.test.js: the loader and personad must hash alike.
func TestHashVector(t *testing.T) {
	got := Hash([]File{{Path: "b/c.js", Data: []byte("y")}, {Path: "a.js", Data: []byte("x")}})
	if want := "d6f3031b914b7e5243281ea484c24fc9ef36488a09bf7fe78df53a1101f06b8f"; got != want {
		t.Fatalf("hash %s, want %s", got, want)
	}
}

func TestValidPath(t *testing.T) {
	for p, ok := range map[string]bool{"dsh/lib/a.js": true, "a.js": true, "": false, "/etc/x": false, "../x.js": false,
		"a/../b.js": false, "a//b.js": false, "a\\b.js": false, "./a.js": false} {
		if ValidPath(p) != ok {
			t.Errorf("ValidPath(%q) = %v", p, !ok)
		}
	}
}

func TestLoadOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(OverrideEnv, dir)
	if p, err := Load("persona-dsh-runtime"); p != nil || err != nil {
		t.Fatalf("no package there: %v %v", p, err)
	}
	root := filepath.Join(dir, "persona-dsh-runtime")
	for path, data := range map[string]string{"dsh/lib/a.js": "x", "runtime-sdk/index.js": "y"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Load("persona-dsh-runtime")
	if err != nil || p == nil {
		t.Fatalf("load: %v %v", p, err)
	}
	if len(p.Files) != 2 || p.Files[0].Path != "dsh/lib/a.js" || p.Hash != Hash(p.Files) {
		t.Fatalf("package %+v", p)
	}
	if _, err := Load("../x"); err == nil {
		t.Fatal("a bad name loaded")
	}
}

// The generator copies what the patterns say, and fails when one matches nothing.
func TestGenerate(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	cmd := map[string]string{"dsh/package.json": "{}", "dsh/lib/a.js": "a", "dsh/lib/b.txt": "no", "runtime-sdk/package.json": "{}",
		"runtime-sdk/index.js": "i", "runtime-sdk/lib/r.js": "r", "dsh/test/t.js": "no",
		"pi/package.json": "{}", "pi/index.js": "x", "pi/companion.mjs": "c", "pi/lib/pi.js": "p", "pi/e2e/run.mjs": "no",
		"antigravity/package.json": "{}", "antigravity/companion.mjs": "c", "antigravity/desktop.mjs": "d", "antigravity/mcp-proxy.mjs": "m", "antigravity/media-guard.mjs": "g", "antigravity/lib/runtime.js": "a", "antigravity/install.mjs": "no", "antigravity/test/map.test.js": "no",
		"opencode/package.json": "{}", "opencode/index.js": "x", "opencode/companion.mjs": "c", "opencode/lib/companion.js": "o", "opencode/install.mjs": "no", "opencode/test/companion.test.js": "no",
		"kiro/package.json": "{}", "kiro/companion.mjs": "c", "kiro/lib/runtime.js": "k", "kiro/README.md": "no", "kiro/test/runtime.test.js": "no",
		"paseo/package.json": "{}", "paseo/bridge.mjs": "b", "paseo/lib/bridge.js": "l", "paseo/test/bridge.test.js": "no",
		"claude-code-plugin/.claude-plugin/plugin.json": "{}", "claude-code-plugin/hooks/hooks.json": "{}",
		"claude-code-plugin/hooks/register.ts": "r", "claude-code-plugin/hooks/register.test.ts": "no",
		"claude-code-plugin/test/fixture.json": "no", "claude-code-plugin/node_modules/x/index.js": "no",
		"claude-code-plugin/.gitignore": "no", "claude-code-plugin/README.md": "doc"}
	for path, data := range cmd {
		_ = os.MkdirAll(filepath.Join(src, filepath.Dir(path)), 0o755)
		if err := os.WriteFile(filepath.Join(src, path), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// What an earlier run left: a tree of the layout before parts and a part no package takes now. README.md stays.
	for _, stale := range []string{"persona-dsh-runtime/dsh/lib/a.js", "dsh-0000000000000000.tar.gz", "README.md"} {
		_ = os.MkdirAll(filepath.Join(out, filepath.Dir(stale)), 0o755)
		if err := os.WriteFile(filepath.Join(out, stale), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Generate(src, out)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, f := range files["persona-dsh-runtime"] {
		got = append(got, f.Path)
	}
	want := []string{"dsh/package.json", "dsh/lib/a.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("copied %v, want %v", got, want)
	}
	// One part per directory: the six packages that take runtime-sdk share one blob. The stale files are gone.
	parts, _ := filepath.Glob(filepath.Join(out, "*"+partSuffix))
	if entries, _ := os.ReadDir(out); len(parts) != 8 || len(entries) != 10 || string(mustRead(t, filepath.Join(out, "README.md"))) != "old" {
		t.Fatalf("wrote %d parts, %d entries", len(parts), len(entries))
	}
	for _, part := range parts {
		zr, err := gzip.NewReader(bytes.NewReader(mustRead(t, part)))
		if err != nil || zr.Name != "" || zr.ModTime.Unix() > 0 {
			t.Fatalf("%s: gzip header %v", part, err)
		}
	}
	again := t.TempDir()
	if _, err := Generate(src, again); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(parts, filepath.Join(out, indexFile)) {
		name = filepath.Base(name)
		if !bytes.Equal(mustRead(t, filepath.Join(out, name)), mustRead(t, filepath.Join(again, name))) {
			t.Fatalf("%s differs between two runs", name)
		}
	}
	// Loading one package unpacks its own parts only.
	d := &dist{fsys: os.DirFS(out), root: "."}
	p, err := d.load("persona-dsh-runtime")
	if err != nil || p == nil || p.Hash != Hash(files["persona-dsh-runtime"]) || len(p.Files) != 5 {
		t.Fatalf("load: %+v %v", p, err)
	}
	for part, dp := range d.parts {
		if unpacked := dp.files != nil; unpacked != (strings.HasPrefix(part, "dsh-") || strings.HasPrefix(part, "runtime-sdk-")) {
			t.Fatalf("%s unpacked: %v", part, unpacked)
		}
	}
	got = got[:0]
	for _, f := range files["persona-pi-runtime"] {
		got = append(got, f.Path)
	}
	want = []string{"pi/package.json", "pi/index.js", "pi/companion.mjs", "pi/lib/pi.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pi copied %v, want %v", got, want)
	}
	got = got[:0]
	for _, f := range files["persona-antigravity-runtime"] {
		got = append(got, f.Path)
	}
	want = []string{"antigravity/package.json", "antigravity/companion.mjs", "antigravity/desktop.mjs", "antigravity/mcp-proxy.mjs", "antigravity/media-guard.mjs", "antigravity/lib/runtime.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("antigravity copied %v, want %v", got, want)
	}
	got = got[:0]
	for _, f := range files["persona-opencode-runtime"] {
		got = append(got, f.Path)
	}
	want = []string{"opencode/package.json", "opencode/index.js", "opencode/companion.mjs", "opencode/lib/companion.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("opencode copied %v, want %v", got, want)
	}
	got = got[:0]
	for _, f := range files["persona-kiro-runtime"] {
		got = append(got, f.Path)
	}
	want = []string{"kiro/package.json", "kiro/companion.mjs", "kiro/lib/runtime.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kiro copied %v, want %v", got, want)
	}
	got = got[:0]
	for _, f := range files["persona-paseo-runtime"] {
		got = append(got, f.Path)
	}
	want = []string{"paseo/package.json", "paseo/bridge.mjs", "paseo/lib/bridge.js", "runtime-sdk/package.json", "runtime-sdk/index.js", "runtime-sdk/lib/r.js"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paseo copied %v, want %v", got, want)
	}
	// An asset's "/**" takes the directory's files, without tests, dependencies and hidden files.
	got = got[:0]
	for _, f := range files[ClaudeCodePlugin] {
		got = append(got, f.Path)
	}
	if want = []string{"claude-code-plugin/.claude-plugin/plugin.json", "claude-code-plugin/README.md",
		"claude-code-plugin/hooks/hooks.json", "claude-code-plugin/hooks/register.ts"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("claude-code-plugin copied %v, want %v", got, want)
	}
	_ = os.Remove(filepath.Join(src, "runtime-sdk", "index.js"))
	if _, err := Generate(src, out); err == nil || !strings.Contains(err.Error(), "matches no file") {
		t.Fatalf("a missing file: %v", err)
	}
	_ = os.WriteFile(filepath.Join(src, "runtime-sdk", "index.js"), []byte("i"), 0o644)
	_ = os.RemoveAll(filepath.Join(src, "claude-code-plugin"))
	if _, err := Generate(src, out); err == nil || !strings.Contains(err.Error(), "matches no file") {
		t.Fatalf("a missing asset directory: %v", err)
	}
}

// The loader's list (integrations/runtime-sdk/lib/package.js) is this one: otherwise every hello looks like another
// version.
func TestPackagesMatchTheLoader(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "integrations", "runtime-sdk", "lib", "package.js"))
	if err != nil {
		t.Skipf("no integrations checkout beside server/: %v", err)
	}
	block := regexp.MustCompile(`(?s)export const PACKAGES = (?:addPackageAliases\()?\{(.*?)\n\}`).FindSubmatch(src)
	if block == nil {
		t.Fatal("PACKAGES not found in package.js")
	}
	js := map[string][]string{}
	for _, m := range regexp.MustCompile(`'([^']+)':\s*\[([^\]]*)\]`).FindAllSubmatch(block[1], -1) {
		var list []string
		for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllSubmatch(m[2], -1) {
			list = append(list, string(q[1]))
		}
		js[string(m[1])] = list
	}
	if !reflect.DeepEqual(js, Packages) {
		t.Fatalf("package.js PACKAGES %v, runtimepkg.Packages %v", js, Packages)
	}
}

// generateIntegrations runs Generate on the packages as committed in integrations/ into a temporary directory.
func generateIntegrations(t *testing.T) (map[string][]File, string) {
	t.Helper()
	src := filepath.Join("..", "..", "..", "integrations")
	if _, err := os.Stat(filepath.Join(src, "runtime-sdk", "package.json")); err != nil {
		t.Skipf("no integrations checkout beside server/: %v", err)
	}
	out := t.TempDir()
	files, err := Generate(src, out)
	if err != nil {
		t.Fatal(err)
	}
	return files, out
}

// The packages as committed in integrations/: each unpacks with exactly the files and hash of its sources, and stays
// under MaxSize, the bound every package is offered and fetched within.
func TestGeneratedPackages(t *testing.T) {
	files, out := generateIntegrations(t)
	d := &dist{fsys: os.DirFS(out), root: "."}
	for name, want := range files {
		p, err := d.load(name)
		if err != nil || p == nil {
			t.Fatalf("%s: %v %v", name, p, err)
		}
		want = append([]File(nil), want...)
		sort.Slice(want, func(i, j int) bool { return want[i].Path < want[j].Path })
		if !reflect.DeepEqual(p.Files, want) || p.Hash != Hash(want) {
			t.Fatalf("%s: unpacked files or hash differ from integrations/", name)
		}
		if name == "persona-antigravity-runtime" {
			for _, path := range []string{"antigravity/lib/models.js", "antigravity/lib/provider.js"} {
				if !slices.ContainsFunc(p.Files, func(f File) bool { return f.Path == path }) {
					t.Errorf("%s: model discovery module %s is missing", name, path)
				}
			}
		}
		size := 0
		for _, f := range p.Files {
			size += len(f.Data)
		}
		if size > MaxSize {
			t.Fatalf("%s: %d files, %d bytes (MaxSize %d)", name, len(p.Files), size, MaxSize)
		}
	}
}

func sha256FileHex(t *testing.T, path string) string {
	t.Helper()
	sum := sha256.Sum256(mustRead(t, path))
	return hex.EncodeToString(sum[:])
}

// TestAntigravityBuildManifestSync verifies that integrations/antigravity sources and their compiled
// lib/*.js outputs match .build-manifest.json without requiring Node or npm in pure-Go test runs.
func TestAntigravityBuildManifestSync(t *testing.T) {
	integrationsDir := filepath.Join("..", "..", "..", "integrations")
	if _, err := os.Stat(filepath.Join(integrationsDir, "runtime-sdk", "package.json")); err != nil {
		t.Skipf("no integrations checkout beside server/: %v", err)
	}
	pkgRoot := filepath.Join(integrationsDir, "antigravity")
	manifestData, err := os.ReadFile(filepath.Join(pkgRoot, ".build-manifest.json"))
	if err != nil {
		t.Fatalf("read .build-manifest.json: %v", err)
	}
	var manifest struct {
		Version           int               `json:"version"`
		TSConfigSHA256    string            `json:"tsconfigSha256"`
		BuildScriptSHA256 string            `json:"buildScriptSha256"`
		TypeDeclarations  map[string]string `json:"typeDeclarations"`
		Files             map[string]struct {
			SrcSHA256 string `json:"srcSha256"`
			Out       string `json:"out"`
			OutSHA256 string `json:"outSha256"`
		} `json:"files"`
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("parse .build-manifest.json: %v", err)
	}
	if manifest.Version != 1 {
		t.Fatalf("manifest version = %d, want 1", manifest.Version)
	}
	if manifest.TypeDeclarations == nil {
		t.Fatalf("missing typeDeclarations map in .build-manifest.json (run cd integrations/antigravity && npm run build)")
	}
	if got := sha256FileHex(t, filepath.Join(pkgRoot, "tsconfig.json")); got != manifest.TSConfigSHA256 {
		t.Fatalf("tsconfig.json hash mismatch: got %s, manifest %s (run cd integrations/antigravity && npm run build)", got, manifest.TSConfigSHA256)
	}
	if got := sha256FileHex(t, filepath.Join(pkgRoot, "scripts", "build.mjs")); got != manifest.BuildScriptSHA256 {
		t.Fatalf("scripts/build.mjs hash mismatch: got %s, manifest %s (run cd integrations/antigravity && npm run build)", got, manifest.BuildScriptSHA256)
	}

	srcRoot := filepath.Join(pkgRoot, "src")
	var sources []string
	var typeDecls []string
	err = filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".d.ts") {
			typeDecls = append(typeDecls, rel)
			return nil
		}
		if ext := filepath.Ext(d.Name()); ext != ".ts" && ext != ".js" {
			return nil
		}
		if strings.Contains(rel, "/") {
			t.Errorf("unsupported nested source src/%s (expected a file directly under src/)", rel)
			return nil
		}
		sources = append(sources, d.Name())
		return nil
	})
	if err != nil {
		t.Fatalf("walk src/: %v", err)
	}
	sort.Strings(sources)
	sort.Strings(typeDecls)

	seenDecls := make(map[string]bool, len(typeDecls))
	for _, rel := range typeDecls {
		declKey := "src/" + rel
		seenDecls[declKey] = true
		wantHash, ok := manifest.TypeDeclarations[declKey]
		if !ok {
			t.Errorf("%s is missing from .build-manifest.json typeDeclarations (run cd integrations/antigravity && npm run build)", declKey)
			continue
		}
		if got := sha256FileHex(t, filepath.Join(pkgRoot, filepath.FromSlash(declKey))); got != wantHash {
			t.Errorf("%s hash mismatch: modified after build (run cd integrations/antigravity && npm run build)", declKey)
		}
	}
	for key := range manifest.TypeDeclarations {
		if !seenDecls[key] {
			t.Errorf(".build-manifest.json typeDeclarations lists missing declaration %s", key)
		}
	}

	seenKeys := make(map[string]bool, len(sources))
	seenOutputs := make(map[string]bool, len(sources))
	for _, name := range sources {
		srcKey := "src/" + name
		seenKeys[srcKey] = true
		entry, ok := manifest.Files[srcKey]
		if !ok {
			t.Errorf("%s is missing from .build-manifest.json (run cd integrations/antigravity && npm run build)", srcKey)
			continue
		}
		wantOut := "lib/" + strings.TrimSuffix(name, filepath.Ext(name)) + ".js"
		if seenOutputs[wantOut] {
			t.Errorf("multiple sources build to %s", wantOut)
		}
		seenOutputs[wantOut] = true
		if entry.Out != wantOut {
			t.Errorf("%s maps to %q, want %q", srcKey, entry.Out, wantOut)
			continue
		}
		if got := sha256FileHex(t, filepath.Join(pkgRoot, filepath.FromSlash(srcKey))); got != entry.SrcSHA256 {
			t.Errorf("%s hash mismatch: modified after build (run cd integrations/antigravity && npm run build)", srcKey)
		}
		if got := sha256FileHex(t, filepath.Join(pkgRoot, filepath.FromSlash(entry.Out))); got != entry.OutSHA256 {
			t.Errorf("%s hash mismatch against .build-manifest.json (hand-edited or stale; run cd integrations/antigravity && npm run build)", entry.Out)
		}
	}
	for key := range manifest.Files {
		if !seenKeys[key] {
			t.Errorf(".build-manifest.json lists missing source %s", key)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDistEmbeddedNames(t *testing.T) {
	t.Run("empty dist returns nil", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("Generated\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d := &dist{fsys: os.DirFS(dir), root: "."}
		if got := d.embeddedNames(); got != nil {
			t.Fatalf("empty dist embeddedNames() = %v, want nil", got)
		}
	})

	t.Run("index with empty parts returns nil", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(`{"persona-antigravity-runtime":[]}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d := &dist{fsys: os.DirFS(dir), root: "."}
		if got := d.embeddedNames(); got != nil {
			t.Fatalf("empty-part index embeddedNames() = %v, want nil", got)
		}
	})

	t.Run("populated dist returns sorted package names without unpacking", func(t *testing.T) {
		dir := t.TempDir()
		index := `{"persona-pi-runtime":["pi-0123456789abcdef.tar.gz"],"persona-antigravity-runtime":["antigravity-0123456789abcdef.tar.gz"]}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(index), 0o644); err != nil {
			t.Fatal(err)
		}
		d := &dist{fsys: os.DirFS(dir), root: "."}
		got := d.embeddedNames()
		want := []string{"persona-antigravity-runtime", "persona-pi-runtime"}
		if !slices.Equal(got, want) {
			t.Fatalf("embeddedNames() = %v, want %v", got, want)
		}
	})
}
