package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Declarative contributions (docs/extensions/extensions.md "Purely declarative contributions", #1854): an extension made of a manifest and a few files,
// running no program, can give the assistant skills and instructions, the apps quick prompts and a theme, and the
// inbox's triage settings templates.

// SkillItem is a contribution to skills: a directory of the package with SKILL.md, put in with the assistant's skills
// (the same as an assistant contribution's skills). With Source "data", Dir is in the extension's data directory and
// each of its subdirectories with a SKILL.md is one skill the extension writes at run time
// (docs/extensions/extensions.md "Assistant content from the data directory").
type SkillItem struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"` // display-only, for the contribution switch
	Dir    string `json:"dir"`
	Source string `json:"source,omitempty"`
	// Programs are the programs the skill runs, by name, each one package path per platform ("linux-amd64":
	// "bin/x-linux-amd64"). The assistant's computer gets only its own platform's, at SkillProgramFile in the skill
	// (#16265). At most SkillProgramsMost; not with source data.
	Programs map[string]Command `json:"programs,omitempty"`
	// Agents: the Agents Persona starts on every computer get the skill too, in their plugin beside the built-in skills
	// (agent.skills.apply, docs/extensions/extensions.md "Skills for Agents on every computer", #16265); without it only
	// the assistant does. Part of what the owner agrees to (Digest). Not with source data. It takes effect only for a
	// package from the official market or one under `personad extension dev`.
	Agents bool `json:"agents,omitempty"`
}

// SkillProgramsMost is the most programs one skill may carry.
const SkillProgramsMost = 2

// skillProgramName is a skill program's name: the file it becomes in the skill's bin directory.
var skillProgramName = lazyre.New(`^[a-z][a-z0-9-]{0,31}$`)

// skillProgramSystems are the systems a skill's program may be built for.
var skillProgramSystems = []string{"darwin", "linux", "windows"}

// SkillProgramFile is where program name goes in a skill on platform ("linux-amd64"): bin/<name>, bin/<name>.exe on
// Windows.
func SkillProgramFile(name, platform string) string {
	if sys, _, _ := strings.Cut(platform, "-"); sys == "windows" {
		return "bin/" + name + ".exe"
	}
	return "bin/" + name
}

// ProgramsFor are s's programs on platform, program name → package path; false when one of them has no build for
// it (the skill does not go to a computer of that platform without all of its programs).
func (s SkillItem) ProgramsFor(platform string) (map[string]string, bool) {
	out := make(map[string]string, len(s.Programs))
	for name, c := range s.Programs {
		if c.ByPlatform == nil {
			return nil, false
		}
		p, ok := c.For(platform)
		if !ok {
			return nil, false
		}
		out[name] = p
	}
	return out, true
}

