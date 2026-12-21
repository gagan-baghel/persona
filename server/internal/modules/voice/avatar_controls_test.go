package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	lksdk "github.com/livekit/server-sdk-go/v2"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Avatar controls v1 (docs/assistant/voice.md 5.13 "Controls"): what a service declares, the expression each reply
// shows and when it goes, a look the user asks for, and a service that declares none or does not take them.

// ctlAvatarSession is an in-memory avatar session whose service declared ctl: each control message is an op "ctl" (its
// payload in pcm) in the session's order, answered by answer.
type ctlAvatarSession struct {
	*fakeAvatarSession
	ctl    avatarControls
	mu     sync.Mutex
	answer func(method string, body map[string]any) avatarCtlAnswer
}

func (s *ctlAvatarSession) controls() avatarControls { return s.ctl }

func (s *ctlAvatarSession) control(method string, payload []byte, answered func(avatarCtlAnswer)) error {
	var body map[string]any
	_ = json.Unmarshal(payload, &body)
	body["_method"] = method
	b, _ := json.Marshal(body)
	s.ops <- fakeOp{kind: "ctl", pcm: b, at: time.Now()}
	s.mu.Lock()
	answer := s.answer
	s.mu.Unlock()
	ans := avatarCtlAnswer{ok: true}
	if answer != nil {
		ans = answer(method, body)
	}
	go answered(ans)
	return nil
}

func (s *ctlAvatarSession) answers(f func(method string, body map[string]any) avatarCtlAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = f
}

// testControls is what the GPU avatar service of the contract declares.
var testControls = avatarControls{
	expressions: []string{"smile", "surprised", "thinking", "blink", "nod", "tilt", "eyes_wide"},
	looks:       []string{"base", "glasses", "bg_warm", "bg_sky", "ribbon_navy"},
	look:        "base",
}

// liveCtlAvatarCall is liveAvatarCall whose service declared ctl, on an upstream that takes function tools.
func liveCtlAvatarCall(t *testing.T, ctl avatarControls) (*avatarCall, *ctlAvatarSession) {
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
	return ac, s
}

// until reads the session's ops up to the first of kind, and returns them all (that one last).
func (s *ctlAvatarSession) until(t *testing.T, kind string) []fakeOp {
	t.Helper()
	var ops []fakeOp
	deadline := time.After(10 * time.Second)
	for {
		select {
		case op := <-s.ops:
			if ops = append(ops, op); op.kind == kind {
				return ops
			}
		case <-deadline:
			t.Fatalf("the avatar never got %s (got %d ops)", kind, len(ops))
		}
	}
}

// ctlOps are the control messages among ops, as "<method> <name or variant>".
func ctlOps(ops []fakeOp) []string {
	var out []string
	for _, op := range ops {
		if op.kind != "ctl" {
			continue
		}
		var body map[string]any
		_ = json.Unmarshal(op.pcm, &body)
		name, _ := body["name"].(string)
		if v, ok := body["variant"].(string); ok {
			name = v
		}
		out = append(out, body["_method"].(string)+" "+name)
	}
	return out
}

// logBuffer keeps what a plugin logs.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func logTo(pl *Plugin) *logBuffer {
	l := &logBuffer{}
	pl.logger.SetOutput(l)
	return l
}

