package kb

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

// This file locks the phase-2 selection enhancements (#23939):
//   - Messages.Sources per-source rule overrides through the single EffectiveMessageRule resolver;
//   - kbwire.SourceChat.Bot propagates through ChatFactsOf and drives the bot rule in daily ingestion;
//   - One NormalizeChatKind rule shared by daily ingestion and the history paths, distinguishing chat-domain
//     sources (unknown/empty kind -> group, fail closed) from non-chat sources (mail/issue/pr/subscription stay
//     outside the selection and are archived as before).

// chatDomainSource is a test kb.Source that declares itself an IM chat source (kb.ChatDomainSource).
type chatDomainSource string

func (n chatDomainSource) Name() string                                   { return string(n) }
func (chatDomainSource) Chats(context.Context, int) ([]SourceChat, error) { return nil, nil }
func (chatDomainSource) Messages(context.Context, SourceChat, string, int) ([]SourceMessage, string, bool, error) {
	return nil, "", false, nil
}
func (chatDomainSource) Download(context.Context, string, string) error { return nil }
func (chatDomainSource) ChatDomain() bool                               { return true }

func sourceOverride(sel *Selection, source, name string, r MessageRule) {
	if sel.Messages.Sources == nil {
		sel.Messages.Sources = map[string]map[string]MessageRule{}
	}
	if sel.Messages.Sources[source] == nil {
		sel.Messages.Sources[source] = map[string]MessageRule{}
	}
	sel.Messages.Sources[source][name] = r
}

func TestEffectiveMessageRuleSourcePrecedence(t *testing.T) {
	s := sel(func(s *Selection) {
		setRule(s, RuleGroup, func(r *MessageRule) { r.On = true })
		sourceOverride(s, "imchat", RuleGroup, MessageRule{On: false, Days: intp(7), AttachmentDays: intp(3)})
		sourceOverride(s, "imchat", RuleMentions, MessageRule{On: true, IncludeAll: boolp(false)})
		sourceOverride(s, "imchat", RuleMine, MessageRule{On: true, Context: intp(5)})
	})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := s.EffectiveMessageRule("imchat", RuleGroup); got.On || got.Days == nil || *got.Days != 7 || got.AttachmentDays == nil || *got.AttachmentDays != 3 {
		t.Fatalf("imchat group override = %+v", got)
	}
	// A source without an override for the rule gets the global rule.
	if got := s.EffectiveMessageRule("imchat", RuleDM); !got.On {
		t.Fatalf("imchat dm should fall back to global on: %+v", got)
	}
	// Another source sees the global group rule (on, null days).
	if got := s.EffectiveMessageRule("otherim", RuleGroup); !got.On || got.Days != nil {
		t.Fatalf("other group should be global: %+v", got)
	}
	// The mine context is source-aware.
	if got := s.MineContext("imchat"); got != 5 {
		t.Fatalf("imchat mine context = %d, want 5", got)
	}
	if got := s.MineContext("otherim"); got != defaultMineContext {
		t.Fatalf("other mine context = %d, want %d", got, defaultMineContext)
	}
	// Turning the source's mine rule off yields no context.
	sourceOverride(s, "imchat", RuleMine, MessageRule{On: false})
	if got := s.MineContext("imchat"); got != 0 {
		t.Fatalf("imchat mine off context = %d, want 0", got)
	}
}

