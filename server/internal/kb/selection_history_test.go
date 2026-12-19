package kb

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// historyOverrideRules is a complete, valid MessageRules document for a history source: private chats stay whole
// through the dm rule, groups are decided only by the personal rules with small explicit contexts. It is built from
// the defaults so every rule name and the order stay complete.
func historyOverrideRules(t *testing.T, mineCtx, mentionCtx *int, groupOn bool) MessageRules {
	t.Helper()
	mr := Defaults().Messages
	mr.Rules[RuleMine] = MessageRule{On: true, Context: mineCtx}
	mr.Rules[RuleMentions] = MessageRule{On: true, IncludeAll: boolp(true), Context: mentionCtx}
	mr.Rules[RuleDM] = MessageRule{On: true}
	mr.Rules[RuleGroup] = MessageRule{On: groupOn}
	if err := validateMessageRules("history.test.messages", mr); err != nil {
		t.Fatalf("test fixture rules invalid: %v", err)
	}
	return mr
}

// A history source may carry a complete independent Messages document; it validates with the same strict rules as
// the top-level document, and the field round-trips through ParseSelection (strict JSON).
func TestHistorySelectionMessagesValidateAndRoundTrip(t *testing.T) {
	sel := Defaults()
	sel.History["chat"] = HistorySelection{
		BackDays: intp(90),
		Messages: ptrRules(historyOverrideRules(t, intp(3), intp(4), false)),
	}
	if err := sel.Validate(); err != nil {
		t.Fatalf("valid history override rejected: %v", err)
	}
	raw, err := json.Marshal(sel)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSelection(raw)
	if err != nil {
		t.Fatalf("ParseSelection round trip: %v", err)
	}
	h := parsed.History["chat"]
	if h.Messages == nil {
		t.Fatal("history messages lost in round trip")
	}
	if got := h.Messages.Rules[RuleMentions].Context; got == nil || *got != 4 {
		t.Fatalf("mention context not round-tripped: %+v", h.Messages.Rules[RuleMentions])
	}
	if got := h.Messages.Rules[RuleMine].Context; got == nil || *got != 3 {
		t.Fatalf("mine context not round-tripped: %+v", h.Messages.Rules[RuleMine])
	}
	if h.BackDays == nil || *h.BackDays != 90 {
		t.Fatalf("back_days lost: %+v", h.BackDays)
	}
}

func ptrRules(mr MessageRules) *MessageRules { return &mr }

// The shared validator refuses the same shape mistakes in a history override as at the top level.
func TestHistorySelectionMessagesValidationBounds(t *testing.T) {
	base := func() Selection {
		s := Defaults()
		s.History["chat"] = HistorySelection{Messages: ptrRules(historyOverrideRules(t, intp(50), intp(50), false))}
		return s
	}
	cases := []struct {
		name   string
		mutate func(*Selection)
		want   string
	}{
		{
			name: "context on a non-personal rule",
			mutate: func(s *Selection) {
				r := s.History["chat"].Messages.Rules[RuleGroup]
				r.Context = intp(10)
				s.History["chat"].Messages.Rules[RuleGroup] = r
			},
			want: "context is only for mine and mentions",
		},
		{
			name: "mention context too large",
			mutate: func(s *Selection) {
				r := s.History["chat"].Messages.Rules[RuleMentions]
				r.Context = intp(SelectionMostContext + 1)
				s.History["chat"].Messages.Rules[RuleMentions] = r
			},
			want: "mentions.context 201",
		},
		{
			name: "mention context negative",
			mutate: func(s *Selection) {
				r := s.History["chat"].Messages.Rules[RuleMentions]
				r.Context = intp(-1)
				s.History["chat"].Messages.Rules[RuleMentions] = r
			},
			want: "mentions.context -1",
		},
		{
			name: "order missing a rule",
			mutate: func(s *Selection) {
				s.History["chat"].Messages.Order = [][]string{{RuleMentions, RuleMine}, {RuleDM}}
			},
			want: "order: \"group\" is missing",
		},
		{
			name: "unknown rule in rules map",
			mutate: func(s *Selection) {
				s.History["chat"].Messages.Rules["bogus"] = MessageRule{On: true}
			},
			want: "rules: unknown rule \"bogus\"",
		},
		{
			name: "include_all on mine",
			mutate: func(s *Selection) {
				r := s.History["chat"].Messages.Rules[RuleMine]
				r.IncludeAll = boolp(true)
				s.History["chat"].Messages.Rules[RuleMine] = r
			},
			want: "include_all is only for mentions",
		},
		{
			name: "back_days zero is invalid",
			mutate: func(s *Selection) {
				h := s.History["chat"]
				h.BackDays = intp(0)
				s.History["chat"] = h
			},
			want: "back_days 0",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := base()
			tc.mutate(&s)
			err := s.Validate()
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !errors.Is(err, ErrSelection) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not wrap ErrSelection or contain %q", err, tc.want)
			}
		})
	}
}

