package acceptlanding

import (
	"testing"
	"time"
)

func TestIsNewQuestion(t *testing.T) {
	questions := []string{
		"我说的是重复发的问题 有吗？",
		"我说的是重复发的问题 有吗?@飞书 CLI",
		"这个问题到底怎么修的",
		"为什么还在重复发",
		"有没有这个问题",
		"能不能现在修",
		"你看看啥意思",
		"这是哪里出的问题",
		"哪个版本引入的",
		"是否已经上线",
		"这个是干嘛的",
		"指标那个咋导来着",
		"你在干啥",
		"这个如何处理",
		"为何还在重复发",
		"is this fixed",
		"Is this fixed?",
		"why did it happen",
		"can you check again",
	}
	for _, q := range questions {
		if !IsNewQuestion(q) {
			t.Errorf("want %q recognized as a new question", q)
		}
	}
	answers := []string{
		"通过", "好的", "ok", "OK", "可以", "没问题", "👍",
		"再改一下这个开关", "开关名字改成任务进展", "就按推荐的来",
	}
	for _, a := range answers {
		if IsNewQuestion(a) {
			t.Errorf("answer %q must not be treated as a new question", a)
		}
	}
}

func TestAnchor(t *testing.T) {
	if got := Anchor("om_parent", "om_root"); got != "om_root" {
		t.Fatalf("root must win, got %q", got)
	}
	if got := Anchor("om_parent", ""); got != "om_parent" {
		t.Fatalf("parent fallback, got %q", got)
	}
	if got := Anchor("", ""); got != "" {
		t.Fatalf("empty ids -> empty anchor, got %q", got)
	}
}

func TestReceiptsDedupPerKeyAndWindow(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	cur := base
	r := NewReceipts(5 * time.Minute)
	r.now = func() time.Time { return cur }

	if !r.Allow("task\x00root\x00text") {
		t.Fatal("first receipt must be allowed")
	}
	if r.Allow("task\x00root\x00text") {
		t.Fatal("identical receipt inside the window must be suppressed")
	}
	if !r.Allow("task\x00other-root\x00text") {
		t.Fatal("another topic must get its own receipt")
	}
	cur = base.Add(5 * time.Minute)
	if !r.Allow("task\x00root\x00text") {
		t.Fatal("after the window the receipt may be sent again")
	}
}
