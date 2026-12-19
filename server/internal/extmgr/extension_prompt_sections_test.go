package extmgr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The rendered prompt_sections of enabled extensions (docs/extensions/extensions.md "Assistant prompt sections
// (`prompt_sections`, #13401)"): the three language goldens pin the wrapper and the owner-language provenance, and
// the other cases pin the absence bytes, cleaning, the language fallback, the tools switch gate, the memory_sources
// exclusion and the 24 KB total budget.

// promptSectionGoldenManifest is the example-notes fixture the goldens pin: name "Example notes", with zh-Hans and
// ja package translations of the name and one section "notes" with an en, zh-Hans and ja file of two short sentences.
const promptSectionGoldenManifest = `{
  "manifest_version": 1,
  "id": "example-notes",
  "name": "Example notes",
  "version": "1.0.0",
  "contributes": {"prompt_sections": [
    {"id": "notes", "files": {
      "en": "assistant/notes.en.md",
      "zh-Hans": "assistant/notes.zh-Hans.md",
      "ja": "assistant/notes.ja.md"}}]}
}`

// writePromptSectionGoldenPackage writes the golden fixture package under dir (the manifest via declarativePackage's
// shape, then the l10n and section files).
func writePromptSectionGoldenPackage(t *testing.T, dir string) {
	t.Helper()
	mustWrite(t, filepath.Join(dir, extension.ManifestFile), promptSectionGoldenManifest)
	mustWrite(t, filepath.Join(dir, extension.L10nDir, "zh-Hans.json"), `{"name": "示例笔记"}`+"\n")
	mustWrite(t, filepath.Join(dir, extension.L10nDir, "ja.json"), `{"name": "サンプルノート"}`+"\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.en.md"),
		"Short reminders from Example notes.\nKeep each reminder to one line.\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.zh-Hans.md"),
		"这里是示例笔记的简短说明。\n每条提醒保持一行。\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.ja.md"),
		"サンプルノートの短いメモがここに表示されます。\n各リマインダーは一行にまとめてください。\n")
}

// TestPromptSectionGolden renders the example-notes section in en, zh-Hans and ja and pins each result to
// testdata/prompts/extension_section.<lang>.golden (UPDATE_GOLDEN=1 writes them). The goldens show the plugin comment,
// the provenance line in the owner's language naming the localized extension, and that language's file body.
func TestPromptSectionGolden(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx := context.Background()
	dir := declarativePackage(t, promptSectionGoldenManifest)
	writePromptSectionGoldenPackage(t, dir)
	installForTest(t, h, dir)

	cases := []struct {
		lang        i18n.Lang
		provenance  string
		bodySnippet string
	}{
		{i18n.En, "From the extension “Example notes” the user installed:", "Short reminders from Example notes."},
		{i18n.ZhHans, "以下来自用户安装的扩展「示例笔记」：", "这里是示例笔记的简短说明。"},
		{i18n.Ja, "ユーザーがインストールした拡張機能「サンプルノート」より：", "サンプルノートの短いメモがここに表示されます。"},
	}
	for _, c := range cases {
		t.Run(string(c.lang), func(t *testing.T) {
			h.opts.Lang = func() i18n.Lang { return c.lang }
			got := h.extensions.extensionInstructions(ctx, "")
			golden(t, "extension_section."+string(c.lang), got)
			if !strings.HasPrefix(got, "\n\n<!-- plugin example-notes section notes -->\n") {
				t.Fatalf("the block must start with the separator and the wrapper comment:\n%q", got)
			}
			if !strings.Contains(got, c.provenance) {
				t.Errorf("missing %s provenance line %q in:\n%s", c.lang, c.provenance, got)
			}
			if !strings.Contains(got, c.bodySnippet) {
				t.Errorf("missing %s body %q in:\n%s", c.lang, c.bodySnippet, got)
			}
			if strings.Count(got, "<!--") != 1 {
				t.Errorf("the cleaned body must not add comment openers; got %d comment openers:\n%s", strings.Count(got, "<!--"), got)
			}
		})
	}
}

