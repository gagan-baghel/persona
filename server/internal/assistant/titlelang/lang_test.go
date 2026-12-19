package titlelang

import "testing"

// UX review G16 / review rounds 1-3: the deterministic language hint must classify the observed
// Japanese/Chinese/English and quoted-mixed cases without guessing on other scripts.
func TestHint(t *testing.T) {
	cases := []struct {
		first string
		want  string
	}{
		// Review finding 1: kanji-heavy Japanese with hiragana must be Japanese, not Chinese.
		{"議事録を作成して共有する", "Japanese"},
		{"この会議の議事録をまとめて", "Japanese"},
		// Other scripts must not be misclassified as English via the old < 0x2FF0 range.
		{"Создай протокол встречи и поделись им", ""}, // Russian (Cyrillic)
		{"أنشئ محضر الاجتماع وشاركه", ""},             // Arabic
		{"צור פרוטוקול פגישה", ""},                    // Hebrew
		// An English request that quotes Chinese: the quoted span is stripped before counting, so the
		// outer English request wins instead of the quoted Chinese (round 2 finding 3).
		{`Translate "请把报告翻译成英文" to English`, "English"},
		// Round 2 finding 3: short outer requests with quoted foreign material keep the outer language.
		{`Hi "你好"`, "English"},
		{`Translate "こんにちは" to English`, "English"},
		{`"你好"`, ""}, // quoted material alone, no outer request language: do not guess
		// Round 3 finding 2: boundary ASCII single quotes and CJK 『』 quotes strip like double quotes.
		{`Hi '你好'`, "English"},
		{`Translate 『こんにちは』 to English`, "English"},
		// Apostrophes inside contractions are not quote delimiters and must not change the hint.
		{"Don't rename the file and summarize the meeting", "English"},
		// Chinese requests with embedded ASCII paths, URLs, code or product names stay Chinese.
		{"[体验测试] Agent 分享测试：请只读地列出 ~/persona-test-hub 目录下的文件", "Chinese"},
		{"[体验测试] 复测：只读列出 ~/persona-test-hub 的文件…", "Chinese"},
		{"[UX-Review] 只读列出 ~/persona-test-hub 的文件", "Chinese"},
		{"检查 persona-test-hub/README.md 的配置", "Chinese"},
		{"修一下 agent_naming.go 的 bug", "Chinese"},
		{"请把这个报告翻译成日文并总结", "Chinese"},
		// Leading bracket prefixes do not override the body language; tag-only falls back to the tag.
		{"[体验测试] List the files in ~/persona-test-hub", "English"},
		{"[Test] List files in ~/persona-test-hub", "English"},
		{"[体验测试] ~/persona-test-hub", "Chinese"},
		{"[体验测试]", "Chinese"},
		// Japanese with Hiragana or Katakana+Kanji and embedded paths stays Japanese.
		{"[体験テスト] ~/persona-test-hub のファイルを一覧表示して", "Japanese"},
		{"[体験テスト] ~/persona-test-hub ファイル一覧", "Japanese"},
		{"ログイン修正", "Japanese"},
		{"List the files in ~/persona-test-hub and summarize them", "English"},
		{"Fix the image export flow and add tests", "English"},
		{"Translate 请把报告翻译成英文 to English", ""},
		{"~/persona-test-hub", ""},
		{"", ""},
		{"~/---...", ""}, // symbols and punctuation only
	}
	for _, tc := range cases {
		if got := Hint(tc.first); got != tc.want {
			t.Errorf("Hint(%q) = %q, want %q", tc.first, got, tc.want)
		}
	}
}

func TestSourcePrefersRecentUserLine(t *testing.T) {
	// Ambiguous opening (Russian) with a clear recent Chinese subject uses the recent user line.
	first := "Сделай задачу"
	recent := "user: 帮我整理季度报告\nassistant: 好的"
	if got := Hint(Source(first, recent)); got != "Chinese" {
		t.Fatalf("recent user line should clarify the language, got %q", got)
	}
	// A high-confidence opening is kept even when recent dialogue is present.
	if got := Source("議事録を作成して共有する", "user: 別の話\nassistant: ok"); got != "議事録を作成して共有する" {
		t.Fatalf("high-confidence first message should win, got %q", got)
	}
}
