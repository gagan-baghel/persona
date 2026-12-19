package voice

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The expression the voice model chooses for its reply (avatar_expression.go, docs/assistant/voice.md 5.13
// "Controls"): a tag the reply opens with, cut from its words wherever they go and sent right before its audio; the rule
// on its opening when it has none the session declared; and one log line per reply saying which, without its words.

// A tag is read from a reply's opening as it comes: whole, half (held), or none at all.
func TestAvatarTagRead(t *testing.T) {
	for _, c := range []struct {
		text    string
		decided bool
		name    string
		rest    string // what follows the tag and its spaces
	}{
		{"[smile] Sure!", true, "smile", "Sure!"},
		{"[nod:0.7]Sure.", true, "nod", "Sure."},
		{"[nod:1] ok", true, "nod", "ok"},
		{"[nod:.5] ok", true, "nod", "ok"},
		{"  [Smile]  好的。", true, "smile", "好的。"}, // i18n-ignore: the model's words
		{"[eyes_wide]", true, "eyes_wide", ""},
		{"[" + strings.Repeat("a", 32) + "] ok", true, strings.Repeat("a", 32), "ok"},
		{"", false, "", ""},
		{"  ", false, "", ""},
		{"[", false, "", ""},
		{"[smi", false, "", ""},
		{"[nod:0.", false, "", ""},
		{"Sure, [smile]", true, "", ""},
		{"[1] the first", true, "", ""},
		{"[ smile]", true, "", ""},
		{"[smile x]", true, "", ""},
		{"[nod:2] ok", true, "", ""},
		{"[nod:abc] ok", true, "", ""},
		{"[nod:] ok", true, "", ""},
		{"[nod:0.12345] ok", true, "", ""},
		{"[" + strings.Repeat("a", 33) + "] ok", true, "", ""},
		{"【smile】好的", true, "", ""}, // i18n-ignore: the model's words
	} {
		name, n, decided := readAvatarTag(c.text)
		rest := ""
		if name != "" {
			rest = c.text[n:]
		}
		if decided != c.decided || name != c.name || rest != c.rest {
			t.Errorf("%q: %v %q %q, want %v %q %q", c.text, decided, name, rest, c.decided, c.name, c.rest)
		}
	}
}

// A line's tag is cut from its words however the service sends them: split over its deltas, in one, as the whole line
// so far, or both; what may still be a tag is held, and nothing else is: words without a tag go on as they come.
func TestAvatarTagCut(t *testing.T) {
	type piece struct {
		text           string
		replace, final bool
	}
	for _, c := range []struct {
		name   string
		pieces []piece
		outs   []string // what went on, in order
		tag    string
	}{
		{"split over deltas", []piece{{"[thin", false, false}, {"king", false, false}, {"]", false, false}, {" ", false, false},
			{"Let me see.", false, false}, {"", false, true}}, []string{"Let me see.", ""}, "thinking"},
		{"in one delta", []piece{{"[smile] Haha!", false, false}, {" Done.", false, true}}, []string{"Haha!", " Done."}, "smile"},
		{"no tag: nothing held", []piece{{"Sure", false, false}, {", done.", false, true}}, []string{"Sure", ", done."}, ""},
		{"spaces first", []piece{{"  ", false, false}, {"Hi.", false, true}}, []string{"  Hi."}, ""},
		{"brackets that are no tag", []piece{{"[1", false, false}, {"] first", false, true}}, []string{"[1", "] first"}, ""},
		{"half a tag as the line ends", []piece{{"[smi", false, false}, {"", false, true}}, []string{"[smi"}, ""},
		{"the line so far", []piece{{"[no", true, false}, {"[nod] Sure", true, false}, {"[nod] Sure, done.", true, true}},
			[]string{"Sure", "Sure, done."}, "nod"},
		{"deltas, then the whole line", []piece{{"[nod] Su", false, false}, {"re.", false, false}, {"[nod] Sure.", true, true}},
			[]string{"Su", "re.", "Sure."}, "nod"},
		{"a tag later on stays", []piece{{"Sure [smile]", false, true}}, []string{"Sure [smile]"}, ""},
	} {
		var cut avatarTagCut
		var outs []string
		tag := ""
		for _, p := range c.pieces {
			out, tg, pass := cut.take(p.text, p.replace, p.final)
			if pass {
				outs = append(outs, out)
			}
			if tg != "" {
				tag = tg
			}
		}
		if !slices.Equal(outs, c.outs) || tag != c.tag {
			t.Errorf("%s: %q, tag %q; want %q, tag %q", c.name, outs, tag, c.outs, c.tag)
		}
	}
	// A line's end begins the next one: its tag is not the next line's.
	var cut avatarTagCut
	cut.take("[smile] Hi.", false, true)
	if out, tag, pass := cut.take("Bye.", false, true); out != "Bye." || tag != "" || !pass {
		t.Errorf("the next line: %q %q %v", out, tag, pass)
	}
}

// The rule's openings: an answer's first word after an interjection, greetings and "I'm here", a tone whose names the
// service did not declare giving way to the next one, and Japanese words read only in Japanese.
func TestAvatarExpressionRuleOpenings(t *testing.T) {
	avatar2d := avatar2dExpressions
	for _, c := range []struct {
		text     string
		declared []string
		want     string
	}{
		{"嗯，好的，我这就去。", avatar2d, "nod"}, // i18n-ignore: the model's words
		{"嗯……对，就是它。", avatar2d, "nod"},  // i18n-ignore: the model's words
		{"嗯嗯，好的。", avatar2d, "nod"},     // i18n-ignore: the model's words
		{"啊，可以的。", avatar2d, "nod"},     // i18n-ignore: the model's words
		{"Oh, sure, I can do that.", avatar2d, "nod"},
		{"Um, okay.", avatar2d, "nod"},
		{"あ、はい、わかりました。", avatar2d, "nod"},   // i18n-ignore: the model's words
		{"嗯。", avatar2d, ""},                // i18n-ignore: the model's words
		{"嗯？你说什么？", avatar2d, "tilt"},       // i18n-ignore: the model's words
		{"你好！有什么可以帮你的？", avatar2d, "smile"}, // i18n-ignore: the model's words
		{"您好，我在。", avatar2d, "smile"},       // i18n-ignore: the model's words
		{"Hi! What can I do for you?", avatar2d, "smile"},
		{"こんにちは！", avatar2d, "smile"}, // i18n-ignore: the model's words
		{"我在呢，你说。", avatar2d, "nod"},  // i18n-ignore: the model's words
		{"我在！", avatar2d, "nod"},      // i18n-ignore: the model's words
		{"在的，怎么了？", avatar2d, "nod"},  // i18n-ignore: the model's words
		{"对的，就是这个。", avatar2d, "nod"}, // i18n-ignore: the model's words
		{"知道了，马上看。", avatar2d, "nod"}, // i18n-ignore: the model's words
		{"我在想这个问题怎么办。", avatar2d, ""}, // i18n-ignore: the model's words
		{"在这里可以看到结果。", avatar2d, ""},  // i18n-ignore: the model's words
		{"哇，太好了！", avatar2d, "smile"}, // i18n-ignore: the model's words
		{"Wow, great job!", avatar2d, "smile"},
		{"哇，这么快。", avatar2d, ""},     // i18n-ignore: the model's words
		{"哇，这么快？", avatar2d, "tilt"}, // i18n-ignore: the model's words
		{"Wow!", testControls.expressions, "surprised"},
		{"Sorry, great question though.", avatar2d, ""},
		{"今天最高十二度，记得带外套。", avatar2d, ""},   // i18n-ignore: the model's words
		{"还有十多分钟就到。", avatar2d, ""},        // i18n-ignore: the model's words
		{"最高ですね！", avatar2d, "smile"},      // i18n-ignore: the model's words
		{"多分大丈夫です。", avatar2d, "thinking"}, // i18n-ignore: the model's words
	} {
		if got := avatarExpressionFor(c.text, c.declared); got != c.want {
			t.Errorf("%q with %v: %q, want %q", c.text, c.declared, got, c.want)
		}
	}
	for text, ready := range map[string]bool{"嗯，": false, "嗯……": false, "嗯……好的。": true} { // i18n-ignore: the model's words
		if avatarLeadReady(text) != ready {
			t.Errorf("%q ready %v", text, !ready)
		}
	}
	// Where a reply's expression comes from: its tag when the service declared it, else the rule, else none.
	for _, c := range []struct {
		tag, lead, name, from string
	}{
		{"thinking", "Sure, I'll do it.", "thinking", exprFromTag},
		{"surprised", "Sure, I'll do it.", "nod", exprFromRule},
		{"", "Sure, I'll do it.", "nod", exprFromRule},
		{"surprised", "The meeting is at three.", "", exprFromNone},
	} {
		if name, from := avatarExpressionOf(c.tag, c.lead, avatar2d); name != c.name || from != c.from {
			t.Errorf("%q %q: %q from %s, want %q from %s", c.tag, c.lead, name, from, c.name, c.from)
		}
	}
}

// tagAvatarCall is a TTS call, its upstream text only, whose live avatar session's service declared ctl, with the
// call's archive kept (archive_machine), on an upstream that takes function tools.
func tagAvatarCall(t *testing.T, ctl avatarControls) (*avatarCall, *ctlAvatarSession) {
	t.Helper()
	fake := newFakeAvatar()
	sessions := make(chan *ctlAvatarSession, 4)
	fake.wrap = func(s *fakeAvatarSession) avatarLink {
		cs := &ctlAvatarSession{fakeAvatarSession: s, ctl: ctl}
		sessions <- cs
		return cs
	}
	ac := newAvatarCallWith(t, true, true, 480*10, fake, func(c *Config) {
		c.Providers[0].Tools = new(true)
		c.ArchiveMachine = "mac"
	})
	ac.a.until(ofType("ready"))
	fake.session(t)
	s := <-sessions
	s.ev.video(keyAU(), true, 0)
	for {
		if f := ac.frame(); f["type"] == "avatar" && f["state"] == avatarLive {
			break
		}
	}
	return ac, s
}

// replyIn has the upstream say reply id in pieces, its text deltas (text only: TTS speaks it).
func (ac *avatarCall) replyIn(id string, pieces ...string) {
	ac.up.send(ac.conn, replyLifecycleEvent(id, "response.created"))
	for _, p := range pieces {
		ac.up.send(ac.conn, map[string]any{"type": "response.event", "delegation_id": id, "event": map[string]any{
			"type": "response.output_text.delta", "delta": p}})
	}
	ac.up.send(ac.conn, replyLifecycleEvent(id, "response.completed"))
}

// captions reads the app's captions of the model's next line up to its final one.
func (ac *avatarCall) captions() []string {
	var got []string
	ac.a.until(func(f map[string]any) bool {
		if f["type"] != "transcript" || f["role"] != "assistant" {
			return false
		}
		text, _ := f["text"].(string)
		got = append(got, text)
		return f["final"] == true
	})
	return got
}

// played has the avatar play its reply under way out, so the next one begins after it.
func (ac *avatarCall) played(t *testing.T, s *ctlAvatarSession) {
	t.Helper()
	s.ev.started()
	s.ev.audio(opusPacket(1), 0, 20*time.Millisecond)
	s.ev.finished(time.Second, false)
	c := ac.conv()
	waitFor(t, "the reply's end", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.avatarSpeaking()
	})
}

