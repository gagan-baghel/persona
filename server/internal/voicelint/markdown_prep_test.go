package voicelint

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

type strikethroughFixtureFile struct {
	Version int                      `json:"version"`
	Cases   []strikethroughFixtureTC `json:"cases"`
}

type strikethroughFixtureTC struct {
	Name  string `json:"name"`
	Input struct {
		Markdown string `json:"markdown"`
	} `json:"input"`
	Expected struct {
		Struck []string `json:"struck"`
		Text   string   `json:"text"`
	} `json:"expected"`
}

func TestStrikethroughSharedFixtures(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "..", "spec", "fixtures", "markdown", "strikethrough.json")
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read shared fixture %s: %v", fixturePath, err)
	}
	var ff strikethroughFixtureFile
	if err := json.Unmarshal(raw, &ff); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(ff.Cases) < 10 {
		t.Fatalf("expected >= 10 shared fixture cases, got %d", len(ff.Cases))
	}

	wantNorm := map[string]struct {
		text      string
		tildeWarn int
	}{
		"approx_range_single_tilde":            {"Remaining ~14–16 ms gap", 0},
		"two_ranges_same_paragraph":            {"Patch A (-15–18 ms) + Patch B (-5–7 ms)", 0},
		"cjk_approx_range":                     {"剩下的 ~14–16 ms 差距", 0},                // i18n-ignore: shared fixture expectation
		"cjk_two_ranges":                       {"方案一 (-15–18 ms) + 方案二 (-5–7 ms)", 0}, // i18n-ignore: shared fixture expectation
		"single_tilde_word":                    {"Keep ~word~ literal", 1},             // non-range pair stays literal, warns
		"double_tilde_strikethrough":           {"This is ~~removed~~ text", 0},        // intentional strikethrough protected
		"double_tilde_with_inner_single_tilde": {"Old ~~approx ~14~16 ms~~ value", 0},  // inner protected inside ~~...~~
		"mixed_single_and_double_tilde":        {"From ~10–20 ms to ~~30 ms~~ now", 0}, // single range fixed, ~~ kept
		"triple_tilde_inline":                  {"Literal ~~~not struck~~~ here", 0},   // ~~~ protected
		"tilde_in_inline_code":                 {"Code `~14~16` and `~~x~~` stays", 0}, // inline code protected
		"tilde_in_link_label_and_url":          {"See [~14–16 ms](https://example.com/~user/a~b)", 0},
		"home_paths_with_tildes":               {"Files ~/notes/a.md and ~/notes/b.md", 1},
		"escaped_tilde_and_backslash":          {"Keep \\~14\\~16 and \\\\~14–16", 0},
		"unpaired_double_between_singles":      {"Keep ~14~~16~ literal", 1},
	}

	for _, tc := range ff.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if gotStruck := countDoubleTildeSpans(tc.Input.Markdown); gotStruck != len(tc.Expected.Struck) {
				t.Errorf("countDoubleTildeSpans(%q) = %d, want %d", tc.Input.Markdown, gotStruck, len(tc.Expected.Struck))
			}
			want, ok := wantNorm[tc.Name]
			if !ok {
				t.Fatalf("missing expectation for shared fixture case %q", tc.Name)
			}
			res := PrepareMarkdown(tc.Input.Markdown)
			if res.Text() != want.text {
				t.Errorf("PrepareMarkdown(%q).Text() = %q, want %q", tc.Input.Markdown, res.Text(), want.text)
			}
			if res.UnescapedTildePairs() != want.tildeWarn {
				t.Errorf("PrepareMarkdown(%q).UnescapedTildePairs() = %d, want %d", tc.Input.Markdown, res.UnescapedTildePairs(), want.tildeWarn)
			}
			// Idempotence check on every shared fixture.
			again := PrepareMarkdown(res.Text())
			if again.Text() != res.Text() || again.Changed() {
				t.Errorf("not idempotent on %q: first=%q second=%q", tc.Name, res.Text(), again.Text())
			}
		})
	}
}

