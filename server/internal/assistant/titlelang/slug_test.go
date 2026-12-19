package titlelang

import (
	"strings"
	"testing"
)

// UX review G16: an English kebab/snake slug must be recognized as a non-readable agent title shape.
func TestIsSlugTitle(t *testing.T) {
	slugs := []string{
		"list-persona-hub-files",
		"list_persona_hub_files",
		"fix-image-export-now",
		"a-b-c",
	}
	for _, in := range slugs {
		if !IsSlugTitle(in) {
			t.Errorf("IsSlugTitle(%q) = false, want true", in)
		}
	}
	readable := []string{
		"List persona hub files",
		"整理 Persona 测试目录文件",
		"修复导出图片的问题",
		"Fix image export",
		"fix-bug", // two segments: a terse phrase, not the observed slug shape
		"",
	}
	for _, in := range readable {
		if IsSlugTitle(in) {
			t.Errorf("IsSlugTitle(%q) = true, want false", in)
		}
	}
}

func TestIsSlugForLanguage(t *testing.T) {
	cases := []struct {
		title string
		lang  string
		want  bool
	}{
		{"list-test-hub-files", "Chinese", true},
		{"list-test-hub-files", "English", true},
		{"list-test-hub-files", "Japanese", true},
		{"list-files", "Chinese", true},
		{"fix-login", "Chinese", true},
		{"list-files", "Japanese", true},
		{"fix-bug", "English", false},
		{"List test hub files", "English", false},
		{"只读列出测试目录的文件", "Chinese", false},
		{"[体验测试] 只读列出测试目录的文件", "Chinese", false},
		{"テストディレクトリのファイル一覧", "Japanese", false},
	}
	for _, tc := range cases {
		if got := IsSlugForLanguage(tc.title, tc.lang); got != tc.want {
			t.Errorf("IsSlugForLanguage(%q, %q) = %v, want %v", tc.title, tc.lang, got, tc.want)
		}
	}
}

func TestTabSlug(t *testing.T) {
	cases := map[string]string{
		"duo-sidebar":                          "duo-sidebar",
		"  Fix Login\n(because the task…)":     "fix-login",
		"`inbox_agent`":                        "inbox-agent",
		"修复 Duo 侧边栏":                           "duo",
		"--release--notes--":                   "release-notes",
		"a-very-long-name-that-keeps-going-on": "a-very-long-name-that-ke",
		"名字":                                   "",
	}
	for in, want := range cases {
		if got := TabSlug(in); got != want {
			t.Errorf("TabSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocalTabName(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
		want   string
	}{
		{"english", "Fix login", "fix-login"},
		{"english with issue number", "Fix PR #13875", "fix-pr-13875"},
		{"english with punctuation", "Fix login…", "fix-login"},
		{"english first line", "  Fix login\n修登录", "fix-login"},
		{"chinese", "修登录", "persona"},
		{"chinese with bracket prefix", "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件…", "persona"},
		{"japanese with bracket prefix", "[体験テスト] ~/persona-test-hub のファイルを一覧表示", "persona"},
		{"cjk with two issue numbers", "重开#13841新PR并关旧#13875", "persona"},
		{"cjk with spaced fragments", "再解 PR #13875 合并冲突", "persona"},
		{"cjk with priority", "修PR#22914评审P1", "persona"},
		{"cjk with acronym", "检查 URL", "persona"},
		{"cjk with product name", "修复 Duo 侧边栏", "persona"},
		{"issue numbers only", "#13841 / #13875", "persona"},
		{"issue with short fragments", "PR#22914 P1", "persona"},
		{"joined short fragments", "PR.QA", "persona"},
		{"word beyond slug limit", strings.Repeat("1", 24) + " Fix login", "persona"},
	}
	for _, tc := range cases {
		if got := LocalTabName(tc.prompt); got != tc.want {
			t.Errorf("%s: LocalTabName(%q) = %q, want %q", tc.name, tc.prompt, got, tc.want)
		}
	}
}
