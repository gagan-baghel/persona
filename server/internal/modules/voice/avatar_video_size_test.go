package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// The avatar video's size (docs/assistant/voice.md 5.13): avatar_video names the longer side or the width and height,
// the generic dialect asks for that size and reads the size the service will send, and ready.avatar and the avatar
// frame tell the app the size to lay out by before the first frame.

// avatar_video takes <max side>@<fps> as before and <width>x<height>@<fps> (multiples of 16); anything else is refused.
func TestParseAvatarVideo(t *testing.T) {
	for _, tc := range []struct {
		in        string
		maxSide   int
		size      avatarVideoSize
		fps       int
		canonical string
	}{
		{"720@25", 720, avatarVideoSize{}, 25, "720@25"},
		{"128@1", 128, avatarVideoSize{}, 1, "128@1"},
		{"1920@60", 1920, avatarVideoSize{}, 60, "1920@60"},
		{"448x768@25", 768, avatarVideoSize{448, 768}, 25, "448x768@25"},
		{"768x448@30", 768, avatarVideoSize{768, 448}, 30, "768x448@30"},
		{"512x512@25", 512, avatarVideoSize{512, 512}, 25, "512x512@25"},
		{"1088x1920@24", 1920, avatarVideoSize{1088, 1920}, 24, "1088x1920@24"},
		{"128x1920@1", 1920, avatarVideoSize{128, 1920}, 1, "128x1920@1"},
	} {
		maxSide, size, fps, ok := parseAvatarVideo(tc.in)
		if !ok || maxSide != tc.maxSide || size != tc.size || fps != tc.fps {
			t.Errorf("%q: %d %v %d %v, want %d %v %d", tc.in, maxSide, size, fps, ok, tc.maxSide, tc.size, tc.fps)
		}
		if got := (AvatarEndpoint{maxSide: maxSide, size: size, fps: fps}).video(); got != tc.canonical {
			t.Errorf("%q is written %q", tc.in, got)
		}
	}
	for _, bad := range []string{"", "720", "720@", "@25", "720@0", "720@61", "127@25", "1921@25", "720p@25",
		"448x768", "448x768@", "448x768@0", "450x768@25", "448x770@25", "112x768@25", "448x1936@25", "448X768@25",
		"448*768@25", "448x@25", "x768@25", "448x768x16@25", "448 x 768@25", "-448x768@25", "448x768@25@25"} {
		if maxSide, size, fps, ok := parseAvatarVideo(bad); ok {
			t.Errorf("%q taken: %d %v %d", bad, maxSide, size, fps)
		}
	}
}

// The setting in the extension's config: the new form sets the size and its longer side; the old form and the default
// set no size; a bad value warns and leaves the default (720@25, no size).
func TestAvatarConfigVideoSize(t *testing.T) {
	for _, tc := range []struct {
		setting string
		maxSide int
		size    avatarVideoSize
		fps     int
		warn    bool
	}{
		{"", avatarDefaultMaxSide, avatarVideoSize{}, avatarDefaultFPS, false},
		{"512@30", 512, avatarVideoSize{}, 30, false},
		{"448x768@25", 768, avatarVideoSize{448, 768}, 25, false},
		{" 448x768@25 ", 768, avatarVideoSize{448, 768}, 25, false},
		{"450x768@25", avatarDefaultMaxSide, avatarVideoSize{}, avatarDefaultFPS, true},
	} {
		c := Config{Providers: []Provider{{ID: "p", URL: "wss://live.example.com/v1/live", Key: "k"}}}
		withAvatar(&c)
		c.AvatarVideo = tc.setting
		if err := c.validate(); err != nil {
			t.Fatal(err)
		}
		ep := c.Avatar()
		warned := false
		for _, w := range c.Warnings {
			warned = warned || w == WarnAvatarVideo
		}
		if !c.HasAvatar() || ep.maxSide != tc.maxSide || ep.size != tc.size || ep.fps != tc.fps || warned != tc.warn {
			t.Errorf("%q: on %v, %d %v %d, warned %v", tc.setting, c.HasAvatar(), ep.maxSide, ep.size, ep.fps, warned)
		}
	}
	if (AvatarEndpoint{maxSide: avatarDefaultMaxSide, fps: avatarDefaultFPS}).video() != "720@25" {
		t.Fatal("the default is not 720@25")
	}
}

// avatarLaunch is a generic avatar service that answers each start with answer and keeps the bodies it was sent.
type avatarLaunch struct {
	mu     sync.Mutex
	bodies []map[string]any
	answer string
}

