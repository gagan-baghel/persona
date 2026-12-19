package extension

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// promptSection is a valid prompt_sections item of example-notes (id notes, zh-Hans and en files), changed by change.
func promptSection(change func(it map[string]any)) map[string]any {
	it := map[string]any{
		"id":    "notes",
		"files": map[string]any{"zh-Hans": "assistant/notes.md", "en": "assistant/notes.en.md"},
	}
	if change != nil {
		change(it)
	}
	return it
}

// promptSectionsManifest is the example manifest (its connector and runtime included) carrying the given sections and,
// when tools is non-nil, the given mcp_tools alongside them.
func promptSectionsManifest(t *testing.T, sections []map[string]any, tools []map[string]any) []byte {
	t.Helper()
	return with(t, func(m map[string]any) {
		c := m["contributes"].(map[string]any)
		if tools != nil {
			c["mcp_tools"] = tools
		}
		c["prompt_sections"] = sections
	})
}

// The point is registered as a declarative version-1 point (no RPC program) and has a catalog item type for market
// signature field validation; the generated wire type carries the named PromptSectionContributionID.
func TestPromptSectionPoints(t *testing.T) {
	p := Points["prompt_sections"]
	if p.Name != "prompt_sections" || p.Namespace != "prompt_sections" || p.Version != 1 || p.NeedsRPC || p.NeedsHTTP {
		t.Fatalf("prompt_sections point: %+v", p)
	}
	if catalogItemTypes["prompt_sections"] == nil {
		t.Fatal("prompt_sections missing from catalogItemTypes")
	}
	raw := promptSectionsManifest(t,
		[]map[string]any{promptSection(func(it map[string]any) { it["tools"] = []string{"examplenotes_find"} })},
		[]map[string]any{mcpTool(nil)})
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	sections := m.PromptSections()
	if len(sections) != 1 {
		t.Fatalf("want 1 section, got %d: %+v", len(sections), sections)
	}
	s := sections[0]
	if string(s.ID) != "notes" {
		t.Fatalf("id = %q", s.ID)
	}
	if s.Files["en"] != "assistant/notes.en.md" || s.Files["zh-Hans"] != "assistant/notes.md" || s.Files["ja"] != "" {
		t.Fatalf("files: %+v", s.Files)
	}
	if !slices.Equal(s.Tools, []wire.MCPToolName{"examplenotes_find"}) {
		t.Fatalf("tools: %+v", s.Tools)
	}
	if got := m.Contributions(); !slices.Equal(got["prompt_sections"], []string{"notes"}) {
		t.Fatalf("contributions: %+v", got)
	}
	if (&Manifest{}).PromptSections() != nil {
		t.Error("a nil/empty manifest has no sections")
	}
}