func TestNormalizeTildeRangesPositiveAndNegative(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		want      string
		wantFixes int
	}{
		{"cjk_hops_and_latency", "8~9跳链路31~97ms", "8–9跳链路31–97ms", 2},      // i18n-ignore: range test fixture
		{"cjk_sheet_reduction", "118~148张压到11~37张", "118–148张压到11–37张", 2}, // i18n-ignore: range test fixture
		{"spaced_single_space", "8 ~ 9", "8 – 9", 1},
		{"asymmetric_space_approx", "~100ms ~200ms", "~100ms ~200ms", 0},
		{"two_spaces_not_matched", "8  ~  9", "8  ~  9", 0},
		{"leading_single_backtick_not_fence", "`code`\n8~9ms", "`code`\n8–9ms", 1},
		{"clock_time", "08:00~09:30", "08:00–09:30", 1},
		{"clock_time_seconds", "08:00:00~09:30:15", "08:00:00–09:30:15", 1},
		{"clock_time_vs_bare_int_no", "08:00~9", "08:00~9", 0},
		{"bare_int_vs_clock_time_no", "1~09:30", "1~09:30", 0},
		{"iso_date", "2026-12-01~2026-12-18", "2026-12-01–2026-12-18", 1},
		{"iso_year_month", "2026-12~2027-01", "2026-12–2027-01", 1},
		{"iso_year_month_invalid_month", "2026-13~2027-01", "2026-13~2027-01", 0},
		{"iso_year_month_invalid_right", "2026-12~2027-00", "2026-12~2027-00", 0},
		{"iso_date_invalid_day", "2026-12-32~2026-12-33", "2026-12-32~2026-12-33", 0},
		{"iso_date_invalid_right_day", "2026-12-01~2026-12-32", "2026-12-01~2026-12-32", 0},
		{"slash_date", "12/01~12/18", "12/01–12/18", 1},
		{"dot_year_month", "2026.12~2027.01", "2026.12–2027.01", 1},
		{"cjk_date", "12月1日~12月18日", "12月1日–12月18日", 1}, // i18n-ignore: range test fixture
		{"cjk_date_hao", "12月1号~18号", "12月1号–18号", 1},   // i18n-ignore: range test fixture
		{"cjk_weekday", "周一~周五", "周一–周五", 1},            // i18n-ignore: range test fixture
		{"cjk_weekday_long", "星期一~星期天", "星期一–星期天", 1},   // i18n-ignore: range test fixture
		{"en_weekday", "Mon~Fri", "Mon–Fri", 1},
		{"en_weekday_lower", "mon~fri", "mon–fri", 1},
		{"en_weekday_word_boundary", "Mon~Friday", "Mon~Friday", 0},
		{"weekday_vs_num_no", "Mon~5", "Mon~5", 0},
		{"version_prefix", "v1.2~v1.3", "v1.2–v1.3", 1},
		{"version_mixed_decimal", "v1.2~1.3", "v1.2–1.3", 1},
		{"int_to_decimal", "1~2.5", "1–2.5", 1},
		{"quarter_prefix", "Q1~Q2", "Q1–Q2", 1},
		{"priority_prefix", "P0~P1", "P0–P1", 1},
		{"level_prefix", "L1~L3", "L1–L3", 1},
		{"negative_numbers", "-5~-3", "-5–-3", 1},
		{"currency_usd", "$100~$200", "$100–$200", 1},
		{"currency_fullwidth", "￥100~￥200", "￥100–￥200", 1}, // i18n-ignore: currency range fixture
		{"thousands_commas", "1,000~2,000", "1,000–2,000", 1},
		{"fullwidth_tilde", "延迟8～9ms，10 ～ 20%", "延迟8–9ms，10 – 20%", 2}, // i18n-ignore: full-width tilde fixture
		{"leading_approx_and_range", "~14~16 ms", "~14–16 ms", 1},
		{"units_percent_temp_size", "10%~20%, 15℃~25℃, 1°C~5°C, 2GiB~4GiB, 10k~20k, 1.5pp~2.5pp", "10%–20%, 15℃–25℃, 1°C–5°C, 2GiB–4GiB, 10k–20k, 1.5pp–2.5pp", 6}, // i18n-ignore: unit range fixture
		{"cjk_units", "1小时~2小时，5分钟~10分钟，3折~5折，2倍~4倍", "1小时–2小时，5分钟–10分钟，3折–5折，2倍–4倍", 4},                                                                           // i18n-ignore: unit range fixture
		{"port_after_colon", "port:8000~9000", "port:8000–9000", 1},

		// Negative non-range cases
		{"approx_only", "~100ms", "~100ms", 0},
		{"cjk_approx_only", "约~100", "约~100", 0}, // i18n-ignore: negative fixture
		{"home_path", "~/path", "~/path", 0},
		{"user_path", "~user/a", "~user/a", 0},
		{"git_head_rev", "HEAD~1", "HEAD~1", 0},
		{"git_main_rev", "main~2", "main~2", 0},
		{"git_hyphen_rev", "feature-1~2", "feature-1~2", 0},
		{"word_tilde_word", "foo~bar", "foo~bar", 0},
		{"debian_rc_version", "1.0~rc1", "1.0~rc1", 0},
		{"attached_alpha_left", "dev1~dev2", "dev1~dev2", 0},
		{"attached_alpha_right", "1~2foo", "1~2foo", 0},
		{"double_tilde", "~~old~~", "~~old~~", 0},
		{"triple_tilde", "~~~", "~~~", 0},
		{"escaped_tilde", `10\~20`, `10\~20`, 0},
		{"escaped_backslash_before_tilde", `\\~10~20`, `\\~10–20`, 1},
		{"across_newline", "8\n~9", "8\n~9", 0},
		{"across_newline_right", "8~\n9", "8~\n9", 0},

		// Protected spans
		{"fenced_backtick", "```go\nx := \"8~9ms\"\n```\n8~9ms", "```go\nx := \"8~9ms\"\n```\n8–9ms", 1},
		{"fenced_tilde", "~~~\n8~9ms\n~~~\n8~9ms", "~~~\n8~9ms\n~~~\n8–9ms", 1},
		{"fenced_nested_len4", "````md\n```\n8~9ms\n```\n8~9ms\n````\n8~9ms", "````md\n```\n8~9ms\n```\n8~9ms\n````\n8–9ms", 1},
		{"fenced_in_blockquote", "> ```\n> 8~9ms\n> ```\n> 8~9ms", "> ```\n> 8~9ms\n> ```\n> 8–9ms", 1},
		{"fenced_unclosed_to_eof", "8~9ms\n```\n10~20ms\n30~40ms", "8–9ms\n```\n10~20ms\n30~40ms", 1},
		{"fenced_in_list_indent4_closes", "- item\n    ```go\n    x := 1~2\n    ```\n\nAfter: 8~9ms", "- item\n    ```go\n    x := 1~2\n    ```\n\nAfter: 8–9ms", 1},
		{"fenced_in_ordered_list_indent4_closes", "10. item\n    ```go\n    x := 1~2\n    ```\n\n    After: 8~9ms", "10. item\n    ```go\n    x := 1~2\n    ```\n\n    After: 8–9ms", 1},
		{"fenced_in_list_unclosed_ends_on_dedent", "- item\n    ```go\n    x := 1~2\nAfter: 8~9ms", "- item\n    ```go\n    x := 1~2\nAfter: 8–9ms", 1},
		{"fenced_in_list_blank_line_stays_open", "- item\n    ```go\n    x := 1~2\n\n    y := 3~4\n    ```\nAfter: 8~9ms", "- item\n    ```go\n    x := 1~2\n\n    y := 3~4\n    ```\nAfter: 8–9ms", 1},
		{"indented_code_start_of_doc", "    8~9ms\n    10~20ms\n\n8~9ms", "    8~9ms\n    10~20ms\n\n8–9ms", 1},
		{"indented_code_after_blank", "intro\n\n\t8~9ms\n", "intro\n\n\t8~9ms\n", 0},
		{"paragraph_indented_continuation", "intro line\n    8~9ms\n", "intro line\n    8–9ms\n", 1},
		{"unordered_list_indented_continuation", "- item 1\n    8~9ms\n\n    10~20ms\n", "- item 1\n    8–9ms\n\n    10–20ms\n", 2},
		{"ordered_list_indented_continuation", "1. item 1\n\n    8~9ms\n", "1. item 1\n\n    8–9ms\n", 1},
		{"inline_code_single", "`8~9ms` and 8~9ms", "`8~9ms` and 8–9ms", 1},
		{"inline_code_double_with_inner", "``8~9`10~11`` and 8~9", "``8~9`10~11`` and 8–9", 1},
		{"inline_code_unclosed_literal", "unclosed ` 8~9ms", "unclosed ` 8–9ms", 1},
		{"html_pre_code_comment", "<pre>8~9</pre><CODE>10~20</CODE><!-- 3~4 -->5~6", "<pre>8~9</pre><CODE>10~20</CODE><!-- 3~4 -->5–6", 1},
		{"unclosed_code_does_not_cross_blank_or_fence", "Unclosed <code> here.\n\nLatency 8~9ms.\n\n```html\n<code>1~2</code>\n```\n\n<code>3~4</code> 5~6", "Unclosed <code> here.\n\nLatency 8–9ms.\n\n```html\n<code>1~2</code>\n```\n\n<code>3~4</code> 5–6", 2},
		{"unclosed_comment_does_not_cross_fence", "<!-- unclosed 8~9ms\n```html\n<!-- 1~2 -->\n```\n<!-- 3~4 --> 5~6", "<!-- unclosed 8–9ms\n```html\n<!-- 1~2 -->\n```\n<!-- 3~4 --> 5–6", 2},
		{"html_comparison_not_tag", "a<b && 8~9 > c", "a<b && 8–9 > c", 1},
		{"html_bool_and_self_closing_attr", `<a href="https://example.com/~u/8~9" target=_blank disabled/>10~20`, `<a href="https://example.com/~u/8~9" target=_blank disabled/>10–20`, 1},
		{"url_boundary_no_cross_space", "https://example.com/10 ~ 20", "https://example.com/10 ~ 20", 0},
		{"url_boundary_no_cross_fullwidth", "https://example.com/10～20", "https://example.com/10～20", 0}, // i18n-ignore: full-width tilde URL boundary fixture
		{"email_boundary_no_cross_space", "10 ~ 2@example.com", "10 ~ 2@example.com", 0},
		{"html_at_tag_and_attr", `<at id="1~2">3~4</at><a href="https://example.com/~u/8~9">~14~16 ms</a>`, `<at id="1~2">3~4</at><a href="https://example.com/~u/8~9">~14–16 ms</a>`, 1},
		{"markdown_link_and_image", `[~14~16 ms](https://example.com/~u/a~b) ![8~9](<https://example.com/1~2.png> "3~4")`, `[~14–16 ms](https://example.com/~u/a~b) ![8–9](<https://example.com/1~2.png> "3~4")`, 2},
		{"markdown_ref_def", "[1~2]: https://example.com/3~4 \"5~6\"\nSee [8~9][1~2]", "[1~2]: https://example.com/3~4 \"5~6\"\nSee [8–9][1~2]", 1},
		{"bare_url_and_autolink", "https://example.com/1~2. <https://example.com/3~4> 5~6", "https://example.com/1~2. <https://example.com/3~4> 5–6", 1},
		{"email_with_tilde", "mail 1~2@example.com 3~4", "mail 1~2@example.com 3–4", 1},
		{"math_spans", "$$1~2$$ and $3~4$ and $100~$200", "$$1~2$$ and $3~4$ and $100–$200", 1},
		{"airlock_slot", "⟦r1~2⟧ and 3~4", "⟦r1~2⟧ and 3–4", 1}, // i18n-ignore: Airlock slot placeholder fixture
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, fixes := NormalizeTildeRanges(tc.in)
			if got != tc.want || fixes != tc.wantFixes {
				t.Errorf("NormalizeTildeRanges(%q) = (%q, %d), want (%q, %d)", tc.in, got, fixes, tc.want, tc.wantFixes)
			}
			got2, fixes2 := NormalizeTildeRanges(got)
			if got2 != got || fixes2 != 0 {
				t.Errorf("not idempotent: second call on %q = (%q, %d)", got, got2, fixes2)
			}
		})
	}
}

