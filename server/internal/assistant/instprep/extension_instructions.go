package instprep

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	claudeExtGuidesRelPrefix = ".claude/skills/persona-ext-guides/references/"
	agentsExtGuidesRelPrefix = ".agents/skills/persona-ext-guides/references/"
	maxSummaryRunes          = 72
)

// PreparedExtensions is the prepared inline and optional indexed representation of extension instructions.
type PreparedExtensions struct {
	inlineText   string
	claudeText   string
	agentsText   string
	guides       []nodeproto.ExtensionGuideFile
	guidesDigest string
	hasIndexed   bool
}

// InlineText returns the unmodified inline extension instructions text.
func (p PreparedExtensions) InlineText() string { return p.inlineText }

// ClaudeText returns the effective extension instructions text for CLAUDE.md.
func (p PreparedExtensions) ClaudeText() string { return p.claudeText }

// AgentsText returns the effective extension instructions text for AGENTS.md.
func (p PreparedExtensions) AgentsText() string { return p.agentsText }

// Guides returns the materialized extension guide reference files.
func (p PreparedExtensions) Guides() []nodeproto.ExtensionGuideFile { return p.guides }

// GuidesDigest returns the content digest of materialized guides (empty when not indexed).
func (p PreparedExtensions) GuidesDigest() string { return p.guidesDigest }

// HasIndexed reports whether at least one extension block was materialized to a managed guide file.
func (p PreparedExtensions) HasIndexed() bool { return p.hasIndexed }

// PrepareExtensionInstructions partitions extension instruction blocks under mode.
// When mode is "" or "inline" (the default), InlineText, ClaudeText, and AgentsText are
// byte-for-byte identical to fullInstructions and HasIndexed is false.
// When mode is "indexed", blocks with aggregated body <= 512 UTF-8 bytes stay inline while
// larger blocks are materialized into 1-hop managed reference files with compact index entries.
func PrepareExtensionInstructions(mode, fullInstructions string, blocks []assistantwire.ExtensionInstructionBlock) PreparedExtensions {
	res := PreparedExtensions{
		inlineText: fullInstructions,
		claudeText: fullInstructions,
		agentsText: fullInstructions,
	}
	if !IsExtensionInstructionsIndexed(mode) || len(blocks) == 0 {
		return res
	}

	var inlineBuf strings.Builder
	type pendingGuide struct {
		block   assistantwire.ExtensionInstructionBlock
		body    string
		base    string
		summary string
	}
	var materialized []pendingGuide
	baseCounts := map[string]int{}

	for _, blk := range blocks {
		body := strings.TrimSpace(blk.Body)
		if body == "" {
			body = strings.TrimSpace(blk.Content)
		}
		if len(body) <= ExtensionInstructionInlineLimitBytes {
			inlineBuf.WriteString(blk.Content)
			continue
		}
		base := sanitizeGuideSlug(blk.Extension)
		baseCounts[base]++
		materialized = append(materialized, pendingGuide{
			block:   blk,
			body:    body,
			base:    base,
			summary: extractGuideSummary(blk.Summary, body),
		})
	}

	if len(materialized) == 0 {
		return res
	}

	usedNames := map[string]bool{}
	guides := make([]nodeproto.ExtensionGuideFile, 0, len(materialized))
	claudeEntries := make([]prompts.ExtensionGuideEntry, 0, len(materialized))
	agentsEntries := make([]prompts.ExtensionGuideEntry, 0, len(materialized))

	for _, item := range materialized {
		fileName := uniqueGuideFileName(item.base, item.block.Extension, baseCounts[item.base] > 1, usedNames)
		displayName := strings.TrimSpace(item.block.DisplayName)
		if displayName == "" {
			displayName = strings.TrimSpace(item.block.Extension)
		}
		guides = append(guides, nodeproto.ExtensionGuideFile{
			FileName: fileName,
			Content:  prompts.RenderExtensionGuideFile(displayName, item.block.Extension, item.body),
		})
		claudeEntries = append(claudeEntries, prompts.ExtensionGuideEntry{
			Extension:   strings.TrimSpace(item.block.Extension),
			DisplayName: displayName,
			Summary:     item.summary,
			Path:        claudeExtGuidesRelPrefix + fileName,
		})
		agentsEntries = append(agentsEntries, prompts.ExtensionGuideEntry{
			Extension:   strings.TrimSpace(item.block.Extension),
			DisplayName: displayName,
			Summary:     item.summary,
			Path:        agentsExtGuidesRelPrefix + fileName,
		})
	}

	inlinePrefix := inlineBuf.String()
	res.claudeText = inlinePrefix + prompts.RenderExtensionGuidesIndex(claudeEntries)
	res.agentsText = inlinePrefix + prompts.RenderExtensionGuidesIndex(agentsEntries)
	res.guides = guides
	res.guidesDigest = digestGuides(guides)
	res.hasIndexed = true
	return res
}

