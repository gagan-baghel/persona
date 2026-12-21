//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/healthtell"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The fake node publishes each new Health conversation in its list as a real node does.
func tellNodeListsStarts(f *fakeHub) {
	f.onAssistantSend = func(f *fakeHub, p map[string]any) {
		sid, _ := p["new_session_id"].(string)
		if sid != "" && !f.known[sid] {
			f.sessions["server"] = append(f.sessions["server"], proto.Session{SessionID: sid, Space: SpaceHealth, Assistant: true, Cwd: p["cwd"].(string), Launcher: "claude"})
		}
	}
}

func TestHealthTellRetrySameIDAddsNothing(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	a := tellHealth(t, s, "once-client", "private first")
	b := tellHealth(t, s, "once-client", "different")
	s.healthTell().TellRound(t.Context(), st)
	s.healthTell().TellRound(t.Context(), st)
	c := tellHealth(t, s, "once-client", "third")
	if a.ID != b.ID || a.ID != c.ID || !b.Duplicate || c.Status != "delivered" || len(st.Rows) != 1 || len(f.sends) != 1 {
		t.Fatalf("retry: %+v %+v %+v, sends %v", a, b, c, f.sends)
	}
	if p := f.lastSend(t); p["text"] != prompts.ProtectUserMessage("private first") {
		t.Fatalf("first words changed: %v", p)
	}
}

func TestHealthTellReceivedBeforeRestartIsHandled(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	r := tellHealth(t, s, "restart-client", "private restart")
	// A new service runs the production worker against the same durable rows, without another POST or kick.
	resumed := newServiceOn(t, f, st)
	setSettings(t, resumed, func(v *Settings) { v.MachineID = "server" })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); resumed.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("Run did not stop")
		}
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		got := st.Row(t, r.ID)
		if got.Status == "delivered" {
			if got.Text != "" {
				t.Fatal("delivered text retained")
			}
			break
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatalf("not recovered: %+v", got)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) != 1 {
		t.Fatalf("recovered sends: %v", f.sends)
	}
}

func TestHealthTellRestartDoesNotStartTwice(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	r := tellHealth(t, s, "reserved-client", "private already started")
	sid := "00000000-0000-4000-8000-000000000002"
	if _, err := st.ReserveHealthTellSession(t.Context(), r.ID, sid); err != nil {
		t.Fatal(err)
	}
	f.known[sid] = true
	f.sessions["server"] = append(f.sessions["server"], proto.Session{SessionID: sid, Assistant: true, Space: SpaceHealth, Cwd: "/home/me/" + s.healthRel()})
	// The pointer may have been saved before the terminal row update was lost.
	s.healthTell().KeepTrainingChat(t.Context(), time.Now().In(s.location(t.Context())).Format("2006-01-02"), SessionRef{MachineID: "server", SessionID: sid}, true)
	resumed := newServiceOn(t, f, st)
	setSettings(t, resumed, func(v *Settings) { v.MachineID = "server" })
	resumed.healthTell().TellRound(t.Context(), st)
	if got := st.Row(t, r.ID); got.Status != "delivered" || got.SessionID != sid || f.made != 0 || len(f.sentOnce) != 0 || len(f.sentItems[sid]) != 0 {
		t.Fatalf("restart duplicated first turn: %+v, made %d, once %v", got, f.made, f.sentOnce)
	}
	if p := f.lastSend(t); p["new_session_id"] != sid {
		t.Fatalf("lost reservation: %v", p)
	}
}

func TestHealthTellReachesOnlyHealth(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	day := time.Now().In(s.location(t.Context())).Format("2006-01-02")
	if err := st.PutSetting(t.Context(), healthtell.TrainingChatSetting, healthtell.TrainingChatPointer{Day: day, MachineID: "server", SessionID: "main-0000-0000"}); err != nil {
		t.Fatal(err)
	}
	w := intakeHTTP(s, "POST", "/api/v1/assistant/health/tell", `{"client_id":"injected-client","text":"private sentence","space":"","main":true,"session_id":"main-0000-0000","machine_id":"other","source":"human","via":"app"}`, "answer")
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	s.healthTell().TellRound(t.Context(), st)
	if p := f.lastSend(t); p["cwd"] != "/home/me/"+s.healthRel() || p["is_main"] != false || p["session_id"] != nil {
		t.Fatalf("escaped Health: %v", p)
	}
	ref, ok := s.healthTell().TrainingChat(t.Context(), day)
	if !ok || ref.SessionID == "main-0000-0000" || ref.MachineID != "server" || len(f.sentOnce) != 0 || st.Rows[0].Source != "shortcut" {
		t.Fatalf("bad destination: %+v %v", ref, ok)
	}
}