// The model's tag chooses its reply's expression over the rule, and goes nowhere else: not to the TTS, the app's
// captions, the call's lines or its archive. It goes right before the reply's stream at the avatar, as the rule's
// choice does, so nothing of the reply waits for it. A tag the session did not declare is cut all the same, and the
// rule chooses; a reply with neither shows none. Each reply logs where its expression came from, never its words.
func TestAvatarExpressionTagCutEverywhere(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := tagAvatarCall(t, avatarControls{expressions: avatar2dExpressions})
	logs := logTo(ac.pl)
	c := ac.conv()
	words := map[string]string{"r1": "Sure, I'll hand it over now.", "r2": "Sure, will do.", "r3": "The meeting is at three."}

	// Tagged: the rule would nod to "Sure", the tag thinks.
	ac.replyIn("r1", "[thin", "king] ", words["r1"])
	ops := slices.DeleteFunc(s.until(t, "open"), func(op fakeOp) bool { return op.kind == "key" })
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" thinking" || ops[len(ops)-2].kind != "ctl" {
		t.Fatalf("before the reply's stream: %v", got)
	}
	if slices.ContainsFunc(ops, func(op fakeOp) bool { return op.kind == "write" }) {
		t.Fatal("the reply's audio went before its stream opened")
	}
	if got := ac.captions(); got[len(got)-1] != words["r1"] || slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "[") }) {
		t.Fatalf("captions %q", got)
	}
	if got := ctlOps(s.until(t, "end")); len(got) != 0 {
		t.Fatalf("more controls within the reply: %v", got)
	}
	ac.played(t, s)

	// A tag the session did not declare: cut, and the rule nods.
	ac.replyIn("r2", "[surprised] "+words["r2"])
	if got := ctlOps(s.until(t, "open")); strings.Join(got, "|") != avatarCtlExpression+" nod" {
		t.Fatalf("an undeclared tag: %v", got)
	}
	if got := ac.captions(); got[len(got)-1] != words["r2"] {
		t.Fatalf("captions %q", got)
	}
	s.until(t, "end")
	ac.played(t, s)

	// Neither: none sent, and a line says so.
	ac.replyIn("r3", words["r3"])
	if got := ctlOps(s.until(t, "end")); len(got) != 0 {
		t.Fatalf("a reply without a tag or a cue sent %v", got)
	}

	var spoken []string
	waitFor(t, "the TTS's pieces", func() bool {
		spoken = spoken[:0]
		for _, r := range ac.tts.recorded() {
			spoken = append(spoken, r.Input)
		}
		all := strings.Join(spoken, "")
		return strings.Contains(all, "three")
	})
	if all := strings.Join(spoken, ""); strings.Contains(all, "[") || strings.Contains(all, "thinking") || strings.Contains(all, "surprised") ||
		!strings.Contains(all, words["r1"]) || !strings.Contains(all, words["r2"]) {
		t.Fatalf("the TTS was given %q", spoken)
	}
	c.mu.Lock()
	var said, kept []string
	for _, l := range c.history {
		if l.Role == "assistant" {
			said = append(said, l.Text)
		}
	}
	for _, l := range c.kept {
		if l.role == "assistant" {
			kept = append(kept, l.text)
		}
	}
	c.mu.Unlock()
	want := []string{words["r1"], words["r2"], words["r3"]}
	if !slices.Equal(said, want) || !slices.Equal(kept, want) {
		t.Fatalf("the call's lines %q, its archive %q", said, kept)
	}

	waitFor(t, "a line for each reply", func() bool { return strings.Contains(logs.String(), "avatar: reply 3 expression: none") })
	l := logs.String()
	for _, line := range []string{"avatar: reply 1 expression: tag thinking\n",
		"avatar: reply 2 expression: rule nod (tag surprised not declared)\n", "avatar: reply 3 expression: none\n"} {
		if strings.Count(l, line) != 1 {
			t.Errorf("the log has %q %d times:\n%s", line, strings.Count(l, line), l)
		}
	}
	if strings.Contains(l, "Sure") || strings.Contains(l, "meeting") || strings.Contains(l, "hand it over") {
		t.Fatalf("the log has the replies' words:\n%s", l)
	}
}

