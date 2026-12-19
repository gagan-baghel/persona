package outboundtext_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
	"github.com/nwverse/persona/server/internal/i18n"
)

// A chat title that only repeats the target id in another case is not shown beside it (from the root's message_send
// M5 security review, MAJOR-1).
func TestFormatTargetDropsACaseVariantTitle(t *testing.T) {
	if got := outboundtext.FormatTarget(i18n.En, "oc_example_group", "OC_EXAMPLE_GROUP"); got != "oc_example_group" {
		t.Fatalf("FormatTarget duplicated case-variant target: %q", got)
	}
}
