//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/availability"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A new conversation the owner starts (limit_fallback.go limitFallbackStartLauncher, start.go ownerStart): its first
// round is the owner's, and it does not start on a default launcher already known to be at its usage limit.

// limitStartFixture is pickFixture (Model configuration runs the assistant on "gw") with a second managed launcher,
// "gw2", named as the backup.
func limitStartFixture(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	s, f := pickFixture(t)
	putLaunchers(t, s,
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw2", BaseURL: "https://gw2.example", Model: "m2"}})
	setSettings(t, s, func(v *Settings) { v.LimitFallbacks = []string{"gw2"} })
	return s, f
}

// setFailingHealth records launcher as failing with kind (not a usage limit), checked just now.
func setFailingHealth(s *Service, launcher, kind string) {
	s.models().HealthState().Mu.Lock()
	defer s.models().HealthState().Mu.Unlock()
	s.models().HealthLoadLocked(context.Background())
	s.models().HealthState().Recs[models.HealthKey("server", launcher)] = &models.LauncherHealth{Machine: "server", Launcher: launcher,
		State: models.HealthFailing, Kind: kind, CheckedAt: time.Now()}
}

// startNote is key's launcher note for a start moved from gw to gw2, in the hub's language.
func startNote(s *Service, key string) string {
	return i18n.T(s.lang(context.Background()), key, i18n.Args{"launcher": "gw", "to": "gw2"})
}

// startApp is the app's POST /api/v1/assistant/conversations: its status, the new session and its launcher note.
func startApp(t *testing.T, s *Service, body string) (int, proto.Session, string) {
	t.Helper()
	r := appRequest(t, s, "POST", "/api/v1/assistant/conversations", body, "en")
	var out struct {
		Session      proto.Session `json:"session"`
		LauncherNote string        `json:"launcher_note"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &out)
	if r.Code != 200 {
		t.Fatalf("start: %d %s", r.Code, r.Body.String())
	}
	return r.Code, out.Session, out.LauncherNote
}

func TestNewConversationStartsOnABackupWhileItsLauncherIsLimited(t *testing.T) {
	t.Run("default launcher limited", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setLimitHealth(s, "gw", time.Now().Add(2*time.Hour))
		_, _, note := startApp(t, s, `{"prompt":"plan the trip"}`)
		if p := f.lastSend(t); p["launcher"] != "gw2" || p["model"] == "m1" {
			t.Fatalf("first message: %v", p)
		}
		if want := startNote(s, "assistant-start.launcher_limit_backup"); note != want {
			t.Fatalf("launcher note: %q, want %q", note, want)
		}
	})
	for _, kind := range []string{models.ErrKindUpstream, models.ErrKindTimeout} {
		t.Run("default launcher failing: "+kind, func(t *testing.T) {
			s, f := limitStartFixture(t)
			setFailingHealth(s, "gw", kind)
			_, _, note := startApp(t, s, `{"prompt":"plan the trip"}`)
			if p := f.lastSend(t); p["launcher"] != "gw2" || p["model"] == "m1" {
				t.Fatalf("first message: %v", p)
			}
			if want := startNote(s, "assistant-start.launcher_unavailable_backup"); note != want ||
				note == startNote(s, "assistant-start.launcher_limit_backup") || strings.Contains(note, "usage limit") {
				t.Fatalf("launcher note: %q, want %q", note, want)
			}
		})
	}
	t.Run("the limit is over", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setLimitHealth(s, "gw", time.Now().Add(-time.Minute))
		startApp(t, s, `{"prompt":"plan the trip"}`)
		if p := f.lastSend(t); p["launcher"] != "gw" {
			t.Fatalf("a reset limit still moved the start: %v", p)
		}
	})
	t.Run("a launcher the owner picked stands", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setLimitHealth(s, "gw", time.Now().Add(2*time.Hour))
		startApp(t, s, `{"prompt":"plan the trip","launcher":"gw"}`)
		if p := f.lastSend(t); p["launcher"] != "gw" {
			t.Fatalf("the owner's pick was overridden: %v", p)
		}
	})
	t.Run("setting off", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setSettings(t, s, func(v *Settings) { v.LimitFallbacks, v.LimitFallbacksOff = nil, true })
		setLimitHealth(s, "gw", time.Now().Add(2*time.Hour))
		startApp(t, s, `{"prompt":"plan the trip"}`)
		if p := f.lastSend(t); p["launcher"] != "gw" {
			t.Fatalf("moved with the setting off: %v", p)
		}
	})
	t.Run("the backup is limited too", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setLimitHealth(s, "gw", time.Now().Add(2*time.Hour))
		setLimitHealth(s, "gw2", time.Now().Add(2*time.Hour))
		startApp(t, s, `{"prompt":"plan the trip"}`)
		if p := f.lastSend(t); p["launcher"] != "gw" {
			t.Fatalf("moved to a limited backup: %v", p)
		}
	})
	t.Run("not the owner's start", func(t *testing.T) {
		s, f := limitStartFixture(t)
		setLimitHealth(s, "gw", time.Now().Add(2*time.Hour))
		if _, err := s.Start(context.Background(), StartParams{Text: "daily digest", Origin: OriginTask}); err != nil {
			t.Fatal(err)
		}
		if p := f.lastSend(t); p["launcher"] != "gw" {
			t.Fatalf("a scheduled start moved: %v", p)
		}
	})
}

// The owner's new conversation's first round is RoundOwner, so a usage limit or gateway failure on it falls back
// (limitFallbackEligible): when its round was seen starting before the start answered, and when it had already ended.
func TestNewConversationFirstRoundIsTheOwners(t *testing.T) {
	ctx := context.Background()
	t.Run("round after the start", func(t *testing.T) {
		s, _ := limitStartFixture(t)
		_, sess, _ := startApp(t, s, `{"prompt":"plan the trip"}`)
		now := time.Now()
		s.availability().AvailTurnStarted(sess.MachineID, sess.SessionID, true, now)
		s.availability().AvailTurnEnded(ctx, sess.MachineID, sess.SessionID, now)
		if round, ok := s.availLastRound(sess.MachineID, sess.SessionID); !ok || round.source != availability.RoundOwner {
			t.Fatalf("first round: %+v %v", round, ok)
		}
	})
	// A round seen starting (or even ending) before the start answered: the node lists the new session before the
	// manager knows its id, so the round is in the book as RoundOther (as supervise_background_test.go seeds one).
	for _, ended := range []bool{false, true} {
		name := map[bool]string{false: "round under way before the start answered", true: "round ended before the start answered"}[ended]
		t.Run(name, func(t *testing.T) {
			s, _ := limitStartFixture(t)
			k := [2]string{"server", "fresh"}
			s.avail.mu.Lock()
			s.avail.init()
			if ended {
				s.avail.ended[k] = availRound{source: roundOther, started: time.Now()}
			} else {
				s.avail.rounds[k] = availRound{source: roundOther, started: time.Now()}
			}
			s.avail.mu.Unlock()
			s.availStartedBy("server", "fresh", availability.RoundOwner, time.Now())
			if !ended {
				s.availability().AvailTurnEnded(ctx, "server", "fresh", time.Now())
			}
			if round, ok := s.availLastRound("server", "fresh"); !ok || round.source != availability.RoundOwner {
				t.Fatalf("first round: %+v %v", round, ok)
			}
		})
	}
}

func TestOwnerStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		app  appConversationStart
		want bool
	}{
		{"app", appConversationStart{Start: StartParams{Origin: OriginUser}}, true},
		{"no origin", appConversationStart{}, true},
		{"Lark /agent or a mention", appConversationStart{Start: StartParams{Origin: OriginLarkAgent}}, true},
		{"guest", appConversationStart{Start: StartParams{Origin: OriginLarkAgent}, Guest: true}, false},
		{"guest tools", appConversationStart{Start: StartParams{Origin: OriginUser, GuestTools: []string{}}}, false},
		{"another extension", appConversationStart{Start: StartParams{Origin: OriginExtension}}, false},
		{"scheduled task", appConversationStart{Start: StartParams{Origin: OriginTask}}, false},
		{"relay from a conversation", appConversationStart{Start: StartParams{Origin: OriginSpawned}}, false},
		{"inbox", appConversationStart{Start: StartParams{Origin: OriginInbox}}, false},
	} {
		if got := tc.app.ownerStart(); got != tc.want {
			t.Errorf("%s: ownerStart = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// limitFallbackEligible takes the owner's new chat once its first round is theirs, and only then (no database).
func TestLimitFallbackEligibleForTheOwnersNewChat(t *testing.T) {
	s, f := limitStartFixture(t)
	ctx := context.Background()
	row := proto.Session{SessionID: "new-chat", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	f.setSessions("server", row)
	now := time.Now()
	s.avail.mu.Lock()
	s.avail.init()
	s.avail.ended[[2]string{"server", "new-chat"}] = availRound{source: roundOther, started: now}
	s.avail.mu.Unlock()
	if s.limitFallbackEligible(ctx, "server", "new-chat", row) {
		t.Fatal("a first round nobody vouched for is eligible")
	}
	s.availStartedBy("server", "new-chat", availability.RoundOwner, now)
	if !s.limitFallbackEligible(ctx, "server", "new-chat", row) {
		t.Fatal("the owner's new chat is not eligible")
	}
}

// The owner's new side chat that a usage limit stopped on its first round falls back like one they wrote to.
func TestLimitFallbackTakesTheOwnersNewChat(t *testing.T) {
	r, _ := newLimitFallbackRig(t)
	ctx := context.Background()
	limitRow(r, "new-chat", usageLimitTurn(time.Now().Add(2*time.Hour)))
	now := time.Now()
	r.s.availability().AvailInput("server", "new-chat", availability.RoundOther, now) // known, as its node's list makes it
	r.s.availability().AvailTurnStarted("server", "new-chat", true, now)
	r.s.availability().AvailTurnEnded(ctx, "server", "new-chat", now)
	r.s.limitFallbackTurnSettled(ctx, "server", "new-chat")
	if fallbacks, _ := limitFallbackBatches(limitFallbackState(t, r.s)); len(fallbacks) != 0 {
		t.Fatalf("a first round nobody vouched for fell back: %+v", fallbacks)
	}
	r.s.availStartedBy("server", "new-chat", availability.RoundOwner, now)
	r.s.limitFallbackTurnSettled(ctx, "server", "new-chat")
	fallbacks, _ := limitFallbackBatches(limitFallbackState(t, r.s))
	if len(fallbacks) != 1 || fallbacks[0].Items[0].ConversationID != "new-chat" || fallbacks[0].Items[0].Target.Launcher != "backup" {
		t.Fatalf("the owner's new chat did not fall back: %+v", fallbacks)
	}
}
