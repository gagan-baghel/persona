package titleguard

import (
	"strings"
	"testing"
)

// UX review G16: the user's own leading bracket prefix (e.g. "[体验测试]") must survive the automatic title.
func TestLeadingTag(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"ascii square", "[Test] render the markdown page", "[Test]"},
		{"cjk square", "[体验测试] 渲染测试：全元素页面", "[体验测试]"},
		{"cjk lenticular", "【项目A】季度报告", "【项目A】"},
		{"leading whitespace", "  [标签] 开头", "[标签]"},
		{"after context blocks were stripped to spaces", " \n [体验测试] 渲染", "[体验测试]"},
		{"no tag", "搜索的时候搜索框和顶栏叠在一起", ""},
		{"mid-message bracket is not a leading tag", "请运行 uptime，结果见 [附录] 表格", ""},
		{"media placeholder", "[图片] 看看这两张截图", ""},
		{"english media placeholder", "[Image] fix the contrast", ""},
		{"too long", "[" + strings.Repeat("修", 25) + "] x", ""},
		{"empty brackets", "[] hello", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LeadingTag(tc.in); got != tc.want {
				t.Fatalf("LeadingTag(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestWithTag(t *testing.T) {
	if got := WithTag("1209 | 探索 | Markdown 渲染测试", "[体验测试]"); got != "1209 | 探索 | [体验测试] Markdown 渲染测试" {
		t.Fatalf("got %q", got)
	}
	if got := WithTag("1102 | 修复 | 搜索框重叠", ""); got != "1102 | 修复 | 搜索框重叠" {
		t.Fatalf("empty tag changed title: %q", got)
	}
	if got := WithTag("plain title", "[标签]"); got != "[标签] plain title" {
		t.Fatalf("title without separators: %q", got)
	}
}

func TestCompose(t *testing.T) {
	got := Compose("1209", "探索", "Markdown 渲染测试", "[体验测试]")
	if want := "1209 | 探索 | [体验测试] Markdown 渲染测试"; got != want {
		t.Fatalf("Compose = %q, want %q", got, want)
	}
	// The fallback topic may already begin with the tag: never draw it twice.
	got = Compose("1209", "探索", "[体验测试] 渲染", "[体验测试]")
	if want := "1209 | 探索 | [体验测试] 渲染"; got != want {
		t.Fatalf("Compose with tagged topic = %q, want %q", got, want)
	}
	if got := Compose("1102", "修复", "搜索框重叠", ""); got != "1102 | 修复 | 搜索框重叠" {
		t.Fatalf("Compose without tag = %q", got)
	}
}

func TestStripLeadingTag(t *testing.T) {
	cases := []struct {
		in       string
		wantTag  string
		wantRest string
	}{
		{"[体验测试] 只读列出测试目录的文件", "[体验测试]", "只读列出测试目录的文件"},
		{"【项目A】季度报告", "【项目A】", "季度报告"},
		{"[Test] List hub files", "[Test]", "List hub files"},
		{"[体験テスト] ファイル一覧", "[体験テスト]", "ファイル一覧"},
		{"[图片] 看看截图", "", "[图片] 看看截图"},
		{"plain title", "", "plain title"},
	}
	for _, tc := range cases {
		tag, rest := StripLeadingTag(tc.in)
		if tag != tc.wantTag || rest != tc.wantRest {
			t.Errorf("StripLeadingTag(%q) = (%q, %q), want (%q, %q)", tc.in, tag, rest, tc.wantTag, tc.wantRest)
		}
	}
}

func TestApplyAgentTag(t *testing.T) {
	cases := []struct {
		name      string
		title     string
		firstUser string
		maxRunes  int
		wantFinal string
		wantTopic string
	}{
		{
			name:      "attaches missing Chinese bracket prefix",
			title:     "只读列出测试目录的文件",
			firstUser: "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件…",
			maxRunes:  40,
			wantFinal: "[体验测试] 只读列出测试目录的文件",
			wantTopic: "只读列出测试目录的文件",
		},
		{
			name:      "keeps existing matching prefix without duplication",
			title:     "[体验测试] 只读列出测试目录的文件",
			firstUser: "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件…",
			maxRunes:  40,
			wantFinal: "[体验测试] 只读列出测试目录的文件",
			wantTopic: "只读列出测试目录的文件",
		},
		{
			name:      "restores exact bracket style when model switches to full-width",
			title:     "【体验测试】只读列出测试目录的文件",
			firstUser: "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件…",
			maxRunes:  40,
			wantFinal: "[体验测试] 只读列出测试目录的文件",
			wantTopic: "只读列出测试目录的文件",
		},
		{
			name:      "restores exact ASCII case on English prefix",
			title:     "[test] List test hub files",
			firstUser: "[Test] List files in ~/persona-test-hub",
			maxRunes:  40,
			wantFinal: "[Test] List test hub files",
			wantTopic: "List test hub files",
		},
		{
			name:      "attaches Japanese prefix",
			title:     "テストディレクトリのファイル一覧",
			firstUser: "[体験テスト] ~/persona-test-hub のファイルを一覧表示",
			maxRunes:  40,
			wantFinal: "[体験テスト] テストディレクトリのファイル一覧",
			wantTopic: "テストディレクトリのファイル一覧",
		},
		{
			name:      "rejects tag-only title with empty topic",
			title:     "[体验测试]",
			firstUser: "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件",
			maxRunes:  40,
			wantFinal: "",
			wantTopic: "",
		},
		{
			name:      "ignores media placeholder prefix",
			title:     "排查截图里的报错",
			firstUser: "[图片] 看看这个报错",
			maxRunes:  40,
			wantFinal: "排查截图里的报错",
			wantTopic: "排查截图里的报错",
		},
		{
			name:      "trims English topic at word boundary to keep prefix inside budget",
			title:     "List every file inside the test hub directory",
			firstUser: "[Test] List every file inside the test hub directory",
			maxRunes:  40,
			wantFinal: "",
			wantTopic: "", // raw topic itself is 45 runes > 40
		},
		{
			name:      "trims valid English topic that overflows only after adding prefix",
			title:     "List files inside the test hub folder",
			firstUser: "[Test] List files inside the test hub folder",
			maxRunes:  40,
			wantFinal: "[Test] List files inside the test hub",
			wantTopic: "List files inside the test hub",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			final, topic := ApplyAgentTag(tc.title, tc.firstUser, tc.maxRunes)
			if final != tc.wantFinal || topic != tc.wantTopic {
				t.Fatalf("ApplyAgentTag(%q, %q, %d) = (%q, %q), want (%q, %q)",
					tc.title, tc.firstUser, tc.maxRunes, final, topic, tc.wantFinal, tc.wantTopic)
			}
		})
	}
}

func TestFinalizeAgentTitle(t *testing.T) {
	valid := func(s string) bool {
		return s != "" && !strings.Contains(s, "list-test-hub-files")
	}
	if got := FinalizeAgentTitle("<think>checking</think>\n只读列出测试目录的文件\n(note)", "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件", 40, true, valid); got != "[体验测试] 只读列出测试目录的文件" {
		t.Fatalf("Chinese first-line finalize = %q", got)
	}
	if got := FinalizeAgentTitle("We need answer title", "[体验测试] 复测", 40, true, valid); got != "" {
		t.Fatalf("thinking leak must be dropped, got %q", got)
	}
	if got := FinalizeAgentTitle("[体验测试] list-test-hub-files", "[体验测试] 复测", 40, true, valid); got != "" {
		t.Fatalf("slug topic must be rejected, got %q", got)
	}
	if got := FinalizeAgentTitle("- Fix login", "Fix login", 40, true, valid); got != "" {
		t.Fatalf("leading dash must be rejected, got %q", got)
	}
	if got := FinalizeAgentTitle("two\nlines", "Fix login", 40, false, valid); got != "" {
		t.Fatalf("multiline must be rejected when firstLineOnly=false, got %q", got)
	}
}