// Nothing of a reply waits for its tag: words without one go to the app as they come, and a tag in the same delta as
// the first words lets them go at once too.
func TestAvatarExpressionTagHoldsNothingElse(t *testing.T) {
	ac, _ := tagAvatarCall(t, avatarControls{expressions: avatar2dExpressions})
	caption := func(text string) bool { // a caption of the model's with text, before its line ends
		f := ac.a.until(func(f map[string]any) bool {
			return f["type"] == "transcript" && f["role"] == "assistant" && f["text"] == text
		})
		return f["final"] != true
	}
	ac.up.send(ac.conn, replyLifecycleEvent("r1", "response.created"))
	ac.up.send(ac.conn, map[string]any{"type": "response.event", "delegation_id": "r1", "event": map[string]any{
		"type": "response.output_text.delta", "delta": "Sure"}})
	if !caption("Sure") {
		t.Fatal("words without a tag were held")
	}
	ac.up.send(ac.conn, replyLifecycleEvent("r1", "response.completed"))
	ac.up.send(ac.conn, replyLifecycleEvent("r2", "response.created"))
	ac.up.send(ac.conn, map[string]any{"type": "response.event", "delegation_id": "r2", "event": map[string]any{
		"type": "response.output_text.delta", "delta": "[nod] Okay"}})
	if !caption("Okay") {
		t.Fatal("the words after a whole tag were held")
	}
}

