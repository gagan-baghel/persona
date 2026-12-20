package relayfold

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

// When even the shortest starts do not fit, the index lists the relays that do and counts the rest.
func TestIndexCountsRelaysThatDoNotFit(t *testing.T) {
	var items []prompts.RelayLaterItem
	for i := range 40 {
		items = append(items, prompts.RelayLaterItem{FromID: fmt.Sprintf("conv-%02d", i), FromTitle: fmt.Sprintf("Sender %02d", i),
			At: fmt.Sprintf("12-17 09:%02d", i), Text: strings.Repeat("detail ", 80)})
	}
	const limit = 900
	index := Index(items, "English", limit)
	if encoded, _ := json.Marshal(index); len(encoded)-2 > limit {
		t.Fatalf("index is %d bytes encoded, over %d:\n%s", len(encoded)-2, limit, index)
	}
	shown := strings.Count(index, `From the conversation "Sender `)
	m := regexp.MustCompile(`\+(\d+) more quiet messages are in this event`).FindStringSubmatch(index)
	if shown == 0 || m == nil {
		t.Fatalf("index should list some relays and count the rest:\n%s", index)
	}
	if more, _ := strconv.Atoi(m[1]); shown+more != len(items) {
		t.Fatalf("index lists %d and counts %d more, want %d in all:\n%s", shown, more, len(items), index)
	}
	if Index(nil, "English", limit) != "" {
		t.Fatal("no relays should give no index")
	}
}

// A start is one line, cut at a UTF-8 boundary and marked when cut.
func TestStartCutsAtARuneBoundary(t *testing.T) {
	if got := start("a\n  b", 48); got != "a b" {
		t.Fatalf("start = %q, want the text on one line", got)
	}
	got := start(strings.Repeat("背景", 30), 50)
	if len(got) > 50 || !strings.HasSuffix(got, "…") || !utf8.ValidString(got) {
		t.Fatalf("start = %q (%d bytes), want at most 50 valid bytes ending in a mark", got, len(got))
	}
}
