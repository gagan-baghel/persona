package voice

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What the avatar service last declared is kept across the extension's restarts (avatar_controls_kept.go,
// docs/assistant/voice.md 5.13 "Controls"): the first call's first upstream session after a restart is told the tag
// names and declares avatar_expression and change_look with them, without waiting for the avatar; a later declaration
// replaces them, and one of none removes them.

// keptPlugin is a plugin whose avatar service is withAvatar's with avatar id (""none), keeping its controls in dir ("":
// nowhere), as the extension starts; and its log from its start on.
func keptPlugin(t *testing.T, dir, avatarID string) (*Plugin, *logBuffer) {
	t.Helper()
	cfg := Config{Providers: []Provider{{ID: "p1", URL: "wss://upstream.example.com", Dialect: DialectLive, Key: "k",
		Models: []string{"m1"}}}, DataDir: dir}
	withAvatar(&cfg)
	cfg.AvatarID = avatarID
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	logs := &logBuffer{}
	return New(cfg, "http://127.0.0.1:1", "tok", log.New(logs, "", 0)), logs
}

// keptDeclared is what pl's data directory keeps for its avatar service (false: nothing, or a file that cannot be read
// yet).
func keptDeclared(t *testing.T, pl *Plugin) (avatarKeptDeclared, bool) {
	t.Helper()
	k, err := readAvatarKept(filepath.Join(pl.cfg.DataDir, avatarKeptFile))
	if err != nil {
		return avatarKeptDeclared{}, false
	}
	d, ok := k.Services[avatarServiceKey(pl.cfg.Avatar())]
	return d, ok
}

// keptAvatarCall is a TTS avatar call on an upstream that takes function tools, its plugin keeping its controls in dir,
// whose avatar sessions declare ctl. With hold, its avatar's dial waits until hold is closed.
func keptAvatarCall(t *testing.T, dir string, ctl avatarControls, hold chan struct{}) (*avatarCall, *fakeAvatar) {
	t.Helper()
	fake := newFakeAvatar()
	fake.block = hold
	fake.wrap = func(s *fakeAvatarSession) avatarLink { return &ctlAvatarSession{fakeAvatarSession: s, ctl: ctl} }
	ac := newAvatarCallWith(t, true, true, 480*10, fake, func(c *Config) {
		c.Providers[0].Tools = new(true)
		c.DataDir = dir
	})
	return ac, fake
}

// A restart (a new plugin on the same data directory) knows what the last run's avatar session declared: the first
// session of its first call, started while the avatar has not answered yet, is told the tag names and declares
// avatar_expression and change_look with them. The next declaration replaces what is kept, and one of none removes it.
func TestAvatarControlsKeptAcrossRestarts(t *testing.T) {
	setVar(t, &avatarDrain, 50*time.Millisecond)
	dir := t.TempDir()
	looks := []string{"base", "glasses"}

	// The first run: its avatar session declares the 2D pack and two looks, which are kept.
	ac, fake := keptAvatarCall(t, dir, avatarControls{expressions: avatar2dExpressions, looks: looks}, nil)
	fake.session(t)
	waitFor(t, "the declaration kept", func() bool {
		d, ok := keptDeclared(t, ac.pl)
		return ok && slices.Equal(d.Expressions, avatar2dExpressions) && slices.Equal(d.Looks, looks)
	})

	// The restart: its avatar's first session is held, and its first call's first upstream session goes all the same,
	// with the kept names.
	hold := make(chan struct{})
	ac2, fake2 := keptAvatarCall(t, dir, avatarControls{expressions: []string{"smile", "nod"}}, hold)
	if got := ac2.pl.knownExpressions(); !slices.Equal(got, avatar2dExpressions) {
		t.Fatalf("the restarted extension knows %v", got)
	}
	first := ac2.up.nextMatch("the first session's start", isStart)
	tools := startedTools(first)
	if got := tools[expressionTool]; !strings.Contains(got, `"enum":["smile","thinking","blink","nod","tilt"]`) {
		t.Fatalf("the first session declared %v", tools)
	}
	if got := tools[lookTool]; !strings.Contains(got, `"enum":["base","glasses"]`) {
		t.Fatalf("the first session declared %v", tools)
	}
	if instr := instructionsOf(first); !strings.Contains(instr, "such as [smile]: one of smile, thinking, blink, nod, tilt.") {
		t.Fatalf("the first session was not told the tags:\n%s", instr)
	}
	if len(fake2.sessions) != 0 {
		t.Fatal("the avatar answered before the first session started: the test proves nothing")
	}

	// Its avatar session then declares others: they replace the kept ones (the looks too: it has fewer than two).
	close(hold)
	fake2.session(t)
	waitFor(t, "the new declaration kept", func() bool {
		d, ok := keptDeclared(t, ac2.pl)
		return ok && slices.Equal(d.Expressions, []string{"smile", "nod"}) && len(d.Looks) == 0
	})

	// The next run is told those; its avatar session declares none, which removes them.
	hold3 := make(chan struct{})
	ac3, fake3 := keptAvatarCall(t, dir, avatarControls{}, hold3)
	first = ac3.up.nextMatch("the first session's start", isStart)
	if tools := startedTools(first); !strings.Contains(tools[expressionTool], `"enum":["smile","nod"]`) || tools[lookTool] != "" {
		t.Fatalf("the third run's first session declared %v", tools)
	}
	close(hold3)
	fake3.session(t)
	waitFor(t, "the kept declaration removed", func() bool { _, ok := keptDeclared(t, ac3.pl); return !ok })

	// And the run after that knows none: no tool, no tags.
	ac4, _ := keptAvatarCall(t, dir, avatarControls{}, make(chan struct{}))
	if got := ac4.pl.knownExpressions(); got != nil {
		t.Fatalf("knows %v after a declaration of none", got)
	}
	first = ac4.up.nextMatch("the first session's start", isStart)
	if tools := startedTools(first); tools[expressionTool] != "" || strings.Contains(instructionsOf(first), "square brackets") {
		t.Fatalf("the fourth run's first session: tools %v", tools)
	}
}

