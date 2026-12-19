package supervisequeue

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestReadonlyStopTextFormatsClosedCodes(t *testing.T) {
	text := ReadonlyStopText(i18n.En, assistantwire.NewReadonlyStopDetails("PowerShell", "write_denied"))
	if !strings.Contains(text, "PowerShell") || !strings.Contains(text, "mutating tool") {
		t.Fatalf("unexpected formatted text: %q", text)
	}
	unknown := ReadonlyStopText(i18n.En, assistantwire.NewReadonlyStopDetails("rm -rf /", "raw_secret"))
	if strings.Contains(unknown, "rm -rf") || strings.Contains(unknown, "raw_secret") {
		t.Fatalf("uncontrolled values leaked into alert text: %q", unknown)
	}
}
