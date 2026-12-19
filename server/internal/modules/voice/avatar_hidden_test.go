package voice

import (
	"testing"
	"time"
)

// The avatar the app does not show (docs/assistant/voice.md 5.13 "Shown or not"): while the app's last avatar_view
// says off, replies are voice straight to the app and the call keeps no avatar session; the app is told the avatar is
// starting, never off, so that it says when it shows it again; shown again, a new session speaks from the first reply
// after it is live. With no avatar_view at all the call is what it always was.

// spokenAsVoice has the upstream say text as reply id and waits for it as voice: its reply start, typed PCM, its end.
// The avatar session s (nil: none) gets none of it. It returns the avatar frames the app got meanwhile.
func (ac *avatarCall) spokenAsVoice(t *testing.T, id, text string, s *fakeAvatarSession) []map[string]any {
	t.Helper()
	var avatars []map[string]any
	reply := func(state string) func(map[string]any) bool {
		return func(f map[string]any) bool {
			if f["type"] == "avatar" {
				avatars = append(avatars, f)
			}
			return f["type"] == "reply" && f["state"] == state
		}
	}
	ac.reply(id, text)
	ac.a.until(reply(replyStart))
	if b := ac.binary(); b[0] != avatarFramePCM || len(b) != 1+960 {
		t.Fatalf("frame % x… (%d bytes), want voice", b[:min(len(b), 4)], len(b))
	}
	ac.a.until(reply(replyEnd))
	for len(ac.a.audio) > 0 {
		if b := <-ac.a.audio; b[0] != avatarFramePCM {
			t.Fatalf("frame %#x in a reply spoken as voice", b[0])
		}
	}
	if s != nil {
		s.none(t, "open", 100*time.Millisecond)
	}
	return avatars
}

// neverOff: none of the avatar frames says off (the apps would stop asking for the avatar).
func neverOff(t *testing.T, avatars []map[string]any) {
	t.Helper()
	for _, f := range avatars {
		if f["state"] == avatarOff {
			t.Fatalf("the app was told the avatar is off: %v", f)
		}
	}
}

// viewTaken waits until the call has read the app's avatar_view on (or off).
func (ac *avatarCall) viewTaken(t *testing.T, on bool) {
	t.Helper()
	c := ac.conv()
	waitFor(t, "the call to read avatar_view", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.av.viewSaid && c.av.view == on
	})
}

// noSession: the call keeps no avatar session and dials none, and says the avatar is starting.
func (ac *avatarCall) noSession(t *testing.T) {
	t.Helper()
	c := ac.conv()
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.av; a.send != nil || a.link != nil || a.dialing || a.cancel != nil || a.state != avatarStarting {
		t.Fatalf("the avatar the app does not show: session %v, dialing %v, state %s", a.send != nil, a.dialing, a.state)
	}
}

// A call whose app says it does not show the avatar before any reply (the web's first avatar_view, right after
// ready: Show avatar off, reduced motion, the call page hidden) speaks every reply as voice and drops the session it
// began dialing at the start, whether that dial is still under way (cancelled), done, or live; the app is never told
// off.
func TestAvatarHiddenFromTheStart(t *testing.T) {
	t.Run("while the session is dialed", func(t *testing.T) {
		fake := newFakeAvatar()
		fake.block = make(chan struct{}) // the dial waits until its context ends
		ac := newAvatarCall(t, true, true, 480*10, fake)
		ready := ac.a.until(ofType("ready"))
		if av, _ := ready["avatar"].(map[string]any); av["state"] != avatarStarting {
			t.Fatalf("ready.avatar %v", av)
		}
		waitFor(t, "the dial begun at the start", func() bool { return fake.dialCount() == 1 })
		ac.a.send(avatarView(false))
		waitFor(t, "the dial cancelled", func() bool { return fake.cancelledCount() == 1 })
		fake.joined(t)
		ac.noSession(t)
		neverOff(t, ac.spokenAsVoice(t, "r1", "Plain voice.", nil))
		neverOff(t, ac.spokenAsVoice(t, "r2", "And again.", nil))
		if n := fake.dialCount(); n != 1 {
			t.Fatalf("%d dials", n)
		}
	})
	t.Run("once the session is up, before it is live", func(t *testing.T) {
		fake := newFakeAvatar()
		ac := newAvatarCall(t, true, true, 480*10, fake)
		ac.a.until(ofType("ready"))
		s := fake.session(t)
		ac.a.send(avatarView(false))
		s.next(t, "close")
		ac.noSession(t)
		s.ev.video(keyAU(), true, 0) // the closed session's: nothing
		neverOff(t, ac.spokenAsVoice(t, "r1", "Plain voice.", s))
		if n := fake.dialCount(); n != 1 {
			t.Fatalf("%d dials", n)
		}
	})
	t.Run("live", func(t *testing.T) {
		ac, s := liveAvatarCall(t, 480*10)
		logs := captureLog(t, ac.pl)
		ac.a.send(avatarView(false))
		ac.a.until(avatarIn(avatarStarting, ""))
		s.next(t, "close")
		logs.wait("avatar: session 1 ended: the app does not show the avatar; voice from now on")
		ac.noSession(t)
		neverOff(t, ac.spokenAsVoice(t, "r1", "Plain voice.", s))
	})
}

