package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func TestSanitizeShareTextPreservesMarkdownLinksAndFullWidthPunctuation(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{
			name: "bold_markdown_link_with_query_params",
			in:   `1. **[Example Doc (Draft)](https://www.example.com/docs/?b=2&a=1&page=3&mode=full&flag=0)** — **一句说明**`,
		},
		{
			name: "bold_markdown_link_with_balanced_parens_in_url",
			in:   `**[Example Article](https://www.example.com/wiki/Item_(v2))** — **说明（参考）**`,
		},
		{
			name: "parenthesized_url_with_balanced_parens_and_period",
			in:   `(see https://www.example.com/wiki/Item_(v2).)`,
		},
		{
			name: "trailing_markdown_and_ascii_punctuation",
			in:   `See **https://www.example.com/a?z=2&a=1**, _https://www.example.com/b?z=2&a=1_, [https://www.example.com/c?z=2&a=1], and https://www.example.com/d?z=2&a=1.`,
		},
		{
			name: "ipv6_url_in_brackets",
			in:   `[http://[::1]:8080/api?z=2&a=1] and http://[::1]:8080/status`,
		},
		{
			name: "url_followed_by_chinese_punctuation",
			in: strings.Join([]string{
				`详情见 https://www.example.com/docs/?z=2&a=1，点击即可查看。`,
				`地址：https://www.example.com/item?b=2&a=1（测试版）；或者 https://www.example.com/alt?c=3&b=2！`,
				`参考 https://www.example.com/page?k=v：这里是说明、细节「示例」【备注】《指南》。`,
				`这是 https://www.example.com/check?x=1？不确定——请再确认…`,
			}, "\n"),
		},
		{
			name: "fullwidth_chinese_punctuation_preserved",
			in: strings.Join([]string{
				`二、整理的「2 份参考文档」（草稿/修订版，离线可读）`,
				`1. **[Example Doc (Draft)](https://www.example.com/docs/?b=2&a=1&page=3&mode=full&flag=0)** — **一句说明**`,
				`- 要点：支持离线（测试版），默认关闭；详见「设置」页（第 3 步！）。`,
			}, "\n"),
		},
		{
			name: "non_sensitive_url_order_and_encoding_verbatim",
			in:   `https://www.example.com/search?z=hello%20world&a=foo+bar&b=1&b=2&raw=50%#section-1 and https://www.example.com/@author/post?z=2&a=1`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeShareText(tc.in)
			if err != nil {
				t.Fatalf("SanitizeShareText error: %v", err)
			}
			if got != tc.in {
				t.Errorf("SanitizeShareText changed benign input:\n got: %q\nwant: %q", got, tc.in)
			}
			if maskGot := MaskSecrets(tc.in); maskGot != tc.in {
				t.Errorf("MaskSecrets changed benign input:\n got: %q\nwant: %q", maskGot, tc.in)
			}
		})
	}
}