func TestSourceOverrideChangesOnlyThatSourceEvaluation(t *testing.T) {
	ret := testRet
	base := func() *Selection {
		return sel(func(s *Selection) {
			setRule(s, RuleGroup, func(r *MessageRule) { r.On = true; r.Days = intp(30) })
		})
	}
	// Without an override both sources store a plain group message with the global group days.
	for _, source := range []string{"imchat", "otherim"} {
		d := base().Evaluate(ret, ChatFacts{Source: source, ID: "g", Kind: "group"}, MessageFacts{})
		if !d.Store || d.Rule != RuleGroup || d.Days != 30 {
			t.Fatalf("%s global group decision %+v", source, d)
		}
	}
	// The imchat override turns its group rule off and gives explicit days that must not leak to the other source.
	s := base()
	sourceOverride(s, "imchat", RuleGroup, MessageRule{On: false, Days: intp(7)})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	imchat := s.Evaluate(ret, ChatFacts{Source: "imchat", ID: "g", Kind: "group"}, MessageFacts{})
	if imchat.Store || imchat.Rule != RuleGroup {
		t.Fatalf("imchat overridden group: %+v", imchat)
	}
	other := s.Evaluate(ret, ChatFacts{Source: "otherim", ID: "g", Kind: "group"}, MessageFacts{})
	if !other.Store || other.Rule != RuleGroup || other.Days != 30 {
		t.Fatalf("other must keep the global rule: %+v", other)
	}
	// The overridden group rule is OFF: its explicit days do not shorten retention (the safety rule that turning a
	// rule off only stops new writes), so LineDays falls back to text retention and the source attachment days.
	if text, att := s.LineDays(ret, "imchat", "g", RuleGroup); text != 365 || att != 30 {
		t.Fatalf("off override LineDays = %d/%d, want 365/30", text, att)
	}
	if text, _ := s.LineDays(ret, "otherim", "g", RuleGroup); text != 30 {
		t.Fatalf("other LineDays text = %d, want 30 (global group days)", text)
	}
	// An ON override's explicit days do flow into the decision and the retention ledger for that source only.
	on := base()
	sourceOverride(on, "imchat", RuleGroup, MessageRule{On: true, Days: intp(7), AttachmentDays: intp(3)})
	d := on.Evaluate(ret, ChatFacts{Source: "imchat", ID: "g", Kind: "group"}, MessageFacts{})
	if !d.Store || d.Days != 7 || d.AttachmentDays != 3 {
		t.Fatalf("on override decision %+v, want days 7/att 3", d)
	}
	if text, att := on.LineDays(ret, "imchat", "g", RuleGroup); text != 7 || att != 3 {
		t.Fatalf("on override LineDays = %d/%d, want 7/3", text, att)
	}
	if text, _ := on.LineDays(ret, "otherim", "g", RuleGroup); text != 30 {
		t.Fatalf("other LineDays text = %d, want 30", text)
	}
}

func TestSourceOverrideIncludeAllAndContext(t *testing.T) {
	ret := testRet
	s := sel(func(s *Selection) {
		sourceOverride(s, "imchat", RuleMentions, MessageRule{On: true, IncludeAll: boolp(false)})
	})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	all := MessageFacts{MentionedAll: true}
	// The imchat override disables @all counting; the message then falls to the default-off group level.
	imchat := s.Evaluate(ret, ChatFacts{Source: "imchat", ID: "g", Kind: "group"}, all)
	if imchat.Store || imchat.Rule != RuleGroup {
		t.Fatalf("imchat @all with include_all=false: %+v", imchat)
	}
	// The global default still counts @all for another source.
	other := s.Evaluate(ret, ChatFacts{Source: "otherim", ID: "g", Kind: "group"}, all)
	if !other.Store || other.Rule != RuleMentions {
		t.Fatalf("other @all should hit global mentions: %+v", other)
	}
	// A direct @mention still counts under the override (only include_all changed).
	mention := s.Evaluate(ret, ChatFacts{Source: "imchat", ID: "g", Kind: "group"}, MessageFacts{Mentioned: true})
	if !mention.Store || mention.Rule != RuleMentions {
		t.Fatalf("imchat direct mention: %+v", mention)
	}
}

