package instprep

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestPrepareExtensionInstructionsInlineByteIdentical(t *testing.T) {
	body := strings.Repeat("detailed guidance line\n", 120)
	content := "\n\n<!-- plugin big-ext -->\n" + body + "\n"
	blocks := []assistantwire.ExtensionInstructionBlock{
		{Extension: "big-ext", DisplayName: "Big Ext", Summary: "Handles big workflows", Content: content, Body: body},
	}

	for _, mode := range []string{"", "inline"} {
		res := PrepareExtensionInstructions(mode, content, blocks)
		if res.HasIndexed() {
			t.Fatalf("mode %q unexpectedly indexed", mode)
		}
		if res.InlineText() != content || res.ClaudeText() != content || res.AgentsText() != content {
			t.Fatalf("mode %q altered output bytes", mode)
		}
		if len(res.Guides()) != 0 || res.GuidesDigest() != "" {
			t.Fatalf("mode %q produced guides: %+v", mode, res)
		}
	}
}

func TestPrepareExtensionInstructionsThreshold512Bytes(t *testing.T) {
	exact512 := strings.Repeat("a", ExtensionInstructionInlineLimitBytes)
	over512 := strings.Repeat("b", ExtensionInstructionInlineLimitBytes+1)

	smallContent := "\n\n<!-- plugin small-ext -->\n" + exact512 + "\n"
	largeContent := "\n\n<!-- plugin large-ext -->\n" + over512 + "\n"
	full := smallContent + largeContent
	blocks := []assistantwire.ExtensionInstructionBlock{
		{Extension: "small-ext", DisplayName: "Small Ext", Summary: "Small summary", Content: smallContent, Body: exact512},
		{Extension: "large-ext", DisplayName: "Large Ext", Summary: "Large summary", Content: largeContent, Body: over512},
	}

	res := PrepareExtensionInstructions("indexed", full, blocks)
	if !res.HasIndexed() {
		t.Fatalf("expected HasIndexed=true")
	}
	if len(res.Guides()) != 1 || res.Guides()[0].FileName != "large-ext.md" {
		t.Fatalf("unexpected guides: %+v", res.Guides())
	}
	if !strings.Contains(res.ClaudeText(), exact512) {
		t.Fatalf("512-byte extension did not stay inline")
	}
	if strings.Contains(res.ClaudeText(), over512) {
		t.Fatalf("513-byte extension body leaked into CLAUDE.md index")
	}
	if !strings.Contains(res.ClaudeText(), ".claude/skills/persona-ext-guides/references/large-ext.md") {
		t.Fatalf("missing claude reference path in %s", res.ClaudeText())
	}
	if !strings.Contains(res.AgentsText(), ".agents/skills/persona-ext-guides/references/large-ext.md") {
		t.Fatalf("missing agents reference path in %s", res.AgentsText())
	}
	if !strings.Contains(res.Guides()[0].Content, over512) {
		t.Fatalf("materialized guide missing full body")
	}
}

func TestPrepareExtensionInstructionsMultiExtensionShrinksOver85PercentAndBelow19KiB(t *testing.T) {
	const numExt = 10
	var fullBuf strings.Builder
	blocks := make([]assistantwire.ExtensionInstructionBlock, 0, numExt)
	for i := range numExt {
		extID := fmt.Sprintf("ext-suite-%02d", i)
		body := fmt.Sprintf("# Suite %02d\n\n%s", i, strings.Repeat("Use this extension for specialized workflow steps and structured checks.\n", 60))
		content := "\n\n<!-- plugin " + extID + " -->\n" + body + "\n"
		fullBuf.WriteString(content)
		blocks = append(blocks, assistantwire.ExtensionInstructionBlock{
			Extension:   extID,
			DisplayName: fmt.Sprintf("Suite %02d", i),
			Summary:     fmt.Sprintf("Workflow automation helper %02d", i),
			Content:     content,
			Body:        body,
		})
	}
	full := fullBuf.String()
	if len(full) < 40*1024 {
		t.Fatalf("expected multi-extension inline size >= 40 KB, got %d", len(full))
	}

	res := PrepareExtensionInstructions("indexed", full, blocks)
	if !res.HasIndexed() || len(res.Guides()) != numExt {
		t.Fatalf("expected %d guides, got indexed=%v len=%d", numExt, res.HasIndexed(), len(res.Guides()))
	}
	reduction := 1.0 - float64(len(res.ClaudeText()))/float64(len(full))
	if reduction < 0.85 {
		t.Fatalf("expected >= 85%% reduction, got %.2f%% (inline=%d, indexed=%d)", reduction*100, len(full), len(res.ClaudeText()))
	}
	// Combined with a realistic 10 KiB base prompt, total must stay comfortably under 19 KiB.
	const basePromptBytes = 10 * 1024
	if basePromptBytes+len(res.ClaudeText()) >= 19*1024 {
		t.Fatalf("combined size %d >= 19 KiB", basePromptBytes+len(res.ClaudeText()))
	}
}