func TestHealthTellContinuesTodaysChat(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	ctx := t.Context()
	setSettings(t, s, func(v *Settings) { v.Timezone = "Asia/Tokyo" })
	// Two receipt dates straddle Tokyo's midnight while staying in the same UTC date.
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 15, 0, 0, 0, time.UTC)
	if midnight.After(now) {
		midnight = midnight.Add(-24 * time.Hour)
	}
	first := tellHealth(t, s, "today-first", "first")
	st.Rows[0].CreatedAt = midnight.Add(-time.Minute)
	s.healthTell().TellRound(ctx, st)
	a := st.Row(t, first.ID)
	second := tellHealth(t, s, "today-second", "second")
	st.Rows[1].CreatedAt = midnight.Add(-time.Second)
	s.healthTell().TellRound(ctx, st)
	if b := st.Row(t, second.ID); b.SessionID != a.SessionID || len(f.sentOnce) != 1 {
		t.Fatalf("did not continue: %+v %+v", a, b)
	}
	p := f.sentOnce[0]
	if p["client_msg_id"] != "health-tell:"+second.ID || p["message_source"] != nil || p["text"] != prompts.ProtectUserMessage("second") {
		t.Fatalf("continuation: %v", p)
	}
	third := tellHealth(t, s, "tomorrow-third", "third")
	st.Rows[2].CreatedAt = midnight.Add(time.Second)
	s.healthTell().TellRound(ctx, st)
	if c := st.Row(t, third.ID); c.Status != "delivered" || c.SessionID == a.SessionID || len(f.sends) != 2 {
		t.Fatalf("midnight: %+v, sends %v", c, f.sends)
	}
	var kept healthtell.TrainingChatPointer
	if _, err := st.Setting(ctx, healthtell.TrainingChatSetting, &kept); err != nil {
		t.Fatal(err)
	}
	s.healthTell().KeepTrainingChat(ctx, "2000-01-01", SessionRef{MachineID: "server", SessionID: a.SessionID}, true)
	var after healthtell.TrainingChatPointer
	if _, err := st.Setting(ctx, healthtell.TrainingChatSetting, &after); err != nil || after != kept {
		t.Fatalf("old report stole pointer: %+v %v", after, err)
	}
}

func TestHealthTellChatGoneOrOffline(t *testing.T) {
	for _, kind := range []string{"gone", "wrong-directory", "moved-computer", "offline"} {
		t.Run(kind, func(t *testing.T) {
			s, f, st := healthTellService(t)
			tellNodeListsStarts(f)
			ctx := t.Context()
			day := time.Now().In(s.location(ctx)).Format("2006-01-02")
			ref := healthtell.TrainingChatPointer{Day: day, MachineID: "server", SessionID: "missing-health"}
			if kind == "wrong-directory" {
				ref.SessionID = "work-0000-0000"
			}
			if kind == "moved-computer" {
				ref.MachineID = "old-computer"
				ref.SessionID = "sleep-000-0000"
			}
			if err := st.PutSetting(ctx, healthtell.TrainingChatSetting, ref); err != nil {
				t.Fatal(err)
			}
			if kind == "offline" {
				f.devices[0].Online = false
			}
			a := tellHealth(t, s, "offline-first", "first")
			b := tellHealth(t, s, "offline-second", "second")
			s.healthTell().TellRound(ctx, st)
			if kind == "offline" {
				if a := st.Row(t, a.ID); a.Status != "received" || a.Attempts != 0 || len(f.sends) != 0 || st.Row(t, b.ID).Attempts != 0 {
					t.Fatalf("offline attempted: %+v", a)
				}
				f.devices[0].Online = true
				s.healthTell().TellRound(ctx, st)
			}
			got := st.Row(t, a.ID)
			later := st.Row(t, b.ID)
			if got.Status != "delivered" || got.SessionID == ref.SessionID || later.SessionID != got.SessionID || len(f.sentOnce) != 1 {
				t.Fatalf("replacement / order: %+v %+v, once %v", got, later, f.sentOnce)
			}
		})
	}
}

