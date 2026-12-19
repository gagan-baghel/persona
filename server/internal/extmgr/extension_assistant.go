package extmgr

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The assistant extension point (docs/extensions/extensions.md "Assistant"): a plugin's skills go to the machine that runs the
// assistant with assistant.prepare (the files only when that machine does not have them yet), and its instructions are
// added to the assistant's CLAUDE.md; the assistant asks for both (app.call plugins.assistant, assistant_apps.go).

// extensionSkillMost is the most a plugin's skills may weigh, all files together.
const extensionSkillMost = 8 << 20

// promptSectionsTotalMost is the total rendered weight of every enabled extension's prompt sections in one
// extensionInstructions render (each wrapper block as RenderExtensionSection writes it): the main assistant
// directory's instructions keep their size budget. A section whose block would cross the total is skipped and the
// later smaller sections are still tried (docs/extensions/extensions.md "Assistant prompt sections
// (`prompt_sections`, #13401)").
const promptSectionsTotalMost = 24 << 10

// ExtensionSkill is one plugin skill as assistant.prepare carries it: Files only when the machine needs them.
// Programs name the programs a skill with programs carries for the machine's platform (assistantskills.PluginSkill).
type ExtensionSkill struct {
	Name      string            `json:"name"`
	Extension string            `json:"plugin"`
	Digest    string            `json:"digest"`
	Files     map[string][]byte `json:"files,omitempty"` // relative path → content
	Programs  []string          `json:"programs,omitempty"`
	// Granted: the skill takes the place of the built-in skill of its name (skill_grants.go).
	Granted bool `json:"granted,omitempty"`
	// programFiles reads a program skill's files when the machine needs them (extension_skill_programs.go); nil for
	// every other skill, whose Files are read with it.
	programFiles func() map[string][]byte
}

// extensionSkills are the skills of every plugin switched on, read from their packages, then those their programs
// wrote in their data directories (dataSkillsOf). A name taken already (by another extension's skill) is left out, and
// so is a built-in's name the host grants, unless this is the skill granted it (skill_grants.go: then Granted).
// A skill with programs is listed for platform, the assistant's computer's ("" when unknown): with that platform's
// builds, without its files (programFiles reads them), and not at all when one of its programs has no build for it
// (extension_skill_programs.go).
func (ps *extensions) extensionSkills(platform string) []ExtensionSkill {
	var out []ExtensionSkill
	if ps == nil {
		return out
	}
	taken := map[string]string{}
	readable := ps.marketsReadable()
	add := func(s ExtensionSkill) {
		if by, ok := taken[s.Name]; ok {
			ps.logf("plugin %s: skill %s: not sent, %s has one with that name", s.Extension, s.Name, by)
			return
		}
		taken[s.Name] = s.Extension
		out = append(out, s)
	}
	installed := ps.reg.Snapshots()
	for _, p := range installed {
		if !p.Record.Enabled || p.Problem != "" || p.Dir == "" {
			continue
		}
		total := 0
		withPrograms := map[string]extension.SkillItem{}
		for _, s := range p.Manifest.Skills() {
			if !s.FromData() && len(s.Programs) > 0 {
				withPrograms[s.Dir] = s
			}
		}
		for _, a := range p.Manifest.AssistantParts() { // with the declarative skills (contributes.skills)
			for _, dir := range a.Skills {
				root := filepath.Join(p.Dir, filepath.FromSlash(dir))
				reserved, granted := ps.assistantGrant(p, withPrograms[dir], filepath.Base(root), readable)
				if reserved && !granted {
					ps.reservedSkillLog(p.Record.ID, filepath.Base(root), "the assistant")
					continue
				} else if granted {
					ps.reservedSkillSent(p.Record.ID, filepath.Base(root), "the assistant")
				}
				if s, ok := withPrograms[dir]; ok {
					// The 8 MB are counted as this platform's computer gets the skill: its own builds only.
					// A skill not sent does not count against the others.
					// Logged once per (skill, platform) while it lasts: the assistant asks with every refresh.
					key := "programs/" + p.Record.ID + "/" + dir + "/" + platform
					b, ok, err := ps.programSkill(p, s, platform)
					switch {
					case !ok:
						ps.dataLog(key, fmt.Sprintf("plugin %s: skill %s: not sent, no build of its programs for %q", p.Record.ID, dir, platform))
					case err != nil || total+b.size > extensionSkillMost:
						ps.dataLog(key, fmt.Sprintf("plugin %s: skill %s: not sent (%v, %d bytes for %s)", p.Record.ID, dir, err, total+b.size, platform))
					default:
						ps.dataLogged.Delete(key)
						total += b.size
						add(ExtensionSkill{Name: filepath.Base(root), Extension: p.Record.ID, Digest: b.digest, Granted: granted,
							Programs: slices.Sorted(maps.Keys(s.Programs)), programFiles: ps.programFilesLoader(p, s, platform, b.digest)})
					}
					continue
				}
				files := map[string][]byte{}
				err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() || !d.Type().IsRegular() {
						return err
					}
					b, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					total += len(b)
					rel, _ := filepath.Rel(root, path)
					files[filepath.ToSlash(rel)] = b
					return nil
				})
				if err != nil || total > extensionSkillMost {
					ps.logf("plugin %s: skill %s: not sent (%v, %d bytes)", p.Record.ID, dir, err, total)
					continue
				}
				add(ExtensionSkill{Name: filepath.Base(root), Extension: p.Record.ID, Digest: skillDigest(files), Files: files})
			}
		}
	}
	for _, p := range installed {
		if !p.Record.Enabled || p.Problem != "" {
			continue
		}
		if extension.DeclaresMemorySources(p) {
			continue // its data skills are text it writes, an outlet around the hub's filter (memory_sources.go)
		}
		skills, _ := ps.dataSkillsOf(p)
		for _, s := range skills {
			if _, _, _, reserved := assistantskills.SkillGrant(s.Name); reserved {
				ps.reservedSkillLog(p.Record.ID, s.Name, "the assistant") // a data skill never takes a built-in's place
				continue
			}
			add(s)
		}
	}
	return out
}