// Kept by service: another avatar service or character does not take this one's names; a file that cannot be read, or
// names that are not names, are not taken; the file keeps at most avatarKeptMost services, the oldest going first; and
// without a data directory nothing is kept.
func TestAvatarControlsKeptByService(t *testing.T) {
	dir := t.TempDir()
	pl, logs := keptPlugin(t, dir, "")
	pl.knowAvatarControls(avatarControls{expressions: avatar2dExpressions, looks: []string{"base", "glasses"}})
	pl.keepAvatarControls()
	waitFor(t, "kept", func() bool { _, ok := keptDeclared(t, pl); return ok })
	waitFor(t, "its log line", func() bool {
		return strings.Contains(logs.String(), "avatar: controls kept for the next start: 5 expressions, 2 looks")
	})

	if again, logs := keptPlugin(t, dir, ""); !slices.Equal(again.knownExpressions(), avatar2dExpressions) ||
		!slices.Equal(again.knownLooks(), []string{"base", "glasses"}) ||
		!strings.Contains(logs.String(), "avatar: controls kept from before: 5 expressions, 2 looks") {
		t.Fatalf("the same service again: %v %v, log %q", again.knownExpressions(), again.knownLooks(), logs.String())
	}
	if other, _ := keptPlugin(t, dir, "char2"); other.knownExpressions() != nil || other.knownLooks() != nil {
		t.Fatalf("another character took %v %v", other.knownExpressions(), other.knownLooks())
	}
	b, err := os.ReadFile(filepath.Join(dir, avatarKeptFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "avatar.example.com") {
		t.Fatalf("the file has the service's address: %s", b)
	}
	if fi, err := os.Stat(filepath.Join(dir, avatarKeptFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file's mode: %v %v", fi.Mode(), err)
	}

	// Names that are not names are left out.
	key := avatarServiceKey(pl.cfg.Avatar())
	if err := writeAvatarKept(filepath.Join(dir, avatarKeptFile), avatarKept{Version: avatarKeptVersion,
		Services: map[string]avatarKeptDeclared{key: {Expressions: []string{"smile", "Bad Name", "smile", "nod"}, Looks: []string{"base"}}}}); err != nil {
		t.Fatal(err)
	}
	if again, _ := keptPlugin(t, dir, ""); !slices.Equal(again.knownExpressions(), []string{"smile", "nod"}) || again.knownLooks() != nil {
		t.Fatalf("took %v %v", again.knownExpressions(), again.knownLooks())
	}

	// A file that cannot be read is not taken, and the next write replaces it whole.
	if err := os.WriteFile(filepath.Join(dir, avatarKeptFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken, logs := keptPlugin(t, dir, "")
	if broken.knownExpressions() != nil || !strings.Contains(logs.String(), "could not be read") || strings.Contains(logs.String(), dir) {
		t.Fatalf("a broken file: %v, log %q", broken.knownExpressions(), logs.String())
	}
	broken.knowAvatarControls(avatarControls{expressions: []string{"smile"}})
	broken.keepAvatarControls()
	waitFor(t, "rewritten", func() bool {
		d, ok := keptDeclared(t, broken)
		return ok && slices.Equal(d.Expressions, []string{"smile"})
	})

	// At most avatarKeptMost services: the oldest goes.
	k := avatarKept{Version: avatarKeptVersion, Services: map[string]avatarKeptDeclared{}}
	for i := range avatarKeptMost {
		k.Services[string(rune('a'+i))] = avatarKeptDeclared{Expressions: []string{"smile"}, At: time.Unix(int64(1000+i), 0)}
	}
	if err := writeAvatarKept(filepath.Join(dir, avatarKeptFile), k); err != nil {
		t.Fatal(err)
	}
	full, _ := keptPlugin(t, dir, "")
	full.knowAvatarControls(avatarControls{expressions: []string{"nod"}})
	full.keepAvatarControls()
	waitFor(t, "kept among the others", func() bool { _, ok := keptDeclared(t, full); return ok })
	got, err := readAvatarKept(filepath.Join(dir, avatarKeptFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, oldest := got.Services["a"]; len(got.Services) != avatarKeptMost || oldest {
		t.Fatalf("kept %d services, the oldest still there: %v", len(got.Services), oldest)
	}

	// Without a data directory nothing is written, and nothing read.
	none, _ := keptPlugin(t, "", "")
	none.knowAvatarControls(avatarControls{expressions: []string{"smile"}})
	none.keepAvatarControls()
	if none.avatarKeptPath() != "" {
		t.Fatal("a plugin without a data directory keeps its controls somewhere")
	}
}
