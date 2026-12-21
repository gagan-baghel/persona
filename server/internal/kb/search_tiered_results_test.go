package kb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchTieredResultsLooserMatchingAndVisibility(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}

	// Recording with CJK decision split across adjacent lines (strict same-line AND misses paraphrases).
	recDir := filepath.Join(dir, KindRecording, "rec_q3")
	if err := os.MkdirAll(recDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recDir, "meta.json"), []byte(`{"id":"rec_q3","title":"Q3 Capacity Review"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recDir, "minutes.md"), []byte(
		"# Q3 Capacity Review\n\n## Decisions\nJordan agreed to raise the cache quota before Friday.\n\n## 容量方案\n示例成员甲负责周四前给出扩容评估报告。\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	// Sensitive document excluded via skipPath.
	docDir := filepath.Join(dir, KindDoc)
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "secret1.json"), []byte(`{"id":"secret1","title":"Private Compensation","sensitive":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "secret1.md"), []byte("Private quota bonus details\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Multi-term paraphrase across lines.
	res := e.SearchTieredResults("容量评估 周四", KindRecording, true, 10, nil)
	if len(res) == 0 || res[0].Entry.ID != "rec_q3" {
		t.Fatalf("CJK relaxed/proximity search = %+v, want rec_q3", res)
	}

	// Cross-line query fails strict Find on a single line, succeeds via tiered proximity.
	res2 := e.SearchTieredResults("Capacity Jordan", KindRecording, true, 10, nil)
	if len(res2) == 0 || res2[0].Entry.ID != "rec_q3" {
		t.Fatalf("cross-line proximity search = %+v, want rec_q3", res2)
	}

	// Visibility skipPath hides sensitive doc.
	skipSecret := func(rel string) bool { return strings.Contains(rel, "secret1") }
	res3 := e.SearchTieredResults("quota", "", true, 10, skipSecret)
	for _, r := range res3 {
		if r.Entry.ID == "secret1" {
			t.Fatalf("skipPath leaked sensitive doc: %+v", res3)
		}
	}
}