// A call that shows the avatar from the start is unchanged: its session is dialed at the start, beside the upstream's
// (here before the upstream's session has started, so before ready), and its replies are the avatar's.
func TestAvatarShownFromTheStart(t *testing.T) {
	t.Run("dialed beside the upstream", func(t *testing.T) {
		up := newSessionsUp(t, false, nil)
		release := up.slowStart(t, 0)
		cfg := Config{Providers: []Provider{{ID: "rt", URL: up.url(), Dialect: DialectRealtime, Models: []string{"m1"}, Tools: new(false)}}}
		withAvatar(&cfg)
		pl := testPlugin(t, cfg, agentHub(t).server(t))
		fake := newFakeAvatar()
		fake.attach(pl)
		a := dialApp(t, pl, boundStart("a1", avatarStartMore))
		fake.session(t)
		a.mu.Lock()
		early := a.types["ready"]
		a.mu.Unlock()
		if early {
			t.Fatal("the avatar was dialed after ready")
		}
		release()
		a.until(ofType("ready"))
	})
	t.Run("its replies are the avatar's", func(t *testing.T) {
		setVar(t, &avatarDrain, 50*time.Millisecond)
		ac, s := liveAvatarCall(t, 480*10)
		ac.a.send(avatarView(true))
		ac.pushed(t, s, "r1", "Hello there.")
		s.ev.started()
		ac.replyFrame(t, replyStart)
		if gen := ac.relayOne(t, s, 0); gen != 1 {
			t.Fatalf("gen %d", gen)
		}
		s.ev.finished(20*time.Millisecond, false)
		ac.replyFrame(t, replyEnd)
		ac.noBinary(100 * time.Millisecond) // no voice beside it
		s.none(t, "close", 100*time.Millisecond)
	})
}

// With no avatar_view at all (the iPhone app sends none until it shows the video, so a call it starts with Show Avatar
// off or Reduce Motion says nothing), the call is what it always was: the avatar speaks and its session stays.
func TestAvatarNeverToldUnchanged(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := liveAvatarCall(t, 480*10)
	for i, id := range []string{"r1", "r2"} {
		ac.pushed(t, s, id, "Hello there.")
		s.ev.started()
		ac.replyFrame(t, replyStart)
		if gen := ac.relayOne(t, s, time.Duration(i)*time.Second); gen != uint32(i+1) {
			t.Fatalf("reply %s: gen %d", id, gen)
		}
		s.ev.finished(20*time.Millisecond, false)
		ac.replyFrame(t, replyEnd)
	}
	s.none(t, "close", 100*time.Millisecond)
}