func TestSelectionSourcesValidation(t *testing.T) {
	validDoc := func() Selection {
		s := Defaults()
		sourceOverride(&s, "imchat", RuleGroup, MessageRule{On: false})
		sourceOverride(&s, "imchat", RuleMentions, MessageRule{On: true, IncludeAll: boolp(true)})
		return s
	}
	if err := validDoc().Validate(); err != nil {
		t.Fatalf("a valid sources document must validate: %v", err)
	}
	raw, err := json.Marshal(validDoc())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSelection(raw)
	if err != nil {
		t.Fatalf("the marshaled sources document must parse strictly: %v", err)
	}
	if parsed.Messages.Sources["imchat"][RuleGroup].On {
		t.Fatal("override did not survive the JSON round trip")
	}

	bad := map[string]func(*Selection){
		"illegal source key uppercase": func(s *Selection) { sourceOverride(s, "BadKey", RuleGroup, MessageRule{On: false}) },
		"illegal source key dash":      func(s *Selection) { sourceOverride(s, "bad-key", RuleGroup, MessageRule{On: false}) },
		"empty source key":             func(s *Selection) { sourceOverride(s, "", RuleGroup, MessageRule{On: false}) },
		"unknown rule name": func(s *Selection) {
			s.Messages.Sources = map[string]map[string]MessageRule{"imchat": {"everything": {On: true}}}
		},
		"empty rules map": func(s *Selection) {
			s.Messages.Sources = map[string]map[string]MessageRule{"imchat": {}}
		},
		"days too large": func(s *Selection) { sourceOverride(s, "imchat", RuleGroup, MessageRule{On: true, Days: intp(36501)}) },
		"days zero":      func(s *Selection) { sourceOverride(s, "imchat", RuleGroup, MessageRule{On: true, Days: intp(0)}) },
		"attachment too large": func(s *Selection) {
			sourceOverride(s, "imchat", RuleGroup, MessageRule{On: true, AttachmentDays: intp(99999)})
		},
		"include_all on dm": func(s *Selection) {
			sourceOverride(s, "imchat", RuleDM, MessageRule{On: true, IncludeAll: boolp(true)})
		},
		"context on group": func(s *Selection) {
			sourceOverride(s, "imchat", RuleGroup, MessageRule{On: true, Context: intp(5)})
		},
		"context too large on mine": func(s *Selection) {
			sourceOverride(s, "imchat", RuleMine, MessageRule{On: true, Context: intp(201)})
		},
	}
	for name, edit := range bad {
		t.Run(name, func(t *testing.T) {
			s := Defaults()
			edit(&s)
			if err := s.Validate(); !errors.Is(err, ErrSelection) {
				t.Fatalf("want ErrSelection, got %v", err)
			}
		})
	}
}

// A document written before source overrides has no sources field: it parses, keeps a nil map and evaluates like Defaults.
func TestSelectionWithoutSourcesIsUnchanged(t *testing.T) {
	parsed, err := ParseSelection([]byte(selectionJSON))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Messages.Sources != nil {
		t.Fatalf("legacy document should have no sources map: %#v", parsed.Messages.Sources)
	}
	d := Defaults()
	a, _ := json.Marshal(parsed)
	b, _ := json.Marshal(d)
	if string(a) != string(b) {
		t.Fatalf("legacy JSON and Defaults differ:\n%s\n%s", a, b)
	}
	// The resolver falls back to every global rule. DeepEqual compares the pointed-at days/include-all values,
	// not the pointer addresses from the two documents.
	for _, name := range MessageRuleNames {
		if got := parsed.EffectiveMessageRule("any-source", name); !reflect.DeepEqual(got, d.Messages.Rules[name]) {
			t.Fatalf("rule %s did not fall back to global: got %+v want %+v", name, got, d.Messages.Rules[name])
		}
	}
}

