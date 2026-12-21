package cardreport

import "testing"

func TestStrictWithLegacyKeepsDistinctLegacyLink(t *testing.T) {
	got, err := StrictWithLegacy(
		"https://example.com/legacy",
		[]Link{{Label: "New", URL: "https://example.com/new"}},
	)
	if err != nil {
		t.Fatalf("StrictWithLegacy: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want structured + distinct legacy (2), got %+v", got)
	}
	if got[0].URL != "https://example.com/new" || got[1].URL != "https://example.com/legacy" {
		t.Fatalf("legacy must be appended after labelled links, got %+v", got)
	}
}

func TestStrictWithLegacyDeduplicatesSameURL(t *testing.T) {
	got, err := StrictWithLegacy(
		"https://example.com/same",
		[]Link{{Label: "First", URL: "https://example.com/same"}},
	)
	if err != nil {
		t.Fatalf("StrictWithLegacy: %v", err)
	}
	if len(got) != 1 || got[0].Label != "First" {
		t.Fatalf("legacy duplicate must collapse to the labelled link, got %+v", got)
	}
}

func TestStrictWithLegacyKeepsLocalLegacy(t *testing.T) {
	got, err := StrictWithLegacy(
		"/tmp/pr33237-report.md",
		[]Link{{URL: "https://example.com/a"}},
	)
	if err != nil {
		t.Fatalf("StrictWithLegacy: %v", err)
	}
	if len(got) != 2 || got[1].URL != "/tmp/pr33237-report.md" {
		t.Fatalf("local legacy must survive for materialization, got %+v", got)
	}
}

func TestStrictWithLegacyRejectsBadLegacyWithLinkPrefix(t *testing.T) {
	if _, err := StrictWithLegacy("javascript:alert(1)", []Link{{URL: "https://example.com/a"}}); err == nil {
		t.Fatal("unsafe legacy accepted")
	} else if got := err.Error(); len(got) < 5 || got[:5] != "link:" {
		t.Fatalf("legacy error must keep the stable link: prefix, got %q", got)
	}
}

func TestStrictWithLegacyEmptyLegacyMatchesStrict(t *testing.T) {
	got, err := StrictWithLegacy("", []Link{{URL: "https://example.com/a"}})
	if err != nil || len(got) != 1 {
		t.Fatalf("empty legacy: got %+v err=%v", got, err)
	}
}
