package extmgr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestExtensionInstructionBlocksMatchInlineByteForByte(t *testing.T) {
	h, _ := extensionTestHub(t)

	dirSmall := declarativePackage(t, `{
		"manifest_version": 1,
		"id": "small-ext",
		"name": "Small Helper",
		"version": "1.0.0",
		"description": "Concise helper instructions",
		"contributes": {
			"prompts": [{"id": "small-guide", "kind": "instructions", "file": "assistant/guide.md"}]
		}
	}`)
	_ = os.MkdirAll(filepath.Join(dirSmall, "assistant"), 0o755)
	_ = os.WriteFile(filepath.Join(dirSmall, "assistant", "guide.md"), []byte("Keep replies crisp.\n"), 0o644)
	installForTest(t, h, dirSmall)

	dirLarge := declarativePackage(t, `{
		"manifest_version": 1,
		"id": "large-ext",
		"name": "Large Analytics",
		"version": "1.0.0",
		"description": "Run workspace analytics queries",
		"contributes": {
			"prompts": [{"id": "large-guide", "kind": "instructions", "file": "assistant/guide.md"}]
		}
	}`)
	_ = os.MkdirAll(filepath.Join(dirLarge, "assistant"), 0o755)
	largeBody := "# Large Analytics\n\n" + strings.Repeat("Run analytics carefully with bounded filters.\n", 20)
	_ = os.WriteFile(filepath.Join(dirLarge, "assistant", "guide.md"), []byte(largeBody), 0o644)
	installForTest(t, h, dirLarge)

	ctx := context.Background()
	inline := h.extensions.extensionInstructions(ctx, "")
	joined, blocks := h.extensions.extensionInstructionBlocks(ctx, "")
	if joined != inline {
		t.Fatalf("extensionInstructionBlocks string != extensionInstructions")
	}
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2: %+v", len(blocks), blocks)
	}
	var rebuilt strings.Builder
	for _, blk := range blocks {
		rebuilt.WriteString(blk.Content)
	}
	if rebuilt.String() != inline {
		t.Fatalf("concatenated block.Content != inline")
	}
	byExt := map[string]assistantwire.ExtensionInstructionBlock{}
	for _, blk := range blocks {
		byExt[blk.Extension] = blk
	}
	if got := byExt["large-ext"]; got.DisplayName != "Large Analytics" || got.Summary != "Run workspace analytics queries" || !strings.Contains(got.Body, "Run analytics carefully") {
		t.Fatalf("unexpected large-ext block: %+v", got)
	}

	rawResp, err := h.assistantAppCall(ctx, assistantwire.AppCall{
		AppID:  assistantwire.AppPlugins,
		Method: assistantwire.PluginsAssistant,
	})
	if err != nil {
		t.Fatalf("assistantAppCall(plugins.assistant): %v", err)
	}
	resp, ok := rawResp.(pluginsAssistantResponse)
	if !ok {
		t.Fatalf("expected typed pluginsAssistantResponse, got %T", rawResp)
	}
	if resp.Instructions != inline || len(resp.InstructionBlocks) != 2 {
		t.Fatalf("unexpected pluginsAssistantResponse: len(blocks)=%d", len(resp.InstructionBlocks))
	}
}
