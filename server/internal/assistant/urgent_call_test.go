//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestUrgentCallOffPushesInstead: with urgent calls off nothing rings; the matter goes as a P0 push and the model hears why.
func TestUrgentCallOffPushesInstead(t *testing.T) {
	ct := newCallTest(t, false, nil)
	out := ct.call(moneyLoss)
	if !strings.Contains(out, "Did not ring") || !strings.Contains(out, urgentcall.SkipOff) || ct.hub.ringCount() != 0 {
		t.Fatalf("answer %q, rings %d", out, ct.hub.ringCount())
	}
	ct.f.mu.Lock()
	defer ct.f.mu.Unlock()
	if len(ct.f.pushes) != 1 || ct.f.pushes[0].Level != assistantwire.LevelP0 || ct.f.pushes[0].Title != "云账单扣费失控" {
		t.Fatalf("pushes %+v", ct.f.pushes)
	}
}

// TestUrgentCallRuleRings: a matter that matches a rule rings once, and the call is kept with the rule's words.
func TestUrgentCallRuleRings(t *testing.T) {
	ct := newCallTest(t, true, nil)
	out := ct.call(moneyLoss)
	if !strings.Contains(out, "Ringing") || ct.hub.ringCount() != 1 {
		t.Fatalf("answer %q, rings %d", out, ct.hub.ringCount())
	}
	c := ct.st.only(t)
	if c.State != urgentcall.CallRinging || c.Attempt != 1 || c.Step != urgentcall.StepRingTimeout || c.RuleID != "money_loss" || c.RuleText == "" || c.Conversation != "conv" {
		t.Fatalf("call %+v", c)
	}
	if r := ct.hub.rings[0]; r.ID.String() != c.ID || r.Title != "云账单扣费失控" || r.ConversationID != "conv" || r.Attempt != 1 {
		t.Fatalf("ring %+v", r)
	}
	if len(ct.pushTitles()) != 0 {
		t.Fatalf("pushed %v while ringing", ct.pushTitles())
	}
}

