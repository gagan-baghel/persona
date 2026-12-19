package mcpserver

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestGuardToolResultPreservesHeadTailAndErrors(t *testing.T) {
	full := "HEADER: report\n" +
		strings.Repeat("filler line 0123456789\n", 500) +
		"ERROR: upstream returned 503\n" +
		strings.Repeat("more filler 9876543210\n", 500) +
		"FINAL LINK: https://example.com/pr/77\n"

	res := proto.TextResult(full, false)
	guardToolResultWithLimit("kb_search", &res, 4096)
	got := res.Content[0].Text
	if len(got) > 4096 || !utf8.ValidString(got) {
		t.Fatalf("guarded result exceeded limit or invalid UTF-8: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	for _, want := range []string{"HEADER: report", "kb_search truncated: kept head+tail", "ERROR: upstream returned 503", "FINAL LINK: https://example.com/pr/77"} {
		if !strings.Contains(got, want) {
			t.Fatalf("guarded result missing %q:\n%s", want, got)
		}
	}

	// Meta search tools keep valid JSON untouched.
	searchRes := proto.TextResult(full, false)
	guardToolResultWithLimit("persona_tools_search", &searchRes, 4096)
	if searchRes.Content[0].Text != full {
		t.Fatal("persona_tools_search must be exempt from text head+tail truncation")
	}
}