// On a call without TTS (the upstream speaks itself, and is never told of tags) the caption still has any tag cut, and
// a declared one beats the rule there too.
func TestAvatarExpressionTagOnTheUpstreamCaption(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	uc, s := newUpCtlAvatarCall(t, testControls)
	uc.send(replyLifecycleEvent("r1", "response.created"))
	uc.send(map[string]any{"type": "session.output_transcript.delta", "delta": "[nod] "})
	uc.send(map[string]any{"type": "session.output_transcript.delta", "delta": "Wow, that was quick! "})
	f := uc.a.until(func(f map[string]any) bool { return f["type"] == "transcript" && f["role"] == "assistant" })
	if text, _ := f["text"].(string); text != "Wow, that was quick!" {
		t.Fatalf("caption %q", text)
	}
	uc.audio(3200)
	ops := slices.DeleteFunc(s.until(t, "open"), func(op fakeOp) bool { return op.kind == "key" })
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" nod" || ops[len(ops)-2].kind != "ctl" {
		t.Fatalf("before the stream: %v", got)
	}
}

// A session is told to tag its replies only on a call that negotiated the avatar whose TTS speaks its text output,
// text only, once an avatar session declared expressions: with those names, and with the tool's line or without it.
func TestAvatarExpressionTagsTold(t *testing.T) {
	names := slices.Clone(avatar2dExpressions)
	c := &conversation{pl: &Plugin{}}
	c.typed.Store(true)
	tts := prompts.VoiceInstructions{TTS: true}
	if got := c.expressionTags(tts, true); got != nil {
		t.Fatalf("before any avatar session declared: %v", got)
	}
	c.pl.avatarExpressions.Store(&names)
	if got := c.expressionTags(tts, true); !slices.Equal(got, avatar2dExpressions) {
		t.Fatalf("told %v", got)
	}
	for what, told := range map[string][]string{
		"without TTS":                   c.expressionTags(prompts.VoiceInstructions{}, true),
		"with audio output (refused)":   c.expressionTags(tts, false),
		"on a call without the avatar":  (&conversation{pl: c.pl}).expressionTags(tts, true),
		"on a meeting call (no avatar)": (&conversation{pl: c.pl, meeting: &meetingCall{}}).expressionTags(tts, true),
	} {
		if told != nil {
			t.Errorf("%s: told %v", what, told)
		}
	}

	// A call's woken session, once its avatar session declared expressions, is told them.
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, _, sessions := ctlAvatarCallSessions(t, avatarControls{expressions: avatar2dExpressions})
	ac.up.nextMatch("the first session's start", isStart)
	ac.a.send(map[string]any{"type": "hold", "on": true})
	ac.a.until(func(f map[string]any) bool { return f["type"] == "avatar" && f["state"] == avatarOff })
	ac.a.send(map[string]any{"type": "hold", "on": false})
	s2 := ac.fake.session(t)
	s2.ev.video(keyAU(), true, 0)
	<-sessions
	woken := instructionsOf(ac.up.nextMatch("the woken session's start", isStart))
	if !strings.Contains(woken, "such as [smile]: one of smile, thinking, blink, nod, tilt.") || !strings.Contains(woken, "avatar_expression") {
		t.Fatalf("the woken session's instructions:\n%s", woken)
	}
}