// EffectiveExtensionInstructionsText returns the persistent extension instruction text that lands in
// CLAUDE.md under mode (for read-only size observability in SelfCheckInstructionBloat).
func EffectiveExtensionInstructionsText(mode, fullInstructions string, blocks []assistantwire.ExtensionInstructionBlock) string {
	return PrepareExtensionInstructions(mode, fullInstructions, blocks).claudeText
}

// VariantInputs collects the rendered baseline instruction variants before attaching extension instructions.
type VariantInputs struct {
	full               string
	workGuide          string
	viewsGuide         string
	nonClaude          nodeproto.AssistantInstructionVariants
	appendToWorkGuide  bool
	preparedExtensions PreparedExtensions
}

// NewVariantInputs constructs VariantInputs for AssembleVariants.
func NewVariantInputs(full, workGuide, viewsGuide string, nonClaude nodeproto.AssistantInstructionVariants, appendToWorkGuide bool, prep PreparedExtensions) VariantInputs {
	return VariantInputs{
		full:               full,
		workGuide:          workGuide,
		viewsGuide:         viewsGuide,
		nonClaude:          nonClaude,
		appendToWorkGuide:  appendToWorkGuide,
		preparedExtensions: prep,
	}
}

// VariantOutputs holds the full inline payloads (always populated for backward compatibility and fallback)
// plus the optional indexed payload when indexed mode materialized at least one large extension.
type VariantOutputs struct {
	claudeMD     string
	workGuideMD  string
	viewsGuideMD string
	nonClaude    nodeproto.AssistantInstructionVariants
	index        *nodeproto.ExtensionInstructionsIndex
}

// ClaudeMD returns the full inline CLAUDE.md text.
func (o VariantOutputs) ClaudeMD() string { return o.claudeMD }

// WorkGuideMD returns the full inline work-guide CLAUDE.md text.
func (o VariantOutputs) WorkGuideMD() string { return o.workGuideMD }

// ViewsGuideMD returns the full inline views-guide CLAUDE.md text.
func (o VariantOutputs) ViewsGuideMD() string { return o.viewsGuideMD }

// NonClaude returns the full inline non-Claude instruction variants.
func (o VariantOutputs) NonClaude() nodeproto.AssistantInstructionVariants { return o.nonClaude }

// Index returns the optional opt-in indexed payload (nil in inline mode or when all blocks stay inline).
func (o VariantOutputs) Index() *nodeproto.ExtensionInstructionsIndex { return o.index }

// AssembleVariants attaches full inline extension instructions to the baseline variants and, when
// PreparedExtensions.HasIndexed is true, constructs the opt-in ExtensionInstructionsIndex payload.
func AssembleVariants(in VariantInputs) VariantOutputs {
	ext := in.preparedExtensions
	out := VariantOutputs{
		claudeMD: in.full + ext.inlineText,
	}
	if in.workGuide != "" {
		if in.appendToWorkGuide {
			out.workGuideMD = in.workGuide + ext.inlineText
		} else {
			out.workGuideMD = in.workGuide
		}
	}
	if in.viewsGuide != "" {
		out.viewsGuideMD = in.viewsGuide + ext.inlineText
	}
	if in.nonClaude.Full != "" {
		out.nonClaude = nodeproto.AssistantInstructionVariants{
			Full:  in.nonClaude.Full + ext.inlineText,
			Views: in.nonClaude.Views + ext.inlineText,
		}
		if in.nonClaude.WorkGuide != "" {
			out.nonClaude.WorkGuide = in.nonClaude.WorkGuide + ext.inlineText
		}
	}

	if !ext.hasIndexed {
		return out
	}

	idx := &nodeproto.ExtensionInstructionsIndex{
		Guides:   ext.guides,
		ClaudeMD: in.full + ext.claudeText,
	}
	if in.workGuide != "" {
		if in.appendToWorkGuide {
			idx.WorkGuideMD = in.workGuide + ext.claudeText
		} else {
			idx.WorkGuideMD = in.workGuide
		}
	}
	if in.viewsGuide != "" {
		idx.ViewsGuideMD = in.viewsGuide + ext.claudeText
	}
	if in.nonClaude.Full != "" {
		idx.NonClaude = nodeproto.AssistantInstructionVariants{
			Full:  in.nonClaude.Full + ext.agentsText,
			Views: in.nonClaude.Views + ext.agentsText,
		}
		if in.nonClaude.WorkGuide != "" {
			idx.NonClaude.WorkGuide = in.nonClaude.WorkGuide + ext.agentsText
		}
	} else {
		// Even without separate non-Claude base text, point AGENTS.md to .agents/skills/ references.
		idx.NonClaude.Full = in.full + ext.agentsText
		if in.viewsGuide != "" {
			idx.NonClaude.Views = in.viewsGuide + ext.agentsText
		}
		if in.workGuide != "" && in.appendToWorkGuide {
			idx.NonClaude.WorkGuide = in.workGuide + ext.agentsText
		}
	}
	out.index = idx
	return out
}

