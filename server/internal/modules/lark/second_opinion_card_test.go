package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

type fakeCardReview struct {
	mu         sync.Mutex
	available  bool
	availCalls int
	calls      []fakeSecondOpinionCall
	reviewFn   func(ctx context.Context, caller assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error)
}

type fakeSecondOpinionCall struct {
	caller assistantwire.SecondOpinionCaller
	req    assistantwire.SecondOpinionRequest
}

func (p *fakeCardReview) Available(context.Context) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.availCalls++
	return p.available
}

func (p *fakeCardReview) availableCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.availCalls
}

func (p *fakeCardReview) Review(ctx context.Context, caller assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
	p.mu.Lock()
	p.calls = append(p.calls, fakeSecondOpinionCall{caller: caller, req: req})
	fn := p.reviewFn
	p.mu.Unlock()
	if fn == nil {
		return assistantwire.SecondOpinionResponse{}, errors.New("unexpected Review call")
	}
	return fn(ctx, caller, req)
}

func (p *fakeCardReview) callList() []fakeSecondOpinionCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]fakeSecondOpinionCall, len(p.calls))
	copy(out, p.calls)
	return out
}

func samplePendingDecisionCard(l i18n.Lang, todoID string) *botcard.Card {
	c := botcard.NewCard("Decision: Roll out v2", botcard.Orange, "Needs your decision").
		Tag(i18n.T(l, "assistant-reports.tag_decision"), botcard.Orange).
		Markdown("Should we enable the new queue worker?")
	c.Buttons(
		botcard.Btn("Enable 10%", botcard.Primary, map[string]any{"a": "accept", "id": todoID}),
		botcard.Btn("Wait", botcard.Default, map[string]any{"a": "accept", "id": todoID, "opt": "Wait"}),
		botcard.Overflow(map[string]any{"a": "accept", "id": todoID},
			botcard.MenuItem{Label: "Explain first", Value: map[string]any{"resp": "explain_first"}}),
	)
	c.Note("Reply with an option or click a button.")
	c.AppendToLinks(botcard.PageBtn(i18n.T(l, "assistant-feishu_cards.link_todo"), "https://hub.example/todos/"+todoID))
	return c
}