// TestPromptSectionAbsent pins the byte-identical absence: with no extension installed the render is empty; with the
// extension disabled, and with the prompt_sections/notes contribution switched off while the extension stays enabled,
// the render is exactly that same empty string.
func TestPromptSectionAbsent(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	wantAbsent := h.extensions.extensionInstructions(ctx, "") // no extension installed

	dir := declarativePackage(t, promptSectionGoldenManifest)
	writePromptSectionGoldenPackage(t, dir)
	installForTest(t, h, dir)
	if got := h.extensions.extensionInstructions(ctx, ""); !strings.Contains(got, "<!-- plugin example-notes section notes -->") {
		t.Fatalf("the section must render while the extension and contribution are on:\n%q", got)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/example-notes/-/enabled", master, `{"enabled":false}`); code != 200 {
		t.Fatalf("disable the extension: %d %v", code, out)
	}
	if got := h.extensions.extensionInstructions(ctx, ""); got != wantAbsent {
		t.Fatalf("with the extension disabled the output must equal the no-extension output\n--- got ---\n%q\n--- want ---\n%q", got, wantAbsent)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/example-notes/-/enabled", master, `{"enabled":true}`); code != 200 {
		t.Fatalf("re-enable the extension: %d %v", code, out)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/example-notes/-/contributions/prompt_sections/notes", master, `{"enabled":false}`); code != 200 {
		t.Fatalf("switch the section contribution off: %d %v", code, out)
	}
	if got := h.extensions.extensionInstructions(ctx, ""); got != wantAbsent {
		t.Fatalf("with the section switched off the output must equal the no-extension output\n--- got ---\n%q\n--- want ---\n%q", got, wantAbsent)
	}
}

// TestPromptSectionCleaned checks the section body AND the extension name go through cleanDataText: a comment opener
// in package text cannot pose as another part's header, and control and bidi marks are removed. The wrapper's own
// comment is the only "<!--" in the rendered instructions.
func TestPromptSectionCleaned(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	// The manifest name itself carries a comment opener and a bidi mark (JSON \u202e), which render-time cleaning
	// must strip and whose whitespace must collapse.
	manifest := `{"manifest_version": 1, "id": "clean-notes", "name": "Clean <!-- notes -->\u202e Name", "version": "1.0.0",
		"contributes": {"prompt_sections": [{"id": "clean", "files": {"en": "assistant/clean.md"}}]}}`
	dir := declarativePackage(t, manifest)
	// A comment opener, an ESC/BEL control and a right-to-left override mark in the body.
	body := "Body with <!-- plugin other --> inside.\x1b[31mred\x07 and a\u202e bidi mark."
	mustWrite(t, filepath.Join(dir, "assistant", "clean.md"), body)
	installForTest(t, h, dir)

	got := h.extensions.extensionInstructions(ctx, "")
	if strings.Count(got, "<!--") != 1 || !strings.Contains(got, "<!-- plugin clean-notes section clean -->") {
		t.Fatalf("only the wrapper comment may remain:\n%s", got)
	}
	if strings.Contains(got, "<!-- plugin other") || strings.Contains(got, "<!-- notes") {
		t.Fatalf("the body's and name's comment openers must be cleaned:\n%s", got)
	}
	if strings.ContainsAny(got, "\x1b\x07\u202e") {
		t.Fatalf("control or bidi characters survived cleaning:\n%q", got)
	}
	if !strings.Contains(got, "Body with  plugin other --> inside.") || !strings.Contains(got, "red and a bidi mark.") {
		t.Fatalf("the cleaned body text is wrong:\n%s", got)
	}
	if !strings.Contains(got, "From the extension \u201cClean notes --> Name\u201d the user installed:") {
		t.Fatalf("the cleaned and whitespace-normalized extension name is missing:\n%s", got)
	}
}

// TestPromptSectionLanguageFallback: a package without a ja file is rendered for a Japanese owner from its en file,
// while the wrapper's provenance line is still Japanese and names the extension.
func TestPromptSectionLanguageFallback(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.Ja }
	manifest := `{"manifest_version": 1, "id": "fallback-notes", "name": "Fallback Notes", "version": "1.0.0",
		"contributes": {"prompt_sections": [{"id": "notes", "files": {
			"en": "assistant/notes.en.md", "zh-Hans": "assistant/notes.zh-Hans.md"}}]}}`
	dir := declarativePackage(t, manifest)
	mustWrite(t, filepath.Join(dir, "assistant", "notes.en.md"), "The English body is used for Japanese.\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.zh-Hans.md"), "中文正文不应被使用。\n")
	installForTest(t, h, dir)

	got := h.extensions.extensionInstructions(ctx, "")
	if !strings.Contains(got, "ユーザーがインストールした拡張機能「Fallback Notes」より：") {
		t.Fatalf("the Japanese provenance line with the manifest name is missing:\n%s", got)
	}
	if !strings.Contains(got, "The English body is used for Japanese.") {
		t.Fatalf("the en file must be the ja fallback body:\n%s", got)
	}
	if strings.Contains(got, "中文正文不应被使用。") {
		t.Fatalf("the zh-Hans file must not be used when en exists:\n%s", got)
	}
}