func TestNormalizeChatKindContract(t *testing.T) {
	known := []string{RuleDM, RuleGroup, RuleBot, RuleOfficial, ChatKindSystem}
	for _, kind := range known {
		if got := NormalizeChatKind(kind, false); got != kind {
			t.Fatalf("known kind %q changed without domain: %q", kind, got)
		}
		if got := NormalizeChatKind(kind, true); got != kind {
			t.Fatalf("known kind %q changed with domain: %q", kind, got)
		}
		if !IsKnownChatKind(kind) {
			t.Fatalf("IsKnownChatKind(%q) = false", kind)
		}
	}
	// Chat-domain unknown/empty kinds fail closed to group; non-chat kinds pass through.
	for _, kind := range []string{"", "unknown-kind", "made-up"} {
		if got := NormalizeChatKind(kind, true); got != RuleGroup {
			t.Fatalf("chat-domain %q normalized to %q, want group", kind, got)
		}
		if got := NormalizeChatKind(kind, false); got != kind {
			t.Fatalf("non-chat %q must pass through, got %q", kind, got)
		}
	}
	for _, kind := range []string{"mail", "issue", "pr", "subscription"} {
		if got := NormalizeChatKind(kind, false); got != kind {
			t.Fatalf("non-chat producer kind %q changed: %q", kind, got)
		}
		f := ChatFacts{Source: "nonchat", ID: "x", Kind: kind}
		if f.Selected() {
			t.Fatalf("non-chat kind %q must stay outside the selection", kind)
		}
	}
}

// Chat-kind parity: an unknown/empty kind of a chat-domain fact is judged as a group (personal rules still
// apply); the same raw kind without the domain flag stays outside the selection and is fully kept.
func TestUnknownChatDomainKindDecision(t *testing.T) {
	ret := testRet
	s := sel(nil) // defaults: mentions/mine/dm on, group/bot/… off
	for _, kind := range []string{"", "folded-kind"} {
		chat := ChatFacts{Source: "imchat", ID: "u1", Kind: kind, ChatDomain: true}
		if !chat.Selected() || chat.EffectiveKind() != RuleGroup {
			t.Fatalf("kind %q: selected=%v effective=%q", kind, chat.Selected(), chat.EffectiveKind())
		}
		plain := s.Evaluate(ret, chat, MessageFacts{})
		if plain.Store || plain.Rule != RuleGroup {
			t.Fatalf("chat-domain %q plain message: %+v (want off group decision)", kind, plain)
		}
		mine := s.Evaluate(ret, chat, MessageFacts{Mine: true})
		if !mine.Store || mine.Rule != RuleMine {
			t.Fatalf("chat-domain %q owner message: %+v (want mine rule)", kind, mine)
		}
		plan := s.ReadChat(ret, chat)
		if !plan.Read || plan.Whole || !plan.Personal || !plan.Mine || plan.Context != defaultMineContext {
			t.Fatalf("chat-domain %q read plan %+v (want personal mine)", kind, plan)
		}
	}
	// The same raw kind from a non-chat source is outside the selection: everything stored, no rule.
	outside := ChatFacts{Source: "mail", ID: "m1", Kind: ""}
	d := s.Evaluate(ret, outside, MessageFacts{})
	if !d.Store || d.Rule != "" || d.Days != 365 || d.AttachmentDays != 30 {
		t.Fatalf("empty kind without chat domain: %+v", d)
	}
}

// Chat-kind and bot-rule interaction: an unknown chat-domain kind that also carries bot=true matches the bot rule (off by
// default), not the plain-group rule.
func TestUnknownChatDomainKindWithBotFlag(t *testing.T) {
	s := sel(nil)
	chat := ChatFacts{Source: "imchat", ID: "b1", Kind: "weird", ChatDomain: true, Bot: true}
	d := s.Evaluate(testRet, chat, MessageFacts{})
	if d.Store || d.Rule != RuleBot {
		t.Fatalf("unknown kind + bot flag: %+v, want off bot decision", d)
	}
}