func TestStampSecondOpinionDecisionButton(t *testing.T) {
	ctx := context.Background()

	t.Run("stamps open needs_user decision card when available and stays idempotent", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		s.setSecondOpinion(&fakeCardReview{available: true})

		orig := samplePendingDecisionCard(i18n.En, "todo_dec_1")
		origJSON := orig.JSON()

		stamped := s.chat().stampSecondOpinionDecisionButton(ctx, orig)
		if stamped == orig {
			t.Fatal("expected a cloned stamped card, got original pointer")
		}
		if orig.JSON() != origJSON {
			t.Fatal("stamping mutated the caller's original card")
		}
		js := stamped.JSON()
		if !strings.Contains(js, `"a":"second_opinion"`) || !strings.Contains(js, `"kind":"decision"`) || !strings.Contains(js, `"todo_id":"todo_dec_1"`) {
			t.Fatalf("stamped card missing second_opinion callback:\n%s", js)
		}
		if !strings.Contains(js, `"a":"accept"`) {
			t.Fatalf("stamped card dropped original accept buttons:\n%s", js)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if err := botcard.ValidateOverflowActions(js); err != nil {
			t.Fatalf("ValidateOverflowActions failed: %v", err)
		}

		// Calling again must be idempotent (strictly one second_opinion button).
		again := s.chat().stampSecondOpinionDecisionButton(ctx, stamped)
		if again != stamped {
			t.Fatal("expected already-stamped card to be returned unchanged")
		}
		if n := strings.Count(again.JSON(), `"a":"second_opinion"`); n != 1 {
			t.Fatalf("second_opinion count = %d, want 1", n)
		}
	})

	t.Run("Layer.Post stamps open decision card before forwarding to host", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		s.setSecondOpinion(&fakeCardReview{available: true})

		var posted *botcard.Card
		h := &outboundHost{Service: s}
		l := New(h)
		card := samplePendingDecisionCard(i18n.En, "todo_layer_post")
		if _, err := l.Post(ctx, assistantwire.ChannelTarget{}, "", card, "fb", "k1"); err != nil {
			t.Fatalf("Layer.Post: %v", err)
		}
		if len(h.calls) != 1 {
			t.Fatalf("host calls = %d, want 1", len(h.calls))
		}
		posted = h.calls[0].([]any)[3].(*botcard.Card)
		if !strings.Contains(posted.JSON(), `"todo_id":"todo_layer_post"`) {
			t.Fatalf("Layer.Post did not stamp decision card:\n%s", posted.JSON())
		}
	})

	t.Run("stamps decision card that only has overflow accept menu", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "zh-Hans"
		s.setSecondOpinion(&fakeCardReview{available: true})

		c := botcard.NewCard("待拍板：数据库方案", botcard.Orange, "待拍板").
			Tag(i18n.T(i18n.ZhHans, "assistant-reports.tag_decision"), botcard.Orange).
			Markdown("请选择迁移策略")
		c.Buttons(botcard.Overflow(map[string]any{"a": "accept", "id": "todo_overflow_only"},
			botcard.MenuItem{Label: "先解释", Value: map[string]any{"resp": "explain_first"}}))

		stamped := s.chat().stampSecondOpinionDecisionButton(ctx, c)
		if !strings.Contains(stamped.JSON(), `"todo_id":"todo_overflow_only"`) {
			t.Fatalf("expected overflow-only decision card to be stamped:\n%s", stamped.JSON())
		}
	})

	t.Run("skips stamping when unavailable or port is nil", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "en"
		orig := samplePendingDecisionCard(i18n.En, "todo_unavail")

		if got := s.chat().stampSecondOpinionDecisionButton(ctx, orig); got != orig {
			t.Fatal("nil SecondOpinion port must not stamp card")
		}
		s.setSecondOpinion(&fakeCardReview{available: false})
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, orig); got != orig {
			t.Fatal("Available=false must not stamp card")
		}
		if strings.Contains(orig.JSON(), `"second_opinion"`) {
			t.Fatal("card was unexpectedly modified")
		}
	})

	t.Run("excludes closed grey decision, verification tag_accept, batch decision, and briefing cards without calling Available", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "en"
		port := &fakeCardReview{available: true}
		s.setSecondOpinion(port)

		// Closed Grey decision card.
		grey := botcard.NewCard("Decision: Roll out v2", botcard.Grey, "Taken").
			Tag(i18n.T(i18n.En, "assistant-reports.tag_decision"), botcard.Neutral).
			Markdown("Taken").
			Buttons(botcard.Btn("OK", botcard.Primary, map[string]any{"a": "accept", "id": "todo_grey"}))
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, grey); got != grey {
			t.Fatal("closed Grey card must not be stamped")
		}

		// Verification card with tag_accept.
		verify := botcard.NewCard("Please verify: Fix login", botcard.Orange, "Please verify").
			Tag(i18n.T(i18n.En, "assistant-reports.tag_accept"), botcard.Neutral).
			Markdown("Changed login flow").
			Buttons(botcard.Btn("Pass", botcard.Primary, map[string]any{"a": "accept", "id": "todo_verify"}))
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, verify); got != verify {
			t.Fatal("tag_accept verification card must not be stamped")
		}

		// Batch decision card (uses batch_decide, not accept).
		batch := botcard.NewCard("3 decisions waiting", botcard.Orange, "3 waiting").
			Tag(i18n.T(i18n.En, "assistant-reports.tag_decision"), botcard.Orange).
			Markdown("Group 1").
			Buttons(botcard.Btn("Confirm all", botcard.Primary, map[string]any{"a": "batch_decide", "items": "[]"}))
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, batch); got != batch {
			t.Fatal("batch_decide card must not be stamped")
		}

		// Briefing card (Orange + accept button, but no tag_decision).
		brief := botcard.NewCard("Morning", botcard.Orange, "Morning").
			Markdown("To verify").
			Buttons(botcard.Btn("Pass", botcard.Primary, map[string]any{"a": "accept", "id": "todo_brief"}))
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, brief); got != brief {
			t.Fatal("briefing card without tag_decision must not be stamped")
		}

		// Plain informational Blue card.
		info := botcard.NewCard("Status", botcard.Blue, "Status").Markdown("All systems running.")
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, info); got != info {
			t.Fatal("plain Blue info card must not be stamped")
		}

		if got := port.availableCalls(); got != 0 {
			t.Fatalf("non-decision cards must short-circuit before Available(ctx), got %d calls", got)
		}
	})

	t.Run("handles Japanese decision and verification tags accurately", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "ja"
		port := &fakeCardReview{available: true}
		s.setSecondOpinion(port)

		// Japanese tag_accept ("確認") must be excluded before calling Available(ctx).
		jaVerify := botcard.NewCard("確認してください：ログイン修正", botcard.Orange, "確認").
			Tag(i18n.T(i18n.Ja, "assistant-reports.tag_accept"), botcard.Neutral).
			Markdown("変更点を確認してください").
			Buttons(botcard.Btn("OK", botcard.Primary, map[string]any{"a": "accept", "id": "todo_ja_verify"}))
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, jaVerify); got != jaVerify {
			t.Fatal("Japanese tag_accept verification card must not be stamped")
		}
		if got := port.availableCalls(); got != 0 {
			t.Fatalf("Japanese verification card called Available(ctx) %d times, want 0", got)
		}

		// Japanese tag_decision ("判断待ち") must be stamped with Japanese button copy.
		jaDec := samplePendingDecisionCard(i18n.Ja, "todo_ja_dec")
		stamped := s.chat().stampSecondOpinionDecisionButton(ctx, jaDec)
		if stamped == jaDec {
			t.Fatal("expected Japanese pending decision card to be stamped")
		}
		js := stamped.JSON()
		if !strings.Contains(js, `"todo_id":"todo_ja_dec"`) || !strings.Contains(js, i18n.T(i18n.Ja, "assistant-feishu_cards.second_opinion_button")) {
			t.Fatalf("unexpected Japanese stamped card JSON:\n%s", js)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
	})

	t.Run("skips stamping when card size reaches 22000-byte budget", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "en"
		s.setSecondOpinion(&fakeCardReview{available: true})

		big := samplePendingDecisionCard(i18n.En, "todo_big")
		big.Markdown(strings.Repeat("x", secondOpinionStampMaxBytes))
		if len(big.JSON()) < secondOpinionStampMaxBytes {
			t.Fatalf("fixture should exceed %d bytes, got %d", secondOpinionStampMaxBytes, len(big.JSON()))
		}
		if got := s.chat().stampSecondOpinionDecisionButton(ctx, big); got != big {
			t.Fatal("over-budget card must skip stamping and stay unchanged")
		}
	})

	t.Run("Layer.UpdateCard stamps pending orange decision redraw and short-circuits closed grey redraw", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		port := &fakeCardReview{available: true}
		s.setSecondOpinion(port)

		h := &outboundHost{Service: s}
		l := New(h)

		// Closed Grey decision redraw must bypass stamping without calling Available(ctx).
		closed := botcard.NewCard("Decision: Roll out v2", botcard.Grey, "Taken").
			Tag(i18n.T(i18n.En, "assistant-reports.tag_decision"), botcard.Neutral).
			Markdown("Taken")
		if err := l.UpdateCard(ctx, "om_closed", closed); err != nil {
			t.Fatalf("Layer.UpdateCard (closed): %v", err)
		}
		if got := port.availableCalls(); got != 0 {
			t.Fatalf("closed grey redraw called Available(ctx) %d times, want 0", got)
		}
		if gotCard := h.calls[0].([]any)[2].(*botcard.Card); gotCard != closed {
			t.Fatal("closed grey redraw should forward original card untouched")
		}

		// Pending Orange decision redraw (e.g. countdown paused / Explain first) must keep the button.
		pending := samplePendingDecisionCard(i18n.En, "todo_layer_update")
		if err := l.UpdateCard(ctx, "om_pending", pending); err != nil {
			t.Fatalf("Layer.UpdateCard (pending): %v", err)
		}
		updated := h.calls[1].([]any)[2].(*botcard.Card)
		js := updated.JSON()
		if !strings.Contains(js, `"a":"second_opinion"`) || !strings.Contains(js, `"todo_id":"todo_layer_update"`) {
			t.Fatalf("Layer.UpdateCard did not stamp pending decision redraw:\n%s", js)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if err := botcard.ValidateOverflowActions(js); err != nil {
			t.Fatalf("ValidateOverflowActions failed: %v", err)
		}
	})
}

