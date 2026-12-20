package inboxread

import "testing"

func TestSoftMatchHelpers(t *testing.T) {
	if got := SoftNormalize("  Example   Review\t"); got != "example review" {
		t.Fatalf("SoftNormalize = %q", got)
	}
	if !SoftPhrase("Ask Alice Example to check", "alice example") || SoftPhrase("AliceExample", "alice") {
		t.Fatal("SoftPhrase boundary mismatch")
	}
	if !SoftGroupPhrase("Example Review: check issue", "Example Review") || SoftGroupPhrase("Example Review Extended", "Example Review") {
		t.Fatal("SoftGroupPhrase delimiter mismatch")
	}
	if !SoftSharedURL("see https://example.com/issues/7", "https://example.com/issues/7") || SoftSharedURL("https://example.com/", "https://example.com/") {
		t.Fatal("SoftSharedURL mismatch")
	}
	if SoftDistinct("short text") || !SoftDistinct("Please investigate the upload retry regression in release candidate seven") {
		t.Fatal("SoftDistinct mismatch")
	}
}