// extensionSkillsFor is extensionSkills for machine id of platform, the files left out of those it was sent already.
// A skill with programs goes with its digest only, and its files only once the machine said it lacks them
// (plugins.skills_need marks it skillNeeded).
func (ps *extensions) extensionSkillsFor(machine, platform string) []ExtensionSkill {
	all := ps.extensionSkills(platform)
	if ps == nil {
		return all
	}
	v, _ := ps.skillsSent.LoadOrStore(machine, &sync.Map{})
	sent := v.(*sync.Map)
	out := make([]ExtensionSkill, 0, len(all))
	for _, s := range all {
		if s.programFiles != nil {
			if d, _ := sent.Load(s.Name); d == (skillNeeded{}) {
				if s.Files = s.programFiles(); s.Files != nil {
					sent.Store(s.Name, s.Digest)
				}
			}
			out = append(out, s)
			continue
		}
		if d, ok := sent.Load(s.Name); ok && d == s.Digest {
			s.Files = nil
		} else {
			sent.Store(s.Name, s.Digest)
		}
		out = append(out, s)
	}
	return out
}

// extensionInstructions are the plugins' parts of the assistant's CLAUDE.md, each under its plugin's name: those of
// their packages (including the rendered prompt_sections wrappers), then those of their data directories as adopted
// now (dataInstructions; base is the digest of the hub's own part, "" when the caller renders none). Only the main
// assistant directory calls this; the health and space tracks replace the whole markdown with their own baseline in
// assistant.prepareSpaceIf, so the sections never reach them.
func (ps *extensions) extensionInstructions(ctx context.Context, base string) string {
	instructions, _ := ps.extensionInstructionBlocks(ctx, base)
	return instructions
}

