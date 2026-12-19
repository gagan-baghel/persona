package voice

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The calls going on now (live_call.go, #21320): a call bound to a conversation from a device is reported when it
// starts, every liveBeat while it lasts and when it ends; another device ends it through the live_calls message or a
// report's answer.

func fastLiveBeat(t *testing.T) {
	was := liveBeat
	liveBeat = 40 * time.Millisecond
	t.Cleanup(func() { liveBeat = was })
}

var fromPhone = http.Header{"X-Persona-Device": {"dev_phone"}}

// TestLiveCallReports: the call's device, conversation and start, the same id every time, and its end.
func TestLiveCallReports(t *testing.T) {
	fastLiveBeat(t)
	hub := agentHub(t)
	pl := testPlugin(t, liveProvider(delegatingUpstream(t)), hub.server(t))
	a := dialApp(t, pl, boundStart("a1", nil), fromPhone)
	a.until(ofType("ready"))
	waitFor(t, "a start and two heartbeats", func() bool { return len(hub.live()) >= 3 })
	seen := hub.live()
	id := strings.TrimPrefix(seen[0].what, "put ")
	if !strings.HasPrefix(id, "voice-") || len(id) != len("voice-")+16 {
		t.Fatalf("id %q", id)
	}
	for _, s := range seen[:3] {
		r := s.report
		if s.what != "put "+id || r["device_id"] != "dev_phone" || r["machine_id"] != "m" || r["session_id"] != "a1" || r["started_at"] != seen[0].report["started_at"] {
			t.Fatalf("report %+v", s)
		}
	}
	if at, err := time.Parse(time.RFC3339Nano, seen[0].report["started_at"].(string)); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("started_at %v (%v)", seen[0].report["started_at"], err)
	}
	_ = a.c.CloseNow()
	waitFor(t, "the end reported", func() bool {
		l := hub.live()
		return l[len(l)-1].what == "delete "+id
	})
}

// TestLiveCallEndedByMessage: the live_calls message naming the call ends it with ended_elsewhere; one naming another
// call does not.
func TestLiveCallEndedByMessage(t *testing.T) {
	hub := agentHub(t)
	pl := testPlugin(t, liveProvider(delegatingUpstream(t)), hub.server(t))
	a := dialApp(t, pl, boundStart("a1", nil), fromPhone)
	a.until(ofType("ready"))
	waitFor(t, "the start reported", func() bool { return len(hub.live()) >= 1 })
	id := strings.TrimPrefix(hub.live()[0].what, "put ")
	waitFor(t, "the hub link up", func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.ws) > 0
	})
	hub.mu.Lock()
	hub.pushLocked("", map[string]any{"type": "live_calls", "end": []string{"voice-someoneelse"}})
	hub.mu.Unlock()
	a.never(300*time.Millisecond, "an end for another call", ofType("error"))
	hub.mu.Lock()
	hub.pushLocked("", map[string]any{"type": "live_calls", "end": []string{id}})
	hub.mu.Unlock()
	if f := a.until(ofType("error")); f["code"] != codeEndedElsewhere || f["fatal"] != true || f["message"] == "" {
		t.Fatalf("error %v", f)
	}
}

// TestLiveCallEndedByReport: a report answered ending (the message was missed) ends the call too.
func TestLiveCallEndedByReport(t *testing.T) {
	fastLiveBeat(t)
	hub := agentHub(t)
	hub.liveEnding = map[string]bool{}
	pl := testPlugin(t, liveProvider(delegatingUpstream(t)), hub.server(t))
	a := dialApp(t, pl, boundStart("a1", nil), fromPhone)
	a.until(ofType("ready"))
	waitFor(t, "the start reported", func() bool { return len(hub.live()) >= 1 })
	hub.mu.Lock()
	hub.liveEnding[strings.TrimPrefix(hub.liveSeen[0].what, "put ")] = true
	hub.mu.Unlock()
	if f := a.until(ofType("error")); f["code"] != codeEndedElsewhere || f["fatal"] != true {
		t.Fatalf("error %v", f)
	}
}

// TestLiveCallNotReported: no device (the hub's own token), dictation, and another extension's call are not calls on
// a device to show: none has a place among the calls going on now (decided at start, before ready), so none reports.
func TestLiveCallNotReported(t *testing.T) {
	hub := agentHub(t)
	pl := testPlugin(t, liveProvider(delegatingUpstream(t)), hub.server(t))
	dialApp(t, pl, boundStart("a1", nil)).until(ofType("ready"))
	dialApp(t, pl, map[string]any{"type": "start", "protocol": 2}, http.Header{"X-Persona-Role": {"extension"}, "X-Persona-Device": {"extension:notes"}}).until(ofType("ready"))
	dialApp(t, pl, map[string]any{"type": "start", "protocol": 2, "mode": "dictation"}, fromPhone).until(ofType("ready"))
	n := 0
	pl.open.Range(func(k, _ any) bool {
		n++
		if l := k.(*conversation).liveOf(); l != nil {
			t.Errorf("a call with no device to show is reported: %+v", l)
		}
		return true
	})
	if n != 3 {
		t.Fatalf("%d calls open, want 3", n)
	}
	if seen := hub.live(); len(seen) != 0 {
		t.Fatalf("reported %+v", seen)
	}
}
