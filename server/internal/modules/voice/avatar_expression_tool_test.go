package voice

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The avatar_expression tool (docs/assistant/voice.md 5.13 "Controls", "Expressions on request"): declared only on a
// call with the avatar whose service declared expressions, with those names as its choices; the model's call sends the
// expression at once on the session's sender, in order with the replies, within the per-second limit, and is answered
// without waiting for the avatar.

// avatar2dExpressions is what the CPU 2D avatar service's pack declares.
var avatar2dExpressions = []string{"smile", "thinking", "blink", "nod", "tilt"}

// ctlAvatarCallSessions is liveCtlAvatarCall that also hands over the sessions dialed after the first (a wake's).
func ctlAvatarCallSessions(t *testing.T, ctl avatarControls) (*avatarCall, *ctlAvatarSession, chan *ctlAvatarSession) {
	t.Helper()
	fake := newFakeAvatar()
	sessions := make(chan *ctlAvatarSession, 4)
	fake.wrap = func(s *fakeAvatarSession) avatarLink {
		cs := &ctlAvatarSession{fakeAvatarSession: s, ctl: ctl}
		sessions <- cs
		return cs
	}
	ac := newAvatarCallWith(t, true, true, 480*10, fake, func(c *Config) { c.Providers[0].Tools = new(true) })
	ac.a.until(ofType("ready"))
	fake.session(t)
	s := <-sessions
	s.ev.video(keyAU(), true, 0)
	for {
		if f := ac.frame(); f["type"] == "avatar" && f["state"] == avatarLive {
			break
		}
	}
	return ac, s, sessions
}

// callExpression has the model call avatar_expression with args in delegation dlg, and returns what it is answered.
func callExpression(ac *avatarCall, dlg, args string) string {
	ac.t.Helper()
	ac.up.send(ac.conn, map[string]any{"type": "session.delegation.created", "delegation": map[string]any{"id": dlg, "target": "client"}})
	ac.up.send(ac.conn, map[string]any{"type": "response.event", "delegation_id": dlg, "event": map[string]any{
		"type": "function_call", "call_id": "c-" + dlg, "name": expressionTool, "arguments": args}})
	return content(ac.up.nextMatch(on(dlg)))
}

// expressionResult is what the model is told for code, on call c.
func expressionResult(c *conversation, code string, names []string) string {
	return prompts.RenderVoiceToolResult(prompts.VoiceToolResult{Lang: string(c.language()), Tool: expressionTool, Code: code,
		Expressions: names})
}

// startedTools are the tools a session.start declares, by name, with their parameters.
func startedTools(f map[string]any) map[string]string {
	out := map[string]string{}
	sess, _ := f["session"].(map[string]any)
	tools, _ := sess["tools"].([]any)
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		name, _ := tool["name"].(string)
		b, _ := json.Marshal(tool["parameters"])
		out[name] = string(b)
	}
	return out
}

// drainOps are the session's ops that come within d.
func drainOps(s *ctlAvatarSession, d time.Duration) []fakeOp {
	var ops []fakeOp
	deadline := time.After(d)
	for {
		select {
		case op := <-s.ops:
			ops = append(ops, op)
		case <-deadline:
			return ops
		}
	}
}

