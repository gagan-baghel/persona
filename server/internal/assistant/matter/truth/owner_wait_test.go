package truth

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type scan func(*Projection)

func (s scan) ReadWaits(_ context.Context, p *Projection) { s(p) }
func blocker(p Projection) string {
	item := NewHandoff("task", "", "", "", time.Time{}, time.Time{})
	item.Wait("user", "check")
	return Pointer(p, item, func(_, _, _, b string, _ time.Time) string { return b })
}

func TestIncompleteWait(t *testing.T) {
	for _, src := range []string{"agents", "questions", "timeout", ""} {
		ctx, cancel := context.WithCancel(t.Context())
		if src == "timeout" {
			cancel()
		}
		p := Read(ctx, scan(func(p *Projection) {
			if src != "" && src != "timeout" {
				p.Missing(src)
			}
		}))
		cancel()
		var d prompts.CompactRecovery
		p.Apply(&d)
		got := Assemble("zh-Hans", "id", d, 6144, false)
		logged := false
		p.AuditSummary("waiting for user approval", func(string, ...any) { logged = true })
		if strings.Contains(got, "0 张") != (src == "") || strings.Contains(got, "未能完整读取") != (src != "") || strings.Contains(blocker(p), "INVALID_OWNER_WAIT") != (src == "") || logged != (src == "") {
			t.Fatal(src, got)
		}
	}
}

func TestWaitKinds(t *testing.T) {
	for kind, fill := range map[string]scan{
		"ask":                func(p *Projection) { p.Ask("task") },
		"decision":           func(p *Projection) { p.Acceptance("task", true, false) },
		"decision_can_wait":  func(p *Projection) { p.Acceptance("task", true, true) },
		"user_check":         func(p *Projection) { p.Acceptance("task", false, false) },
		"approval":           func(p *Projection) { p.Approval("task") },
		"plan_start":         func(p *Projection) { p.Plan("task") },
		"worker_interaction": func(p *Projection) { p.Worker("task", proto.Session{PendingInteractions: 1}, false, false) },
		"a2a_input":          func(p *Projection) { p.A2A("task", "input_required") },
	} {
		t.Run(kind, func(t *testing.T) {
			p := Read(t.Context(), fill)
			if len(p.cards) != 1 || p.cards[0].Text != kind || blocker(p) != "check" {
				t.Fatal(p)
			}
		})
	}
}
func TestSixFullSections(t *testing.T) {
	var rows []prompts.RecoveryEntry
	for i := 0; i < 80; i++ {
		rows = append(rows, prompts.RecoveryEntry{Source: fmt.Sprint(i), Text: fmt.Sprint(i) + strings.Repeat("界&", 12)})
	}
	d := prompts.CompactRecovery{Waits: rows, Active: rows, Rules: rows, Decisions: rows, Pins: rows, State: rows, Legacy: rows}
	got := Assemble("zh-Hans", "checkpoint", d, 6144, false)
	if len(got) > 6144 || !utf8.ValidString(got) || strings.Count(got, "另有 ") != 7 || !strings.Contains(got, "todo_list") {
		t.Fatal(got)
	}
}

func TestOmittedWaitStillPreventsEmptyClaim(t *testing.T) {
	d := prompts.CompactRecovery{Waits: []prompts.RecoveryEntry{{Source: strings.Repeat("&", 6144), Text: "ask"}}}
	for _, tc := range []struct{ lang, more, zero string }{
		{"en", "1 more.", "actions: 0"}, {"ja", "残り 1 件", "0件です"}, {"zh-Hans", "另有 1 条", "0 张"},
	} {
		got := Assemble(tc.lang, "checkpoint", d, 3072, false)
		if !strings.Contains(got, tc.more) || strings.Contains(got, tc.zero) {
			t.Fatal(got)
		}
	}
}

func TestDomainRules(t *testing.T) { domainrules.Check(t) }

func TestWorkerAndA2AAlternatives(t *testing.T) {
	p := Read(t.Context(), scan(func(p *Projection) {
		p.Worker("agent", proto.Session{State: proto.StateNeedsYou}, false, false)
		p.Worker("awaiting", proto.Session{}, true, false)
		p.Worker("unread", proto.Session{AwaitsReply: true}, false, true)
		p.Worker("working", proto.Session{State: proto.StateWorking}, false, false)
		p.A2A("auth", "auth_required")
		p.A2A("working", "working")
	}))
	if len(p.cards) != 4 || p.ids["working"] {
		t.Fatal(p)
	}
	p.AuditSummary("waiting for user approval", func(string, ...any) { t.Fatal("backed wait triggered audit") })
}

func TestPlanLinksAndDeduplication(t *testing.T) {
	p := Read(t.Context(), scan(func(p *Projection) {
		p.Plan("plan", "existing", "")
		p.Plan("plan", "task")
		p.A2A("other", "auth_required")
		p.A2A("other", "input_required")
		p.Approval("other")
	}))
	if len(p.cards) != 3 || !p.ids["existing"] || p.ids[""] || blocker(p) != "check" {
		t.Fatal(p)
	}
	emptyProjection := Read(t.Context(), scan(func(*Projection) {}))
	emptyProjection.AuditSummary("waiting for user approval", nil)
}

func TestWaitClaims(t *testing.T) {
	for _, s := range []string{"Waiting for the user: none", "Not waiting on user approval", "Waiting on owner:\n- None", "等用户：待核实", "等用户确认：无", "Waiting for user input: none", "~~~\nWaiting for the user: approval\n~~~", "ユーザー待ち：なし", "用户待确认：无", "等用户", "We were waiting for user approval.",
		"## 等用户\n- 核对某配置，卡片 ID 待核实（只在聊天里问过）。", "等用户：任务不确定", "等用户：卡片未确认", "等用户：任务暂未确认",
		"Waiting for user:\n- Check config (card ID unverified)", "Waiting on owner: card ID unknown",
		"Waiting for user: approval TBD", "Waiting for user: approval not verified",
		"ユーザー待ち：カード未確認", "ユーザー待ち：設定は要確認",
	} {
		if ClaimsWait(s) {
			t.Error(s)
		}
	}
	for _, s := range []string{"Waiting for the user: approval", "## 等用户\n- todo_one", "ユーザー待ち：承認",
		"Waiting for user: approval for no-op mode", "Waiting for user: confirm none of the changes are lost",
		"Waiting on owner: unknowns review", "等用户：确认无障碍模式", "ユーザー待ち：設定の承認",
	} {
		if !ClaimsWait(s) {
			t.Error(s)
		}
	}
}

func TestFullPromiseRecovery(t *testing.T) {
	var rows []prompts.RecoveryEntry
	for i := range 50 {
		rows = append(rows, prompts.RecoveryEntry{Source: fmt.Sprint(i), Text: strings.Repeat("abc", 100)})
	}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		promises := prompts.RenderPromiseRecovery(lang, 10, []string{"abc123"}, []string{"daily check"})
		d := prompts.CompactRecovery{Waits: rows, Active: rows, Promises: promises, Legacy: rows, Decisions: rows, State: rows, Rules: rows, Pins: rows}
		got := Assemble(lang, "id", d, 6144, false)
		if len(got) > 6144 || !utf8.ValidString(got) || !strings.Contains(got, promises) || !strings.Contains(got, "[wait |") || !strings.Contains(got, "[active |") {
			t.Fatal(got)
		}
	}
}