// ProgramPaths are the package paths of all of s's programs, every platform's.
func (s SkillItem) ProgramPaths() []string {
	var out []string
	for _, c := range s.Programs {
		for _, p := range c.ByPlatform {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checkSkillPrograms holds a skill's programs to SkillProgramsMost, a name each that is a file name on every system,
// and one package path per darwin-, linux- or windows-<arch>.
func checkSkillPrograms(s SkillItem) error {
	if len(s.Programs) == 0 {
		if s.Programs != nil {
			return errors.New("programs: none listed (leave it out)")
		}
		return nil
	}
	if s.FromData() {
		return errors.New("programs: not for a skill from the data directory (source data)")
	}
	if len(s.Programs) > SkillProgramsMost {
		return fmt.Errorf("programs: at most %d", SkillProgramsMost)
	}
	for _, name := range sortedKeys(s.Programs) {
		c := s.Programs[name]
		if !skillProgramName.MatchString(name) || windowsDeviceName(name) {
			return fmt.Errorf("programs: %q is not a program name (a-z0-9-, starting with a letter)", name)
		}
		if len(c.ByPlatform) == 0 {
			return fmt.Errorf("programs.%s: one package path per platform (\"linux-amd64\": \"bin/%s-linux-amd64\")", name, name)
		}
		for _, platform := range sortedKeys(c.ByPlatform) {
			p := c.ByPlatform[platform]
			sys, _, _ := strings.Cut(platform, "-")
			if !platformKey.MatchString(platform) || !slices.Contains(skillProgramSystems, sys) {
				return fmt.Errorf("programs.%s: platform %q is not darwin-<arch>, linux-<arch> or windows-<arch>", name, platform)
			}
			if IsBuiltinCommand(p) {
				return fmt.Errorf("programs.%s: the hub's own binary is not a skill's program", name)
			}
			if err := checkPackagePath(p); err != nil {
				return fmt.Errorf("programs.%s.%s: %v", name, platform, err)
			}
		}
	}
	return nil
}

// windowsDeviceName says whether name is one Windows keeps for a device (con, nul, com1, …), with any extension.
func windowsDeviceName(name string) bool {
	base, _, _ := strings.Cut(strings.ToLower(name), ".")
	switch base {
	case "con", "prn", "aux", "nul":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) && base[3] >= '0' && base[3] <= '9' {
		return true
	}
	return false
}

// Prompt kinds.
const (
	PromptInstructions = "instructions" // a .md of the package (or of the data directory) added to the assistant's CLAUDE.md
	PromptQuick        = "quick"        // a template the apps offer in the message box
	// PromptProjectContext: a directory of the data directory with "<project slug>.md" files, each added to the
	// project background a new Agent in that project gets.
	PromptProjectContext = "project_context"
	// PromptInboxContext: a .md of the data directory added to the Inbox's triage and draft prompts, with an optional
	// never_quote file of sentences a draft must not repeat word for word.
	PromptInboxContext = "inbox_context"
)

// Where a skill's or a prompt's files are: the package (SourcePackage, also when left out) or the extension's data
// directory, which its program writes and upgrades keep (SourceData).
const (
	SourcePackage = "package"
	SourceData    = "data"
)

// PromptItem is a contribution to prompts.
type PromptItem struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Source     string `json:"source,omitempty"`      // instructions: package (default) or data; project_context, inbox_context: data
	File       string `json:"file,omitempty"`        // instructions, inbox_context
	Dir        string `json:"dir,omitempty"`         // project_context
	NeverQuote string `json:"never_quote,omitempty"` // inbox_context
	Title      string `json:"title,omitempty"`       // quick
	Text       string `json:"text,omitempty"`        // quick
}

// FromData says whether the files are in the extension's data directory rather than its package: project and Inbox
// context always are.
func (p PromptItem) FromData() bool {
	return p.Source == SourceData || p.Kind == PromptProjectContext || p.Kind == PromptInboxContext
}

// FromData says whether the skills are in the extension's data directory rather than its package.
func (s SkillItem) FromData() bool { return s.Source == SourceData }

// checkSource is a contribution's source: package (or none) or data.
func checkSource(s string) error {
	if s != "" && s != SourcePackage && s != SourceData {
		return fmt.Errorf("source %q: package or data", s)
	}
	return nil
}

// ThemeRoles are the allowed role colors of a legacy Theme Color.
var ThemeRoles = []string{"accent", "positive", "caution", "danger", "ai"}

// ThemeItem is a legacy Theme Color or a Settings v2 design-token declaration.
type ThemeItem struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Light  map[string]string `json:"light"`
	Dark   map[string]string `json:"dark"`
	Tokens *wire.ThemeTokens `json:"tokens,omitempty"`
}

// TriageTemplateItem is a contribution to triage_templates: a ready text for an inbox source's triage rules.
type TriageTemplateItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// TriageTemplateMost is the longest template (runes), as triage_rules is read.
const TriageTemplateMost = 4000

var hexColor = lazyre.New(`^#[0-9A-Fa-f]{6}$`)

func init() {
	Points["skills"] = Point{Name: "skills", Namespace: "skills", Version: 1, Item: func(raw json.RawMessage) (string, error) {
		var s SkillItem
		if err := strict(raw, &s); err != nil {
			return "", err
		}
		if !idPattern.MatchString(s.ID) {
			return s.ID, fmt.Errorf("skill id %q: a-z0-9_-", s.ID)
		}
		if utf8.RuneCountInString(s.Title) > 40 {
			return s.ID, fmt.Errorf("skill %s: title: at most 40 characters", s.ID)
		}
		if err := checkSource(s.Source); err != nil {
			return s.ID, fmt.Errorf("skill %s: %v", s.ID, err)
		}
		if err := checkPackagePath(s.Dir); err != nil {
			return s.ID, fmt.Errorf("skill %s: dir: %v", s.ID, err)
		}
		if err := checkSkillPrograms(s); err != nil {
			return s.ID, fmt.Errorf("skill %s: %v", s.ID, err)
		}
		if s.Agents && s.FromData() {
			return s.ID, fmt.Errorf("skill %s: agents: not for a skill from the data directory (source data)", s.ID)
		}
		return s.ID, nil
	}}
	Points["prompts"] = Point{Name: "prompts", Namespace: "prompts", Version: 1, Item: func(raw json.RawMessage) (string, error) {
		var p PromptItem
		if err := strict(raw, &p); err != nil {
			return "", err
		}
		if !idPattern.MatchString(p.ID) {
			return p.ID, fmt.Errorf("prompt id %q: a-z0-9_-", p.ID)
		}
		if err := checkSource(p.Source); err != nil {
			return p.ID, fmt.Errorf("prompt %s: %v", p.ID, err)
		}
		if p.Kind != PromptProjectContext && p.Dir != "" || p.Kind != PromptInboxContext && p.NeverQuote != "" {
			return p.ID, fmt.Errorf("prompt %s: dir is for project_context, never_quote for inbox_context", p.ID)
		}
		switch p.Kind {
		case PromptInstructions:
			if err := checkPackagePath(p.File); err != nil || !strings.HasSuffix(p.File, ".md") || p.Title != "" || p.Text != "" {
				return p.ID, fmt.Errorf("prompt %s: instructions is a .md file inside the package or the data directory (file), nothing else", p.ID)
			}
		case PromptProjectContext:
			if p.Source == SourcePackage {
				return p.ID, fmt.Errorf("prompt %s: project_context is in the data directory (source data)", p.ID)
			}
			if err := checkPackagePath(p.Dir); err != nil || p.File != "" || p.Title != "" || p.Text != "" {
				return p.ID, fmt.Errorf("prompt %s: project_context is a directory of the data directory (dir), nothing else", p.ID)
			}
		case PromptInboxContext:
			if p.Source == SourcePackage {
				return p.ID, fmt.Errorf("prompt %s: inbox_context is in the data directory (source data)", p.ID)
			}
			if err := checkPackagePath(p.File); err != nil || !strings.HasSuffix(p.File, ".md") || p.Title != "" || p.Text != "" {
				return p.ID, fmt.Errorf("prompt %s: inbox_context is a .md file of the data directory (file)", p.ID)
			}
			if p.NeverQuote != "" {
				if err := checkPackagePath(p.NeverQuote); err != nil {
					return p.ID, fmt.Errorf("prompt %s: never_quote: %v", p.ID, err)
				}
			}
		case PromptQuick:
			if p.Source != "" {
				return p.ID, fmt.Errorf("prompt %s: a quick prompt has no source", p.ID)
			}
			if n := utf8.RuneCountInString(strings.TrimSpace(p.Title)); n == 0 || n > 40 || p.File != "" {
				return p.ID, fmt.Errorf("prompt %s: a quick prompt has a title (1 to 40 characters) and a text, no file", p.ID)
			}
			if n := utf8.RuneCountInString(strings.TrimSpace(p.Text)); n == 0 || n > 4000 {
				return p.ID, fmt.Errorf("prompt %s: text: 1 to 4000 characters", p.ID)
			}
		default:
			return p.ID, fmt.Errorf("prompt %s: kind %q: instructions, quick, project_context or inbox_context", p.ID, p.Kind)
		}
		return p.ID, nil
	}}
	Points["themes"] = Point{Name: "themes", Namespace: "themes", Version: 1, Item: checkTheme}
	Points["triage_templates"] = Point{Name: "triage_templates", Namespace: "triage_templates", Version: 1, Item: func(raw json.RawMessage) (string, error) {
		var tt TriageTemplateItem
		if err := strict(raw, &tt); err != nil {
			return "", err
		}
		if !idPattern.MatchString(tt.ID) {
			return tt.ID, fmt.Errorf("triage template id %q: a-z0-9_-", tt.ID)
		}
		if n := utf8.RuneCountInString(strings.TrimSpace(tt.Title)); n == 0 || n > 40 {
			return tt.ID, fmt.Errorf("triage template %s: title: 1 to 40 characters", tt.ID)
		}
		if n := utf8.RuneCountInString(strings.TrimSpace(tt.Text)); n == 0 || n > TriageTemplateMost {
			return tt.ID, fmt.Errorf("triage template %s: text: 1 to %d characters", tt.ID, TriageTemplateMost)
		}
		return tt.ID, nil
	}}
}

// Skills are the manifest's contributions to skills.
func (m *Manifest) Skills() []SkillItem {
	var out []SkillItem
	_ = json.Unmarshal(m.Contributes["skills"], &out)
	return out
}

// Prompts are the manifest's contributions to prompts.
func (m *Manifest) Prompts() []PromptItem {
	var out []PromptItem
	_ = json.Unmarshal(m.Contributes["prompts"], &out)
	return out
}

// Themes are the manifest's contributions to themes.
func (m *Manifest) Themes() []ThemeItem {
	var out []ThemeItem
	_ = json.Unmarshal(m.Contributes["themes"], &out)
	return out
}

// TriageTemplates are the manifest's contributions to triage_templates.
func (m *Manifest) TriageTemplates() []TriageTemplateItem {
	var out []TriageTemplateItem
	_ = json.Unmarshal(m.Contributes["triage_templates"], &out)
	return out
}

// AssistantParts are what the assistant gets of the manifest's package: its assistant contributions, and the
// declarative skills and instructions as if they were assistant contributions without a gate ("skills/<id>",
// "prompts/<id>"). Those from the data directory are not here (DataSkills, DataPrompts): the package has no such files.
func (m *Manifest) AssistantParts() []AssistantItem {
	out := m.Assistants()
	for _, s := range m.Skills() {
		if !s.FromData() {
			out = append(out, AssistantItem{ID: "skills/" + s.ID, Skills: []string{s.Dir}})
		}
	}
	for _, p := range m.Prompts() {
		if p.Kind == PromptInstructions && !p.FromData() {
			out = append(out, AssistantItem{ID: "prompts/" + p.ID, Instructions: p.File})
		}
	}
	return out
}

// AgentSkills are the manifest's skills contributions the Agents on every computer get too (SkillItem.Agents).
func (m *Manifest) AgentSkills() []SkillItem {
	var out []SkillItem
	for _, s := range m.Skills() {
		if s.Agents && !s.FromData() {
			out = append(out, s)
		}
	}
	return out
}

// DataSkills are the manifest's skills contributions whose skills are in the data directory.
func (m *Manifest) DataSkills() []SkillItem {
	var out []SkillItem
	for _, s := range m.Skills() {
		if s.FromData() {
			out = append(out, s)
		}
	}
	return out
}

// DataPrompts are the manifest's prompts contributions of kind whose files are in the data directory.
func (m *Manifest) DataPrompts(kind string) []PromptItem {
	var out []PromptItem
	for _, p := range m.Prompts() {
		if p.Kind == kind && p.FromData() {
			out = append(out, p)
		}
	}
	return out
}

// HasDataContent says whether the manifest adds content its program writes at run time to what the assistant reads
// (DataSkills, DataPrompts): the install screen says so.
func (m *Manifest) HasDataContent() bool {
	for _, s := range m.Skills() {
		if s.FromData() {
			return true
		}
	}
	for _, p := range m.Prompts() {
		if p.FromData() {
			return true
		}
	}
	return false
}

// ThemeProblems are the roles of th whose color does not stand out enough on the background of its scheme (WCAG
// contrast below 3:1 against white in light, black in dark): the apps do not offer a theme with problems.
func ThemeProblems(th ThemeItem) []string {
	var out []string
	for _, scheme := range []struct {
		name   string
		colors map[string]string
		bg     float64
	}{{"light", th.Light, 1}, {"dark", th.Dark, 0}} {
		for _, role := range ThemeRoles {
			c, ok := scheme.colors[role]
			if !ok {
				continue
			}
			if r := contrast(luminance(c), scheme.bg); r < 3 {
				out = append(out, fmt.Sprintf("%s.%s %s 对比度 %.1f，低于 3", scheme.name, role, c, r))
			}
		}
	}
	return out
}

func luminance(hex string) float64 {
	ch := func(i int) float64 {
		v, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(1) + 0.7152*ch(3) + 0.0722*ch(5)
}

func contrast(a, b float64) float64 {
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}