func TestSanitizeShareTextRedactsOnlySensitiveURLPartsInPlace(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		secrets []string
	}{
		{
			name:    "bold_link_with_token_param_keeps_order_encoding_and_markdown",
			in:      `1. **[Example Doc](https://www.example.com/docs/?b=2&token=synthetic-tok-1&a=1&note=a%20b+c)** — **一句说明（测试版）！**`,
			want:    `1. **[Example Doc](https://www.example.com/docs/?b=2&token=[REDACTED]&a=1&note=a%20b+c)** — **一句说明（测试版）！**`,
			secrets: []string{"synthetic-tok-1"},
		},
		{
			name:    "bold_link_with_line_scoped_password_param_does_not_eat_rest_of_line",
			in:      `1. **[Example Doc](https://www.example.com/docs/?password=synthetic-pw-1&page=2)** — **一句说明（测试版）！**`,
			want:    `1. **[Example Doc](https://www.example.com/docs/?password=[REDACTED]&page=2)** — **一句说明（测试版）！**`,
			secrets: []string{"synthetic-pw-1"},
		},
		{
			name:    "bold_link_no_space_before_chinese_prose",
			in:      `**[示例](https://www.example.com/docs/?token=synthetic-tok-2)**内容清晰，已确认！`,
			want:    `**[示例](https://www.example.com/docs/?token=[REDACTED])**内容清晰，已确认！`,
			secrets: []string{"synthetic-tok-2"},
		},
		{
			name:    "url_with_sensitive_param_followed_by_chinese_punctuation",
			in:      `详见 https://www.example.com/a?z=1&token=synthetic-tok-3，以及 https://www.example.com/b?sig=synthetic-sig-1（附说明）和 https://www.example.com/c?api_key=synthetic-key-1：详情！`,
			want:    `详见 https://www.example.com/a?z=1&token=[REDACTED]，以及 https://www.example.com/b?sig=[REDACTED]（附说明）和 https://www.example.com/c?api_key=[REDACTED]：详情！`,
			secrets: []string{"synthetic-tok-3", "synthetic-sig-1", "synthetic-key-1"},
		},
		{
			name:    "url_with_sensitive_param_followed_by_chinese_question_slash_period",
			in:      `看 https://www.example.com/a?token=synthetic-t1？或者 https://www.example.com/b?token=synthetic-t2／另一个，还有 https://www.example.com/c?token=synthetic-t3．结束`,
			want:    `看 https://www.example.com/a?token=[REDACTED]？或者 https://www.example.com/b?token=[REDACTED]／另一个，还有 https://www.example.com/c?token=[REDACTED]．结束`,
			secrets: []string{"synthetic-t1", "synthetic-t2", "synthetic-t3"},
		},
		{
			name:    "url_with_trailing_markdown_and_punctuation",
			in:      `**https://www.example.com/a?token=synthetic-t4**, _https://www.example.com/b?token=synthetic-t5_, [https://www.example.com/c?token=synthetic-t6], https://www.example.com/d?token=synthetic-t7.`,
			want:    `**https://www.example.com/a?token=[REDACTED]**, _https://www.example.com/b?token=[REDACTED]_, [https://www.example.com/c?token=[REDACTED]], https://www.example.com/d?token=[REDACTED].`,
			secrets: []string{"synthetic-t4", "synthetic-t5", "synthetic-t6", "synthetic-t7"},
		},
		{
			name:    "userinfo_redacted_in_place_preserving_query_order",
			in:      `https://alice:synthetic-pw-2@www.example.com/docs/?b=2&a=1`,
			want:    `https://[REDACTED]@www.example.com/docs/?b=2&a=1`,
			secrets: []string{"alice", "synthetic-pw-2"},
		},
		{
			name:    "userinfo_without_colon_and_sensitive_query",
			in:      `https://synthetic-pat-user@www.example.com/repo.git?z=2&api_key=synthetic-key-2&a=1`,
			want:    `https://[REDACTED]@www.example.com/repo.git?z=2&api_key=[REDACTED]&a=1`,
			secrets: []string{"synthetic-pat-user", "synthetic-key-2"},
		},
		{
			name:    "multiple_repeated_and_semicolon_and_encoded_and_fragment_params",
			in:      `https://www.example.com/cb?z=1&token=synthetic-a&a=2;api_key=synthetic-b&%74oken=synthetic-c#access_token=synthetic-d&state=ok`,
			want:    `https://www.example.com/cb?z=1&token=[REDACTED]&a=2;api_key=[REDACTED]&%74oken=[REDACTED]#access_token=[REDACTED]&state=ok`,
			secrets: []string{"synthetic-a", "synthetic-b", "synthetic-c", "synthetic-d"},
		},
		{
			name:    "escaped_json_url_keeps_closing_escaped_quote",
			in:      `{\"url\":\"https://www.example.com/api?z=1&token=synthetic-json-tok\"}`,
			want:    `{\"url\":\"https://www.example.com/api?z=1&token=[REDACTED]\"}`,
			secrets: []string{"synthetic-json-tok"},
		},
		{
			name:    "nested_assignment_inside_non_sensitive_query_param_keeps_siblings",
			in:      `https://www.example.com/run?cmd=password=synthetic-nested-pw&page=2`,
			want:    `https://www.example.com/run?cmd=password=[REDACTED]&page=2`,
			secrets: []string{"synthetic-nested-pw"},
		},
		{
			name:    "ipv6_url_with_secret_param",
			in:      `[http://[::1]:8080/api?z=1&token=synthetic-v6-tok&a=2]`,
			want:    `[http://[::1]:8080/api?z=1&token=[REDACTED]&a=2]`,
			secrets: []string{"synthetic-v6-tok"},
		},
		{
			name:    "balanced_parens_in_url_with_secret_param_inside_bold_link",
			in:      `**[Wiki](https://www.example.com/wiki/Item_(v2)?token=synthetic-wiki-tok&lang=zh)**`,
			want:    `**[Wiki](https://www.example.com/wiki/Item_(v2)?token=[REDACTED]&lang=zh)**`,
			secrets: []string{"synthetic-wiki-tok"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeShareText(tc.in)
			if err != nil {
				t.Fatalf("SanitizeShareText error: %v", err)
			}
			for _, sec := range tc.secrets {
				if strings.Contains(got, sec) {
					t.Errorf("secret %q leaked in %q", sec, got)
				}
			}
			if got != tc.want {
				t.Errorf("SanitizeShareText:\n got: %q\nwant: %q", got, tc.want)
			}
			if maskGot := MaskSecrets(tc.in); maskGot != tc.want {
				t.Errorf("MaskSecrets:\n got: %q\nwant: %q", maskGot, tc.want)
			}
		})
	}
}