func newAvatarLaunch(t *testing.T, answer string) (*avatarLaunch, avatarDialect) {
	t.Helper()
	l := &avatarLaunch{answer: answer}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		l.mu.Lock()
		l.bodies = append(l.bodies, body)
		l.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, l.answer)
	}))
	t.Cleanup(srv.Close)
	return l, newAvatarDialect(AvatarEndpoint{url: srv.URL + "/launch", dialect: AvatarDialectGeneric}, avatarHTTP)
}

func (l *avatarLaunch) video(t *testing.T) map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.bodies) == 0 {
		t.Fatal("the service was not asked")
	}
	v, _ := l.bodies[len(l.bodies)-1]["video"].(map[string]any)
	return v
}

// The generic dialect's start: video carries width and height beside max_side, fps and codec only when the setting
// names them; the answer's video, when it names a sane size, is the size the service will send.
func TestAvatarGenericDialectVideoSize(t *testing.T) {
	ctx := context.Background()
	t.Run("no size asked, none answered", func(t *testing.T) {
		l, d := newAvatarLaunch(t, `{"session_id":"s-1"}`)
		answer, err := d.start(ctx, avatarStart{room: "r", sampleRate: 24000, maxSide: 720, fps: 25})
		if err != nil || answer.session != "s-1" || answer.video.known() {
			t.Fatalf("answer %+v, %v", answer, err)
		}
		v := l.video(t)
		if len(v) != 3 || v["max_side"] != 720.0 || v["fps"] != 25.0 || v["codec"] != "h264" {
			t.Fatalf("video asked %v", v)
		}
	})
	t.Run("size asked, the same answered", func(t *testing.T) {
		l, d := newAvatarLaunch(t, `{"session_id":"s-2","video":{"width":448,"height":768}}`)
		answer, err := d.start(ctx, avatarStart{room: "r", sampleRate: 24000, maxSide: 768, fps: 25,
			size: avatarVideoSize{448, 768}})
		if err != nil || answer.session != "s-2" || answer.video != (avatarVideoSize{448, 768}) {
			t.Fatalf("answer %+v, %v", answer, err)
		}
		v := l.video(t)
		if len(v) != 5 || v["width"] != 448.0 || v["height"] != 768.0 || v["max_side"] != 768.0 || v["fps"] != 25.0 ||
			v["codec"] != "h264" {
			t.Fatalf("video asked %v", v)
		}
	})
	t.Run("max side asked, a size answered", func(t *testing.T) {
		_, d := newAvatarLaunch(t, `{"video":{"width":512,"height":512}}`)
		answer, err := d.start(ctx, avatarStart{room: "r", sampleRate: 24000, maxSide: 720, fps: 25})
		if err != nil || answer.session != "" || answer.video != (avatarVideoSize{512, 512}) {
			t.Fatalf("answer %+v, %v", answer, err)
		}
	})
	for _, body := range []string{`OK`, `{"video":null}`, `{"video":"448x768"}`, `{"video":{"width":448}}`,
		`{"video":{"width":0,"height":768}}`, `{"video":{"width":-448,"height":768}}`, `{"video":{"width":448,"height":8192}}`,
		`{"video":{"width":"448","height":"768"}}`, `{"video":{"width":448.5,"height":768}}`} {
		t.Run("no size in "+body, func(t *testing.T) {
			_, d := newAvatarLaunch(t, body)
			answer, err := d.start(ctx, avatarStart{room: "r", sampleRate: 24000, maxSide: 768, fps: 25,
				size: avatarVideoSize{448, 768}})
			if err != nil || answer.video.known() {
				t.Fatalf("answer %+v, %v", answer, err)
			}
		})
	}
	t.Run("the session id survives a bad size", func(t *testing.T) {
		_, d := newAvatarLaunch(t, `{"session_id":"s-3","video":{"width":"wide","height":768}}`)
		answer, err := d.start(ctx, avatarStart{room: "r", sampleRate: 24000, maxSide: 720, fps: 25})
		if err != nil || answer.session != "s-3" || answer.video.known() {
			t.Fatalf("answer %+v, %v", answer, err)
		}
	})
}

// videoIn is the video size a ready.avatar or an avatar frame carries, and whether it carries one.
func videoIn(t *testing.T, f map[string]any) (avatarVideoSize, bool) {
	t.Helper()
	raw, here := f["video"]
	if !here {
		return avatarVideoSize{}, false
	}
	v, _ := raw.(map[string]any)
	w, _ := v["width"].(float64)
	h, _ := v["height"].(float64)
	if len(v) != 2 || w <= 0 || h <= 0 {
		t.Fatalf("video is not {width,height}: %v", raw)
	}
	return avatarVideoSize{int(w), int(h)}, true
}