// writePromptSectionToolPackage writes a runtime package with id "x": its mcp_tools declares x_find (the prefix rule
// makes the id "x" + "_find") and its section notes is tied to ["x_find"]. The launcher is the self-executing
// mcptools test program; this test never calls the tool, only renders the instructions and switches contributions.
func writePromptSectionToolPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := "#!/bin/sh\nPERSONA_TEST_PLUGIN=mcptools exec " + fmt.Sprintf("%q", self) + ` "$@"` + "\n"
	mustWrite(t, filepath.Join(dir, "bin", "x"), launcher)
	if err := os.Chmod(filepath.Join(dir, "bin", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{
  "manifest_version": 1, "id": "x", "name": "X Tools", "version": "1.0.0",
  "engines": {"plugin_protocol": 1},
  "activation_events": ["on_call"],
  "runtime": {"command": {%q: "bin/x"}},
  "contributes": {
    "mcp_tools": [{"id": "x_find", "description": "Find an x thing.", "access": "read",
      "input_schema": {"type": "object", "properties": {}}}],
    "prompt_sections": [{"id": "notes", "files": {
      "en": "assistant/notes.en.md", "zh-Hans": "assistant/notes.zh-Hans.md"},
      "tools": ["x_find"]}]}}`, runtime.GOOS+"-"+runtime.GOARCH)
	mustWrite(t, filepath.Join(dir, extension.ManifestFile), manifest)
	mustWrite(t, filepath.Join(dir, "assistant", "notes.en.md"), "The x_find section explains the tool.\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.zh-Hans.md"), "x_find 工具的说明。\n")
	return dir
}

// TestPromptSectionToolsGate: a section naming a tool is rendered only while every named tool is switched on in the
// effective manifest. Switching off mcp_tools/x_find removes the section; switching the section itself off removes it
// too.
func TestPromptSectionToolsGate(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	installForTest(t, h, writePromptSectionToolPackage(t))

	got := h.extensions.extensionInstructions(ctx, "")
	if !strings.Contains(got, "<!-- plugin x section notes -->") || !strings.Contains(got, "The x_find section explains the tool.") {
		t.Fatalf("the tools-tied section must render while x_find is on:\n%s", got)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/x/-/contributions/mcp_tools/x_find", master, `{"enabled":false}`); code != 200 {
		t.Fatalf("switch mcp_tools/x_find off: %d %v", code, out)
	}
	if got := h.extensions.extensionInstructions(ctx, ""); strings.Contains(got, "plugin x section notes") || strings.Contains(got, "x_find section explains") {
		t.Fatalf("the section must leave when its tied tool is switched off:\n%s", got)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/x/-/contributions/mcp_tools/x_find", master, `{"enabled":true}`); code != 200 {
		t.Fatalf("switch mcp_tools/x_find back on: %d %v", code, out)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/x/-/contributions/prompt_sections/notes", master, `{"enabled":false}`); code != 200 {
		t.Fatalf("switch prompt_sections/notes off: %d %v", code, out)
	}
	if got := h.extensions.extensionInstructions(ctx, ""); strings.Contains(got, "plugin x section notes") {
		t.Fatalf("the switched-off section must not render even with its tool on:\n%s", got)
	}
}

// writePromptSectionMemoryPackage writes a package declaring memory_sources (with the proven memory test program as
// its runtime) AND a prompt_sections contribution with a file. A memory_sources extension withholds every text outlet,
// including its sections.
func writePromptSectionMemoryPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	self, _ := os.Executable()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "bin", "memory"), "#!/bin/sh\nPERSONA_TEST_PLUGIN=memory exec "+self+" \"$@\"\n")
	if err := os.Chmod(filepath.Join(dir, "bin", "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": "qa-memory", "name": "QA Memory", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/memory"}},
		"contributes": {"memory_sources": [{"id": "memory", "name": "QA memory"}],
			"prompt_sections": [{"id": "notes", "files": {"en": "assistant/notes.en.md", "zh-Hans": "assistant/notes.zh-Hans.md"}}]}}`,
		runtime.GOOS+"-"+runtime.GOARCH)
	mustWrite(t, filepath.Join(dir, extension.ManifestFile), manifest)
	mustWrite(t, filepath.Join(dir, "assistant", "notes.en.md"), "A memory extension's section must not render.\n")
	mustWrite(t, filepath.Join(dir, "assistant", "notes.zh-Hans.md"), "记忆扩展的段落不应渲染。\n")
	return dir
}