// The app stops showing the avatar mid-call: the next reply is voice and the session ends. A reply the avatar is
// speaking then finishes there, with one begun meanwhile queued behind it as before (voice sent now would reach the
// app ahead of the avatar's audio still to come); the session ends once the avatar is quiet.
func TestAvatarHiddenMidCall(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	t.Run("quiet", func(t *testing.T) {
		ac, s := liveAvatarCall(t, 480*10)
		ac.a.send(avatarView(true))
		ac.a.send(avatarView(false))
		ac.a.until(avatarIn(avatarStarting, ""))
		s.next(t, "close")
		neverOff(t, ac.spokenAsVoice(t, "r1", "Voice now.", s))
	})
	t.Run("speaking", func(t *testing.T) {
		ac, s := liveAvatarCall(t, 480*10)
		ac.a.send(avatarView(true))
		ac.pushed(t, s, "r1", "A reply under way.")
		s.ev.started()
		ac.replyFrame(t, replyStart)
		ac.relayOne(t, s, 0)
		ac.a.send(avatarView(false))
		ac.viewTaken(t, false)
		ac.reply("r2", "Begun meanwhile.")
		if op, _ := s.next(t, "open"); op.stream != 2 {
			t.Fatalf("the reply begun meanwhile went to stream %d", op.stream)
		}
		if gen := ac.relayOne(t, s, 20*time.Millisecond); gen != 1 {
			t.Fatalf("the reply under way: gen %d", gen)
		}
		s.ev.finished(40*time.Millisecond, false)
		ac.replyFrame(t, replyEnd)
		s.ev.started()
		ac.replyFrame(t, replyStart)
		if gen := ac.relayOne(t, s, time.Second); gen != 2 {
			t.Fatalf("the queued reply: gen %d", gen)
		}
		ac.noBinary(50 * time.Millisecond) // nothing of it as voice
		s.ev.finished(20*time.Millisecond, false)
		ac.replyFrame(t, replyEnd)
		s.next(t, "close")
		ac.a.until(avatarIn(avatarStarting, ""))
		neverOff(t, ac.spokenAsVoice(t, "r3", "Voice now.", s))
	})
	t.Run("without TTS", func(t *testing.T) {
		uc := newUpAvatarCall(t, true, true)
		s := uc.live(t)
		uc.a.send(avatarView(true))
		uc.a.send(avatarView(false))
		uc.a.until(avatarIn(avatarStarting, ""))
		s.next(t, "close")
		uc.send(replyLifecycleEvent("r1", "response.created"))
		if f := uc.a.within(5*time.Second, "reply"); f == nil || f["state"] != replyStart {
			t.Fatalf("got %v, want a reply start", f)
		}
		uc.audio(3200)
		uc.pcm(t, 3200)
		uc.send(replyLifecycleEvent("r1", "response.completed"))
		if f := uc.a.within(5*time.Second, "reply"); f == nil || f["state"] != replyEnd {
			t.Fatalf("got %v, want the reply's end", f)
		}
		s.none(t, "open", 100*time.Millisecond)
	})
}

// The app shows the avatar again: a new session is dialed, the replies before it is live are voice, and the first one
// after is the avatar's.
func TestAvatarShownAgainMidCall(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	ac, s := liveAvatarCall(t, 480*10)
	ac.a.send(avatarView(false))
	ac.a.until(avatarIn(avatarStarting, ""))
	s.next(t, "close")
	neverOff(t, ac.spokenAsVoice(t, "r1", "Voice while hidden.", s))

	logs := captureLog(t, ac.pl)
	ac.a.send(avatarView(true))
	s2 := ac.fake.session(t)
	logs.wait("avatar: the app shows the avatar again: a new session")
	if n := ac.fake.dialCount(); n != 2 {
		t.Fatalf("%d dials, want 2", n)
	}
	neverOff(t, ac.spokenAsVoice(t, "r2", "Not live yet.", s2))
	s2.ev.video(keyAU(), true, 0)
	ac.a.until(avatarIn(avatarLive, ""))
	ac.pushed(t, s2, "r3", "On the avatar again.")
	s2.ev.started()
	ac.replyFrame(t, replyStart)
	if gen := ac.relayOne(t, s2, 0); gen != 1 {
		t.Fatalf("gen %d", gen)
	}
	s2.ev.finished(20*time.Millisecond, false)
	ac.replyFrame(t, replyEnd)
	s.none(t, "open", 50*time.Millisecond) // the first session stays closed
}

// A pause while the app does not show the avatar: the wake dials nothing and tells the app the avatar is starting (not
// off, so that the app says when it shows it), and an off the app sends while the avatar is off keeps what it said
// before; shown again, a session is dialed.
func TestAvatarHiddenAcrossAPause(t *testing.T) {
	uc := newUpAvatarCall(t, true, true)
	s := uc.live(t)
	uc.a.send(avatarView(true))
	uc.a.send(avatarView(false))
	uc.a.until(avatarIn(avatarStarting, ""))
	s.next(t, "close")
	uc.a.send(hold(true))
	uc.a.until(avatarIn(avatarOff, avatarPaused))
	uc.a.send(avatarView(false)) // as the apps do for an avatar that is off: it says nothing new
	uc.a.send(hold(false))
	uc.a.until(avatarIn(avatarStarting, ""))
	uc.a.until(linkIn(linkLive))
	if n := uc.fake.dialCount(); n != 1 {
		t.Fatalf("%d dials after the wake, want 1", n)
	}
	uc.a.send(avatarView(true))
	uc.fake.session(t)
	if n := uc.fake.dialCount(); n != 2 {
		t.Fatalf("%d dials, want 2", n)
	}
}