func TestSanitizeShareTextNFKCDetectionMapsBackToOriginalSpans(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		secrets []string
	}{
		{
			name:    "fullwidth_assignment_preserves_chinese_punctuation",
			in:      "ｔｏｋｅｎ＝ｓｙｎｔｈｅｔｉｃ－１２３，请妥善保管！",
			want:    "ｔｏｋｅｎ＝[REDACTED]，请妥善保管！",
			secrets: []string{"ｓｙｎｔｈｅｔｉｃ－１２３"},
		},
		{
			name:    "fullwidth_known_credential_token",
			in:      "请勿泄露 ｓｋ－ａｂｃｄｅｆｇｈｉｊｋｌｍｎｏｐｑｒ，切记（测试）！",
			want:    "请勿泄露 [REDACTED]，切记（测试）！",
			secrets: []string{"ｓｋ－ａｂｃｄｅｆｇｈｉｊｋｌｍｎｏｐｑｒ"},
		},
		{
			name:    "fullwidth_bearer_token",
			in:      "Ｂｅａｒｅｒ ｓｙｎｔｈｅｔｉｃ－ｂｅａｒｅｒ，注意！",
			want:    "Ｂｅａｒｅｒ [REDACTED]，注意！",
			secrets: []string{"ｓｙｎｔｈｅｔｉｃ－ｂｅａｒｅｒ"},
		},
		{
			name:    "fullwidth_private_key_block_preserves_following_prose",
			in:      "－－－－－ＢＥＧＩＮ ＲＳＡ ＰＲＩＶＡＴＥ ＫＥＹ－－－－－\nＡＢＣＤＥＦ\n－－－－－ＥＮＤ ＲＳＡ ＰＲＩＶＡＴＥ ＫＥＹ－－－－－\n后续说明：正常显示（无改写）！",
			want:    "[REDACTED PRIVATE KEY]\n后续说明：正常显示（无改写）！",
			secrets: []string{"ＡＢＣＤＥＦ", "ＢＥＧＩＮ"},
		},
		{
			name:    "fullwidth_obfuscated_url_userinfo_and_sig",
			in:      "ｈｔｔｐｓ：／／ｕｓｅｒ：ｓｙｎｔｈｅｔｉｃ－ｐｗ＠ｅｘａｍｐｌｅ．ｃｏｍ／？ｚ＝１＆ｓｉｇ＝ｓｙｎｔｈｅｔｉｃ－ｓｉｇ，说明！",
			want:    "ｈｔｔｐｓ：／／[REDACTED]＠ｅｘａｍｐｌｅ．ｃｏｍ／？ｚ＝１＆ｓｉｇ＝[REDACTED]，说明！",
			secrets: []string{"ｕｓｅｒ", "ｓｙｎｔｈｅｔｉｃ－ｐｗ", "ｓｙｎｔｈｅｔｉｃ－ｓｉｇ"},
		},
		{
			name:    "hybrid_ascii_scheme_fullwidth_authority_and_query",
			in:      "https://user：synthetic-pw＠example.com/？z=1&ｓｉｇ＝synthetic-sig，说明！",
			want:    "https://[REDACTED]＠example.com/？z=1&ｓｉｇ＝[REDACTED]，说明！",
			secrets: []string{"synthetic-pw", "synthetic-sig"},
		},
		{
			name:    "ligature_and_combining_mark_offset_mapping",
			in:      "ﬁle e\u0301 conﬁg_secret=synthetic-lig-secret\n保留：全角（标点）！",
			want:    "ﬁle e\u0301 conﬁg_secret=[REDACTED]\n保留：全角（标点）！",
			secrets: []string{"synthetic-lig-secret"},
		},
		{
			name:    "chinese_secret_word_followed_by_fullwidth_exclamation",
			in:      "验证码 482913！不要告诉别人（仅限本人）。",
			want:    "验证码 [REDACTED]！不要告诉别人（仅限本人）。",
			secrets: []string{"482913"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeShareText(tc.in)
			if err != nil {
				t.Fatalf("SanitizeShareText error: %v", err)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("output is not valid UTF-8: %q", got)
			}
			for _, sec := range tc.secrets {
				if strings.Contains(got, sec) {
					t.Errorf("secret %q leaked in %q", sec, got)
				}
			}
			if got != tc.want {
				t.Errorf("SanitizeShareText:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}

	// NFKC expansion past ShareMessageLimit is still rejected fail-closed.
	bomb := strings.Repeat("\uFDFA", ShareMessageLimit/10)
	if len(bomb) > ShareMessageLimit {
		t.Fatalf("test setup error: bomb raw len %d > ShareMessageLimit", len(bomb))
	}
	if _, err := SanitizeShareText(bomb); !errors.Is(err, ErrShareComponentLimit) {
		t.Fatalf("NFKC expansion bomb err = %v, want ErrShareComponentLimit", err)
	}
}

func TestBuildNFKCViewMatchesNormNFKC(t *testing.T) {
	samples := []string{
		"",
		"plain ascii",
		"全角标点：，；（）！以及「」和。",
		"ﬁle ﬀ ﬂ ①②③ ¼ e\u0301 ﬁ\u0301",
		"\u1100\u1161\u11A8 hangul jamo + ｐａｓｓｗｏｒｄ＝１２３",
		"emoji 🙂 and ｈｔｔｐｓ：／／ｅｘａｍｐｌｅ．ｃｏｍ／？ａ＝１",
	}
	for _, s := range samples {
		v, ok := buildNFKCView(s, true, 0)
		if !ok {
			t.Fatalf("buildNFKCView(%q) failed", s)
		}
		want := norm.NFKC.String(s)
		if v.norm != want {
			t.Errorf("buildNFKCView(%q).norm = %q, want %q", s, v.norm, want)
		}
		if v.segs != nil {
			prevOrig, prevNorm := 0, 0
			for i, seg := range v.segs {
				if seg.origStart != prevOrig || seg.origEnd <= seg.origStart || seg.normStart != prevNorm || seg.normEnd < seg.normStart {
					t.Fatalf("non-contiguous seg[%d]=%+v for %q", i, seg, s)
				}
				if !utf8.ValidString(s[seg.origStart:seg.origEnd]) {
					t.Fatalf("seg[%d] splits UTF-8 rune in %q", i, s)
				}
				prevOrig, prevNorm = seg.origEnd, seg.normEnd
			}
			if prevOrig != len(s) || prevNorm != len(v.norm) {
				t.Fatalf("segs end at (%d,%d), want (%d,%d)", prevOrig, prevNorm, len(s), len(v.norm))
			}
		}
	}
}

func TestSanitizeShareArgumentsPreservesFullWidthStringValues(t *testing.T) {
	raw := json.RawMessage(`{"note":"详情：见 **[示例](https://www.example.com/docs/?z=2&a=1)**（说明，详见正文）！","\uff54\uff4f\uff4b\uff45\uff4e":"synthetic-secret"}`)
	clean, err := SanitizeShareArguments(raw)
	if err != nil {
		t.Fatalf("SanitizeShareArguments error: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(clean), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", clean, err)
	}
	wantNote := `详情：见 **[示例](https://www.example.com/docs/?z=2&a=1)**（说明，详见正文）！`
	if got["note"] != wantNote {
		t.Errorf("note = %q, want %q", got["note"], wantNote)
	}
	if got["token"] != "[REDACTED]" {
		t.Errorf("normalized sensitive key not redacted: %#v", got)
	}
}

func TestProjectShareBytesPreservesBoldMarkdownLinksAndFullWidthPunctuation(t *testing.T) {
	reply := "1. **[Example Doc (Draft)](https://www.example.com/docs/?b=2&a=1&page=3&mode=full&flag=0)** — **一句说明**\n" +
		"- 要点：支持离线（测试版），默认关闭；详见「设置」页（第 3 步！）。"
	replyJSON, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	history := []byte(
		`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"列出两份文档（带链接）！"}}` + "\n" +
			`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":` + string(replyJSON) + `}]}}` + "\n" +
			`{"type":"system","subtype":"turn_duration","uuid":"end1","parentUuid":"a1"}` + "\n",
	)
	proj, err := ProjectShareBytes(context.Background(), history, "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || !proj.Complete || len(proj.Messages) != 2 {
		t.Fatalf("ProjectShareBytes: %+v %v", proj, err)
	}
	if proj.Messages[0].Message.Text != "列出两份文档（带链接）！" {
		t.Errorf("user text = %q, want full-width punctuation preserved", proj.Messages[0].Message.Text)
	}
	if proj.Messages[1].Message.Text != reply {
		t.Errorf("assistant text mismatch:\n got: %q\nwant: %q", proj.Messages[1].Message.Text, reply)
	}
}