func TestSecondOpinionResultCardStrictCard20AndAntiRubberStamp(t *testing.T) {
	t.Run("no_blocking_found never uses green and always displays uncovered_scope and advisory_only", func(t *testing.T) {
		res := assistantwire.SecondOpinionResponse{
			Kind:           assistantwire.SecondOpinionKindDecision,
			TodoID:         "todo_1",
			Outcome:        assistantwire.SecondOpinionNoBlockingFound,
			Summary:        "No obvious blockers in the staged rollout from owner@example.com.",
			Findings:       nil,
			UncoveredScope: nil, // force default uncovered_scope fallback
			Provider:       "reviewer",
			Model:          "review-model-v1",
			Cached:         true,
			AdvisoryOnly:   true,
			Quota:          assistantwire.SecondOpinionQuota{Used: 2, Limit: 10},
		}
		openBtn := botcard.PageBtn("Open the to-do", "https://hub.example/todos/todo_1")
		card, fallback := secondOpinionResultCard(i18n.En, res, openBtn)
		js := card.JSON()

		if card.Header == nil || card.Header.Template != botcard.Blue {
			t.Fatalf("header template = %v, want neutral blue (never green)", card.Header)
		}
		if strings.Contains(strings.ToLower(js), `"template":"green"`) || strings.Contains(strings.ToLower(js), `"color":"green"`) {
			t.Fatalf("anti-rubber-stamp violation: card used green styling:\n%s", js)
		}
		for _, forbidden := range []string{`"tag":"form"`, `"tag":"table"`, `"tag":"collapsible_panel"`} {
			if strings.Contains(js, forbidden) {
				t.Fatalf("Card 2.0 flat-layout violation: found %s in:\n%s", forbidden, js)
			}
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if len(js) > maxCardJSONBytes {
			t.Fatalf("card JSON %d bytes exceeds %d", len(js), maxCardJSONBytes)
		}
		for _, want := range []string{
			"Decision second opinion",
			"No blocking issues found",
			"Uncovered scope",
			"runtime behavior",
			"Advisory only — never auto-approves",
			"review-model-v1",
			"Daily quota: 2/10",
			"Cached",
			"&#91;email&#93;",
		} {
			if !strings.Contains(js, want) {
				t.Errorf("card JSON missing %q:\n%s", want, js)
			}
		}
		if strings.Contains(js, "owner@example.com") {
			t.Fatalf("email was not masked in card JSON:\n%s", js)
		}
		if !strings.Contains(fallback, "No blocking issues found") || !strings.Contains(fallback, "Advisory only") {
			t.Fatalf("fallback missing expected content: %q", fallback)
		}
	})

	t.Run("blocking_found uses orange header, caps findings at 5, and includes finding metadata", func(t *testing.T) {
		findings := make([]assistantwire.SecondOpinionFinding, 7)
		for i := range findings {
			sev := assistantwire.FindingSeverityNote
			if i == 0 {
				sev = assistantwire.FindingSeverityBlocking
			} else if i == 1 {
				sev = assistantwire.FindingSeverityConcern
			}
			findings[i] = assistantwire.SecondOpinionFinding{
				Severity:                sev,
				Title:                   fmt.Sprintf("Finding %d", i+1),
				Detail:                  fmt.Sprintf("Concrete risk %d", i+1),
				EvidenceRef:             fmt.Sprintf("Task %d", i+1),
				WhatWouldChangeDecision: fmt.Sprintf("Add check %d", i+1),
			}
		}
		res := assistantwire.SecondOpinionResponse{
			Kind:           assistantwire.SecondOpinionKindPlan,
			PlanID:         "plan_7",
			Outcome:        assistantwire.SecondOpinionBlockingFound,
			Summary:        "Found a missing rollback step.",
			Findings:       findings,
			UncoveredScope: []string{"Live traffic replay not executed"},
			Model:          "review-model-v2",
			AdvisoryOnly:   true,
			Quota:          assistantwire.SecondOpinionQuota{Used: 4, Limit: 10},
		}
		card, _ := secondOpinionResultCard(i18n.En, res, nil)
		js := card.JSON()

		if card.Header == nil || card.Header.Template != botcard.Orange {
			t.Fatalf("blocking_found header = %v, want orange", card.Header)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		for _, want := range []string{
			"Plan second opinion",
			"Blocking issues found",
			"[blocking]",
			"[concern]",
			"[note]",
			"Finding 1",
			"Finding 5",
			"Evidence: Task 1",
			"What would change decision: Add check 1",
			"Live traffic replay not executed",
			"Advisory only — never auto-approves",
			"Daily quota: 4/10",
		} {
			if !strings.Contains(js, want) {
				t.Errorf("blocking card missing %q:\n%s", want, js)
			}
		}
		if strings.Contains(js, "Finding 6") || strings.Contains(js, "Finding 7") {
			t.Fatalf("findings were not capped at 5:\n%s", js)
		}
	})

	t.Run("oversized findings degrade cleanly within 24KB safeCard budget", func(t *testing.T) {
		huge := strings.Repeat("Very long risk analysis detail without stopping. ", 300)
		findings := make([]assistantwire.SecondOpinionFinding, 5)
		for i := range findings {
			findings[i] = assistantwire.SecondOpinionFinding{
				Severity:                assistantwire.FindingSeverityBlocking,
				Title:                   fmt.Sprintf("Oversized finding %d %s", i+1, strings.Repeat("T", 200)),
				Detail:                  huge,
				EvidenceRef:             strings.Repeat("file/path.go:", 100),
				WhatWouldChangeDecision: strings.Repeat("Fix step ", 100),
			}
		}
		res := assistantwire.SecondOpinionResponse{
			Kind:           assistantwire.SecondOpinionKindPlan,
			PlanID:         "plan_huge",
			Outcome:        assistantwire.SecondOpinionBlockingFound,
			Summary:        strings.Repeat("Summary line ", 200),
			Findings:       findings,
			UncoveredScope: []string{strings.Repeat("Uncovered area ", 100)},
			Model:          "review-model",
			AdvisoryOnly:   true,
			Quota:          assistantwire.SecondOpinionQuota{Used: 1, Limit: 10},
		}
		openBtn := botcard.PageBtn("Open on web", "https://hub.example/plans/plan_huge")
		card, _ := secondOpinionResultCard(i18n.En, res, openBtn)
		js := card.JSON()
		if len(js) > maxCardJSONBytes {
			t.Fatalf("degraded card JSON %d bytes exceeds %d", len(js), maxCardJSONBytes)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if !strings.Contains(js, "Uncovered scope") || !strings.Contains(js, "Advisory only — never auto-approves") {
			t.Fatalf("degraded card dropped mandatory uncovered_scope or advisory footer:\n%s", js)
		}
	})

	t.Run("oversized 10KB model name is clipped without falling back to generic orange stub", func(t *testing.T) {
		res := assistantwire.SecondOpinionResponse{
			Kind:           assistantwire.SecondOpinionKindDecision,
			TodoID:         "todo_long_model",
			Outcome:        assistantwire.SecondOpinionNoBlockingFound,
			Summary:        "No blocking risks observed.",
			UncoveredScope: []string{"Integration latency was not measured"},
			Model:          strings.Repeat("m", 10*1024),
			AdvisoryOnly:   true,
			Quota:          assistantwire.SecondOpinionQuota{Used: 2, Limit: 10},
		}
		card, _ := secondOpinionResultCard(i18n.En, res, nil)
		js := card.JSON()
		if card.Header == nil || card.Header.Template != botcard.Blue {
			t.Fatalf("header template = %v, want neutral blue (must not fall back to orange stub)", card.Header)
		}
		if len(js) > maxCardJSONBytes {
			t.Fatalf("card JSON %d bytes exceeds %d", len(js), maxCardJSONBytes)
		}
		if err := botcard.ValidateCardNesting(js); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if strings.Contains(js, i18n.T(i18n.En, "assistant-feishu_cards.too_long_in_app")) {
			t.Fatalf("card unexpectedly fell back to safeCard too_long_in_app stub:\n%s", js)
		}
		for _, want := range []string{
			"Integration latency was not measured",
			"Advisory only — never auto-approves",
			"Daily quota: 2/10",
		} {
			if !strings.Contains(js, want) {
				t.Errorf("card with 10KB model name missing %q:\n%s", want, js)
			}
		}
	})
}

type ctxAwareHub struct {
	inner Hub
	on    func(ctx context.Context, p AppCall) (json.RawMessage, error, bool)
}

func (h *ctxAwareHub) AppCall(ctx context.Context, p AppCall) (json.RawMessage, error) {
	if h.on != nil {
		if raw, err, handled := h.on(ctx, p); handled {
			return raw, err
		}
	}
	return h.inner.AppCall(ctx, p)
}

func makeSecondOpinionCardAction(val map[string]any, mid, chatID string) *botcard.CardAction {
	a := &botcard.CardAction{}
	a.Action.Value = val
	a.Context.MessageID = mid
	a.Context.ChatID = chatID
	return a
}

func TestSecondOpinionCardActionCallback(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid or missing args return card_expired toast", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "en"
		s.setSecondOpinion(&fakeCardReview{available: true})

		for _, val := range []map[string]any{
			{"a": "second_opinion"},
			{"a": "second_opinion", "kind": "diff_summary", "todo_id": "t1"},
			{"a": "second_opinion", "kind": "decision"},
			{"a": "second_opinion", "kind": "plan"},
		} {
			resp := s.layer.Action(ctx, makeSecondOpinionCardAction(val, "om_bad", ""), "")
			if resp == nil || resp.Toast == nil || resp.Toast.Type != "info" ||
				resp.Toast.Content != i18n.T(i18n.En, "assistant-feishu_cards.card_expired") {
				t.Fatalf("val=%v resp=%+v, want card_expired info toast", val, resp)
			}
		}
	})

	t.Run("nil or unconfigured port returns warning not_configured toast", func(t *testing.T) {
		s := newTestService(t, newFakeHub())
		s.lang = "en"
		a := makeSecondOpinionCardAction(map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": "todo_1"}, "om_1", "")

		resp := s.layer.Action(ctx, a, "")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" ||
			resp.Toast.Content != i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_not_configured") {
			t.Fatalf("nil port resp = %+v, want not_configured warning toast", resp)
		}

		s.setSecondOpinion(&fakeCardReview{available: false})
		resp = s.layer.Action(ctx, a, "")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" {
			t.Fatalf("Available=false resp = %+v, want warning toast", resp)
		}
	})

	t.Run("decision callback replies under original card with FromHTTP=true and dedups rapid repeat taps", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		s.wb().web = "https://hub.example"
		port := &fakeCardReview{
			available: true,
			reviewFn: func(_ context.Context, caller assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
				return assistantwire.SecondOpinionResponse{
					Kind:           req.Kind,
					TodoID:         req.TodoID,
					Outcome:        assistantwire.SecondOpinionNoBlockingFound,
					Summary:        "Looks consistent with task goals.",
					UncoveredScope: []string{"Production database load not tested"},
					Model:          "review-model",
					AdvisoryOnly:   true,
					Quota:          assistantwire.SecondOpinionQuota{Used: 1, Limit: 10},
				}, nil
			},
		}
		s.setSecondOpinion(port)

		act := makeSecondOpinionCardAction(
			map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": "todo_dec_42"},
			"om_dec_42", "oc_dm_1",
		)
		resp1 := s.layer.Action(ctx, act, "")
		if resp1 == nil || resp1.Toast == nil || resp1.Toast.Type != "info" ||
			resp1.Toast.Content != i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_loading") {
			t.Fatalf("first click resp = %+v, want loading info toast", resp1)
		}
		if resp1.Card != nil {
			t.Fatal("callback must leave original decision card intact (Card == nil)")
		}

		// Rapid second click within dedup window must not invoke port.Review again.
		resp2 := s.layer.Action(ctx, act, "")
		if resp2 == nil || resp2.Toast == nil || resp2.Toast.Type != "info" {
			t.Fatalf("second click resp = %+v, want loading info toast", resp2)
		}

		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.layer.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait: %v", err)
		}

		calls := port.callList()
		if len(calls) != 1 {
			t.Fatalf("Review calls = %d, want 1 (deduped)", len(calls))
		}
		if !calls[0].caller.FromHTTP {
			t.Fatal("Feishu callback must pass FromHTTP=true so context_files fail closed")
		}
		if calls[0].req.Kind != assistantwire.SecondOpinionKindDecision || calls[0].req.TodoID != wireids.TodoID("todo_dec_42") || calls[0].req.Lang != "en" {
			t.Fatalf("unexpected Review req: %+v", calls[0].req)
		}

		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 {
			t.Fatalf("FeishuPost calls = %d, want 1", len(posts))
		}
		if posts[0]["reply_to"] != "om_dec_42" || posts[0]["chat_id"] != "oc_dm_1" {
			t.Fatalf("unexpected post target: %+v", posts[0])
		}
		cardJSON, _ := posts[0]["card"].(string)
		if err := botcard.ValidateCardNesting(cardJSON); err != nil {
			t.Fatalf("posted card failed ValidateCardNesting: %v", err)
		}
		if !strings.Contains(cardJSON, "Decision second opinion") ||
			!strings.Contains(cardJSON, "Production database load not tested") ||
			!strings.Contains(cardJSON, "https://hub.example/todos/todo_dec_42") ||
			strings.Contains(strings.ToLower(cardJSON), `"template":"green"`) {
			t.Fatalf("unexpected posted decision result card:\n%s", cardJSON)
		}
	})

	t.Run("plan callback posts Plan second opinion card under pressed card", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		port := &fakeCardReview{
			available: true,
			reviewFn: func(_ context.Context, _ assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
				return assistantwire.SecondOpinionResponse{
					Kind:           req.Kind,
					PlanID:         req.PlanID,
					Outcome:        assistantwire.SecondOpinionBlockingFound,
					Summary:        "Missing migration rollback.",
					Findings:       []assistantwire.SecondOpinionFinding{{Severity: assistantwire.FindingSeverityBlocking, Title: "No rollback", Detail: "Add down migration"}},
					UncoveredScope: []string{"Schema locks on large tables"},
					Model:          "review-model",
					AdvisoryOnly:   true,
					Quota:          assistantwire.SecondOpinionQuota{Used: 3, Limit: 10},
				}, nil
			},
		}
		s.setSecondOpinion(port)

		act := makeSecondOpinionCardAction(
			map[string]any{"a": "second_opinion", "kind": "plan", "plan_id": "plan_abc"},
			"om_plan_1", "",
		)
		resp := s.layer.Action(ctx, act, "")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "info" {
			t.Fatalf("plan click resp = %+v", resp)
		}

		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.layer.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait: %v", err)
		}

		calls := port.callList()
		if len(calls) != 1 || calls[0].req.Kind != assistantwire.SecondOpinionKindPlan || calls[0].req.PlanID != assistantwire.PlanID("plan_abc") {
			t.Fatalf("unexpected plan Review calls: %+v", calls)
		}
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 || posts[0]["reply_to"] != "om_plan_1" {
			t.Fatalf("unexpected FeishuPost calls: %+v", posts)
		}
		cardJSON, _ := posts[0]["card"].(string)
		if !strings.Contains(cardJSON, "Plan second opinion") || !strings.Contains(cardJSON, "No rollback") {
			t.Fatalf("unexpected plan result card:\n%s", cardJSON)
		}
	})

	t.Run("classified errors post safe notes without leaking paths and release pressOnce for retry", func(t *testing.T) {
		cases := []struct {
			name    string
			err     error
			wantSub string
			forbid  string
		}{
			{
				name:    "not_configured",
				err:     &assistantwire.SecondOpinionError{Code: assistantwire.SecondOpinionErrNotConfigured, Message: "/internal/secret/path"},
				wantSub: i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_not_configured"),
				forbid:  "/internal/secret/path",
			},
			{
				name: "quota_exceeded",
				err: &assistantwire.SecondOpinionError{
					Code:    assistantwire.SecondOpinionErrQuotaExceeded,
					Message: "internal quota store /var/lib/persona.db",
					Quota:   &assistantwire.SecondOpinionQuota{Used: 10, Limit: 10},
				},
				wantSub: "10/10",
				forbid:  "/var/lib/persona.db",
			},
			{
				name:    "target_not_found",
				err:     &assistantwire.SecondOpinionError{Code: assistantwire.SecondOpinionErrTargetNotFound, Message: "sql: no rows in /tmp/db"},
				wantSub: i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_target_not_found"),
				forbid:  "/tmp/db",
			},
			{
				name:    "reviewer_unavailable",
				err:     &assistantwire.SecondOpinionError{Code: assistantwire.SecondOpinionErrReviewerUnavailable, Message: "dial tcp upstream.example.invalid:443 refused"},
				wantSub: i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_reviewer_unavailable"),
				forbid:  "upstream.example.invalid",
			},
			{
				name:    "generic_error_hides_stack_and_paths",
				err:     errors.New("goroutine 1: panic in /Users/dev/persona/server/internal/ai/client.go:99"),
				wantSub: i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_failed"),
				forbid:  "/Users/dev/persona",
			},
		}

		for idx, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newFakeHub()
				s := newTestService(t, f)
				s.lang = "en"
				attempt := 0
				port := &fakeCardReview{
					available: true,
					reviewFn: func(_ context.Context, _ assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
						attempt++
						if attempt == 1 {
							return assistantwire.SecondOpinionResponse{}, tc.err
						}
						return assistantwire.SecondOpinionResponse{
							Kind:           req.Kind,
							TodoID:         req.TodoID,
							Outcome:        assistantwire.SecondOpinionNoBlockingFound,
							Summary:        "Retry succeeded.",
							UncoveredScope: []string{"Runtime not run"},
							Model:          "review-model",
							AdvisoryOnly:   true,
							Quota:          assistantwire.SecondOpinionQuota{Used: 1, Limit: 10},
						}, nil
					},
				}
				s.setSecondOpinion(port)

				mid := fmt.Sprintf("om_err_%d", idx)
				act := makeSecondOpinionCardAction(
					map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": fmt.Sprintf("todo_err_%d", idx)},
					mid, "oc_err",
				)
				_ = s.layer.Action(ctx, act, "")

				waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if err := s.layer.Wait(waitCtx); err != nil {
					t.Fatalf("Layer.Wait (fail): %v", err)
				}

				notes := f.appParams(AppFeishu, FeishuText)
				if len(notes) != 1 || notes[0]["reply_to"] != mid || notes[0]["chat_id"] != "oc_err" {
					t.Fatalf("unexpected error notes: %+v", notes)
				}
				text, _ := notes[0]["text"].(string)
				if !strings.Contains(text, tc.wantSub) {
					t.Fatalf("error note %q does not contain %q", text, tc.wantSub)
				}
				if strings.Contains(text, tc.forbid) {
					t.Fatalf("error note leaked internal detail %q: %q", tc.forbid, text)
				}
				if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 0 {
					t.Fatalf("expected 0 card posts on error, got %d", len(posts))
				}

				// Failure must have released the pressOnce slot so an immediate retry succeeds.
				_ = s.layer.Action(ctx, act, "")
				waitCtx2, cancel2 := context.WithTimeout(ctx, 5*time.Second)
				defer cancel2()
				if err := s.layer.Wait(waitCtx2); err != nil {
					t.Fatalf("Layer.Wait (retry): %v", err)
				}
				if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
					t.Fatalf("expected retry to post result card, got %d posts", len(posts))
				}
			})
		}
	})

	t.Run("slow review exceeding short replay window stays single-flight and allows re-trigger after completion", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		now := time.Unix(2000, 0)
		var clockMu sync.Mutex
		s.ch().now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}

		started := make(chan struct{}, 2)
		release := make(chan struct{})
		port := &fakeCardReview{
			available: true,
			reviewFn: func(_ context.Context, _ assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
				started <- struct{}{}
				<-release
				return assistantwire.SecondOpinionResponse{
					Kind:           req.Kind,
					TodoID:         req.TodoID,
					Outcome:        assistantwire.SecondOpinionNoBlockingFound,
					Summary:        "Slow review completed.",
					UncoveredScope: []string{"Runtime not run"},
					Model:          "review-model",
					AdvisoryOnly:   true,
					Quota:          assistantwire.SecondOpinionQuota{Used: 1, Limit: 10},
				}, nil
			},
		}
		s.setSecondOpinion(port)

		act := makeSecondOpinionCardAction(
			map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": "todo_slow"},
			"om_slow", "oc_slow",
		)
		resp1 := s.layer.Action(ctx, act, "")
		if resp1 == nil || resp1.Toast == nil || resp1.Toast.Type != "info" {
			t.Fatalf("first click resp = %+v", resp1)
		}
		<-started

		// Advance clock past the short 15s pressOnce window while the first Review is still in flight.
		clockMu.Lock()
		now = now.Add(30 * time.Second)
		clockMu.Unlock()

		resp2 := s.layer.Action(ctx, act, "")
		if resp2 == nil || resp2.Toast == nil || resp2.Toast.Type != "info" {
			t.Fatalf("in-flight repeat click resp = %+v", resp2)
		}
		if got := len(port.callList()); got != 1 {
			t.Fatalf("in-flight duplicate triggered %d Review calls, want 1", got)
		}

		// Finish the first review; in-flight lock must release via defer.
		close(release)
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.layer.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait (first): %v", err)
		}
		if got := len(port.callList()); got != 1 {
			t.Fatalf("Review calls after first completion = %d, want 1", got)
		}

		// After the short replay window passes, another deliberate click runs again cleanly.
		clockMu.Lock()
		now = now.Add(20 * time.Second)
		clockMu.Unlock()

		resp3 := s.layer.Action(ctx, act, "")
		if resp3 == nil || resp3.Toast == nil || resp3.Toast.Type != "info" {
			t.Fatalf("post-window re-trigger resp = %+v", resp3)
		}
		waitCtx2, cancel2 := context.WithTimeout(ctx, 5*time.Second)
		defer cancel2()
		if err := s.layer.Wait(waitCtx2); err != nil {
			t.Fatalf("Layer.Wait (second): %v", err)
		}
		if got := len(port.callList()); got != 2 {
			t.Fatalf("Review calls after post-window re-trigger = %d, want 2", got)
		}
		if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 2 {
			t.Fatalf("FeishuPost calls = %d, want 2", len(posts))
		}
	})

	t.Run("cancelled run context refuses before acquiring inFlight or calling Review", func(t *testing.T) {
		f := newFakeHub()
		s := newTestService(t, f)
		s.lang = "en"
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		s.ctx = cancelled

		port := &fakeCardReview{available: true}
		s.setSecondOpinion(port)
		act := makeSecondOpinionCardAction(
			map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": "todo_shutdown"},
			"om_shut", "",
		)
		resp := s.layer.Action(ctx, act, "")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" {
			t.Fatalf("shutdown click resp = %+v, want warning toast", resp)
		}
		if got := len(port.callList()); got != 0 {
			t.Fatalf("Review calls during shutdown = %d, want 0", got)
		}
		s.layer.turns.mu.Lock()
		inFlight := len(s.layer.turns.secondOpinionInFlight)
		s.layer.turns.mu.Unlock()
		if inFlight != 0 {
			t.Fatalf("secondOpinionInFlight leaked %d entries on shutdown", inFlight)
		}
	})

	t.Run("botPostTo deadline timeout uses fresh uncancelled context for botNoteTo error notice", func(t *testing.T) {
		inner := newFakeHub()
		var mu sync.Mutex
		postAttempts := 0
		var noteCtxErr error
		noteSeen := false
		hub := &ctxAwareHub{
			inner: inner,
			on: func(callCtx context.Context, p AppCall) (json.RawMessage, error, bool) {
				if p.AppID == AppFeishu && p.Method == FeishuPost {
					mu.Lock()
					postAttempts++
					attempt := postAttempts
					mu.Unlock()
					if attempt == 1 {
						<-callCtx.Done()
						return nil, callCtx.Err(), true
					}
				}
				if p.AppID == AppFeishu && p.Method == FeishuText {
					mu.Lock()
					noteSeen = true
					noteCtxErr = callCtx.Err()
					mu.Unlock()
				}
				return nil, nil, false
			},
		}
		s := newTestService(t, hub)
		s.lang = "en"
		s.setLarkTiming("second_opinion_deliver_timeout", 30*time.Millisecond)
		port := &fakeCardReview{
			available: true,
			reviewFn: func(_ context.Context, _ assistantwire.SecondOpinionCaller, req assistantwire.SecondOpinionRequest) (assistantwire.SecondOpinionResponse, error) {
				return assistantwire.SecondOpinionResponse{
					Kind:           req.Kind,
					TodoID:         req.TodoID,
					Outcome:        assistantwire.SecondOpinionNoBlockingFound,
					Summary:        "Reviewed cleanly.",
					UncoveredScope: []string{"Runtime not run"},
					Model:          "review-model",
					AdvisoryOnly:   true,
					Quota:          assistantwire.SecondOpinionQuota{Used: 1, Limit: 10},
				}, nil
			},
		}
		s.setSecondOpinion(port)

		act := makeSecondOpinionCardAction(
			map[string]any{"a": "second_opinion", "kind": "decision", "todo_id": "todo_post_timeout"},
			"om_post_timeout", "oc_timeout",
		)
		_ = s.layer.Action(ctx, act, "")

		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.layer.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait (post timeout): %v", err)
		}

		mu.Lock()
		gotNoteSeen, gotNoteCtxErr := noteSeen, noteCtxErr
		mu.Unlock()
		if !gotNoteSeen {
			t.Fatal("expected botNoteTo to run after botPostTo timed out")
		}
		if gotNoteCtxErr != nil {
			t.Fatalf("botNoteTo received cancelled/expired ctx (%v); must derive fresh timeout from base", gotNoteCtxErr)
		}
		notes := inner.appParams(AppFeishu, FeishuText)
		if len(notes) != 1 || notes[0]["reply_to"] != "om_post_timeout" ||
			notes[0]["text"] != i18n.T(i18n.En, "assistant-feishu_cards.second_opinion_failed") {
			t.Fatalf("unexpected fallback note after post timeout: %+v", notes)
		}

		// Failed post must also have released inFlight and pressOnce so retry succeeds immediately.
		_ = s.layer.Action(ctx, act, "")
		waitCtx2, cancel2 := context.WithTimeout(ctx, 5*time.Second)
		defer cancel2()
		if err := s.layer.Wait(waitCtx2); err != nil {
			t.Fatalf("Layer.Wait (retry after post timeout): %v", err)
		}
		if posts := inner.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
			t.Fatalf("expected retry after post timeout to succeed, got %d posts", len(posts))
		}
	})
}