// TestUrgentCallGates: each gate stops the call and the matter is pushed instead, with the reason.
func TestUrgentCallGates(t *testing.T) {
	with := func(change map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range moneyLoss {
			out[k] = v
		}
		for k, v := range change {
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out
	}
	for _, c := range []struct {
		name   string
		args   map[string]any
		edit   func(*urgentcall.CallSettings)
		reason string
	}{
		{"unknown rule", with(map[string]any{"rule": "weather"}), nil, urgentcall.SkipNoRule},
		{"deleted rule", moneyLoss, func(s *urgentcall.CallSettings) { s.Rules = s.Rules[1:] }, urgentcall.SkipNoRule},
		{"no happening", with(map[string]any{"happening": "涨了"}), nil, urgentcall.SkipNoHappening},
		{"nothing to do", with(map[string]any{"body": nil}), nil, urgentcall.SkipNoAction},
		{"card not pending", with(map[string]any{"interaction_id": "ix_gone"}), nil, urgentcall.SkipNoAction},
		{"quiet hours", moneyLoss, func(s *urgentcall.CallSettings) { s.Quiet = &urgentcall.Quiet{Start: "00:00", End: "23:59"} }, urgentcall.SkipQuiet},
	} {
		t.Run(c.name, func(t *testing.T) {
			ct := newCallTest(t, true, c.edit)
			if c.name == "quiet hours" && (&urgentcall.Quiet{Start: "00:00", End: "23:59"}).InQuiet(time.Now().In(ct.s.location(context.Background()))) == false {
				t.Skip("the one minute outside the quiet hours")
			}
			out := ct.call(c.args)
			if !strings.Contains(out, "("+c.reason+":") || ct.hub.ringCount() != 0 || len(ct.pushTitles()) != 1 {
				t.Fatalf("answer %q, rings %d, pushes %v", out, ct.hub.ringCount(), ct.pushTitles())
			}
		})
	}
}

// TestUrgentCallShortOwnerQuote: owner_asked counts not a few characters: a quote that short is refused before the
// conversation is read, and the matter is pushed instead. urgent_call_quote_test.go has the rest of the quote's check.
func TestUrgentCallShortOwnerQuote(t *testing.T) {
	ct := newCallTest(t, true, nil)
	out := ct.call(map[string]any{"title": "部署出问题", "why": "owner_asked", "owner_quote": "打给", "body": "登录失败率 18%，要不要回滚？"})
	if !strings.Contains(out, urgentcall.SkipNoQuote) || ct.hub.ringCount() != 0 || len(ct.pushTitles()) != 1 {
		t.Fatalf("answer %q", out)
	}
}

// TestUrgentCallCapAndRepeats: one matter rings once; the day's cap counts matters, and two matters keep 10 minutes
// apart.
func TestUrgentCallCapAndRepeats(t *testing.T) {
	ct := newCallTest(t, true, func(s *urgentcall.CallSettings) { s.DailyCap = 1 })
	ct.call(moneyLoss)
	if out := ct.call(moneyLoss); !strings.Contains(out, urgentcall.SkipAlreadyCalled) {
		t.Fatalf("same matter: %q", out)
	}
	other := map[string]any{"title": "删库", "why": "rule", "rule": "agent_disaster", "happening": "Agent 在生产库删了 users 表", "body": "已停掉它，要不要从备份恢复？"}
	if out := ct.call(other); !strings.Contains(out, urgentcall.SkipCap) {
		t.Fatalf("over the cap: %q", out)
	}
	ct2 := newCallTest(t, true, nil)
	ct2.call(moneyLoss)
	if out := ct2.call(other); !strings.Contains(out, urgentcall.SkipSpacing) {
		t.Fatalf("within 10 minutes: %q", out)
	}
}

// TestUrgentCallNoPhone: a ring no phone took is failed and not counted; the matter goes as a P0 push at once.
func TestUrgentCallNoPhone(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ct.hub.phones = 0
	out := ct.call(moneyLoss)
	if !strings.Contains(out, "Could not ring") || len(ct.pushTitles()) != 1 {
		t.Fatalf("answer %q, pushes %v", out, ct.pushTitles())
	}
	if c := ct.st.only(t); c.State != urgentcall.CallFailed || c.NextAt != nil {
		t.Fatalf("call %+v", c)
	}
	ct.hub.phones = 1
	if out := ct.call(moneyLoss); !strings.Contains(out, "Ringing") {
		t.Fatalf("a failed call is not the matter's call: %q", out)
	}
}

// TestUrgentCallMissedRetriesThenReminds: a missed ring rings once more after the retry wait; missed again, the matter
// is pushed and reminded at 10 and 30 minutes, and then left alone.
func TestUrgentCallMissedRetriesThenReminds(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ctx := context.Background()
	ct.call(moneyLoss)
	id := ct.st.only(t).ID
	ct.report(id, `{"state":"missed"}`)
	c := ct.st.only(t)
	if c.State != urgentcall.CallMissed || c.Step != urgentcall.StepRetry || len(ct.pushTitles()) != 0 {
		t.Fatalf("after the first miss %+v, pushes %v", c, ct.pushTitles())
	}
	ct.s.urgentcall().RunDueSteps(ctx, c.NextAt.Add(time.Second))
	c = ct.st.only(t)
	if c.State != urgentcall.CallRinging || c.Attempt != 2 || ct.hub.ringCount() != 2 {
		t.Fatalf("the retry %+v, rings %d", c, ct.hub.ringCount())
	}
	ct.report(id, `{"state":"missed"}`)
	c = ct.st.only(t)
	if c.State != urgentcall.CallMissed || c.Step != urgentcall.StepRemind || len(ct.pushTitles()) != 1 || !strings.Contains(ct.pushTitles()[0], "云账单扣费失控") {
		t.Fatalf("after the second miss %+v, pushes %v", c, ct.pushTitles())
	}
	ct.s.urgentcall().RunDueSteps(ctx, c.NextAt.Add(time.Second))
	c = ct.st.only(t)
	ct.s.urgentcall().RunDueSteps(ctx, c.NextAt.Add(time.Second))
	c = ct.st.only(t)
	if c.NextAt != nil || c.Reminders != 2 || len(ct.pushTitles()) != 3 || ct.hub.ringCount() != 2 {
		t.Fatalf("after the reminders %+v, pushes %v, rings %d", c, ct.pushTitles(), ct.hub.ringCount())
	}
}

// TestUrgentCallRingTimeout: a ring no phone reports on counts as missed when its timeout passes.
func TestUrgentCallRingTimeout(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ct.call(moneyLoss)
	c := ct.st.only(t)
	ct.s.urgentcall().RunDueSteps(context.Background(), c.NextAt.Add(time.Second))
	if c = ct.st.only(t); c.State != urgentcall.CallMissed || c.Step != urgentcall.StepRetry {
		t.Fatalf("after the timeout %+v", c)
	}
}

// TestUrgentCallDeclinedAndAnswered: declined pushes the matter once and never rings again; answered then ended keeps
// the transcript, and the apps hear each change.
func TestUrgentCallDeclinedAndAnswered(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ct.call(moneyLoss)
	id := ct.st.only(t).ID
	ct.report(id, `{"state":"declined"}`)
	if c := ct.st.only(t); c.State != urgentcall.CallDeclined || c.NextAt != nil || len(ct.pushTitles()) != 1 {
		t.Fatalf("declined %+v, pushes %v", c, ct.pushTitles())
	}
	if w := serve(ct.s, "POST", "/api/v1/assistant/calls/"+id+"/state", `{"state":"answered"}`); w.Code != 409 {
		t.Fatalf("answered after declined: %d", w.Code)
	}

	ct = newCallTest(t, true, nil)
	ct.call(moneyLoss)
	id = ct.st.only(t).ID
	ct.report(id, `{"state":"answered"}`)
	ct.report(id, `{"state":"answered"}`) // a second phone, or the same report again
	ct.report(id, `{"state":"ended","seconds":125,"outcome":"停掉了实例","transcript":"Persona：GPU 实例在扣费…\n你：停掉"}`)
	w := serve(ct.s, "GET", "/api/v1/assistant/calls/"+id, "")
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if w.Code != 200 || v["state"] != urgentcall.CallEnded || v["seconds"] != 125.0 || !strings.Contains(v["transcript"].(string), "停掉") || v["rule"] == nil {
		t.Fatalf("view %d %v", w.Code, v)
	}
	ct.f.mu.Lock()
	events := slices.Clone(ct.f.events)
	ct.f.mu.Unlock()
	if n := len(slices.DeleteFunc(events, func(e string) bool { return e != "urgent_call" })); n != 3 {
		t.Fatalf("urgent_call messages %d, want 3 (ringing, answered, ended): %v", n, events)
	}
	if w := serveAs(ct.s, "read", "GET", "/api/v1/assistant/calls/"+id, ""); w.Code != 403 {
		t.Fatalf("read-only device: %d", w.Code)
	}
	w = serve(ct.s, "GET", "/api/v1/assistant/calls?conversation=conv", "")
	var list struct {
		Calls []map[string]any `json:"calls"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || len(list.Calls) != 1 || list.Calls[0]["id"] != id {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	if w := serve(ct.s, "GET", "/api/v1/assistant/calls?conversation=other", ""); !strings.Contains(w.Body.String(), `"calls":[]`) {
		t.Fatalf("another conversation's list: %s", w.Body)
	}
}

// TestUrgentCardDone: a card answered elsewhere cancels the call that still rings about it.
func TestUrgentCardDone(t *testing.T) {
	ct := newCallTest(t, true, nil)
	now := time.Now()
	ctx := context.Background()
	c := db.UrgentCall{ID: "call_card", MachineID: "mac", Conversation: "conv", Matter: "ix:ix_1", Title: "t", Why: urgentcall.WhyRule,
		InteractionID: "ix_1", State: urgentcall.CallRinging, Attempt: 1, CreatedAt: now}
	if _, err := ct.s.urgentcall().RingNew(ctx, ct.st, &c, now); err != nil {
		t.Fatal(err)
	}
	ct.s.urgentcall().CardDone("ix_1")
	if got := ct.st.only(t); got.State != urgentcall.CallCancelled || got.NextAt != nil {
		t.Fatalf("after the card %+v", got)
	}
}

// TestUrgentSettingsRoutes: the settings start off with the three built-in rules; a change is checked, needs a full
// device, and brings the tool and the instructions' section.
func TestUrgentSettingsRoutes(t *testing.T) {
	ct := newCallTest(t, false, nil)
	w := serve(ct.s, "GET", "/api/v1/assistant/urgent-call", "")
	var got struct {
		Settings urgentcall.CallSettings `json:"settings"`
		CanWrite bool                    `json:"can_write"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || got.Settings.Enabled || got.Settings.DailyCap != 3 || len(got.Settings.Rules) != 3 || !got.CanWrite {
		t.Fatalf("defaults %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{`{"daily_cap":11}`, `{"retry_minutes":31}`, `{"quiet":{"start":"25:00","end":"07:00"}}`,
		`{"rules":[{"id":"r_1","text":""}]}`, `{"rules":[{"id":"r_1","text":"a"},{"id":"r_1","text":"b"}]}`} {
		if w := serve(ct.s, "PUT", "/api/v1/assistant/urgent-call", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := serveAs(ct.s, "read", "PUT", "/api/v1/assistant/urgent-call", `{"enabled":true}`); w.Code != 403 {
		t.Fatalf("read-only device: %d", w.Code)
	}
	if tools := ct.s.Tools(context.Background()); slices.ContainsFunc(tools, func(t proto.Tool) bool { return t.Name == "urgent_call" }) {
		t.Fatal("urgent_call listed while off")
	}
	if ct.s.urgentcall().Prompt(context.Background()) != nil {
		t.Fatal("instructions' section while off")
	}
	body := `{"enabled":true,"daily_cap":5,"rules":[{"id":"harm","builtin":true},{"id":"r_kids","text":"接孩子相关的事"}]}`
	if w := serve(ct.s, "PUT", "/api/v1/assistant/urgent-call", body); w.Code != 200 {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	if tools := ct.s.Tools(context.Background()); !slices.ContainsFunc(tools, func(t proto.Tool) bool { return t.Name == "urgent_call" }) {
		t.Fatal("urgent_call not listed once on")
	}
	ct.f.mu.Lock()
	told := slices.ContainsFunc(ct.f.told, func(e told) bool { return e.event == assistantwire.EventToolsChanged })
	ct.f.mu.Unlock()
	if !told {
		t.Fatal("the hub was not told the tools changed")
	}
	p := ct.s.urgentcall().Prompt(context.Background())
	if p == nil || len(p.Rules) != 2 || p.Rules[0].Text != prompts.UrgentRuleBuiltin("harm") || p.Rules[1].Text != "接孩子相关的事" {
		t.Fatalf("prompt %+v", p)
	}
	md := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{UrgentCall: p})
	if !strings.Contains(md, "## 加急来电") || !strings.Contains(md, "`r_kids`：接孩子相关的事") || !strings.Contains(md, "`harm`：人身伤害") {
		t.Fatalf("instructions:\n%s", md)
	}
	if md := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{}); strings.Contains(md, "加急来电") {
		t.Fatal("the section shows while urgent calls are off")
	}
}

// TestUrgentRulesSetting: persona_settings adds, rewords and removes a rule only through the change the owner approves.
func TestUrgentRulesSetting(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ctx := context.Background()
	apply := func(action, value string) string {
		t.Helper()
		ch, err := ct.s.changeUrgentRules(ctx, action, json.RawMessage(value))
		if err != nil {
			t.Fatalf("%s %s: %v", action, value, err)
		}
		if ch.apply == nil {
			return ch.summary
		}
		if strings.TrimSpace(ch.card("zh-Hans")) == "" {
			t.Fatalf("%s: no card text", action)
		}
		out, err := ch.apply(ctx)
		if err != nil {
			t.Fatalf("%s apply: %v", action, err)
		}
		return out
	}
	apply("add", `{"text":"接孩子相关的事"}`)
	if out := apply("add", `{"text":"接孩子相关的事"}`); !strings.Contains(out, "already") {
		t.Fatalf("added twice: %q", out)
	}
	set, _ := ct.s.urgentcall().Settings(ctx)
	kids := set.Rules[len(set.Rules)-1]
	if len(set.Rules) != 4 || kids.Text != "接孩子相关的事" || kids.Builtin {
		t.Fatalf("rules %+v", set.Rules)
	}
	apply("update", `{"id":"money_loss","text":"信用卡出现陌生扣款"}`)
	apply("remove", `{"id":"harm"}`)
	set, _ = ct.s.urgentcall().Settings(ctx)
	if len(set.Rules) != 3 || set.Rules[0].Text != "信用卡出现陌生扣款" || slices.ContainsFunc(set.Rules, func(r urgentcall.Rule) bool { return r.ID == "harm" }) {
		t.Fatalf("rules %+v", set.Rules)
	}
	if _, err := ct.s.changeUrgentRules(ctx, "remove", json.RawMessage(`{"id":"nope"}`)); err == nil {
		t.Fatal("removed a rule that is not there")
	}
	// A custom rule rings like a built-in one.
	out := ct.call(map[string]any{"title": "提前放学", "why": "rule", "rule": kids.ID, "happening": "学校群说 15 分钟后提前放学，还没人去接", "body": "要不要让人去接？"})
	if !strings.Contains(out, "Ringing") || ct.st.only(t).RuleText != "接孩子相关的事" {
		t.Fatalf("custom rule: %q", out)
	}
}

// TestUrgentCallRingsTheComputers: the ring says the computers ring too unless the owner turned that off, and a ring
// that reached a device is told to the apps (urgent_call), so an open page that rings shows the call; one that reached
// nothing is not.
func TestUrgentCallRingsTheComputers(t *testing.T) {
	ct := newCallTest(t, true, nil)
	ct.call(moneyLoss)
	if r := ct.hub.rings[0]; !r.Computers {
		t.Fatalf("ring %+v: the computers ring by default", r)
	}
	ct.f.mu.Lock()
	told := slices.Contains(ct.f.events, "urgent_call")
	ct.f.mu.Unlock()
	if !told {
		t.Fatal("the apps were not told the call rings")
	}

	off := false
	ct2 := newCallTest(t, true, func(s *urgentcall.CallSettings) { s.RingComputers = &off })
	ct2.hub.phones = 0
	ct2.call(moneyLoss)
	if r := ct2.hub.rings[0]; r.Computers {
		t.Fatalf("ring %+v with the computers off", r)
	}
	ct2.f.mu.Lock()
	told = slices.Contains(ct2.f.events, "urgent_call")
	ct2.f.mu.Unlock()
	if told {
		t.Fatal("a ring that reached nothing was told to the apps")
	}
}

// TestUrgentSettingsRingComputers: on by default and said either way; a client that does not know it (an older app)
// saves the other settings without turning it back on.
func TestUrgentSettingsRingComputers(t *testing.T) {
	ct := newCallTest(t, true, nil)
	read := func() *bool {
		t.Helper()
		w := serve(ct.s, "GET", "/api/v1/assistant/urgent-call", "")
		var got struct {
			Settings urgentcall.CallSettings `json:"settings"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
			t.Fatalf("get %d %s", w.Code, w.Body)
		}
		return got.Settings.RingComputers
	}
	if on := read(); on == nil || !*on {
		t.Fatalf("default %v", on)
	}
	for _, step := range []struct {
		body string
		want bool
	}{
		{`{"enabled":true,"ring_computers":false}`, false},
		{`{"enabled":true,"daily_cap":4}`, false}, // an older client
		{`{"enabled":true,"ring_computers":true}`, true},
	} {
		if w := serve(ct.s, "PUT", "/api/v1/assistant/urgent-call", step.body); w.Code != 200 {
			t.Fatalf("put %s: %d %s", step.body, w.Code, w.Body)
		}
		if on := read(); on == nil || *on != step.want {
			t.Fatalf("after %s: %v", step.body, on)
		}
	}
}
