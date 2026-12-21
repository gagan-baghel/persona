//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Over the budget, sections are left out until it fits, and what waits for the user stays.
func TestFitSnapshotStaysInBudget(t *testing.T) {
	s := bigSnapshot(fitNow)
	if n := runes(prompts.RenderSnapshot(s)); n <= snapshotBudget {
		t.Fatalf("the fixture has to be over the budget to prove anything (%d characters)", n)
	}
	got := fitSnapshot(s)
	if n := runes(got); n > snapshotBudget {
		t.Fatalf("the fitted snapshot has %d characters, the budget is %d", n, snapshotBudget)
	}
	if strings.Contains(got, strings.TrimSpace(prompts.SnapshotCut())) {
		t.Fatalf("leaving sections out should have been enough, it was cut:\n%s", got)
	}
	for _, want := range []string{"  - 需要你：", "  - 在问用户、用户看过还没回的", "等用户点「开始」的计划", "没成功的定时任务",
		"@我：", "周会"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q, which is never left out, is missing:\n%s", want, got)
		}
	}
	if strings.Count(got, "session_id=01a1c3f3") < 6+4 {
		t.Errorf("an agent waiting for the user went missing:\n%s", got)
	}
}

// A section left out keeps its heading and its count, and says where the rest is: never "none", never a count of 0,
// and never gone (the node sends only what changed, so a missing section would read as unchanged).
func TestFitSnapshotKeepsCountsOfWhatItLeavesOut(t *testing.T) {
	got := fitSnapshot(bigSnapshot(fitNow))
	for _, want := range []string{
		"- Agents：需要你 6 个，完成未看 6 个，工作中 12 个",
		"  - 做完的（24 小时内）：20 个，agents_list state=done 查",
		"  - 已屏蔽（用户关了它们的通知，上面的数不算它们；别主动提，问到再说）：4 个，agents_list state=muted 查",
		"- 已安排的跟进：11 个，这份快照放不下，没列出来，要看用 list_followups",
		"- 知识库（kb_get 看详情）：这份快照放不下",
		"- 飞书未读会话 2 个",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	for _, wrong := range []string{"已安排的跟进：没有", "飞书：没有未读", "工作中 0 个", "完成未看 0 个"} {
		if strings.Contains(got, wrong) {
			t.Errorf("a section left out reads as empty (%q):\n%s", wrong, got)
		}
	}
}

// The free text a snapshot carries is cut where it is taken, so one long line cannot crowd the rest out (clip adds
// its ellipsis after the limit).
func TestSnapshotSourcesClipFreeText(t *testing.T) {
	long := strings.Repeat("一段很长的话\n", 100)
	if p := snapshotPlan(proto.Session{Plan: &proto.PlanInfo{Done: 1, Total: 3, Current: long}}); runes(p.Current) > 61 || strings.Contains(p.Current, "\n") {
		t.Errorf("plan step kept %d characters: %q", runes(p.Current), p.Current)
	}
	var task prompts.SnapshotTask
	reported(&task, &TaskProgress{Kind: "progress", Text: long, At: fitNow}, proto.Session{}, fitNow.Location())
	if runes(task.Reported.Text) > 161 || strings.Contains(task.Reported.Text, "\n") {
		t.Errorf("report kept %d characters: %q", runes(task.Reported.Text), task.Reported.Text)
	}
	got := snapshotTask(Todo{ID: "todo_1", Title: long}, "working", []proto.Session{{SessionID: "s1", State: proto.StateWorking, Activity: long}}, fitNow)
	if runes(got.Title) > 61 || runes(got.Doing) > 81 {
		t.Errorf("task kept a %d-character title and a %d-character step", runes(got.Title), runes(got.Doing))
	}
}
