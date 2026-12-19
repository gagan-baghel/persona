package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Assistant prompt sections declared in the manifest's prompt_sections point (docs/extensions/extensions.md
// "Assistant prompt sections (`prompt_sections`, #13401)"): an extension declares up to three static Markdown sections
// of the assistant's instructions, each one package .md file per language (zh-Hans or en required), optionally tied
// to some of this extension's mcp_tools so a section is included only while those tools are switched on. This slice
// only reads and checks the declaration (strict decoding, the id and language rules, the .md paths, the tool
// references and the files' presence, type, encoding and size at preview) and shows one install line. It does not
// render the sections into the assistant's instructions; that comes in a following #13401 PR. It ports the
// prompt-section half of draft #16326 onto current main.

// PromptSectionItem is a contribution to prompt_sections: one section, a .md file in the package per language.
type PromptSectionItem = wire.PromptSectionItem

const (
	// PromptSectionMost is the largest section file (bytes as written), the same bound as a data-directory
	// instructions file and manifest.schema.json's file rule.
	PromptSectionMost = 6 << 10
	// promptSectionsMost is how many sections one manifest may declare, the same as manifest.schema.json's maxItems.
	promptSectionsMost = 3
)

// promptSectionLang is a BCP-47-ish language tag the manifest's files map may use: a two or three letter language,
// optionally a two to eight letter/digit script or region suffix (zh-Hans, en, ja).
var promptSectionLang = lazyre.New(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

func init() {
	Points["prompt_sections"] = Point{Name: "prompt_sections", Namespace: "prompt_sections", Version: 1,
		Item: func(raw json.RawMessage) (string, error) {
			var s PromptSectionItem
			if err := strict(raw, &s); err != nil {
				return "", err
			}
			return string(s.ID), checkPromptSection(s)
		}}
	catalogItemTypes["prompt_sections"] = reflect.TypeFor[PromptSectionItem]()
}

// checkPromptSection holds one section to its files and tools as written (the Point's Item): its id, the required
// zh-Hans or en file, the language keys and .md paths inside the package, and the tools list's shape. That the
// files are there, regular, UTF-8 and small enough is checkPromptSectionFiles; that every named tool is one this
// manifest declares is checkPromptSections.
func checkPromptSection(s PromptSectionItem) error {
	id := string(s.ID)
	if !idPattern.MatchString(id) {
		return fmt.Errorf("prompt_sections id %q: a lowercase letter or digit first, then a-z0-9_- characters, at most 32", id)
	}
	if s.Files[string(i18n.ZhHans)] == "" && s.Files[string(i18n.En)] == "" {
		return fmt.Errorf("prompt_sections %s: files has zh-Hans or en", id)
	}
	for _, lang := range sortedKeys(s.Files) {
		f := s.Files[lang]
		if !promptSectionLang.MatchString(lang) {
			return fmt.Errorf("prompt_sections %s: files: %q is not a language (zh-Hans, en, ja)", id, lang)
		}
		if err := checkPackagePath(f); err != nil || !strings.HasSuffix(f, ".md") {
			return fmt.Errorf("prompt_sections %s: files.%s is a .md file inside the package", id, lang)
		}
	}
	if s.Tools != nil && len(s.Tools) == 0 {
		return fmt.Errorf("prompt_sections %s: tools is left out or names at least one", id)
	}
	for i, t := range s.Tools {
		if !mcpToolID.MatchString(string(t)) || slices.Contains(s.Tools[:i], t) {
			return fmt.Errorf("prompt_sections %s: tools: %q is a tool's name, once", id, string(t))
		}
	}
	return nil
}

// PromptSections are the manifest's contributions to prompt_sections.
func (m *Manifest) PromptSections() []PromptSectionItem {
	if m == nil {
		return nil
	}
	var out []PromptSectionItem
	_ = json.Unmarshal(m.Contributes["prompt_sections"], &out)
	return out
}

// checkPromptSections are the prompt_sections rules that read the rest of the manifest (Validate): at most
// promptSectionsMost sections, and every tool a section names is one of this manifest's mcp_tools.
func (m *Manifest) checkPromptSections() []error {
	var errs []error
	sections := m.PromptSections()
	if len(sections) > promptSectionsMost {
		errs = append(errs, fmt.Errorf("contributes.prompt_sections: at most %d sections", promptSectionsMost))
	}
	tools := m.MCPTools()
	for _, s := range sections {
		for _, t := range s.Tools {
			if !slices.ContainsFunc(tools, func(o MCPToolItem) bool { return o.ID == t }) {
				errs = append(errs, fmt.Errorf("contributes.prompt_sections: %s: tool %s is not in this extension's mcp_tools",
					s.ID, string(t)))
			}
		}
	}
	return errs
}

// checkPromptSectionFiles holds each section's files in the package at root to what the assistant can read: a
// regular file that resolves inside the package, UTF-8 and at most PromptSectionMost bytes. It runs at preview and
// install, before the other package-file checks.
func checkPromptSectionFiles(m *Manifest, root string) error {
	for _, s := range m.PromptSections() {
		for _, lang := range sortedKeys(s.Files) {
			if err := checkPromptSectionFile(root, s.Files[lang]); err != nil {
				return fmt.Errorf("prompt_sections %s: %s: %v", s.ID, s.Files[lang], err)
			}
		}
	}
	return nil
}

// checkPromptSectionFile checks one section file path relative to the package root. A symlink is resolved and the
// resolved target must stay inside the package, so a link pointing out is refused even though the path itself is
// clean.
func checkPromptSectionFile(root, file string) error {
	p := filepath.Join(root, filepath.FromSlash(file))
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return errors.New("not in the package")
	}
	rootResolved, _ := filepath.EvalSymlinks(root)
	if rel, err := filepath.Rel(rootResolved, resolved); err != nil || !inside(filepath.ToSlash(rel)) {
		return errors.New("leads out of the package")
	}
	f, err := os.Open(resolved)
	if err != nil {
		return errors.New("not in the package")
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, PromptSectionMost+1))
	switch {
	case err != nil:
		return err
	case len(raw) > PromptSectionMost:
		return fmt.Errorf("larger than %d KB", PromptSectionMost>>10)
	case !utf8.Valid(raw):
		return errors.New("not UTF-8")
	}
	return nil
}