// Context 0 and the top-level mentions context are accepted now (mentions is a context-bearing rule).
func TestMentionContextBoundsAccepted(t *testing.T) {
	for _, ctx := range []*int{nil, intp(0), intp(1), intp(SelectionMostContext)} {
		s := Defaults()
		r := s.Messages.Rules[RuleMentions]
		r.Context = ctx
		s.Messages.Rules[RuleMentions] = r
		if err := s.Validate(); err != nil {
			t.Fatalf("mentions context %v rejected: %v", ctx, err)
		}
	}
}

// MentionContext is symmetric to MineContext but a nil mentions context means zero (the anchor alone), while a nil
// mine context keeps the historical default of 50.
func TestMentionContextSemantics(t *testing.T) {
	s := Defaults()
	if got := s.MentionContext(""); got != 0 {
		t.Fatalf("default mentions context = %d, want 0", got)
	}
	if got := s.MineContext(""); got != defaultMineContext {
		t.Fatalf("default mine context = %d, want %d", got, defaultMineContext)
	}
	r := s.Messages.Rules[RuleMentions]
	r.Context = intp(7)
	s.Messages.Rules[RuleMentions] = r
	if got := s.MentionContext(""); got != 7 {
		t.Fatalf("explicit mentions context = %d, want 7", got)
	}
	r.Context = intp(0)
	s.Messages.Rules[RuleMentions] = r
	if got := s.MentionContext(""); got != 0 {
		t.Fatalf("zero mentions context = %d, want 0", got)
	}
	r.On = false
	s.Messages.Rules[RuleMentions] = r
	r.Context = intp(7)
	if got := s.MentionContext(""); got != 0 {
		t.Fatalf("mentions off context = %d, want 0", got)
	}
}

// Without a history override the history view is the daily rules and HistoryReadChat equals ReadChat; with an
// override the view uses the override while the daily selection stays untouched (isolation).
func TestHistoryViewInheritanceAndIsolation(t *testing.T) {
	ret := Retention{TextDays: 365}
	group := ChatFacts{Source: "chat", ID: "g", Kind: "group"}

	daily := Defaults() // group rule off: a plain group message is not stored whole
	if p := daily.ReadChat(ret, group); p.Whole || !p.Personal || !p.Mine || !p.Mentions {
		t.Fatalf("daily default group plan = %+v", p)
	}
	if p := daily.HistoryReadChat(ret, "chat", group); p != daily.ReadChat(ret, group) {
		t.Fatalf("nil override must inherit daily plan: history=%+v daily=%+v", p, daily.ReadChat(ret, group))
	}

	withHistory := Defaults()
	// History override turns the group rule ON (history reads groups whole) with mention context 9.
	withHistory.History["chat"] = HistorySelection{Messages: ptrRules(historyOverrideRules(t, intp(50), intp(9), true))}
	hview := withHistory.HistoryView("chat")
	if hview.Messages.Rules[RuleGroup].On != true {
		t.Fatal("history view did not take the override rules")
	}
	if withHistory.Messages.Rules[RuleGroup].On != false {
		t.Fatal("the daily Messages were mutated by the history view")
	}
	hp := withHistory.HistoryReadChat(ret, "chat", group)
	if !hp.Whole || !hp.Read {
		t.Fatalf("history override with group on should read the group whole: %+v", hp)
	}
	if hp.MentionContext != 0 { // whole plans do not report personal context
		t.Fatalf("whole plan should not carry mention context: %+v", hp)
	}
	// The daily view of the same document still sees the default personal-only group.
	dp := withHistory.ReadChat(ret, group)
	if dp.Whole {
		t.Fatalf("daily plan must stay personal-only: %+v", dp)
	}

	// A personal history override (group off, mention context 9) reports the mention window width.
	personal := Defaults()
	personal.History["chat"] = HistorySelection{Messages: ptrRules(historyOverrideRules(t, intp(3), intp(9), false))}
	pp := personal.HistoryReadChat(ret, "chat", group)
	if pp.Whole || !pp.Personal || !pp.Mine || !pp.Mentions {
		t.Fatalf("personal history plan = %+v", pp)
	}
	if pp.Context != 3 || pp.MentionContext != 9 {
		t.Fatalf("history spans = mine %d mention %d, want 3/9", pp.Context, pp.MentionContext)
	}
	view := personal.HistoryView("chat")
	if got := view.MentionContext(""); got != 9 {
		t.Fatalf("view MentionContext = %d, want 9", got)
	}
}