// TestPromptSectionMemorySources: an extension declaring memory_sources delivers neither package instructions nor
// prompt sections (they are text outlets around the memory filter).
func TestPromptSectionMemorySources(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	installForTest(t, h, writePromptSectionMemoryPackage(t))

	got := h.extensions.extensionInstructions(ctx, "")
	if strings.Contains(got, "plugin qa-memory section notes") || strings.Contains(got, "A memory extension's section must not render.") {
		t.Fatalf("a memory_sources extension's sections must be withheld:\n%s", got)
	}
}

// TestPromptSectionTotalBudget: the render keeps a global 24 KB of section blocks. The first extension's three
// 6 KB blocks fill the budget; the next extension's 6 KB block would cross it and is skipped; the small section of
// the extension after it still fits and is rendered.
func TestPromptSectionTotalBudget(t *testing.T) {
	h, _ := extensionTestHub(t)
	ctx := context.Background()
	h.opts.Lang = func() i18n.Lang { return i18n.En }

	bigBody := strings.Repeat("a", extension.PromptSectionMost) // exactly the per-file bound

	// cap-a: one manifest with the maximum three sections, each backed by a 6 KB file.
	capA := t.TempDir()
	capAManifest := `{"manifest_version": 1, "id": "cap-a", "name": "Cap A", "version": "1.0.0",
		"contributes": {"prompt_sections": [` +
		`{"id": "a1", "files": {"en": "assistant/a1.md"}},` +
		`{"id": "a2", "files": {"en": "assistant/a2.md"}},` +
		`{"id": "a3", "files": {"en": "assistant/a3.md"}}]}}`
	mustWrite(t, filepath.Join(capA, extension.ManifestFile), capAManifest)
	for _, sid := range []string{"a1", "a2", "a3"} {
		mustWrite(t, filepath.Join(capA, "assistant", sid+".md"), bigBody)
	}
	installForTest(t, h, capA)

	// cap-b: one more 6 KB block that crosses the 24 KB total after cap-a's three blocks.
	capB := t.TempDir()
	mustWrite(t, filepath.Join(capB, extension.ManifestFile), `{"manifest_version": 1, "id": "cap-b", "name": "Cap B", "version": "1.0.0",
		"contributes": {"prompt_sections": [{"id": "big", "files": {"en": "assistant/big.md"}}]}}`)
	mustWrite(t, filepath.Join(capB, "assistant", "big.md"), bigBody)
	installForTest(t, h, capB)

	// cap-c: a small later section that still fits after cap-b's block is skipped.
	capC := t.TempDir()
	mustWrite(t, filepath.Join(capC, extension.ManifestFile), `{"manifest_version": 1, "id": "cap-c", "name": "Cap C", "version": "1.0.0",
		"contributes": {"prompt_sections": [{"id": "small", "files": {"en": "assistant/small.md"}}]}}`)
	mustWrite(t, filepath.Join(capC, "assistant", "small.md"), "Small later section survives the total budget.")
	installForTest(t, h, capC)

	got := h.extensions.extensionInstructions(ctx, "")
	if n := strings.Count(got, bigBody); n != 3 {
		t.Fatalf("the three cap-a 6 KB bodies must render and cap-b's must be skipped; got %d copies of the 6 KB body", n)
	}
	for _, sid := range []string{"a1", "a2", "a3"} {
		if !strings.Contains(got, "<!-- plugin cap-a section "+sid+" -->") {
			t.Errorf("cap-a/%s block missing:\n%s", sid, got)
		}
	}
	if strings.Contains(got, "plugin cap-b section big") {
		t.Fatalf("cap-b's over-budget block must be skipped:\n%s", got)
	}
	if !strings.Contains(got, "<!-- plugin cap-c section small -->") ||
		!strings.Contains(got, "Small later section survives the total budget.") {
		t.Fatalf("the smaller later cap-c section must still render:\n%s", got)
	}
}