// What a section may be: the hub's Parse and the SDK's JSON Schema agree on shape; rules that read the rest of the
// manifest or the package files are hub-only.
func TestPromptSectionRefusals(t *testing.T) {
	section := func(change func(it map[string]any)) []map[string]any {
		return []map[string]any{promptSection(change)}
	}
	four := []map[string]any{
		promptSection(nil),
		promptSection(func(it map[string]any) { it["id"] = "b" }),
		promptSection(func(it map[string]any) { it["id"] = "c" }),
		promptSection(func(it map[string]any) { it["id"] = "d" }),
	}
	for _, c := range []struct {
		name     string
		sections []map[string]any
		tools    []map[string]any
		hubOK    bool
		schemaOK bool
		wantErr  string
	}{
		{"plain", section(nil), nil, true, true, ""},
		{"three sections", []map[string]any{
			promptSection(nil),
			promptSection(func(it map[string]any) { it["id"] = "b" }),
			promptSection(func(it map[string]any) { it["id"] = "c" }),
		}, nil, true, true, ""},
		{"a section in Japanese and English", section(func(it map[string]any) {
			it["files"] = map[string]any{"ja": "a.ja.md", "en": "a.md"}
		}), nil, true, true, ""},
		{"a section for its tool", section(func(it map[string]any) {
			it["tools"] = []string{"examplenotes_find"}
		}), []map[string]any{mcpTool(nil)}, true, true, ""},
		{"a declarative-only section", section(nil), nil, true, true, ""},

		{"a bad section id", section(func(it map[string]any) { it["id"] = "Notes!" }), nil, false, false, "prompt_sections id"},
		{"a 33-character id", section(func(it map[string]any) { it["id"] = "a" + strings.Repeat("b", 32) }), nil, false, false, "prompt_sections id"},
		{"no files", section(func(it map[string]any) { delete(it, "files") }), nil, false, false, "files"},
		{"no files named", section(func(it map[string]any) { it["files"] = map[string]any{} }), nil, false, false, "files"},
		{"only Japanese", section(func(it map[string]any) { it["files"] = map[string]any{"ja": "a.ja.md"} }), nil, false, true, "zh-Hans or en"},
		{"not a language", section(func(it map[string]any) {
			it["files"] = map[string]any{"en": "a.md", "English": "b.md"}
		}), nil, false, false, "not a language"},
		{"not markdown", section(func(it map[string]any) { it["files"] = map[string]any{"en": "a.txt"} }), nil, false, false, ".md"},
		{"out of the package", section(func(it map[string]any) { it["files"] = map[string]any{"en": "../a.md"} }), nil, false, true, "inside the package"},
		{"an absolute path", section(func(it map[string]any) { it["files"] = map[string]any{"en": "/tmp/a.md"} }), nil, false, true, "inside the package"},
		{"a tool it does not have", section(func(it map[string]any) {
			it["tools"] = []string{"examplenotes_save"}
		}), []map[string]any{mcpTool(nil)}, false, true, "not in this extension's mcp_tools"},
		{"a tool without mcp_tools", section(func(it map[string]any) {
			it["tools"] = []string{"examplenotes_find"}
		}), nil, false, true, "not in this extension's mcp_tools"},
		{"a tool twice", section(func(it map[string]any) {
			it["tools"] = []string{"examplenotes_find", "examplenotes_find"}
		}), []map[string]any{mcpTool(nil)}, false, false, "a tool's name, once"},
		{"no tools named", section(func(it map[string]any) { it["tools"] = []string{} }), []map[string]any{mcpTool(nil)}, false, false, "at least one"},
		{"four sections", four, nil, false, false, "at most 3"},
		{"an unknown section field", section(func(it map[string]any) { it["template"] = "x.tmpl" }), nil, false, false, "unknown field"},
		{"no sections", []map[string]any{}, nil, false, false, "empty"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw := promptSectionsManifest(t, c.sections, c.tools)
			_, hubErr := Parse(raw)
			if (hubErr == nil) != c.hubOK {
				t.Errorf("hub: want valid=%v, got %v: %v", c.hubOK, hubErr != nil, hubErr)
			}
			schemaErr := wire.ValidateJSON("Manifest", raw)
			if (schemaErr == nil) != c.schemaOK {
				t.Errorf("schema: want valid=%v, got %v", c.schemaOK, schemaErr)
			}
			if !c.hubOK && c.wantErr != "" && (hubErr == nil || !strings.Contains(hubErr.Error(), c.wantErr)) {
				t.Errorf("hub error want containing %q, got %v", c.wantErr, hubErr)
			}
		})
	}
}

// A prompt_sections-only manifest needs no runtime or program: the point is declarative.
func TestPromptSectionDeclarativeWithoutProgram(t *testing.T) {
	raw := with(t, func(m map[string]any) {
		delete(m, "runtime")
		delete(m, "activation_events")
		delete(m, "engines")
		m["contributes"] = map[string]any{"prompt_sections": []any{promptSection(nil)}}
	})
	if _, err := Parse(raw); err != nil {
		t.Fatalf("declarative prompt sections must parse without a program: %v", err)
	}
}

// The package files behind a section are checked at preview: present and within the limits, or refused with the
// reason the install page shows.
func TestPromptSectionFiles(t *testing.T) {
	write := func(t *testing.T, root, name string, data []byte) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := Parse(promptSectionsManifest(t, []map[string]any{promptSection(nil)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		setup  func(t *testing.T, root string)
		wantIn string // "" passes
	}{
		{"both files", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte("# 笔记\n"))
			write(t, root, "assistant/notes.en.md", []byte(strings.Repeat("a", PromptSectionMost)))
		}, ""},
		{"one missing", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte("x"))
		}, "assistant/notes.en.md: not in the package"},
		{"too large", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte("x"))
			write(t, root, "assistant/notes.en.md", []byte(strings.Repeat("a", PromptSectionMost+1)))
		}, "larger than 6 KB"},
		{"not UTF-8", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte{0xff, 0xfe})
			write(t, root, "assistant/notes.en.md", []byte("x"))
		}, "not UTF-8"},
		{"a directory", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte("x"))
			if err := os.MkdirAll(filepath.Join(root, "assistant", "notes.en.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "not a regular file"},
		{"a link out of the package", func(t *testing.T, root string) {
			write(t, root, "assistant/notes.md", []byte("x"))
			outsideDir := t.TempDir()
			outside := filepath.Join(outsideDir, "secret.md")
			write(t, outsideDir, "secret.md", []byte("x"))
			if err := os.Symlink(outside, filepath.Join(root, "assistant", "notes.en.md")); err != nil {
				t.Fatal(err)
			}
		}, "leads out of the package"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			c.setup(t, root)
			err := checkPromptSectionFiles(m, root)
			if c.wantIn == "" && err != nil {
				t.Errorf("want pass, got %v", err)
			}
			if c.wantIn != "" && (err == nil || !strings.Contains(err.Error(), c.wantIn)) {
				t.Errorf("want error containing %q, got %v", c.wantIn, err)
			}
		})
	}
}