// extensionInstructionBlocks returns the concatenated inline instructions and the corresponding per-extension
// blocks in deterministic registry order. Concatenating every block's Content is byte-for-byte identical to the
// returned inline instructions string.
func (ps *extensions) extensionInstructionBlocks(ctx context.Context, base string) (string, []assistantwire.ExtensionInstructionBlock) {
	if ps == nil {
		return "", nil
	}
	data := ps.dataInstructions(ctx, base)
	lang := i18n.Default
	if ps.h != nil {
		lang = ps.h.userLang()
	}
	var all strings.Builder
	var blocks []assistantwire.ExtensionInstructionBlock
	// sectionBytes counts the rendered section blocks already written across every extension, so the 24 KB budget is
	// global to one render and a skipped block leaves room for the smaller sections that follow.
	sectionBytes := 0
	for _, p := range ps.reg.Snapshots() {
		// An extension that declares memory_sources gives its memory through the hub's filter, not here
		// (memory_sources.go); its prompt sections are text outlets around that same filter.
		if !p.Record.Enabled || p.Problem != "" || extension.DeclaresMemorySources(p) {
			continue
		}
		var rawBuf strings.Builder
		var bodyParts []string
		for _, a := range p.Manifest.AssistantParts() { // with the declarative instructions (contributes.prompts)
			if a.Instructions == "" || p.Dir == "" {
				continue
			}
			text, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(a.Instructions)))
			trimmed := strings.TrimSpace(string(text))
			if err != nil || len(trimmed) == 0 {
				continue
			}
			rawBuf.WriteString("\n\n<!-- plugin " + p.Record.ID + " -->\n")
			rawBuf.WriteString(trimmed)
			rawBuf.WriteString("\n")
			bodyParts = append(bodyParts, trimmed)
		}
		var secBuf strings.Builder
		ps.writePromptSections(&secBuf, p, lang, &sectionBytes)
		if secBuf.Len() > 0 {
			rawBuf.WriteString(secBuf.String())
			if trimmed := strings.TrimSpace(secBuf.String()); trimmed != "" {
				bodyParts = append(bodyParts, trimmed)
			}
		}
		if dataText := data[p.Record.ID]; dataText != "" {
			rawBuf.WriteString(dataText)
			if trimmed := strings.TrimSpace(dataText); trimmed != "" {
				bodyParts = append(bodyParts, trimmed)
			}
		}
		if rawBuf.Len() == 0 {
			continue
		}
		content := rawBuf.String()
		all.WriteString(content)
		displayName := strings.TrimSpace(p.Record.ID)
		summary := ""
		if p.Manifest != nil {
			if name := strings.TrimSpace(p.Manifest.Name); name != "" {
				displayName = name
			}
			summary = strings.TrimSpace(p.Manifest.Description)
		}
		blocks = append(blocks, assistantwire.ExtensionInstructionBlock{
			Extension:   p.Record.ID,
			DisplayName: displayName,
			Summary:     summary,
			Content:     content,
			Body:        strings.Join(bodyParts, "\n\n"),
		})
	}
	return all.String(), blocks
}

// writePromptSections appends one extension's switched-on prompt_sections, in manifest order, right after its package
// instructions and before its adopted data instructions. Each section is wrapped with prompts.RenderExtensionSection
// in the owner's language (the section file is chosen by the owner's language, then en, then zh-Hans). A section is
// skipped and the case logged once under "sections/<extension>/<section>" when one of its tools is not in the
// effective manifest's mcp_tools (its contribution or tool is switched off), its file cannot be read or cleaned, it
// is empty or over the per-file bound, or its block would cross promptSectionsTotalMost. A skipped oversized block
// does not consume the shared total and later sections are still tried.
func (ps *extensions) writePromptSections(b *strings.Builder, p *extension.Extension, lang i18n.Lang, total *int) {
	if p.Dir == "" || p.Manifest == nil {
		return
	}
	tools := p.Manifest.MCPTools()
	for _, s := range p.Manifest.PromptSections() {
		key := "sections/" + p.Record.ID + "/" + string(s.ID)
		missingTool := ""
		for _, t := range s.Tools {
			if !slices.ContainsFunc(tools, func(item extension.MCPToolItem) bool { return item.ID == t }) {
				missingTool = string(t)
				break
			}
		}
		if missingTool != "" {
			ps.dataLog(key, fmt.Sprintf("plugin %s: prompt section %s not rendered: its tool %s is switched off or not declared",
				p.Record.ID, s.ID, missingTool))
			continue
		}
		file := s.Files[string(lang)]
		if file == "" {
			file = s.Files[string(i18n.En)]
		}
		if file == "" {
			file = s.Files[string(i18n.ZhHans)]
		}
		if file == "" {
			ps.dataLog(key, fmt.Sprintf("plugin %s: prompt section %s not rendered: no file for %s, en or zh-Hans",
				p.Record.ID, s.ID, lang))
			continue
		}
		raw, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(file)))
		if err != nil {
			ps.dataLog(key, fmt.Sprintf("plugin %s: prompt section %s not rendered: %v", p.Record.ID, s.ID, err))
			continue
		}
		body, err := cleanDataText(raw)
		if err != nil || body == "" || len(body) > extension.PromptSectionMost {
			ps.dataLog(key, fmt.Sprintf("plugin %s: prompt section %s not rendered: the file is empty, not UTF-8 or over %d bytes",
				p.Record.ID, s.ID, extension.PromptSectionMost))
			continue
		}
		// The extension name is owner-installed text too: clean it with the same rules as the body (no comment
		// opener, control or bidi marks), then collapse whitespace; a name that cleans to nothing attributes the
		// section by its id (the wrapper comment already carries it).
		nameText := p.L10n.Name(lang, p.Manifest.Name)
		if cleaned, err := cleanDataText([]byte(nameText)); err == nil {
			nameText = cleaned
		}
		name := strings.Join(strings.Fields(nameText), " ")
		if name == "" {
			name = p.Record.ID
		}
		block := prompts.RenderExtensionSection(prompts.ExtensionSection{
			Lang:      string(lang),
			Extension: p.Record.ID,
			Section:   string(s.ID),
			Name:      name,
			Body:      body,
		})
		if *total+len(block) > promptSectionsTotalMost {
			ps.dataLog(key, fmt.Sprintf("plugin %s: prompt section %s not rendered: its %d-byte block would cross the %d-byte total budget (%d already used)",
				p.Record.ID, s.ID, len(block), promptSectionsTotalMost, *total))
			continue
		}
		b.WriteString("\n\n")
		b.WriteString(block)
		b.WriteString("\n")
		*total += len(block)
		ps.dataLogged.Delete(key) // rendered now; a later skip is logged again
	}
}