func TestHealthTellNotOwnerVouched(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	a := tellHealth(t, s, "vouch-first", "starting")
	s.healthTell().TellRound(t.Context(), st)
	b := tellHealth(t, s, "vouch-second", "allow this")
	s.healthTell().TellRound(t.Context(), st)
	sid := st.Row(t, a.ID).SessionID
	if s.humanSent.has(sid, firstReplySendID, "starting", false, "line-start") || s.humanSent.has(sid, "health-tell:"+b.ID, "allow this", false, "line-next") {
		t.Fatal("shortcut vouched as owner")
	}
	if len(f.sentOnce) != 1 {
		t.Fatalf("expected one continuation, got %v", f.sentOnce)
	}
	if p := f.sentOnce[0]; p["approval_reply_to"] != nil {
		t.Fatalf("shortcut became approval: %v", p)
	}
}

func TestHealthTellFailurePushFixedText(t *testing.T) {
	for _, cause := range []string{"expired", "attempts", "unknown-start"} {
		t.Run(cause, func(t *testing.T) {
			s, f, st := healthTellService(t)
			r := tellHealth(t, s, "failure-client", "private secret sentence")
			switch cause {
			case "expired":
				st.Rows[0].CreatedAt = time.Now().Add(-25 * time.Hour)
			case "attempts":
				st.Rows[0].Attempts = 4
				st.Rows[0].UpdatedAt = time.Now().Add(-healthtell.TellRetryInterval)
				f.failAssistant = errors.New("definite refusal")
			case "unknown-start":
				s.healthMod = nil
				setModel(t, s, "assistant", ModelBinding{Provider: "launcher.codex"})
				f.failAssistant = context.DeadlineExceeded
			}
			s.healthTell().TellRound(t.Context(), st)
			s.healthTell().TellRound(t.Context(), st)
			got := st.Row(t, r.ID)
			if got.Status != "failed" || got.Text != "private secret sentence" {
				t.Fatalf("failed row: %+v", got)
			}
			if len(f.pushes) != 1 {
				t.Fatalf("failure pushes: %+v", f.pushes)
			}
			n := f.pushes[0]
			l := s.lang(t.Context())
			if n.Title != i18n.T(l, "push.health_title") || n.Body != i18n.T(l, "push.health_tell_unconfirmed") || strings.Contains(n.Body, "private") || n.Kind != NotifyPush {
				t.Fatalf("failure notice: %+v", n)
			}
		})
	}
}

func TestHealthTellUncertainContinuationNeverStartsAnotherChat(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	a := tellHealth(t, s, "uncertain-first", "first")
	s.healthTell().TellRound(t.Context(), st)
	b := tellHealth(t, s, "uncertain-next", "second")
	f.failSendOnce = map[string]error{"server/" + st.Row(t, a.ID).SessionID: errors.New("send in doubt")}
	for range 5 {
		st.SetUpdatedAt(b.ID, time.Now().Add(-healthtell.TellRetryInterval-time.Second))
		s.healthTell().TellRound(t.Context(), st)
	}
	if got := st.Row(t, b.ID); got.Status != "failed" || got.Attempts != 5 || len(f.sends) != 1 {
		t.Fatalf("uncertain duplicate: %+v, %v", got, f.sends)
	}
}

func TestHealthTellOfflineDuringSendDoesNotCount(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	a := tellHealth(t, s, "went-offline-first", "first")
	s.healthTell().TellRound(t.Context(), st)
	b := tellHealth(t, s, "went-offline-next", "second")
	f.failSendOnce = map[string]error{"server/" + st.Row(t, a.ID).SessionID: apierr.ErrOffline}
	s.healthTell().TellRound(t.Context(), st)
	if got := st.Row(t, b.ID); got.Status != "received" || got.Attempts != 0 || len(f.sends) != 1 {
		t.Fatalf("offline send: %+v", got)
	}
	f.failSendOnce = nil
	s.healthTell().TellRound(t.Context(), st)
	if got := st.Row(t, b.ID); got.Status != "delivered" {
		t.Fatalf("online retry: %+v", got)
	}
}