// A declaration is taken as the contract says: version 1 only, names that are names, the session's look only when it
// is one of them; anything else declares nothing.
func TestAvatarControlsDeclaration(t *testing.T) {
	full := `{"version":1,"expressions":["smile","surprised","thinking","blink","nod","tilt","eyes_wide"],` +
		`"variants":[{"id":"base","label":"Default"},{"id":"glasses","label":"Glasses"}],"variant":"base"}`
	k := parseAvatarControls(json.RawMessage(full))
	if strings.Join(k.expressions, ",") != "smile,surprised,thinking,blink,nod,tilt,eyes_wide" ||
		strings.Join(k.looks, ",") != "base,glasses" || k.look != "base" || !k.switchable() {
		t.Fatalf("full: %+v", k)
	}
	k = parseAvatarControls(json.RawMessage(`{"version":1,"expressions":["Smile","smile","smile","x y","` +
		strings.Repeat("a", 33) + `"],"variants":[{"id":"base"},{"id":"-bad"},{"id":"bg_sky"}],"variant":"nope"}`))
	if strings.Join(k.expressions, ",") != "smile" || strings.Join(k.looks, ",") != "base,bg_sky" || k.look != "" {
		t.Fatalf("filtered: %+v", k)
	}
	for name, raw := range map[string]string{
		"absent":      ``,
		"version 2":   `{"version":2,"expressions":["smile"]}`,
		"no version":  `{"expressions":["smile"]}`,
		"not an obj":  `"smile"`,
		"wrong types": `{"version":1,"expressions":[1,2]}`,
	} {
		if k := parseAvatarControls(json.RawMessage(raw)); len(k.expressions)+len(k.looks) != 0 || k.switchable() {
			t.Errorf("%s: declares %+v", name, k)
		}
	}
	if (avatarControls{looks: []string{"base"}}).switchable() {
		t.Error("one look is something to switch between")
	}
}

// The generic dialect reads the controls from its start answer; LiveKit's example dispatcher's text answer, or a JSON
// answer without them, declares none.
func TestAvatarGenericDialectReadsControls(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	d := genericDialect{url: srv.URL + "/launch", client: avatarHTTP}
	answer = `{"session_id":"s-1","controls":{"version":1,"expressions":["smile","nod"],"variants":[{"id":"base"},{"id":"glasses"}],"variant":"glasses"}}`
	got, err := d.start(context.Background(), avatarStart{room: "r", sampleRate: 24000})
	if err != nil || got.session != "s-1" || strings.Join(got.ctl.expressions, ",") != "smile,nod" || got.ctl.look != "glasses" {
		t.Fatalf("start: %+v %v", got, err)
	}
	for _, a := range []string{"Avatar launched", `{"session_id":"s-2"}`} {
		answer = a
		got, err := d.start(context.Background(), avatarStart{room: "r", sampleRate: 24000})
		if err != nil || len(got.ctl.expressions)+len(got.ctl.looks) != 0 {
			t.Fatalf("%q: %+v %v", a, got, err)
		}
	}
}

