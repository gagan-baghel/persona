package promisecheck

import (
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRecurringPromises(t *testing.T) {
	for _, tc := range []struct {
		reply, name, input string
		want               int
	}{
		{"我会每天 18:00 核查进度。", "schedule_followup", `{"cron":"0 9 * * *"}`, 1},
		{"I will review hourly.", "schedule_followup", `{"every":"24h"}`, 1},
		{"I will review monthly.", "schedule_followup", `{"cron":"0 9 1 * *"}`, 0},
		{"I'll handle these:\n- Review status\n- Send update\nI'll check daily.", "task_plan", `{"tasks":[{},{}]}`, 1},
		{"我会每天核查进度。", "schedule_followup", `{"at":"1d"}`, 1},
		{"我会每日跟进。", "schedule_followup", `{"every":"7d"}`, 1},
		{"我会每周复查。", "schedule_followup", `{"every":"7d"}`, 0},
		{"我每天检查一次。", "schedule_followup", `{"every":"24h"}`, 0},
		{"I'll check daily.", "mcp__persona__persona_tool_call", `{"name":"schedule_followup","arguments":{"at":"1d"}}`, 1},
		{"I will follow up every week.", "schedule_followup", `{"cron":"0 9 * * 2"}`, 0},
		{"I'll review weekly.", "schedule_followup", `{"cron":"0 9 * * *"}`, 1},
		{"私が毎日確認します。", "schedule_routine", `{"time":"09:00","weekdays":[2]}`, 1},
		{"私が毎週確認します。", "schedule_routine", `{"time":"09:00","weekdays":[2]}`, 0},
		{"私が確認します。", "", "", 1},
		{"I'll check daily.", "todo_create", `{}`, 1},
		{"I will check every day.", "schedule_followup", `{"cron":"0 9 * * *"}`, 0},
		{"我会每天核查。", "schedule_followup", `{"cron":"0 9 * * 1-5"}`, 1},
		{"主管建议我每天核查。", "", "", 0},
		{"If needed I'll check daily.", "", "", 0},
		{"You should check daily.", "", "", 0},
		{"私が毎週確認しました。", "", "", 0},
		{"私が毎週確認しません。", "", "", 0},
	} {
		m, _, h := testModule(t, tc.reply, promiseTestItems(tc.name, tc.input, false), true)
		m.Check(t.Context(), "box", "main")
		m.Check(t.Context(), "box", "main")
		if h.count() != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.reply, tc.input, h.count(), tc.want)
		}
	}
}

func TestPromiseReceiptReconciliation(t *testing.T) {
	ctx := t.Context()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip("database fixture unavailable")
	}
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := repositorystore.New(database)
	reply := "I'll check private-marker daily."
	original, b, h := testModule(t, reply, promiseTestItems("schedule_followup", `{"at":"1d"}`, false), true)
	b.SetStore(store)
	b.SetSessions("box", proto.Session{MachineID: "box", SessionID: "receipt", Assistant: true, Status: proto.StatusDone})
	for range 2 {
		NewModule(b, h, original.ids).Check(ctx, "box", "receipt")
	}
	got := Recovery(ctx, store, "box", "receipt", "en")
	if !strings.Contains(got, "daily check") || strings.Contains(got, "private-marker") || h.count() != 1 || Recovery(ctx, store, "box", "other", "en") != "" {
		t.Fatal(got, h.count())
	}
	h.items = promiseTestItems("schedule_followup", `{"every":"1d"}`, true)
	NewModule(b, h, original.ids).Check(ctx, "box", "receipt")
	if Recovery(ctx, store, "box", "receipt", "en") == "" {
		t.Fatal("failed write cleared receipt")
	}
	h.items = promiseTestItems("schedule_followup", `{"every":"1d"}`, false)
	NewModule(b, h, original.ids).Check(ctx, "box", "receipt")
	if Recovery(ctx, store, "box", "receipt", "en") != "" {
		t.Fatal("matching schedule did not reconcile")
	}
	h.reply = "I'll handle these:\n- Verify shipment\n- Send update"
	h.items = nil
	NewModule(b, h, original.ids).Check(ctx, "box", "receipt")
	h.items = append(promiseTestItems("todo_create", `{"title":"Verify shipment"}`, false), proto.Item{From: "promise_check"})
	NewModule(b, h, original.ids).Check(ctx, "box", "receipt")
	if got := Recovery(ctx, store, "box", "receipt", "en"); !strings.Contains(got, "estimate 1") {
		t.Fatal(got)
	}
}

func TestCadenceNounsPreserveOneOffs(t *testing.T) {
	for _, reply := range []string{
		"I'll check the daily logs.", "I'll review a weekly report.", "I'll check this monthly bill.", "I'll check today's daily logs.",
		"I'll review the weekly report.", "I will implement the daily summary feature.", "我会看一下每日简报。", "我会检查每周报告。", "我会查看每月账单。", "等会儿我再看一下每日简报。",
	} {
		t.Run(reply, func(t *testing.T) {
			if got := evaluateTurn(reply, nil); len(got.single) != 1 || got.labels[got.single[0]] != "follow-up" {
				t.Fatalf("lost or promoted ordinary promise: %+v", got)
			}
			for _, tool := range []string{"todo_create", "schedule_followup"} {
				if got := evaluateTurn(reply, promiseTestItems(tool, `{"at":"1d"}`, false)); len(got.single) != 0 {
					t.Fatal("ordinary write did not cover promise", got)
				}
			}
		})
	}
}

