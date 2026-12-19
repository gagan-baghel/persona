package voicelint

import (
	"strings"
	"testing"
)

func TestCheckRatioThresholds(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		wantChecked int
		wantHits    int
		wantOp      string
	}{
		{"exact_mismatch_no_comma", "通过率 15722/16570 达95%", 1, 1, ">="},     // i18n-ignore: ratio test fixture
		{"exact_mismatch_with_comma", "通过率 15,722/16,570 ≥95%", 1, 1, ">="}, // i18n-ignore: ratio test fixture
		{"exact_rational_29_of_100", "覆盖 29/100 ≥29%", 1, 0, ""},            // i18n-ignore: ratio test fixture (float64 trap)
		{"exact_rational_19_of_20", "覆盖 19/20 ≥95%", 1, 0, ""},              // i18n-ignore: ratio test fixture
		{"strict_gt_boundary_fails", "19/20 超过95%", 1, 1, ">"},              // i18n-ignore: ratio test fixture
		{"strict_gt_passes", "24/25 超过95%", 1, 0, ""},                       // i18n-ignore: ratio test fixture
		{"strict_gt_mismatch", "15722/16570 超过95%", 1, 1, ">"},              // i18n-ignore: ratio test fixture
		{"strict_lt_pass", "15722/16570 低于95%", 1, 0, ""},                   // i18n-ignore: ratio test fixture
		{"strict_lt_fail", "19/20 低于95%", 1, 1, "<"},                        // i18n-ignore: ratio test fixture
		{"le_pass", "19/20 不超过95%", 1, 0, ""},                               // i18n-ignore: ratio test fixture
		{"le_fail", "24/25 不超过95%", 1, 1, "<="},                             // i18n-ignore: ratio test fixture
		{"weida_9488_pass", "15722/16570 未达95%", 1, 0, ""},                  // i18n-ignore: ratio test fixture
		{"weida_96_hit", "24/25 未达95%", 1, 1, "<"},                          // i18n-ignore: ratio test fixture
		{"weidadao_96_hit", "24/25 未达到95%", 1, 1, "<"},                      // i18n-ignore: ratio test fixture
		{"budiyu_9488_hit", "15722/16570 不低于95%", 1, 1, ">="},               // i18n-ignore: ratio test fixture
		{"weichao_95_pass", "19/20 未超95%", 1, 0, ""},                        // i18n-ignore: ratio test fixture (<= boundary)
		{"weichao_96_hit", "24/25 未超95%", 1, 1, "<="},                       // i18n-ignore: ratio test fixture
		{"english_at_least_hit", "Pass rate 15,722/16,570 is at least 95%", 1, 1, ">="},
		{"english_reached_pass", "19/20 reached 95%", 1, 0, ""},
		{"english_exceeds_hit", "19/20 exceeds 95%", 1, 1, ">"},
		{"english_no_more_than_hit", "24/25 no more than 95%", 1, 1, "<="},
		{"english_below_pass", "15722/16570 below 95%", 1, 0, ""},
		{"decimal_fraction_hit", "94.9/100 >= 95%", 1, 1, ">="},
		{"spaced_slash_hit", "15722 / 16570 >= 95%", 1, 1, ">="},

		// Date exclusions
		{"date_ymd_ignored", "2026/12/18 达95%", 0, 0, ""}, // i18n-ignore: date exclusion fixture
		{"date_md_ignored", "12/18 达95%", 0, 0, ""},       // i18n-ignore: date exclusion fixture
		{"date_prep_ignored", "于9/10达95%", 0, 0, ""},      // i18n-ignore: date exclusion fixture
		{"date_prep_en_ignored", "on 18/12 reached 95%", 0, 0, ""},
		{"date_prep_non_date_fraction", "截至目前 15722/16570 达95%", 1, 1, ">="}, // i18n-ignore: non-date with prep fixture
		{"small_int_with_quantifier", "9/10条 达95%", 1, 1, ">="},              // i18n-ignore: quantified small fraction fixture
		{"small_int_en_quantifier", "9/10 cases reached 95%", 1, 1, ">="},
		{"small_int_in_parens_adjacent", "达95%（9/10）", 1, 1, ">="}, // i18n-ignore: parenthesized small fraction fixture

		// Non-ratio exclusions
		{"cidr_ignored", "192.0.2.0/24 reached 95%", 0, 0, ""},
		{"multi_slash_ignored", "10/20/30 reached 95%", 0, 0, ""},
		{"step_zh_ignored", "第3/5步 达95%", 0, 0, ""}, // i18n-ignore: step exclusion fixture
		{"step_en_ignored", "step 3/5 reached 95%", 0, 0, ""},
		{"page_en_ignored", "page 12/20 reached 95%", 0, 0, ""},
		{"aspect_ratio_improper", "16/9 达95%", 0, 0, ""}, // i18n-ignore: improper fraction fixture
		{"zero_denominator", "0/0 >= 95%", 0, 0, ""},
		{"version_slash", "v1/2 >= 95%", 0, 0, ""},

		// Negation / goal / hypothetical / approximate exclusions
		{"goal_zh_ignored", "15722/16570 目标达95%", 0, 0, ""},        // i18n-ignore: goal exclusion fixture
		{"approx_zh_ignored", "15722/16570 约95%", 0, 0, ""},        // i18n-ignore: approx exclusion fixture
		{"approx_op_zh_ignored", "15722/16570 约达95%", 0, 0, ""},    // i18n-ignore: approx operator exclusion fixture
		{"approx_tail_zh_ignored", "15722/16570 达95%左右", 0, 0, ""}, // i18n-ignore: approx suffix exclusion fixture
		{"negated_en_ignored", "15722/16570 did not reach >= 95%", 0, 0, ""},
		{"negated_en_isnt_ignored", "15722/16570 isn't above 95%", 0, 0, ""},
		{"negated_en_isnt_curly_ignored", "15722/16570 isn’t above 95%", 0, 0, ""}, // i18n-ignore: curly apostrophe fixture
		{"negated_en_cannot_ignored", "15722/16570 cannot be >= 95%", 0, 0, ""},
		{"negated_en_wasnt_ignored", "15722/16570 wasn't below 95%", 0, 0, ""},
		{"en_no_less_than_still_checked", "15722/16570 is no less than 95%", 1, 1, ">="},
		{"slo_en_ignored", "15722/16570 SLO >= 95%", 0, 0, ""},
		{"tilde_prefix_ignored", "15722/16570 ~>=95%", 0, 0, ""},

		// Multi-fraction disambiguation
		{"multi_frac_ambiguous_skip", "A 30/100 B 40/100 达95%", 0, 0, ""},                // i18n-ignore: ambiguous multi-fraction fixture
		{"multi_frac_paren_adjacent", "A组30/100 最终达95%（15722/16570）", 1, 1, ">="},        // i18n-ignore: parenthesized disambiguation fixture
		{"multi_frac_far_apart", "基线30/100 经过多轮治理后的最终统计结果 15722/16570 达95%", 1, 1, ">="}, // i18n-ignore: far-apart disambiguation fixture

		// Markdown tables
		{"table_cross_column_ignored", "| 15,722/16,570 | 达95% |", 0, 0, ""}, // i18n-ignore: cross-column table fixture
		{"table_same_cell_checked", "| 15,722/16,570（达95%） |", 1, 1, ">="},   // i18n-ignore: same-cell table fixture

		// Protected spans
		{"fenced_code_ignored", "```\n15722/16570 >= 95%\n```", 0, 0, ""},
		{"inline_code_ignored", "`15722/16570 >= 95%`", 0, 0, ""},
		{"url_ignored", "https://example.com/15722/16570 >= 95%", 0, 0, ""},
		{"comparison_expr_not_html_tag", "x<y and 15722/16570 >= 95%", 1, 1, ">="},
		{"unclosed_code_across_fence_ratio", "Unclosed <code> here.\n\n15722/16570 >= 95%.\n\n```html\n<code>ok</code>\n```", 1, 1, ">="},
		{"huge_digits_skipped", strings.Repeat("9", 65) + "/" + strings.Repeat("9", 66) + " >= 95%", 0, 0, ""},
		{"huge_claimed_skipped", "15722/16570 >= " + strings.Repeat("9", 65) + "%", 0, 0, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := CheckRatioThresholds(tc.in)
			if res.CheckedCount() != tc.wantChecked || res.HitCount() != tc.wantHits {
				t.Fatalf("CheckRatioThresholds(%q) = (checked=%d, hits=%d, warnings=%+v), want (%d, %d)",
					tc.in, res.CheckedCount(), res.HitCount(), res.Warnings(), tc.wantChecked, tc.wantHits)
			}
			if tc.wantHits > 0 && tc.wantOp != "" {
				w := res.Warnings()[0]
				if w.Operator() != tc.wantOp {
					t.Errorf("operator = %q, want %q", w.Operator(), tc.wantOp)
				}
			}
		})
	}
}

func TestRatioWarningAnonymousFieldsAndPrecision(t *testing.T) {
	// Near-boundary rounding-up trap: 949999/1000000 = 94.9999% must NOT print "95" or pass >= 95%.
	res := CheckRatioThresholds("949999/1000000 >= 95%")
	if res.HitCount() != 1 {
		t.Fatalf("expected 1 hit, got %d", res.HitCount())
	}
	w := res.Warnings()[0]
	if w.Actual() == "95" || w.Claimed() != "95" || w.Numerator() != "949999" || w.Denominator() != "1000000" {
		t.Fatalf("unexpected warning fields: actual=%q claimed=%q num=%q den=%q",
			w.Actual(), w.Claimed(), w.Numerator(), w.Denominator())
	}

	// Extremely close rational: (95*10^6 - 1) / 10^8 = 94.999999%.
	res2 := CheckRatioThresholds("94999999/100000000 >= 95%")
	if res2.HitCount() != 1 {
		t.Fatalf("expected 1 hit on ultra-close rational, got %d", res2.HitCount())
	}
	if res2.Warnings()[0].Actual() == "95" {
		t.Fatalf("actual display rounded up to claimed 95: %q", res2.Warnings()[0].Actual())
	}
}