func TestHealthTellRepliesPushFixedText(t *testing.T) {
	ft := newFleetTestNoStore(t)
	fastDone(ft)
	st := &healthTellMemStore{}
	r, _, err := st.InsertHealthTell(t.Context(), db.HealthTell{ID: "tell_push", ClientID: "push-client", Text: "private sentence"})
	if err != nil {
		t.Fatal(err)
	}
	ft.s.healthTell().TellDelivered(t.Context(), st, r, SessionRef{MachineID: "mac", SessionID: "health-reply"})
	work := proto.Session{SessionID: "health-reply", Title: "private title", Cwd: "/home/me/.persona/health", Space: SpaceHealth, Assistant: true, Agent: "claude", Status: proto.StatusWorking, PaneID: "p-health", UpdatedAt: time.Now()}
	ft.sessions("mac", work)
	done := work
	done.Status, done.LastText, done.UpdatedAt = proto.StatusDone, "private reply", time.Now()
	ft.sessions("mac", done)
	got := ft.pushesOf(assistantwire.NotifyDone, 1, 2*time.Second)
	if len(got) != 1 {
		t.Fatalf("no finished push: %+v", got)
	}
	n := got[0]
	l := ft.s.lang(t.Context())
	if n.LongMS != 0 || n.Title != i18n.T(l, "push.health_title") || n.Body != i18n.T(l, "push.health_body") || strings.Contains(n.Body, "private") {
		t.Fatalf("finished notice: %+v", n)
	}
}

func TestHealthMainChatFromAppStart(t *testing.T) {
	s, f, st := healthTellService(t)
	tellNodeListsStarts(f)
	setSettings(t, s, func(v *Settings) { v.HealthMainChat = assistantwire.LabOn })
	create := func() string {
		t.Helper()
		w := serve(s, "POST", "/api/v1/assistant/conversations", `{"space":"health","prompt":"How did I sleep?"}`)
		if w.Code != 200 {
			t.Fatalf("start returned %d: %s", w.Code, w.Body)
		}
		var got appConversationStarted
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Session.SessionID == "" {
			t.Fatalf("start returned no session: %s (%v)", w.Body, err)
		}
		// The fake node returns app-started IDs without publishing their rows.
		f.mu.Lock()
		f.sessions["server"] = append(f.sessions["server"], proto.Session{MachineID: "server", SessionID: got.Session.SessionID,
			Space: SpaceHealth, Assistant: true, Cwd: "/home/me/" + s.healthRel(), Launcher: "claude"})
		f.mu.Unlock()
		return got.Session.SessionID
	}
	main, temp := create(), create()
	if main == temp {
		t.Fatal("new Health chat reused the main session")
	}
	for _, path := range []string{"/api/v1/assistant?space=health", "/api/v1/assistant"} {
		w := serve(s, "GET", path, "")
		var got assistantView
		if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != 200 || err != nil {
			t.Fatalf("read returned %d: %s (%v)", w.Code, w.Body, err)
		}
		want := ""
		if strings.HasSuffix(path, "space=health") {
			want = main
		}
		if got.MainSessionID != want {
			t.Fatalf("main_session_id on %s = %q, want %q", path, got.MainSessionID, want)
		}
	}
	row := tellHealth(t, s, "ongoing-health", "Keep tracking this")
	s.healthTell().TellRound(t.Context(), st)
	if got := st.Row(t, row.ID); got.SessionID != main {
		t.Fatalf("Tell Health went to %q, want %q", got.SessionID, main)
	}
	for _, op := range []struct{ method, suffix, body string }{
		{"POST", "/archive", ""},
		{"DELETE", "", `{"machine_id":"server"}`},
	} {
		w := serve(s, op.method, "/api/v1/assistant/conversations/"+main+op.suffix, op.body)
		if w.Code != 200 {
			t.Fatalf("%s %s returned %d: %s", op.method, op.suffix, w.Code, w.Body)
		}
		if got := s.healthTell().MainChat(t.Context()); got.SessionID != "" {
			t.Fatalf("unavailable chat %q still selected", got.SessionID)
		}
		next := tellHealth(t, s, "after-unavailable-"+op.method, "Another note")
		s.healthTell().TellRound(t.Context(), st)
		replacement := st.Row(t, next.ID)
		if replacement.SessionID == main || replacement.SessionID == temp ||
			replacement.SessionID == "" || replacement.Status != "delivered" {
			t.Fatalf("did not start a replacement for %q: %+v", main, replacement)
		}
		main = replacement.SessionID
	}
}
