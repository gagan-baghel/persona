package pushgrade

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A paragraph longer than a title: 100 CJK runes, over the 80-rune bound openingLine keeps.
const longParagraph = "这一轮巡检发现推理网关连续返回空内容，模型服务没有回复也没有调用工具，已经把任务暂停并在通知里写明，需要你确认后重新开启定时任务并检查网关状态，确认恢复后再手动运行一次，确保结果能够正常送达而不是再次静默失败。"

// A notify_user call is read as the hub reads it: a title or body is required, and a level is P0, P1 or left for the
// hub, never normalized here.
func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    string
		want    Args
		wantErr string
	}{
		{"no level keeps the hub's decision", `{"title":"Report","body":"Ready"}`,
			Args{Title: "Report", Body: "Ready"}, ""},
		{"P0", `{"title":"Report","body":"Ready","push_level":"P0"}`,
			Args{Title: "Report", Body: "Ready", PushLevel: assistantwire.LevelP0}, ""},
		{"P1 with a quote and a key", `{"title":"T","body":"B","push_level":"P1","owner_quote":"do it","related_key":"pr-1"}`,
			Args{Title: "T", Body: "B", PushLevel: assistantwire.LevelP1, OwnerQuote: "do it", RelatedKey: "pr-1"}, ""},
		{"no title and no body", `{"push_level":"P0"}`, Args{PushLevel: "P0"}, "title and body are required"},
		{"blank title and body", `{"title":"   ","body":"\t"}`, Args{Title: "   ", Body: "\t"}, "title and body are required"},
		{"a level that is not P0 or P1", `{"title":"T","body":"B","push_level":"P2"}`, Args{Title: "T", Body: "B", PushLevel: "P2"},
			"push_level must be P0 or P1"},
		{"a level in another case", `{"title":"T","body":"B","push_level":"p0"}`, Args{Title: "T", Body: "B", PushLevel: "p0"},
			"push_level must be P0 or P1"},
		{"not an object", `["title","body"]`, Args{}, "title and body are required"},
		{"a truncated call's leaked closing markup is cut and its title recovered",
			`{"body":"**需要本人处理**\n• Triton 数据权限 3 条即将到期\n\n其余 4 个邮箱本小时无新邮件。</body>\n<parameter name=\"title\">邮件整理 13:00｜2 封新邮件"}`,
			Args{Title: "邮件整理 13:00｜2 封新邮件", Body: "**需要本人处理**\n• Triton 数据权限 3 条即将到期\n\n其余 4 个邮箱本小时无新邮件。"}, ""},
		{"a title that itself starts with closing-tag text is kept and the body untouched",
			`{"title":"</body> syntax","body":"Use the closing tag."}`,
			Args{Title: "</body> syntax", Body: "Use the closing tag."}, ""},
		{"a body with a literal closing tag and prose before the fragment keeps its prose",
			`{"body":"Use </body> literally.\nDetails</body>\n<parameter name=\"title\">Report"}`,
			Args{Title: "Report", Body: "Use </body> literally.\nDetails"}, ""},
		{"an issue reference is not an ATX heading",
			`{"title":"","body":"#123 needs review\nmore"}`,
			Args{Title: "#123 needs review", Body: "more"}, ""},
		{"a recovered title keeps a literal <",
			`{"body":"words</body>\n<parameter name=\"title\">Latency < 1s"}`,
			Args{Title: "Latency < 1s", Body: "words"}, ""},
		{"a recovered title keeps a leading >",
			`{"body":"words</body>\n<parameter name=\"title\">>99% error rate"}`,
			Args{Title: ">99% error rate", Body: "words"}, ""},
		{"an opening-line title keeps a meaningful # inside its bold pair",
			`{"title":"","body":"**C#**\nCompiler fix</body>"}`,
			Args{Title: "C#", Body: "Compiler fix"}, ""},
		{"an ATX heading loses only its leading run of #",
			`{"title":"","body":"## C# notes\nmore"}`,
			Args{Title: "C# notes", Body: "more"}, ""},
		{"a recovered title keeps its leading slash",
			`{"body":"words</body>\n<parameter name=\"title\">/api deploy failed"}`,
			Args{Title: "/api deploy failed", Body: "words"}, ""},
		{"prose mentioning a closing tag with a title is left whole",
			`{"title":"XML help","body":"Use ` + "`</body>`" + ` to close the element."}`,
			Args{Title: "XML help", Body: "Use `</body>` to close the element."}, ""},
		{"a truncated call with no title fragment takes the body's opening line and keeps the rest",
			`{"title":"","body":"**需要本人处理**\n• Triton 数据权限 3 条即将到期</body>"}`,
			Args{Title: "需要本人处理", Body: "• Triton 数据权限 3 条即将到期"}, ""},
		{"prose mentioning XML tags is left whole",
			`{"title":"XML help","body":"Use <parameter name=\"title\"> to set a title."}`,
			Args{Title: "XML help", Body: `Use <parameter name="title"> to set a title.`}, ""},
		{"an opening line that is only leaked markup is no title",
			`{"title":"","body":"</body>"}`,
			Args{Title: "", Body: "</body>"}, "title and body are required"},
		{"a long first paragraph is no title",
			`{"title":"","body":"` + longParagraph + `\nmore"}`,
			Args{Title: "", Body: longParagraph + "\nmore"}, "title and body are required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseArgs(json.RawMessage(tc.args))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("args = %+v, want %+v", got, tc.want)
			}
		})
	}
}
