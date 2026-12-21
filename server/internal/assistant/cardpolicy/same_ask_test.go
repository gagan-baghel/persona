package cardpolicy

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSameAsk(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"等 runner 恢复 + im-extension 0.14.0 发版", "等 runner 恢复和 im-extension 0.14.0 发版", true},
		{"用哪个分支？", "用哪个分支?", true},
		{"用哪个分支？", "要不要合并？", false},
		{"PR #100 还是 Draft，下一步？", "PR #3407 的 CI 一直排队，接下来怎么处理？", false},
	} {
		a := AskText([]proto.Question{{Question: c.a}})
		b := AskText([]proto.Question{{Question: c.b}})
		if got := SameAsk(a, b); got != c.same {
			t.Errorf("SameAsk(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