func TestPrepareExtensionInstructionsBodyUpdateKeepsIndexStable(t *testing.T) {
	bodyV1 := "# Analytics Guide\n\n" + strings.Repeat("Version one body paragraph.\n", 40)
	bodyV2 := "# Analytics Guide\n\n" + strings.Repeat("Version two completely rewritten body paragraph.\n", 50)

	makeBlock := func(body string) (string, []assistantwire.ExtensionInstructionBlock) {
		c := "\n\n<!-- plugin analytics -->\n" + body + "\n"
		return c, []assistantwire.ExtensionInstructionBlock{
			{Extension: "analytics", DisplayName: "Analytics", Summary: "Query workspace analytics", Content: c, Body: body},
		}
	}
	full1, blocks1 := makeBlock(bodyV1)
	full2, blocks2 := makeBlock(bodyV2)

	r1 := PrepareExtensionInstructions("indexed", full1, blocks1)
	r2 := PrepareExtensionInstructions("indexed", full2, blocks2)

	if r1.ClaudeText() != r2.ClaudeText() {
		t.Fatalf("CLAUDE.md index changed on body-only edit:\n%s\nvs\n%s", r1.ClaudeText(), r2.ClaudeText())
	}
	if r1.AgentsText() != r2.AgentsText() {
		t.Fatalf("AGENTS.md index changed on body-only edit")
	}
	if r1.GuidesDigest() == r2.GuidesDigest() {
		t.Fatalf("GuidesDigest did not change when materialized body changed")
	}
}

func TestPrepareExtensionInstructionsSanitizationAndCollisionDisambiguation(t *testing.T) {
	body := strings.Repeat("long extension guide content\n", 40)
	blocks := []assistantwire.ExtensionInstructionBlock{
		{Extension: "../Evil/Ext", DisplayName: "Evil A", Content: body, Body: body},
		{Extension: "evil_ext", DisplayName: "Evil B", Content: body, Body: body},
		{Extension: "evil/ext", DisplayName: "Evil C", Content: body, Body: body},
	}
	res := PrepareExtensionInstructions("indexed", body+body+body, blocks)
	if !res.HasIndexed() || len(res.Guides()) != 3 {
		t.Fatalf("expected 3 guides, got %d", len(res.Guides()))
	}
	seen := map[string]bool{}
	for _, g := range res.Guides() {
		if strings.Contains(g.FileName, "..") || strings.ContainsAny(g.FileName, `/\`) || strings.HasPrefix(g.FileName, ".") {
			t.Fatalf("unsafe filename %q", g.FileName)
		}
		if seen[g.FileName] {
			t.Fatalf("colliding filename %q", g.FileName)
		}
		seen[g.FileName] = true
	}
}

func TestAssembleVariantsPreservesFullFallbackAndBuildsIndex(t *testing.T) {
	body := strings.Repeat("x", 800)
	content := "\n\n<!-- plugin demo -->\n" + body + "\n"
	prep := PrepareExtensionInstructions("indexed", content, []assistantwire.ExtensionInstructionBlock{
		{Extension: "demo", DisplayName: "Demo", Summary: "Demo tools", Content: content, Body: body},
	})
	out := AssembleVariants(NewVariantInputs(
		"# Base Full\n",
		"# Base Work\n",
		"# Base Views\n",
		nodeproto.AssistantInstructionVariants{Full: "# NC Full\n", WorkGuide: "# NC Work\n", Views: "# NC Views\n"},
		true,
		prep,
	))
	if out.ClaudeMD() != "# Base Full\n"+content {
		t.Fatalf("full ClaudeMD fallback altered")
	}
	if out.ViewsGuideMD() != "# Base Views\n"+content {
		t.Fatalf("full ViewsGuideMD fallback altered")
	}
	if out.Index() == nil || len(out.Index().Guides) != 1 {
		t.Fatalf("expected Index with 1 guide, got %+v", out.Index())
	}
	if out.Index().ClaudeMD != "# Base Full\n"+prep.ClaudeText() {
		t.Fatalf("unexpected indexed ClaudeMD")
	}
	if out.Index().NonClaude.Views != "# NC Views\n"+prep.AgentsText() {
		t.Fatalf("unexpected indexed NonClaude.Views")
	}
}