// Declared or not: only on a call that negotiated the avatar while the service's last session declared expressions,
// after change_look when both are; never on a call without the avatar or one whose service declared none.
func TestAvatarExpressionToolOnlyWithExpressions(t *testing.T) {
	pl := &Plugin{}
	c := &conversation{pl: pl, version: 2}
	if got := c.withExpressionTool(boundTools); slices.Contains(got, expressionTool) {
		t.Fatalf("no avatar: %v", got)
	}
	c.typed.Store(true)
	if got := c.withExpressionTool(boundTools); slices.Contains(got, expressionTool) {
		t.Fatalf("no expressions known: %v", got)
	}
	none := []string{}
	pl.avatarExpressions.Store(&none)
	if got := c.withExpressionTool(boundTools); slices.Contains(got, expressionTool) {
		t.Fatalf("none declared: %v", got)
	}
	pl.avatarExpressions.Store(&avatar2dExpressions)
	if got := c.withExpressionTool(boundTools); !slices.Contains(got, expressionTool) || len(boundTools) != 9 {
		t.Fatalf("declared: %v (bound tools %v)", got, boundTools)
	}
	two := []string{"base", "glasses"}
	pl.avatarLooks.Store(&two)
	if got := c.withExpressionTool(c.withLookTool(boundTools)); strings.Join(got, ",") != strings.Join(append(slices.Clone(boundTools), lookTool, expressionTool), ",") {
		t.Fatalf("with looks: %v", got)
	}
	untyped := &conversation{pl: pl, version: 2}
	if got := untyped.withExpressionTool(boundTools); slices.Contains(got, expressionTool) {
		t.Fatalf("a call without the avatar on a plugin that knows expressions: %v", got)
	}

	// A call whose service declared none (only looks, or nothing): no session declares it, and the plugin knows none.
	for name, ctl := range map[string]avatarControls{"looks only": {looks: []string{"base", "glasses"}}, "nothing": {}} {
		t.Run(name, func(t *testing.T) {
			ac, _ := liveCtlAvatarCall(t, ctl)
			c := ac.conv()
			c.mu.Lock()
			tools := c.toolSet()
			c.mu.Unlock()
			if slices.Contains(tools, expressionTool) || ac.pl.knownExpressions() != nil {
				t.Fatalf("tools %v, expressions %v", tools, ac.pl.knownExpressions())
			}
		})
	}
}

// The tool's choices are the names the avatar's session declared, and the instructions of a session that declares it
// say an expression the user asks for is that tool's. (A call's first upstream session starts beside its avatar
// session, nearly always before that one's answer, so it is the next upstream session that declares what the avatar's
// declared: here a wake's.)
func TestAvatarExpressionToolDeclaredWithTheSessionsNames(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, _, sessions := ctlAvatarCallSessions(t, avatarControls{expressions: avatar2dExpressions})
	ac.up.nextMatch("the first session's start", isStart)
	if got := ac.pl.knownExpressions(); strings.Join(got, ",") != strings.Join(avatar2dExpressions, ",") {
		t.Fatalf("expressions known: %v", got)
	}
	decl := expressionDecl(toolDecls([]string{expressionTool}, false, "en")[0], ac.pl.knownExpressions())
	if !strings.Contains(string(decl.Parameters), `"enum":["smile","thinking","blink","nod","tilt"]`) {
		t.Fatalf("declared %s", decl.Parameters)
	}
	if d := toolDecls([]string{expressionTool}, false, "en")[0]; d.Name != expressionTool || strings.Contains(string(d.Parameters), "enum") ||
		!strings.Contains(d.Description, "explicitly asks") || !strings.Contains(d.Description, "never call it for your own replies") {
		t.Fatalf("the plain declaration: %+v", d)
	}

	// A wake: the woken upstream session declares it, with the names the avatar's session declared as its choices, and
	// is told it can show an expression when asked.
	ac.a.send(map[string]any{"type": "hold", "on": true})
	ac.a.until(func(f map[string]any) bool { return f["type"] == "avatar" && f["state"] == avatarOff })
	ac.a.send(map[string]any{"type": "hold", "on": false})
	s2 := ac.fake.session(t)
	s2.ev.video(keyAU(), true, 0)
	<-sessions
	woken := ac.up.nextMatch("the woken session's start", isStart)
	tools := startedTools(woken)
	if got, ok := tools[expressionTool]; !ok || !strings.Contains(got, `"enum":["smile","thinking","blink","nod","tilt"]`) {
		t.Fatalf("the woken session declared %v", tools)
	}
	if _, ok := tools[lookTool]; ok {
		t.Fatalf("change_look declared for a service without looks: %v", tools)
	}
	sess, _ := woken["session"].(map[string]any)
	if instr, _ := sess["instructions"].(string); !strings.Contains(instr, "avatar_expression") {
		t.Fatalf("the woken session's instructions do not name the tool:\n%s", instr)
	}
}