// A real directory package with no runtime and three language files passes preview and install and lists the
// prompt_sections line; a package missing a section file fails preview through the same check.
func TestPromptSectionRegistryPreview(t *testing.T) {
	ctx := t.Context()
	r, _, _ := newTestRegistry(t)

	writeSectionPackage := func(t *testing.T, dir string, files map[string]string) {
		t.Helper()
		manifest := map[string]any{
			"manifest_version": 1,
			"id":               "prompt-notes",
			"name":             "Prompt Notes",
			"version":          "1.0.0",
			"contributes": map[string]any{"prompt_sections": []any{
				map[string]any{"id": "notes", "files": map[string]any{
					"zh-Hans": "assistant/notes.md",
					"en":      "assistant/notes.en.md",
					"ja":      "assistant/notes.ja.md",
				}},
			}},
		}
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		for name, text := range files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	dir := t.TempDir()
	writeSectionPackage(t, dir, map[string]string{
		"assistant/notes.md":    "# 笔记\n",
		"assistant/notes.en.md": "# Notes\n",
		"assistant/notes.ja.md": "# ノート\n",
	})
	pv, err := r.Preview(ctx, "dir:"+dir, "")
	if err != nil {
		t.Fatalf("declarative section package must pass preview: %v", err)
	}
	if !slices.ContainsFunc(pv.Permissions, func(l PermissionLine) bool { return l.Key == "prompt_sections" }) {
		t.Fatalf("preview must list the prompt_sections line: %+v", pv.Permissions)
	}
	if _, err := r.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatalf("install declarative section package: %v", err)
	}

	missing := t.TempDir()
	writeSectionPackage(t, missing, map[string]string{
		"assistant/notes.md": "# 笔记\n",
	})
	if _, err := r.Preview(ctx, "dir:"+missing, ""); err == nil ||
		!strings.Contains(err.Error(), "assistant/notes.en.md: not in the package") {
		t.Fatalf("a missing section file must fail preview, got %v", err)
	}
}

// The install page shows one prompt_sections line in every supported language with the slice's exact strings, placed
// right after the mcp_tools lines; a manifest without sections shows no such line.
func TestPromptSectionExplain(t *testing.T) {
	exact := map[i18n.Lang][2]string{
		i18n.En:     {"Add to your assistant's instructions", "While it is on, a few short notes from it go into what your assistant reads"},
		i18n.ZhHans: {"补充助手的说明", "它开着的时候，会把几段简短的说明加进助手读的内容"},
		i18n.Ja:     {"アシスタントの指示に追加", "オンの間、短いメモがいくつかアシスタントの読む内容に加わります"},
	}
	m, err := Parse(promptSectionsManifest(t,
		[]map[string]any{promptSection(func(it map[string]any) { it["tools"] = []string{"examplenotes_find"} })},
		[]map[string]any{mcpTool(nil)}))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		lines := ExplainIn(l, m)
		idx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "prompt_sections" })
		if idx < 0 {
			t.Fatalf("%s: no prompt_sections line in %+v", l, lines)
		}
		line := lines[idx]
		if want := i18n.T(l, "extension-permissions.prompt_sections_title"); line.Title != want {
			t.Errorf("%s: title = %q, catalog = %q", l, line.Title, want)
		}
		if want := i18n.T(l, "extension-permissions.prompt_sections_detail"); line.Detail != want {
			t.Errorf("%s: detail = %q, catalog = %q", l, line.Detail, want)
		}
		if line.Title != exact[l][0] || line.Detail != exact[l][1] {
			t.Errorf("%s: the line drifted from this slice's pinned strings:\n got title=%q detail=%q\nwant title=%q detail=%q",
				l, line.Title, line.Detail, exact[l][0], exact[l][1])
		}
		toolIdx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "mcp_tools" })
		if toolIdx < 0 || idx <= toolIdx {
			t.Errorf("%s: prompt_sections line must follow the mcp_tools lines (mcp_tools=%d prompt=%d)", l, toolIdx, idx)
		}
	}

	none, err := Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(ExplainIn(i18n.En, none), func(l PermissionLine) bool { return l.Key == "prompt_sections" }) {
		t.Error("a manifest without prompt_sections must not show the line")
	}
}

// Prompt sections are shown, not agreed to: adding them leaves the digest, the upgrade-added lines and the
// MorePermissions answer exactly as the manifest without them.
func TestPromptSectionNotConsented(t *testing.T) {
	none, err := Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	withSections, err := Parse(promptSectionsManifest(t, []map[string]any{promptSection(nil)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if Digest(withSections) != Digest(none) {
		t.Error("the digest must be identical with and without prompt_sections")
	}
	if lines := AddedIn(i18n.En, none, withSections); len(lines) != 0 {
		t.Errorf("sections add no upgrade permission lines: %+v", lines)
	}
	if MorePermissions(&Extension{Full: none, Record: Record{Granted: none.Permissions}}, withSections) {
		t.Error("sections must not make an upgrade ask for more permissions")
	}
}