// A control message goes with PerformRpc to the avatar participant without waiting for its answer, which is read as
// the contract says: the service's JSON, LiveKit's 1400 (unsupported), a timeout, any other failure.
func TestAvatarControlRPC(t *testing.T) {
	rpc := &fakeRPC{params: make(chan lksdk.PerformRpcParams, 1), answer: make(chan error, 1)}
	l := &lkLink{avatar: "persona-avatar-x", rpc: rpc}
	answered := make(chan avatarCtlAnswer, 1)
	began := time.Now()
	if err := l.control(avatarCtlExpression, []byte(`{"name":"smile"}`), func(a avatarCtlAnswer) { answered <- a }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 100*time.Millisecond {
		t.Fatalf("the control waited %v", took)
	}
	p := <-rpc.params
	if p.DestinationIdentity != l.avatar || p.Method != avatarCtlExpression || p.Payload != `{"name":"smile"}` ||
		p.ResponseTimeout == nil || *p.ResponseTimeout != avatarCtlMost {
		t.Fatalf("PerformRpc %+v", p)
	}
	rpc.answer <- lksdk.NewRpcError(lksdk.RpcUnsupportedMethod, "", nil)
	if a := <-answered; a.ok || a.err != avatarCtlUnsupported {
		t.Fatalf("1400: %+v", a)
	}
	if err := (&lkLink{avatar: "x"}).control(avatarCtlVariant, nil, func(avatarCtlAnswer) { t.Error("answered a message not sent") }); err == nil {
		t.Fatal("a session not in its room sent a control")
	}

	str := func(s string) *string { return &s }
	for _, c := range []struct {
		out  *string
		err  error
		want avatarCtlAnswer
	}{
		{str(`{"ok":true}`), nil, avatarCtlAnswer{ok: true}},
		{str(`{"ok":true,"variant":"glasses","poster":"\"abc\""}`), nil, avatarCtlAnswer{ok: true, poster: `"abc"`}},
		{str(`{"ok":false,"error":"unknown_expression"}`), nil, avatarCtlAnswer{err: "unknown_expression"}},
		{str(`{"ok":false,"error":"unknown_variant"}`), nil, avatarCtlAnswer{err: "unknown_variant"}},
		{str(`{"ok":false,"error":"Busy! at http://host"}`), nil, avatarCtlAnswer{err: "refused"}},
		{str(`not json`), nil, avatarCtlAnswer{err: "bad_answer"}},
		{nil, lksdk.NewRpcError(lksdk.RpcResponseTimeout, "", nil), avatarCtlAnswer{err: "timed out"}},
		{nil, lksdk.NewRpcError(lksdk.RpcRecipientDisconnected, "", nil), avatarCtlAnswer{err: "failed"}},
		{nil, lksdk.NewRpcError(lksdk.RpcUnsupportedMethod, "", nil), avatarCtlAnswer{err: avatarCtlUnsupported}},
	} {
		if got := avatarCtlAnswerOf(c.out, c.err, 0); got != c.want {
			t.Errorf("%v %v: %+v, want %+v", c.out, c.err, got, c.want)
		}
	}
}

// The expression a reply shows comes from its opening's tone, in the three languages, and only among the names the
// service declared (the first of a tone's that it has); a reply with no cue, or a service with none of them, shows none.
func TestAvatarExpressionChoice(t *testing.T) {
	all := testControls.expressions
	for _, c := range []struct {
		text, want string
	}{
		{"Haha, that's a good one!", "smile"},
		{"Thanks so much, that helps.", "smile"},
		{"Wow! That's a lot of tests.", "surprised"},
		{"Sure, I'll hand it over now.", "nod"},
		{"OK. Done.", "nod"},
		{"Hmm, let me think about that.", "thinking"},
		{"Maybe the cache is stale.", "thinking"},
		{"What should the new title be?", "tilt"},
		{"Sorry, that did not work.", ""},
		{"Unfortunately the build failed. Great news is the tests pass.", ""},
		{"The meeting is at three.", ""},
		{"Right now the agent is idle.", ""},
		{"", ""},
		{"哈哈，这个好玩。", "smile"},           // i18n-ignore: the model's words
		{"哇，居然这么快！", "surprised"},       // i18n-ignore: the model's words
		{"好的，我交给它。", "nod"},             // i18n-ignore: the model's words
		{"对，就是这个。", "nod"},              // i18n-ignore: the model's words
		{"对不起，我没听清。", ""},               // i18n-ignore: the model's words
		{"行程是明天早上九点。", ""},              // i18n-ignore: the model's words
		{"让我想想，可能是缓存的问题。", "thinking"},  // i18n-ignore: the model's words
		{"你想叫它什么？", "tilt"},             // i18n-ignore: the model's words
		{"ありがとうございます！", "smile"},        // i18n-ignore: the model's words
		{"えっ、本当ですか？", "surprised"},      // i18n-ignore: the model's words
		{"はい、わかりました。", "nod"},           // i18n-ignore: the model's words
		{"うーん、たぶんキャッシュです。", "thinking"}, // i18n-ignore: the model's words
		{"すみません、聞き取れませんでした。", ""},       // i18n-ignore: the model's words
	} {
		if got := avatarExpressionFor(c.text, all); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
	// Only the first sentence counts: a later laugh does not make the reply's opening smile.
	if got := avatarExpressionFor("The deploy is done. Haha, finally!", all); got != "" {
		t.Errorf("a later sentence chose %q", got)
	}
	// The first declared of a tone's names: a service without nod nods with a smile; one without surprised widens its
	// eyes; one with none of a tone's names shows nothing.
	for _, c := range []struct {
		text     string
		declared []string
		want     string
	}{
		{"Sure.", []string{"smile"}, "smile"},
		{"Wow!", []string{"eyes_wide", "smile"}, "eyes_wide"},
		{"Hmm.", []string{"smile", "nod"}, ""},
		{"What now?", []string{"thinking"}, "thinking"},
		{"Haha!", nil, ""},
	} {
		if got := avatarExpressionFor(c.text, c.declared); got != c.want {
			t.Errorf("%q with %v: %q, want %q", c.text, c.declared, got, c.want)
		}
	}
	for text, ready := range map[string]bool{"Sure": false, "Sure.": true, "好的，": false, "好的。": true,
		strings.Repeat("a", avatarLeadMost): true} {
		if avatarLeadReady(text) != ready {
			t.Errorf("%q ready %v", text, !ready)
		}
	}
}

// Each reply's expression goes to the avatar right before the reply's stream opens (so it lands on its first audio,
// and nothing of the reply waits for it), one per reply at most; a reply without a cue sends none.
func TestAvatarExpressionGoesRightBeforeItsReply(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := liveCtlAvatarCall(t, testControls)
	logs := logTo(ac.pl)

	ac.reply("r1", "Haha, that's great! It all passed.")
	ops := slices.DeleteFunc(s.until(t, "open"), func(op fakeOp) bool { return op.kind == "key" })
	if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" smile" || len(ops) < 2 || ops[len(ops)-2].kind != "ctl" {
		t.Fatalf("before the reply's stream: %v", got)
	}
	if slices.ContainsFunc(ops, func(op fakeOp) bool { return op.kind == "write" }) {
		t.Fatal("the reply's audio went before its stream opened")
	}
	more := s.until(t, "end")
	if got := ctlOps(more); len(got) != 0 {
		t.Fatalf("more controls within the reply: %v", got)
	}
	s.ev.started()
	s.ev.audio(opusPacket(1), 0, 20*time.Millisecond)
	s.ev.finished(time.Second, false)
	waitFor(t, "the reply's end", func() bool {
		c := ac.conv()
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.avatarSpeaking()
	})

	ac.reply("r2", "The meeting is at three.")
	if got := ctlOps(s.until(t, "end")); len(got) != 0 {
		t.Fatalf("a reply without a cue sent %v", got)
	}
	waitFor(t, "the control's log line", func() bool {
		return strings.Contains(logs.String(), "avatar ctl: persona.avatar.expression smile -> ok in ")
	})
	if l := logs.String(); strings.Contains(l, "Haha") || strings.Contains(l, "meeting") {
		t.Fatalf("the log has the reply's words: %s", l)
	}
}

// A service that declared no controls (or none at all: the plain session) is sent none, and the call is as before:
// its replies' streams go as they did, and no session declares change_look.
func TestAvatarControlsUndeclared(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := liveCtlAvatarCall(t, avatarControls{})
	ac.reply("r1", "Haha, wow, sure!")
	ops := s.until(t, "end")
	if got := ctlOps(ops); len(got) != 0 {
		t.Fatalf("controls sent to a service that declared none: %v", got)
	}
	c := ac.conv()
	c.mu.Lock()
	sent, tools := len(c.av.ctlSent), c.toolSet()
	c.mu.Unlock()
	if sent != 0 || slices.Contains(tools, lookTool) || ac.pl.knownLooks() != nil {
		t.Fatalf("%d controls queued, tools %v, looks %v", sent, tools, ac.pl.knownLooks())
	}

	// The plain in-memory session takes no controls at all: nothing is queued for it either.
	ac2, s2 := liveAvatarCall(t, 480*10)
	ac2.reply("r1", "Haha, wow, sure!")
	s2.next(t, "end")
	c2 := ac2.conv()
	c2.mu.Lock()
	defer c2.mu.Unlock()
	if len(c2.av.ctlSent) != 0 || slices.Contains(c2.toolSet(), lookTool) {
		t.Fatalf("%d controls queued for a session without controls", len(c2.av.ctlSent))
	}
}

// A service that answers RPC error 1400 is sent no more controls for the rest of that session (logged once); one that
// does not know a name drops that one message only. Either way the replies go on as before.
func TestAvatarControlsUnsupportedOrUnknown(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	for _, c := range []struct {
		name, err string
		more      bool // the next reply's expression is still sent
	}{
		{"unsupported", avatarCtlUnsupported, false},
		{"unknown name", "unknown_expression", true},
		{"busy", "busy", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ac, s := liveCtlAvatarCall(t, testControls)
			logs := logTo(ac.pl)
			s.answers(func(string, map[string]any) avatarCtlAnswer { return avatarCtlAnswer{err: c.err} })
			ac.reply("r1", "Wow, really fast!")
			ops := s.until(t, "end")
			if got := ctlOps(ops); len(got) != 1 || !slices.ContainsFunc(ops, func(op fakeOp) bool { return op.kind == "write" }) {
				t.Fatalf("first reply: controls %v, %d ops", got, len(ops))
			}
			conv := ac.conv()
			waitFor(t, "the answer", func() bool { return strings.Contains(logs.String(), "-> "+c.err+" in ") })
			s.ev.started()
			s.ev.audio(opusPacket(1), 0, 20*time.Millisecond)
			s.ev.finished(time.Second, false)
			waitFor(t, "the reply's end", func() bool {
				conv.mu.Lock()
				defer conv.mu.Unlock()
				return !conv.avatarSpeaking()
			})
			ac.reply("r2", "Sure, I'll do that.")
			ops = s.until(t, "end")
			if got := ctlOps(ops); (len(got) == 1) != c.more || !slices.ContainsFunc(ops, func(op fakeOp) bool { return op.kind == "write" }) {
				t.Fatalf("second reply: controls %v, %d ops", got, len(ops))
			}
			if n := strings.Count(logs.String(), "does not take controls (RPC error 1400)"); (n == 1) == c.more {
				t.Fatalf("logged that it takes no controls %d times", n)
			}
			// The look tool says why not once the session takes none.
			conv.mu.Lock()
			off := conv.av.ctlOff
			conv.mu.Unlock()
			if off == c.more {
				t.Fatalf("controls off: %v", off)
			}
		})
	}
}

// At most avatarCtlPerSecond control messages a second go to a session; past that they are dropped, not queued.
func TestAvatarControlsRate(t *testing.T) {
	ac, _ := liveCtlAvatarCall(t, testControls)
	c := ac.conv()
	c.mu.Lock()
	defer c.mu.Unlock()
	sent := 0
	for range avatarCtlPerSecond + 3 {
		if c.avatarControl(avatarCtlExpression, "blink", map[string]any{"name": "blink"}, nil) {
			sent++
		}
	}
	if sent != avatarCtlPerSecond {
		t.Fatalf("%d sent", sent)
	}
	if c.avatarControl(avatarCtlExpression, "wink", map[string]any{"name": "wink"}, nil) ||
		c.avatarControl(avatarCtlVariant, "hat", map[string]any{"variant": "hat"}, nil) {
		t.Fatal("an undeclared control was queued")
	}
}

// change_look is declared only on a call with the avatar whose service declared more than one look, with those looks
// as its variant's choices; the model's call switches the look at the avatar and is answered with what the avatar said.
func TestAvatarChangeLook(t *testing.T) {
	ac, s := liveCtlAvatarCall(t, testControls)
	logs := logTo(ac.pl)
	c := ac.conv()
	if got := ac.pl.knownLooks(); strings.Join(got, ",") != strings.Join(testControls.looks, ",") {
		t.Fatalf("looks known: %v", got)
	}
	c.mu.Lock()
	tools := c.toolSet()
	c.mu.Unlock()
	if !slices.Contains(tools, lookTool) || strings.Join(tools[:len(boundTools)], ",") != strings.Join(boundTools, ",") {
		t.Fatalf("tools %v", tools)
	}
	decl := lookDecl(toolDecls([]string{lookTool}, false, "en")[0], ac.pl.knownLooks())
	if !strings.Contains(string(decl.Parameters), `"enum":["base","glasses","bg_warm","bg_sky","ribbon_navy"]`) {
		t.Fatalf("declared %s", decl.Parameters)
	}

	call := func(dlg, args string) string {
		t.Helper()
		ac.up.send(ac.conn, map[string]any{"type": "session.delegation.created", "delegation": map[string]any{"id": dlg, "target": "client"}})
		ac.up.send(ac.conn, map[string]any{"type": "response.event", "delegation_id": dlg, "event": map[string]any{
			"type": "function_call", "call_id": "c-" + dlg, "name": lookTool, "arguments": args}})
		return content(ac.up.nextMatch(on(dlg)))
	}
	result := func(code string, looks []string) string {
		return prompts.RenderVoiceToolResult(prompts.VoiceToolResult{Lang: string(c.language()), Tool: lookTool, Code: code, Looks: looks})
	}

	s.answers(func(method string, body map[string]any) avatarCtlAnswer {
		return avatarCtlAnswer{ok: true, poster: `"abc"`}
	})
	if got := call("d1", `{"variant":"glasses"}`); !strings.Contains(got, result("", testControls.looks)) {
		t.Fatalf("ok: %q", got)
	}
	if got := ctlOps(s.until(t, "ctl")); strings.Join(got, "|") != avatarCtlVariant+" glasses" {
		t.Fatalf("sent %v", got)
	}
	// A look the service does not have is not sent; one it says it does not know is told as such.
	if got := call("d2", `{"variant":"top_hat"}`); !strings.Contains(got, result("unknown_look", testControls.looks)) {
		t.Fatalf("unknown look: %q", got)
	}
	s.answers(func(string, map[string]any) avatarCtlAnswer { return avatarCtlAnswer{err: "unknown_variant"} })
	if got := call("d3", `{"variant":"bg_sky"}`); !strings.Contains(got, result("unknown_look", testControls.looks)) {
		t.Fatalf("refused look: %q", got)
	}
	if got := ctlOps(s.until(t, "ctl")); strings.Join(got, "|") != avatarCtlVariant+" bg_sky" {
		t.Fatalf("sent %v", got)
	}
	s.answers(func(string, map[string]any) avatarCtlAnswer { return avatarCtlAnswer{err: avatarCtlUnsupported} })
	if got := call("d4", `{"variant":"bg_warm"}`); !strings.Contains(got, result("failed", testControls.looks)) {
		t.Fatalf("unsupported: %q", got)
	}
	if got := call("d5", `{"variant":"base"}`); !strings.Contains(got, result("unavailable", testControls.looks)) {
		t.Fatalf("after 1400: %q", got)
	}
	if got := call("d6", `{"variant":7}`); !strings.Contains(got, result("bad_args", testControls.looks)) {
		t.Fatalf("bad args: %q", got)
	}
	for _, want := range []string{"avatar ctl: persona.avatar.variant glasses -> ok in ", "avatar ctl: persona.avatar.variant bg_sky -> unknown_variant in ",
		"change_look glasses: ok", "change_look top_hat: unknown_look"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}

// Without the avatar, or when no session declared looks, no session declares change_look, and its instructions are
// a call's without it.
func TestAvatarLookToolOnlyWithLooks(t *testing.T) {
	pl := &Plugin{}
	c := &conversation{pl: pl, version: 2}
	if got := c.withLookTool(boundTools); slices.Contains(got, lookTool) {
		t.Fatalf("no avatar: %v", got)
	}
	c.typed.Store(true)
	if got := c.withLookTool(boundTools); slices.Contains(got, lookTool) {
		t.Fatalf("no looks known: %v", got)
	}
	one := []string{"base"}
	pl.avatarLooks.Store(&one)
	if got := c.withLookTool(boundTools); slices.Contains(got, lookTool) {
		t.Fatalf("one look: %v", got)
	}
	two := []string{"base", "glasses"}
	pl.avatarLooks.Store(&two)
	if got := c.withLookTool(boundTools); !slices.Contains(got, lookTool) || len(boundTools) != 9 {
		t.Fatalf("two looks: %v (bound tools %v)", got, boundTools)
	}
}

// newUpCtlAvatarCall is newUpAvatarCall (a call without TTS, the upstream's own audio) whose avatar service declared
// ctl, made live.
func newUpCtlAvatarCall(t *testing.T, ctl avatarControls) (*upCall, *ctlAvatarSession) {
	t.Helper()
	conns := make(chan *websocket.Conn, 4)
	up := newFakeUpstream(t, func(u *fakeUpstream, c *websocket.Conn, f map[string]any) {
		if f["type"] == "session.start" {
			u.send(c, map[string]any{"type": "session.started", "session": map[string]any{}})
			conns <- c
		}
	})
	cfg := liveProvider(up)
	withAvatar(&cfg)
	pl := testPlugin(t, cfg, agentHub(t).server(t))
	fake := newFakeAvatar()
	sessions := make(chan *ctlAvatarSession, 4)
	fake.wrap = func(s *fakeAvatarSession) avatarLink {
		cs := &ctlAvatarSession{fakeAvatarSession: s, ctl: ctl}
		sessions <- cs
		return cs
	}
	fake.attach(pl)
	uc := &upCall{up: up, pl: pl, fake: fake}
	uc.a = dialApp(t, pl, boundStart("a1", avatarStartMore))
	uc.ready = uc.a.until(ofType("ready"))
	select {
	case uc.conn = <-conns:
	case <-time.After(10 * time.Second):
		t.Fatal("no upstream session")
	}
	uc.live(t)
	return uc, <-sessions
}

// On a call without TTS the expression comes from the upstream's caption of the reply: when its first sentence came
// before the reply's first audio it goes right before the reply's stream; when the audio came first, as soon as the
// sentence does, onto the reply already streaming; once per reply.
func TestAvatarExpressionFromTheUpstreamCaption(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	caption := func(uc *upCall, text string) {
		uc.send(map[string]any{"type": "session.output_transcript.delta", "delta": text})
		uc.a.until(func(f map[string]any) bool { return f["type"] == "transcript" && f["role"] == "assistant" }) // read in order
	}
	t.Run("caption first", func(t *testing.T) {
		uc, s := newUpCtlAvatarCall(t, testControls)
		uc.send(replyLifecycleEvent("r1", "response.created"))
		caption(uc, "Wow, that was quick! ")
		uc.audio(3200)
		ops := slices.DeleteFunc(s.until(t, "open"), func(op fakeOp) bool { return op.kind == "key" })
		if got := ctlOps(ops); strings.Join(got, "|") != avatarCtlExpression+" surprised" || ops[len(ops)-2].kind != "ctl" {
			t.Fatalf("before the stream: %v", got)
		}
	})
	t.Run("audio first", func(t *testing.T) {
		uc, s := newUpCtlAvatarCall(t, testControls)
		uc.send(replyLifecycleEvent("r1", "response.created"))
		uc.audio(3200)
		if got := ctlOps(s.until(t, "open")); len(got) != 0 {
			t.Fatalf("chosen before any caption: %v", got)
		}
		caption(uc, "Sure")
		s.none(t, "ctl", 150*time.Millisecond) // half a sentence: not yet
		caption(uc, ", I can do that. Haha!")
		if got := ctlOps(s.until(t, "ctl")); strings.Join(got, "|") != avatarCtlExpression+" nod" {
			t.Fatalf("sent %v", got)
		}
		caption(uc, " Wow!")
		s.none(t, "ctl", 150*time.Millisecond) // one per reply
	})
	t.Run("no controls declared", func(t *testing.T) {
		uc, s := newUpCtlAvatarCall(t, avatarControls{looks: []string{"base", "glasses"}})
		uc.send(replyLifecycleEvent("r1", "response.created"))
		caption(uc, "Wow, that was quick! ")
		uc.audio(3200)
		if got := ctlOps(s.until(t, "open")); len(got) != 0 {
			t.Fatalf("an expression to a service that declared none: %v", got)
		}
	})
}
