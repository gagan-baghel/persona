package outboundtext_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
)

// The rule check sees through HTML entities and full-width forms: the bare outboundscan.HasSignal misses the hidden
// cases below today, so they fail if PrivacySignal stops decoding.
func TestPrivacySignalDecodesBeforeScanning(t *testing.T) {
	const plain = "My personal phone is +1 (202) 555-0142."
	if !outboundtext.PrivacySignal(plain) {
		t.Fatalf("PrivacySignal(%q) = false, want true", plain)
	}
	for _, hidden := range []string{
		"My personal phone is &#43;&#49; &#40;&#50;&#48;&#50;&#41; &#53;&#53;&#53;&#45;&#48;&#49;&#52;&#50;.",
		"My personal phone is ＋１ （２０２） ５５５－０１４２.",
	} {
		if !outboundtext.PrivacySignal(hidden) {
			t.Fatalf("PrivacySignal(%q) = false, want true", hidden)
		}
	}
	if outboundtext.PrivacySignal("Please review the build log.") {
		t.Fatal("PrivacySignal on a plain request = true, want false")
	}
}
