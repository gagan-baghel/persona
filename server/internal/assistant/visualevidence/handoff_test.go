package visualevidence

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCountTurnImagesCountsAgentProductsOnly(t *testing.T) {
	items := []proto.Item{
		{Role: "assistant", Kind: proto.KindText, Text: "done"},
		{Role: "assistant", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png"}},
		{Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png"}, ToolUseID: "call_1"},
		{Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png"}}, // owner pasted image
		{Role: "user", Kind: proto.KindText, Text: "look"},
	}
	if n := CountTurnImages(items); n != 2 {
		t.Fatalf("CountTurnImages = %d, want 2 (assistant image + tool-result image)", n)
	}
}

func TestMissingHandoffHint(t *testing.T) {
	if got := MissingHandoffHint(0, 0); got != "" {
		t.Fatalf("no images must give no hint: %q", got)
	}
	if got := MissingHandoffHint(2, 3); got != "" {
		t.Fatalf("attached screenshots must suppress hint: %q", got)
	}
	hint := MissingHandoffHint(0, 2)
	if !strings.Contains(hint, "2 images") || !strings.Contains(hint, "not attached") || !strings.Contains(hint, "does not block") {
		t.Fatalf("hint missing count/wording: %q", hint)
	}
	single := MissingHandoffHint(0, 1)
	if !strings.Contains(single, "1 image") {
		t.Fatalf("singular wording: %q", single)
	}
	check := MissingHandoffHintForCheck(0, 4)
	if !strings.Contains(check, "verification card") || !strings.Contains(check, "todo_evidence_add") {
		t.Fatalf("check hint wrong channel: %q", check)
	}
}