func TestUnescapedSingleTildePairParagraphScope(t *testing.T) {
	// Single ~ in two separate paragraphs -> 0 pairs.
	separate := PrepareMarkdown("First ~100ms\n\nSecond ~200ms")
	if separate.UnescapedTildePairs() != 0 || slices.Contains(separate.WarningCodes(), WarningCodeUnescapedSingleTildePair) {
		t.Fatalf("expected 0 pairs across blank line, got pairs=%d codes=%v", separate.UnescapedTildePairs(), separate.WarningCodes())
	}

	// Single ~ in two paragraphs separated by fenced code block -> 0 pairs.
	fencedSep := PrepareMarkdown("First ~100ms\n```\n~inside\n```\nSecond ~200ms")
	if fencedSep.UnescapedTildePairs() != 0 {
		t.Fatalf("expected 0 pairs across fenced code block, got %d", fencedSep.UnescapedTildePairs())
	}

	// Two unescaped single ~ in same paragraph -> 1 pair, text untouched.
	same := PrepareMarkdown("Approx ~100ms and ~200ms")
	if same.Text() != "Approx ~100ms and ~200ms" {
		t.Fatalf("unexpected rewrite: %q", same.Text())
	}
	if same.UnescapedTildePairs() != 1 || !slices.Contains(same.WarningCodes(), WarningCodeUnescapedSingleTildePair) {
		t.Fatalf("expected UNESCAPED_SINGLE_TILDE_PAIR (1), got pairs=%d codes=%v", same.UnescapedTildePairs(), same.WarningCodes())
	}

	// Container/block boundaries flush single-tilde counters (no cross-item/heading/cell pairing).
	for _, tc := range []struct {
		name string
		in   string
		want int
	}{
		{"list_items", "- Latency ~100ms\n- Memory ~200MB", 0},
		{"atx_heading_after_para", "Latency ~100ms\n# Next ~200MB", 0},
		{"atx_heading_before_para", "# Next ~100ms\nLatency ~200MB", 0},
		{"table_cells", "| ~100ms | ~200MB |", 0},
		{"table_same_cell", "| ~100ms and ~200MB |", 1},
		{"thematic_break", "First ~100ms\n---\nSecond ~200MB", 0},
		{"blockquote_depth_change", "> First ~100ms\n>> Second ~200MB", 0},
		{"blockquote_exit", "> First ~100ms\nSecond ~200MB", 0},
		{"same_list_item_pair", "- First ~100ms and ~200MB", 1},
		{"escaped_pipe_stays_same_para", `First ~100ms \| Second ~200MB`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PrepareMarkdown(tc.in).UnescapedTildePairs(); got != tc.want {
				t.Errorf("UnescapedTildePairs(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeDuplicatePunctuation(t *testing.T) {
	in := "甲、、乙，，，丙；；丁：：，保持……和...和..和——和--和---和!!和??和?!和！？和！！和？？和。。和,,和;;和::和//和\\\\和==和!=和<=和>=和&&和||和**和__和~~和``和##和“”和（）" // i18n-ignore: duplicate punctuation fixture
	want := "甲、乙，丙；丁：，保持……和...和..和——和--和---和!!和??和?!和！？和！！和？？和。。和,,和;;和::和//和\\\\和==和!=和<=和>=和&&和||和**和__和~~和``和##和“”和（）"    // i18n-ignore: duplicate punctuation expectation
	got, fixes := NormalizeDuplicatePunctuation(in)
	if got != want || fixes != 4 {
		t.Fatalf("NormalizeDuplicatePunctuation = (%q, %d), want (%q, 4)", got, fixes, want)
	}
	// Protected spans untouched.
	prot := "`甲、、乙` 和 甲、、乙" // i18n-ignore: protected duplicate punctuation fixture
	protGot, protFixes := NormalizeDuplicatePunctuation(prot)
	if protGot != "`甲、、乙` 和 甲、乙" || protFixes != 1 { // i18n-ignore: protected duplicate punctuation expectation
		t.Fatalf("protected = (%q, %d)", protGot, protFixes)
	}
	// Idempotent.
	if got2, fixes2 := NormalizeDuplicatePunctuation(got); got2 != got || fixes2 != 0 {
		t.Fatalf("not idempotent: (%q, %d)", got2, fixes2)
	}
}

func TestLintMessageAllowsRangeEnDashButFlagsProseDash(t *testing.T) {
	zhOK := []string{
		"延迟8–9ms",       // i18n-ignore: ZH range en-dash fixture
		"窗口08:00–09:30", // i18n-ignore: ZH time range en-dash fixture
		"压到118–148张",    // i18n-ignore: ZH count range en-dash fixture
		"预计周一–周五完成",     // i18n-ignore: ZH weekday range en-dash fixture
	}
	for _, s := range zhOK {
		rep := LintMessage(s)
		if hasSoftHint(rep, proto.VoiceLintSoftHintCodeFORBIDDENSYM) {
			t.Errorf("LintMessage(%q) unexpectedly flagged FORBIDDEN_SYM: %+v", s, rep.SoftHints)
		}
	}

	zhBad := []string{
		"这个方案 – 可以考虑",   // i18n-ignore: ZH prose en-dash fixture
		"方案甲–方案乙",       // i18n-ignore: ZH non-range en-dash fixture
		"延迟8—9ms",       // i18n-ignore: ZH em-dash fixture
		"延迟8–9ms – 需排查", // i18n-ignore: ZH mixed range and prose en-dash fixture
	}
	for _, s := range zhBad {
		rep := LintMessage(s)
		if !hasSoftHint(rep, proto.VoiceLintSoftHintCodeFORBIDDENSYM) {
			t.Errorf("LintMessage(%q) missed FORBIDDEN_SYM: %+v", s, rep.SoftHints)
		}
	}

	enOK := LintMessage("Latency dropped to 8–9ms across nodes between 08:00–09:30 today.")
	if enOK.Lang != proto.VoiceLintLangEn || hasSoftHint(enOK, proto.VoiceLintSoftHintCodeENDASH) {
		t.Errorf("EN range en-dash flagged: lang=%s hints=%+v", enOK.Lang, enOK.SoftHints)
	}

	for _, s := range []string{
		"Latency dropped foo – bar across nodes today.",
		"Latency dropped foo–bar across nodes today.",
		"Latency dropped to 8–9ms — needs attention today.",
		"Latency 8–9ms – foo across nodes today.",
	} {
		rep := LintMessage(s)
		if rep.Lang != proto.VoiceLintLangEn || !hasSoftHint(rep, proto.VoiceLintSoftHintCodeENDASH) {
			t.Errorf("EN prose dash %q missed EN_DASH: lang=%s hints=%+v", s, rep.Lang, rep.SoftHints)
		}
	}
}

func TestProtectedSpansLinearTimePathological(t *testing.T) {
	// Many unclosed backticks, tildes, and dollars must complete quickly without quadratic blowup.
	in := strings.Repeat("` ~ $ <a ", 2000) + "8~9ms"
	got, fixes := NormalizeTildeRanges(in)
	if fixes != 1 || !strings.HasSuffix(got, "8–9ms") {
		t.Fatalf("pathological input failed: fixes=%d suffix=%q", fixes, got[len(got)-10:])
	}
	spans := findProtectedSpans(in)
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end || spans[i].start >= spans[i].end {
			t.Fatalf("spans not strictly sorted/non-overlapping at %d: %+v %+v", i, spans[i-1], spans[i])
		}
	}
	// Out-of-bounds isRangeEnDash guard must not panic.
	if isRangeEnDash("8–9", -1) || isRangeEnDash("8–9", 2) || isRangeEnDash("8–9", 100) {
		t.Fatal("isRangeEnDash returned true for out-of-bounds index")
	}
	// Angle autolink must not swallow across a masked byte.
	s := "<https://example.com>"
	m := make([]bool, len(s))
	m[len(s)-1] = true
	if _, ok := scanAngleAutolink(s, 0, m); ok {
		t.Fatal("scanAngleAutolink matched masked '>'")
	}
}