// RenderInstructionVariants renders the full, work-guide, and views-guide variants for d.
func RenderInstructionVariants(d prompts.AssistantClaudeMD, workGuide bool) nodeproto.AssistantInstructionVariants {
	var variants nodeproto.AssistantInstructionVariants
	d.FullViewGuide = true
	variants.Full = prompts.RenderAssistantClaudeMD(d)
	if workGuide {
		d.WorkGuide = true
		variants.WorkGuide = prompts.RenderAssistantClaudeMD(d)
	}
	d.FullViewGuide = false
	variants.Views = prompts.RenderAssistantClaudeMD(d)
	return variants
}

// ApplyPhoneToolFlags populates phone-tool availability flags on d from the registered phone tool names.
func ApplyPhoneToolFlags(d *prompts.AssistantClaudeMD, toolNames []string) {
	for _, name := range toolNames {
		if strings.HasPrefix(name, "phone_") && !strings.HasPrefix(name, "phone_write_queue_") &&
			!strings.HasPrefix(name, "phone_calendar_") {
			d.PhoneTools = true
		}
		if name == "phone_reminders_create" {
			d.PhoneLocationReminders = true
		}
		if isPhoneSystemOpTool(name) {
			d.PhoneSystemOps = true
		}
		if name == "phone_calendar_events" {
			d.PhoneCalendar = true
		}
		if name == "phone_calendar_update_event" || name == "phone_calendar_delete_event" {
			d.PhoneCalendarWrite = true
		}
	}
}

func isPhoneSystemOpTool(name string) bool {
	for _, prefix := range []string{
		"phone_contacts_",
		"phone_messages_",
		"phone_call_",
		"phone_maps_",
		"phone_media_",
		"phone_alarm_",
		"phone_alarms_",
		"phone_timer_",
		"phone_shortcuts_",
		"phone_home_",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// SkillDigests summarizes the plugin skills payload from plugins.assistant so prepareSpaceIf can skip
// redundant assistant.prepare calls when nothing changed.
func SkillDigests(raw json.RawMessage) (digests string, files bool) {
	var skills []struct {
		Name    string              `json:"name"`
		Plugin  string              `json:"plugin"`
		Digest  string              `json:"digest"`
		Files   map[string]struct{} `json:"files"`
		Granted bool                `json:"granted"`
	}
	_ = json.Unmarshal(raw, &skills) // null from a manager without plugins: none
	var b strings.Builder
	for _, sk := range skills {
		fmt.Fprintf(&b, "%s/%s %s", sk.Plugin, sk.Name, sk.Digest)
		if sk.Granted {
			b.WriteString(" granted")
		}
		b.WriteString("\n")
		files = files || len(sk.Files) > 0
	}
	return b.String(), files
}

func sanitizeGuideSlug(ext string) string {
	raw := strings.ToLower(strings.TrimSpace(ext))
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
			lastDash = false
		case r == '.':
			// Disallow leading dots or consecutive dots ("..").
			if b.Len() > 0 && !strings.HasSuffix(b.String(), ".") {
				b.WriteRune('.')
				lastDash = false
			}
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-._")
	if slug == "" || strings.Contains(slug, "..") {
		return "extension"
	}
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-._")
		if slug == "" {
			return "extension"
		}
	}
	return slug
}

func uniqueGuideFileName(base, rawExt string, collided bool, used map[string]bool) string {
	candidate := base + ".md"
	if !collided && !used[candidate] {
		used[candidate] = true
		return candidate
	}
	sum := sha256.Sum256([]byte(rawExt))
	suffix := hex.EncodeToString(sum[:4])
	candidate = base + "-" + suffix + ".md"
	for used[candidate] {
		sum = sha256.Sum256(sum[:])
		candidate = base + "-" + hex.EncodeToString(sum[:4]) + ".md"
	}
	used[candidate] = true
	return candidate
}

func extractGuideSummary(manifestSummary, body string) string {
	if s := cleanOneLineSummary(manifestSummary); s != "" {
		return s
	}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "<!--") || strings.HasPrefix(trimmed, "---") {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#>*+- \t")
		if s := cleanOneLineSummary(trimmed); s != "" {
			return s
		}
	}
	return "Extension usage guide"
}

func cleanOneLineSummary(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) || r == '`' || r == '\r' || r == '\n' {
			if b.Len() > 0 && !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		b.WriteRune(r)
		space = false
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return ""
	}
	runes := []rune(out)
	if len(runes) > maxSummaryRunes {
		out = strings.TrimSpace(string(runes[:maxSummaryRunes-1])) + "…"
	}
	return out
}

func digestGuides(guides []nodeproto.ExtensionGuideFile) string {
	h := sha256.New()
	for _, g := range guides {
		h.Write([]byte(g.FileName))
		h.Write([]byte{0})
		h.Write([]byte(g.Content))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