func TestOwnedCadenceAcrossClausesAndPeriods(t *testing.T) {
	for _, reply := range []string{
		"已完成部署，我会每天 18:00 核查。", "我会每天核查，不会漏掉。", "我会每天 18:00 核查，不会漏掉。", "I'll check daily and not miss it.",
		"I'll check v1.2 daily.", "I'll review foo.go daily.", "Complete. I'll check daily.", "I'll check the weekly report daily.",
	} {
		t.Run(reply, func(t *testing.T) {
			got := evaluateTurn(reply, promiseTestItems("schedule_followup", `{"at":"1d"}`, false))
			if len(got.single) != 1 || got.labels[got.single[0]] != "daily check" {
				t.Fatalf("missed cadence: %+v", got)
			}
			if covered := evaluateTurn(reply, promiseTestItems("schedule_followup", `{"cron":"0 18 * * *"}`, false)); len(covered.single) != 0 {
				t.Fatal("compatible cadence rejected")
			}
		})
	}
	for _, s := range []string{"我不会每天核查。", "我每天不核查。", "I'll not review weekly.", "I will never check daily.", "私が毎週確認しません。"} {
		if len(untrackedPromises(s)) != 0 {
			t.Error(s)
		}
	}
	if got := untrackedPromises("I'll check v1.2 daily. I will review foo.go weekly."); len(got) != 2 || !strings.Contains(got[0], "v1.2") || !strings.Contains(got[1], "foo.go") {
		t.Fatal(got)
	}
}

func TestScheduleForms(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		ok                bool
	}{
		{"schedule_followup", `{"every":"1W"}`, "weekly check", true},
		{"schedule_followup", `{"every":"1D"}`, "daily check", true},
		{"schedule_routine", `{"time":"9:00"}`, "daily check", true},
		{"schedule_followup", `{"cron":"0 9 31 * *"}`, "monthly", true},
		{"schedule_followup", `{"cron":"0 9 30 * *"}`, "monthly", true},
		{"schedule_followup", `{"cron":"0 9 1 */2 *"}`, "monthly", false},
	} {
		if matchesCadence(tc.name, []byte(tc.input), tc.want, "") != tc.ok {
			t.Error(tc)
		}
	}
}

func TestReminderAndLaterWritesReconcileShortTitles(t *testing.T) {
	ctx := t.Context()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip("database fixture unavailable")
	}
	d, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	store := repositorystore.New(d)
	for _, tc := range []struct {
		sid, reply, tool, input string
		reminder                bool
	}{
		{"daily", "I'll check progress daily.", "schedule_followup", `{"title":"Status","every":"24h"}`, true},
		{"weekly", "我会每周核查交付结果。", "schedule_routine", `{"time":"9:00","weekdays":[2],"title":"Progress"}`, false},
		{"recurring", "I'll check regularly.", "schedule_followup", `{"every":"2h","prompt":"Check"}`, true},
		{"todo", "I will implement the migration.", "todo_create", `{"title":"Migration"}`, true},
		{"update", "I'll review the results.", "todo_update", `{"remind":"1h"}`, false},
		{"park", "I'll check progress.", "task_review", `{"verdict":"parked","until":"2030-01-01T00:00:00Z"}`, true},
		{"dispatch", "I'll check the examples.", "agent_send", `{"task":{"title":"Examples"}}`, false},
		{"question", "I will follow up on the selection.", "ask_user", `{"question":"Which option?"}`, true},
	} {
		t.Run(tc.sid, func(t *testing.T) {
			original, b, h := testModule(t, tc.reply, nil, true)
			b.SetStore(store)
			b.SetSessions("box", proto.Session{MachineID: "box", SessionID: tc.sid, Assistant: true, Status: proto.StatusDone})
			check := func(want int) {
				NewModule(b, h, original.ids).Check(ctx, "box", tc.sid)
				n, _, _, err := store.PromiseReceipts(ctx, digest("box/"+tc.sid))
				if err != nil || n != want {
					t.Fatalf("got %d, want %d, err %v", n, want, err)
				}
			}
			check(1)
			h.reply = "Recorded."
			origin := proto.Item{Role: "user"}
			if tc.reminder {
				origin.From = "promise_check"
			}
			if tc.sid == "daily" {
				for _, input := range []string{`{"at":"1d"}`, `{"every":"7d"}`, `{"every":"24h","enabled":false}`} {
					h.items = append([]proto.Item{origin}, promiseTestItems(tc.tool, input, false)...)
					check(1)
				}
			}
			h.items = append([]proto.Item{origin}, promiseTestItems(tc.tool, tc.input, true)...)
			check(1)
			h.items = append([]proto.Item{origin}, promiseTestItems(tc.tool, tc.input, false)...)
			check(0)
			if h.count() != 1 {
				t.Fatal("reminder feedback loop")
			}
		})
	}
}

func TestInvalidWritesNeverReconcile(t *testing.T) {
	for _, tc := range []struct{ tool, input string }{
		{"todo_update", `{"remind":""}`}, {"todo_update", `{"title":"rename"}`}, {"task_review", `{"verdict":"parked"}`}, {"agent_send", `{"message":"ok"}`}, {"schedule_routine", `{"enabled":false}`},
	} {
		got := evaluateTurn("Recorded.", promiseTestItems(tc.tool, tc.input, false))
		if len(got.actions) != 0 {
			t.Fatal(tc)
		}
	}
}
