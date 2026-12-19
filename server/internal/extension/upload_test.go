package extension

import (
	"fmt"
	"strings"
	"testing"
)

func withUpload(t *testing.T, placement string, upload map[string]any) []byte {
	t.Helper()
	return with(t, func(m map[string]any) {
		m["contributes"] = map[string]any{"ui": []any{map[string]any{"id": "shelf", "title": "书架", "placement": placement, "upload": upload}}}
	})
}

// A page's upload is held to what the hub takes, and shown and agreed to like a permission.
func TestUploadDeclaration(t *testing.T) {
	ok := map[string]any{"accept": []any{".epub", ".txt"}, "max_bytes": 200 << 20}
	for _, placement := range []string{"nav_page", "extension_page", "side_panel"} {
		if _, err := Parse(withUpload(t, placement, ok)); err != nil {
			t.Errorf("%s: %v", placement, err)
		}
	}
	for name, c := range map[string]struct {
		placement string
		upload    map[string]any
	}{
		"a card":           {"overview_card", ok},
		"no types":         {"nav_page", map[string]any{"accept": []any{}, "max_bytes": 10}},
		"upper case":       {"nav_page", map[string]any{"accept": []any{".EPUB"}, "max_bytes": 10}},
		"no dot":           {"nav_page", map[string]any{"accept": []any{"epub"}, "max_bytes": 10}},
		"twice":            {"nav_page", map[string]any{"accept": []any{".txt", ".txt"}, "max_bytes": 10}},
		"no limit":         {"nav_page", map[string]any{"accept": []any{".txt"}}},
		"over 1 GiB":       {"nav_page", map[string]any{"accept": []any{".txt"}, "max_bytes": UploadMost + 1}},
		"too many files":   {"nav_page", map[string]any{"accept": []any{".txt"}, "max_bytes": 10, "max_files": UploadFilesMost + 1}},
		"an unknown field": {"nav_page", map[string]any{"accept": []any{".txt"}, "max_bytes": 10, "mime": "text/plain"}},
	} {
		if _, err := Parse(withUpload(t, c.placement, c.upload)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	plain := mustParse(t)(with(t, func(m map[string]any) {
		m["contributes"] = map[string]any{"ui": []any{map[string]any{"id": "shelf", "title": "书架", "placement": "nav_page"}}}
	}))
	takes := mustParse(t)(withUpload(t, "nav_page", ok))
	if Digest(plain) == Digest(takes) {
		t.Fatal("taking files is agreed to")
	}
	if got := fmt.Sprint(Explain(takes)); !strings.Contains(got, "接收你选择的文件") || !strings.Contains(got, "书架：.epub、.txt，每个不超过 200 MB") {
		t.Fatalf("explained: %s", got)
	}
	if got := fmt.Sprint(Added(plain, takes)); !strings.Contains(got, "接收更多你选择的文件") {
		t.Fatalf("an upgrade that starts taking files asks again: %s", got)
	}
	// narrowing needs no consent; widening does
	narrower := mustParse(t)(withUpload(t, "nav_page", map[string]any{"accept": []any{".epub"}, "max_bytes": 100 << 20}))
	if got := Added(takes, narrower); strings.Contains(fmt.Sprint(got), "文件") {
		t.Fatalf("a narrower upload asked again: %v", got)
	}
	wider := mustParse(t)(withUpload(t, "nav_page", map[string]any{"accept": []any{".epub", ".txt", ".pdf"}, "max_bytes": 200 << 20}))
	if got := fmt.Sprint(Added(takes, wider)); !strings.Contains(got, ".pdf") {
		t.Fatalf("a wider upload did not ask again: %s", got)
	}
}

func TestUploadSize(t *testing.T) {
	for n, want := range map[int]string{12: "12 B", 2048: "2 KB", 200 << 20: "200 MB", 1 << 30: "1 GB", (1 << 30) + 1: "1025 MB"} {
		if got := uploadSize(n); got != want {
			t.Errorf("uploadSize(%d) = %q, want %q", n, got, want)
		}
	}
}