// assistantGates are the command gates of the plugins' assistant contributions (their gate files), each with the
// credentials its plugin gives now (assistant.credentials, only the names the file declares) and the user's rules for
// its connector first. For the assistant's machine only: the credentials are never kept or logged.
func (ps *extensions) assistantGates(ctx context.Context, userRules func(connectorID string) []proto.LarkRule) []proto.CommandGate {
	var out []proto.CommandGate
	if ps == nil {
		return out
	}
	// Dynamic evaluation shares one budget across contributions so several slow extensions cannot consume the node's
	// entire assistant.lark deadline. Every contribution still has its complete static gate as the fallback.
	dynamicCtx, cancelDynamic := context.WithTimeout(ctx, assistantGateRulesTimeout)
	defer cancelDynamic()
	for _, p := range ps.reg.Snapshots() {
		if !p.Record.Enabled || p.Problem != "" || p.Dir == "" {
			continue
		}
		for _, a := range p.Manifest.Assistants() {
			if a.Gate == "" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(a.Gate)))
			if err != nil {
				continue
			}
			gf, err := extension.ParseGate(raw)
			if err != nil {
				ps.logf("plugin %s: gate %s: %v", p.Record.ID, a.Gate, err)
				continue
			}
			// Auth: the node keeps the credentials out of the assistant's process and adds them at its proxy (#1317).
			g := proto.CommandGate{Plugin: p.Record.ID, Command: gf.Command, Script: gf.Script, Title: gf.Title, BaseEnv: gf.BaseEnv,
				Secret: gf.Secret, AllowedEnv: gf.AllowedEnv, Headers: gf.Headers, PathPrefix: gf.PathPrefix, Actions: gf.Actions, Tool: gf.Tool,
				Auth: gf.ProxyAuth()}
			if gf.SocketEnv != "" {
				// Relayed (#12904): no Auth, so a node from before still runs it on the socket where that is here.
				g.Relay, g.SocketEnv, g.Auth = true, gf.SocketEnv, nil
			}
			if gf.Connector != "" && userRules != nil {
				g.Rules = append(g.Rules, userRules(gf.Connector)...)
			}
			g.Rules = append(g.Rules, ps.assistantGateRules(dynamicCtx, p.Record.ID, a.ID)...)
			g.Rules = append(g.Rules, gf.Rules...)
			if len(gf.Env) > 0 {
				g.Env = ps.assistantCredentials(ctx, p.Record.ID, a.ID, gf.Env)
			}
			out = append(out, g)
		}
	}
	return out
}

// gateCommands are the commands of the enabled extensions' command gates that are for connector id (their gate files'
// connector field), as assistantGates hands them over.
func (ps *extensions) gateCommands(connectorID string) []string {
	var out []string
	if ps == nil {
		return out
	}
	for _, p := range ps.reg.Snapshots() {
		if !p.Record.Enabled || p.Problem != "" || p.Dir == "" {
			continue
		}
		for _, a := range p.Manifest.Assistants() {
			if a.Gate == "" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(a.Gate)))
			if err != nil {
				continue
			}
			if gf, err := extension.ParseGate(raw); err == nil && gf.Connector == connectorID {
				out = append(out, gf.Command)
			}
		}
	}
	return out
}

