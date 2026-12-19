package larkfamily

import (
	"slices"
	"testing"
)

func TestLarkFamily(t *testing.T) {
	for _, s := range []string{"lark", "larkcli", " larksync "} {
		if !IsSource(s) {
			t.Errorf("IsSource(%q) = false", s)
		}
	}
	for _, s := range []string{"", "mail", "LARK", "feishu"} {
		if IsSource(s) {
			t.Errorf("IsSource(%q) = true", s)
		}
	}
	if !slices.IsSorted(Connectors()) || len(Connectors()) != 3 {
		t.Fatalf("Connectors: %v", Connectors())
	}
	if !IsOpenPlatformID("oc_a1") || !IsOpenPlatformID("ou_a1") || IsOpenPlatformID("feed-1") {
		t.Fatal("IsOpenPlatformID")
	}
	if !SameRefSpace("om_1", "om_2") || !SameRefSpace("g-1", "g-2") || SameRefSpace("om_1", "g-1") {
		t.Fatal("SameRefSpace")
	}
	for thread, want := range map[string]string{
		"larkcli:chat:oc_abc":         "oc_abc",
		"larkcli:chat:oc_abc:t1":      "oc_abc",
		"chat:feed-1":                 "feed-1",
		"chat:account-1:feed-1":       "feed-1",
		"larkcli:chat:not-a-chat":     "",
		"telegram:12":                 "",
		"":                            "",
		"chat:":                       "",
		"larkcli:chat:oc_abc!invalid": "",
	} {
		if got := Chat(thread); got != want {
			t.Errorf("Chat(%q) = %q, want %q", thread, got, want)
		}
	}
	if got := Forms(" chat:feed-1 "); !slices.Equal(got, []string{"chat:feed-1", "feed-1"}) {
		t.Fatalf("Forms of a thread: %v", got)
	}
	if got := Forms("oc_abc"); !slices.Equal(got, []string{"oc_abc"}) {
		t.Fatalf("Forms of a chat id: %v", got)
	}
	if Forms("  ") != nil {
		t.Fatal("Forms of nothing")
	}
}