// The model's call: a declared name goes at once on the session's sender and is answered at once, whatever the avatar
// answers and before it does; a name the session did not declare, or no name, is refused and not sent; past the
// per-second limit nothing is sent and the model is told; a session that takes no controls is unavailable.
func TestAvatarExpressionToolCall(t *testing.T) {
	ac, s := liveCtlAvatarCall(t, testControls)
	logs := logTo(ac.pl)
	c := ac.conv()

	// Answered before the avatar answers: the avatar holds its answer until after the model was told.
	release := make(chan struct{})
	s.answers(func(string, map[string]any) avatarCtlAnswer { <-release; return avatarCtlAnswer{err: "busy"} })
	if got := callExpression(ac, "d1", `{"name":"smile"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent: %q", got)
	}
	if got := ctlOps(s.until(t, "ctl")); strings.Join(got, "|") != avatarCtlExpression+" smile" {
		t.Fatalf("sent %v", got)
	}
	close(release)
	waitFor(t, "the avatar's answer in the log", func() bool {
		return strings.Contains(logs.String(), "avatar ctl: persona.avatar.expression smile -> busy in ")
	})
	s.answers(nil)

	// Not declared, or not a name: refused, nothing sent.
	if got := callExpression(ac, "d2", `{"name":"wink"}`); got != expressionResult(c, "unknown_expression", testControls.expressions) {
		t.Fatalf("unknown: %q", got)
	}
	for i, args := range []string{`{"name":7}`, `{"name":"Smile!"}`, `{}`, `not json`} {
		if got := callExpression(ac, "d3"+string(rune('a'+i)), args); got != expressionResult(c, "bad_args", testControls.expressions) {
			t.Fatalf("%s: %q", args, got)
		}
	}
	s.none(t, "ctl", 150*time.Millisecond)

	// The per-second limit: the session's last second is full, so nothing more goes.
	c.mu.Lock()
	blinks := 0
	for len(c.av.ctlSent) < avatarCtlPerSecond {
		if !c.avatarControl(avatarCtlExpression, "blink", map[string]any{"name": "blink"}, nil) {
			break
		}
		blinks++
	}
	full := len(c.av.ctlSent)
	c.mu.Unlock()
	if full != avatarCtlPerSecond || blinks == 0 {
		t.Fatalf("%d in the last second, %d blinks", full, blinks)
	}
	if got := callExpression(ac, "d4", `{"name":"nod"}`); got != expressionResult(c, "failed", testControls.expressions) {
		t.Fatalf("past the limit: %q", got)
	}
	waitFor(t, "the drop's log line, and the answers to what went", func() bool {
		l := logs.String()
		return strings.Contains(l, "avatar ctl: persona.avatar.expression nod -> dropped (10 in the last second)") &&
			strings.Count(l, "avatar ctl: persona.avatar.expression blink -> ok in ") == blinks
	})
	if got := ctlOps(drainOps(s, 150*time.Millisecond)); len(got) != blinks || slices.Contains(got, avatarCtlExpression+" nod") {
		t.Fatalf("sent %v", got)
	}

	// A service that answers RPC error 1400 takes no more: the model is told it cannot now.
	c.mu.Lock()
	c.av.ctlSent = nil
	c.mu.Unlock()
	s.answers(func(string, map[string]any) avatarCtlAnswer { return avatarCtlAnswer{err: avatarCtlUnsupported} })
	if got := callExpression(ac, "d5", `{"name":"tilt"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent before the 1400: %q", got)
	}
	waitFor(t, "controls off", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.av.ctlOff
	})
	if got := callExpression(ac, "d6", `{"name":"smile"}`); got != expressionResult(c, "unavailable", testControls.expressions) {
		t.Fatalf("after 1400: %q", got)
	}
	for _, want := range []string{"call c-d1: avatar_expression smile: sent", "call c-d2: avatar_expression wink: unknown_expression",
		"call c-d3a: avatar_expression -: bad_args", "call c-d4: avatar_expression nod: failed", "call c-d6: avatar_expression smile: unavailable"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}

// On a call whose service declared no expressions the model's call (a session that declared the tool from an earlier
// character) is answered unavailable, and nothing is sent.
func TestAvatarExpressionToolWithoutExpressions(t *testing.T) {
	ac, s := liveCtlAvatarCall(t, avatarControls{looks: []string{"base", "glasses"}})
	c := ac.conv()
	if got := callExpression(ac, "d1", `{"name":"smile"}`); got != expressionResult(c, "unavailable", nil) {
		t.Fatalf("no expressions: %q", got)
	}
	s.none(t, "ctl", 150*time.Millisecond)
}

// The asked-for expression goes on the session's sender in order with the replies: before a reply queued after it,
// after one queued before it; the reply that answers the request does not replace it with the rule's own expression,
// and once the hold is past the rule chooses again.
func TestAvatarExpressionToolInOrderWithReplies(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := liveCtlAvatarCall(t, testControls)
	c := ac.conv()
	speaking := func() {
		t.Helper()
		s.ev.started()
		s.ev.audio(opusPacket(1), 0, 20*time.Millisecond)
		s.ev.finished(time.Second, false)
		waitFor(t, "the reply's end", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return !c.avatarSpeaking()
		})
	}

	// The request, then the reply that answers it ("Sure", which the rule nods to): the asked-for smile goes first,
	// right away, and the reply shows no expression of the rule's over it.
	if got := callExpression(ac, "d1", `{"name":"smile"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent: %q", got)
	}
	ac.reply("r1", "Sure, here you go!")
	ops := slices.DeleteFunc(s.until(t, "end"), func(op fakeOp) bool { return op.kind == "key" })
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" smile" || ops[0].kind != "ctl" {
		t.Fatalf("the request and its answer: %v (first op %s)", got, ops[0].kind)
	}
	speaking()

	// A reply queued before the request: the asked-for expression goes after its stream, as the session's sender has
	// them, and lands where that speech has reached at the avatar. The sender is held (the avatar holds its answer to
	// a blink, which the sender sends before the reply), so the reply's stream is all queued before the request comes.
	setVar(t, &avatarAskedHold, 0)
	release := make(chan struct{})
	s.answers(func(string, map[string]any) avatarCtlAnswer { <-release; return avatarCtlAnswer{ok: true} })
	if got := callExpression(ac, "d2", `{"name":"blink"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent: %q", got)
	}
	s.until(t, "ctl") // the sender holds here
	ac.reply("r2", "The meeting is at three.")
	waitFor(t, "the reply's stream queued behind the held sender", func() bool {
		c.mu.Lock()
		snd := c.av.send
		c.mu.Unlock()
		snd.mu.Lock()
		defer snd.mu.Unlock()
		return slices.ContainsFunc(snd.ops, func(op avatarOp) bool { return op.kind == opOpen }) &&
			slices.ContainsFunc(snd.ops, func(op avatarOp) bool { return op.kind == opEnd })
	})
	if got := callExpression(ac, "d3", `{"name":"nod"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent: %q", got)
	}
	close(release)
	s.answers(nil)
	ops = s.until(t, "ctl")
	var kinds []string
	for _, op := range slices.DeleteFunc(ops, func(op fakeOp) bool { return op.kind == "key" || op.kind == "write" }) {
		kinds = append(kinds, op.kind)
	}
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" nod" || strings.Join(kinds, ",") != "open,end,ctl" {
		t.Fatalf("the request after a queued reply: %v (%v)", kinds, got)
	}
	speaking()

	// Past the hold, the rule's expression is the reply's again: the asked one first, then the reply's own, then its
	// stream.
	if got := callExpression(ac, "d4", `{"name":"tilt"}`); got != expressionResult(c, "", testControls.expressions) {
		t.Fatalf("sent: %q", got)
	}
	ac.reply("r3", "Haha, that's great!")
	ops = slices.DeleteFunc(s.until(t, "open"), func(op fakeOp) bool { return op.kind == "key" })
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" tilt|"+avatarCtlExpression+" smile" {
		t.Fatalf("after the hold: %v", got)
	}
}