// assistantCredentials asks a plugin for its gate's credentials (assistant.credentials → {env}), keeping only the
// names its gate file declares; nothing when it cannot answer (the command then says its API is not reachable).
func (ps *extensions) assistantCredentials(ctx context.Context, id, contribution string, names []string) map[string]string {
	hp := ps.get(id)
	if hp == nil || hp.proc == nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := buswire.Call(cctx, hp.proc, extwire.AssistantCredentialsMethod, extwire.AssistantCredentialsParams{
		Contribution: contribution,
	})
	if err != nil {
		ps.logf("plugin %s: assistant.credentials: %v", id, err) // never the values
		return nil
	}
	out := map[string]string{}
	for _, n := range names {
		if v, ok := res.Env[n]; ok {
			out[n] = extension.HostLoopbackURL(v) // a sandboxed program says host.persona.internal; a gate outside it dials 127.0.0.1 (#13540)
		}
	}
	return out
}

// assistantSummary lets the plugin whose gate is titled title rewrite a phone card's text (ids into names:
// assistant.summary → {summary}); the text as it was when none does or it cannot.
func (ps *extensions) assistantSummary(ctx context.Context, title, summary string) (string, bool) {
	if ps == nil {
		return summary, false
	}
	for _, p := range ps.reg.Snapshots() {
		if !p.Record.Enabled || p.Problem != "" || p.Dir == "" {
			continue
		}
		for _, a := range p.Manifest.Assistants() {
			if a.Gate == "" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(a.Gate)))
			if err != nil {
				continue
			}
			gf, err := extension.ParseGate(raw)
			if err != nil || gf.Title != title {
				continue
			}
			hp := ps.get(p.Record.ID)
			if hp == nil || hp.proc == nil {
				return summary, false
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			res, err := buswire.Call(cctx, hp.proc, extwire.AssistantSummaryMethod, extwire.AssistantSummaryParams{
				Contribution: a.ID,
				Summary:      summary,
			})
			cancel()
			if err != nil || strings.TrimSpace(res.Summary) == "" {
				return summary, true
			}
			return res.Summary, true
		}
	}
	return summary, false
}

// assistantLark is what the assistant's machine gets for its skills' commands (proto.AssistantLark): lark-cli's
// settings and rules, and the plugins' command gates.
func (h *Manager) assistantLark(ctx context.Context) (proto.AssistantLark, error) {
	lc := h.cfg.Lark
	// The hand-written rules first (connector_gate's, then lark_gate's), the user's per-chat ones after them
	// (chat_rules.go): a hand-written deny or confirm that matches still wins. Nothing the user made, nothing added.
	larkRules := append(connector.LarkRules(h.cfg.ConnectorGate, h.cfg.LarkGate), connector.LarkRules(h.connectors.UserRules(), nil)...)
	out := proto.AssistantLark{Rules: larkRules, Prefer: lc.Prefer}
	if lc.CLI != nil {
		profile, err := h.larkCLIExecutionProfile(ctx)
		if err != nil {
			return proto.AssistantLark{}, err
		}
		out.CLI = &proto.LarkCLI{Bin: lc.CLI.Bin, Profile: profile}
	}
	out.Gates = h.extensions.assistantGates(ctx, func(id string) []proto.LarkRule {
		if id == connector.Lark {
			return larkRules
		}
		return connector.GateRules(h.cfg.ConnectorGate, id)
	})
	out.MCPServers = h.extensions.assistantMCPServers()
	return out, nil
}

// assistantMCPServers are the enabled extensions' mcp_servers, the first of an id winning (by extension id).
func (ps *extensions) assistantMCPServers() []proto.AssistantMCPServer {
	var out []proto.AssistantMCPServer
	if ps == nil {
		return out
	}
	seen := map[string]bool{}
	for _, p := range ps.reg.Snapshots() {
		if !p.Record.Enabled || p.Problem != "" {
			continue
		}
		if extension.DeclaresMemorySources(p) && len(p.Manifest.MCPServers()) > 0 {
			// Its own MCP servers could recall its entries around the hub's filter (memory_sources.go).
			ps.logf("plugin %s: mcp servers withheld from the assistant: it declares memory_sources", p.Record.ID)
			continue
		}
		for _, m := range p.Manifest.MCPServers() {
			if seen[m.ID] {
				ps.logf("plugin %s: mcp server %s: another extension has it already", p.Record.ID, m.ID)
				continue
			}
			seen[m.ID] = true
			out = append(out, proto.AssistantMCPServer{Plugin: p.Record.ID, ID: m.ID, Command: m.Command, Env: m.Env,
				Args: m.Args, Requires: m.Requires, Allow: m.Allow, Deny: m.Deny})
		}
	}
	return out
}