// ready.avatar and the avatar frames carry video {width,height} when the size is known: the session's answer first,
// else the setting's <W>x<H>; without either they carry none (the app assumes a square until the first frame). A
// session whose answer changes the size the app was told sends the avatar frame again, its state unchanged, before
// its first frame.
func TestAvatarReadyAndFramesVideoSize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setting string          // avatar_video ("" the default, 720@25)
		answer  avatarVideoSize // what the session says it sends
		ready   avatarVideoSize // ready.avatar.video (zero: absent)
		joined  avatarVideoSize // the starting frame sent again at the join (zero: none is sent)
		live    avatarVideoSize // the live frame's video (zero: absent)
	}{
		{name: "no size anywhere"},
		{name: "max side setting", setting: "512@25"},
		{name: "size setting", setting: "448x768@25", ready: avatarVideoSize{448, 768}, live: avatarVideoSize{448, 768}},
		{name: "answer the same as the setting", setting: "448x768@25", answer: avatarVideoSize{448, 768},
			ready: avatarVideoSize{448, 768}, live: avatarVideoSize{448, 768}},
		{name: "answer over the setting", setting: "448x768@25", answer: avatarVideoSize{432, 768},
			ready: avatarVideoSize{448, 768}, joined: avatarVideoSize{432, 768}, live: avatarVideoSize{432, 768}},
		{name: "answer without a size setting", answer: avatarVideoSize{448, 768}, joined: avatarVideoSize{448, 768},
			live: avatarVideoSize{448, 768}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeAvatar()
			fake.block, fake.video = make(chan struct{}), tc.answer // the session joins after ready went
			ac := newAvatarCallWith(t, true, true, 480, fake, func(c *Config) { c.AvatarVideo = tc.setting })
			ready := ac.a.until(ofType("ready"))
			av, _ := ready["avatar"].(map[string]any)
			if av == nil || av["state"] != avatarStarting {
				t.Fatalf("ready did not negotiate the avatar: %v", ready)
			}
			if got, here := videoIn(t, av); got != tc.ready || here != tc.ready.known() {
				t.Fatalf("ready.avatar.video %v (%v), want %v", got, here, tc.ready)
			}
			close(fake.block)
			s := fake.session(t)
			if s.ep.size != tc.ready || (tc.setting != "" && s.ep.video() != tc.setting) {
				t.Fatalf("the session was asked for %s (size %v)", s.ep.video(), s.ep.size)
			}
			s.ev.video(keyAU(), true, 0)
			f := ac.a.until(ofType("avatar"))
			if tc.joined.known() {
				if got, _ := videoIn(t, f); f["state"] != avatarStarting || got != tc.joined {
					t.Fatalf("at the join: %v, want starting with %v", f, tc.joined)
				}
				f = ac.a.until(ofType("avatar"))
			}
			if f["state"] != avatarLive {
				t.Fatalf("after the first frame: %v", f)
			}
			if got, here := videoIn(t, f); got != tc.live || here != tc.live.known() {
				t.Fatalf("the live frame's video %v (%v), want %v", got, here, tc.live)
			}
		})
	}
}

// The poster's pixel size is logged as it is fetched, and a poster whose aspect is not that of avatar_video's
// <W>x<H> says so (the apps fit it in the video's box).
func TestAvatarPosterLogsItsSize(t *testing.T) {
	for _, tc := range []struct {
		setting string
		w, h    int
		note    bool
	}{
		{"448x768@25", 64, 64, true},
		{"448x768@25", 56, 96, false},   // 7:12, the video's aspect at another scale
		{"448x768@25", 448, 769, false}, // within 1%
		{"720@25", 64, 64, false},       // no size: no aspect to compare with
	} {
		svc := newFakePosterService(t, posterAnswer{ctype: "image/png", body: pngOf(t, tc.w, tc.h, 7)})
		var logs syncBuffer
		cfg := Config{AvatarURL: svc.srv.URL + "/launch/", AvatarRoomURL: "wss://rooms.example.com", AvatarRoomAPIKey: "lk-key",
			AvatarRoomAPISecret: "lk-secret", AvatarVideo: tc.setting}
		cfg.validateAvatar()
		pl := New(cfg, "http://127.0.0.1:1", "", log.New(&logs, "", 0))
		refreshed(t, pl)
		out := logs.String()
		size := fmt.Sprintf(", %dx%d", tc.w, tc.h)
		if !strings.Contains(out, "avatar: poster "+pl.posters.version()+" (png, ") || !strings.Contains(out, size) {
			t.Fatalf("%s %dx%d: the log has no poster with its size:\n%s", tc.setting, tc.w, tc.h, out)
		}
		if got := strings.Contains(out, size+", not the video's aspect 448x768)"); got != tc.note {
			t.Fatalf("%s %dx%d: aspect note %v, want %v:\n%s", tc.setting, tc.w, tc.h, got, tc.note, out)
		}
	}
}