// ChatFactsOf carries SourceChat.Bot, and daily Ingest routes a bot-flagged dm to the bot rule while a plain
// dm follows the dm rule. The chat-domain flag is wired from the Source's optional interface in Engine.Ingest.
func TestSourceChatBotPropagationAndIngest(t *testing.T) {
	facts := ChatFactsOf("imchat", SourceChat{ID: "c1", Kind: "dm", Bot: true})
	if !facts.Bot {
		t.Fatal("ChatFactsOf did not propagate Bot")
	}
	if facts.ChatDomain {
		t.Fatal("ChatFactsOf must not invent the chat-domain flag; Ingest sets it from the Source")
	}

	st, e := selEngine(t, sel(nil))
	ctx := context.Background()
	now := time.Now().Add(-time.Hour)
	// A bot DM from a chat-domain source: the bot rule is off by default -> nothing written.
	n, err := e.Ingest(ctx, chatDomainSource("imchat"), SourceChat{ID: "bot-dm", Kind: "dm", Bot: true},
		[]SourceMessage{{ID: "b1", Text: "bot hello", At: now, SenderName: "Bot"}})
	if err != nil || n != 0 {
		t.Fatalf("bot dm ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("imchat", "bot-dm")); len(got) != 0 {
		t.Fatalf("bot dm lines: %v", got)
	}
	// A person DM (no bot flag) from the same chat-domain source: dm rule on -> written.
	n, err = e.Ingest(ctx, chatDomainSource("imchat"), SourceChat{ID: "person-dm", Kind: "dm"},
		[]SourceMessage{{ID: "d1", Text: "person hello", At: now, SenderName: "Person"}})
	if err != nil || n != 1 {
		t.Fatalf("person dm ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("imchat", "person-dm")); len(got) != 1 {
		t.Fatalf("person dm lines: %v", got)
	}
	// An empty kind from the chat-domain source is normalized to group (off for a plain message) -> nothing.
	n, err = e.Ingest(ctx, chatDomainSource("imchat"), SourceChat{ID: "unknown", Kind: ""},
		[]SourceMessage{{ID: "u1", Text: "plain group-ish", At: now, SenderName: "S"}})
	if err != nil || n != 0 {
		t.Fatalf("unknown chat kind ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("imchat", "unknown")); len(got) != 0 {
		t.Fatalf("unknown-kind chat lines: %v", got)
	}
	// The same empty kind from a non-chat source (no ChatDomain interface) is archived fully as before.
	n, err = e.Ingest(ctx, named("mail"), SourceChat{ID: "m1", Kind: "mail"},
		[]SourceMessage{{ID: "m1", Text: "a mail", At: now, SenderName: "sender@example.com"}})
	if err != nil || n != 1 {
		t.Fatalf("mail ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("mail", "m1")); len(got) != 1 {
		t.Fatalf("mail lines: %v", got)
	}
}

// Source overrides end-to-end through Ingest: a source override turns the group rule on for one chat-domain source only.
func TestIngestUsesSourceOverride(t *testing.T) {
	s := sel(func(s *Selection) {
		// Defaults already have group off; add an imchat override that turns it on with default days.
		sourceOverride(s, "imchat", RuleGroup, MessageRule{On: true})
	})
	st, e := selEngine(t, s)
	ctx := context.Background()
	now := time.Now().Add(-time.Hour)
	n, err := e.Ingest(ctx, chatDomainSource("imchat"), SourceChat{ID: "g1", Kind: "group"},
		[]SourceMessage{{ID: "g1m", Text: "override group message", At: now, SenderName: "S"}})
	if err != nil || n != 1 {
		t.Fatalf("imchat overridden group ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("imchat", "g1")); len(got) != 1 {
		t.Fatalf("imchat group lines: %v", got)
	}
	// The global group rule stays off for another chat-domain source.
	n, err = e.Ingest(ctx, chatDomainSource("otherim"), SourceChat{ID: "g2", Kind: "group"},
		[]SourceMessage{{ID: "g2m", Text: "global group message", At: now, SenderName: "S"}})
	if err != nil || n != 0 {
		t.Fatalf("other global group ingest n=%d err=%v", n, err)
	}
	if got := linesOf(t, st, ChatID("otherim", "g2")); len(got) != 0 {
		t.Fatalf("other group lines: %v", got)
	}
}