// Per-chat Items keep precedence over the history rules, exactly as over the daily rules: an explicit store:true
// reads the chat whole even when the history override turns the kind rule off; read:false skips it entirely.
func TestHistoryViewItemsPrecedence(t *testing.T) {
	ret := Retention{TextDays: 365}
	group := ChatFacts{Source: "chat", ID: "g", Kind: "group"}
	s := Defaults()
	s.History["chat"] = HistorySelection{Messages: ptrRules(historyOverrideRules(t, intp(50), intp(50), false))}
	s.SetItem(SelectionItem{Source: "chat", Kind: ItemChat, ID: "g", Read: true, Store: true})
	if p := s.HistoryReadChat(ret, "chat", group); !p.Whole {
		t.Fatalf("item store:true must win over the history group-off rule: %+v", p)
	}
	s.SetItem(SelectionItem{Source: "chat", Kind: ItemChat, ID: "g", Read: false})
	if p := s.HistoryReadChat(ret, "chat", group); p.Read {
		t.Fatalf("item read:false must skip the chat: %+v", p)
	}
}

// Widening the mention context is a Wider change, symmetric to widening the mine context; equal or narrower plans
// do not widen.
func TestReadPlanWiderMentionContext(t *testing.T) {
	base := ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50}
	cases := []struct {
		name string
		p, q ReadPlan
		want bool
	}{
		{"mention context grows", ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 50},
			ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 0}, true},
		{"mention context equal", ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 9},
			ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 9}, false},
		{"mention context shrinks", ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 1},
			ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50, MentionContext: 9}, false},
		{"new mention kind", ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true},
			ReadPlan{Read: true, Personal: true, Mine: true}, true},
		{"mine context grows still widens", ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 60},
			ReadPlan{Read: true, Personal: true, Mine: true, Mentions: true, Context: 50}, true},
		{"days grow still widens", ReadPlan{Read: true, Personal: true, Mine: true, Days: 400},
			ReadPlan{Read: true, Personal: true, Mine: true, Days: 365}, true},
		{"unread never wider", ReadPlan{}, base, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.Wider(tc.q); got != tc.want {
				t.Fatalf("Wider(%+v, %+v) = %v, want %v", tc.p, tc.q, got, tc.want)
			}
		})
	}
}

// A context neighbour of a mention anchor is decided by the mentions rule through NearMention, and an off mentions
// rule does not store it (the group kind rule is off in the defaults/history personal shape).
func TestEvaluateNearMention(t *testing.T) {
	ret := Retention{TextDays: 365}
	group := ChatFacts{Source: "chat", ID: "g", Kind: "group"}
	s := Defaults()
	r := s.Messages.Rules[RuleMentions]
	r.Context = intp(5)
	s.Messages.Rules[RuleMentions] = r

	near := MessageFacts{NearMention: true}
	d := s.Evaluate(ret, group, near)
	if !d.Store || d.Rule != RuleMentions {
		t.Fatalf("near-mention message decided %+v, want stored by mentions", d)
	}
	// The same neighbour without the near fact matches no on rule in a default group.
	plain := s.Evaluate(ret, group, MessageFacts{})
	if plain.Store {
		t.Fatalf("plain group message must not be stored under defaults: %+v", plain)
	}
	// Turning mentions off stops storing the near-mention neighbour.
	r.On = false
	s.Messages.Rules[RuleMentions] = r
	if d := s.Evaluate(ret, group, near); d.Store {
		t.Fatalf("near-mention stored with mentions off: %+v", d)
	}
}
