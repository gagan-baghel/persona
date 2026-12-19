package meetingbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

type stepClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newStepClock(start time.Time) *stepClock {
	return &stepClock{cur: start.UTC()}
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *stepClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	out := c.cur
	c.mu.Unlock()
	return out
}

func assertWrappedUpLikeOwnerStop(t *testing.T, feishu *fakeFeishuServer, capPort *fakeCapturePort, recID string, expectFeedEnd bool) {
	t.Helper()
	finalUpload, ok := capPort.lastPut()
	if !ok || !finalUpload.Complete || finalUpload.EndedAt == nil {
		t.Fatalf("final upload = %+v (ok=%v), want Complete=true with EndedAt", finalUpload, ok)
	}
	if feishu.leaveCount() != 1 {
		t.Fatalf("BotLeave calls = %d, want 1", feishu.leaveCount())
	}
	if expectFeedEnd {
		capPort.mu.Lock()
		feed := capPort.feeds[recID]
		capPort.mu.Unlock()
		if feed == nil || !feed.ended {
			t.Fatalf("expected CaptureFeed.End to be called on wrap-up")
		}
	}
	// Live card was sent on join and updated on wrap-up.
	if len(feishu.sentCardsSnapshot()) != 1 {
		t.Fatalf("sentCards = %d, want 1", len(feishu.sentCardsSnapshot()))
	}
	if len(feishu.updatedCardsSnapshot()) == 0 {
		t.Fatalf("expected meeting card to be updated on wrap-up, got 0 updates")
	}
}

func TestIsTerminalMeetingErrorClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "ErrMeetingEnded sentinel", err: larkmeetingwire.ErrMeetingEnded, want: true},
		{name: "code 20001 meeting ended", err: &botcard.APIError{Op: "bot events", Code: 20001, Msg: "meeting has ended"}, want: true},
		{name: "code 121104 bot not in meeting", err: &botcard.APIError{Op: "bot events", Code: 121104, Msg: "bot not in meeting"}, want: true},
		{name: "code 131006 meeting not found", err: &botcard.APIError{Op: "meeting get", Code: 131006, Msg: "meeting not found"}, want: true},
		{name: "code 121005 meeting not exist", err: &botcard.APIError{Op: "meeting get", Code: 121005, Msg: "meeting not exist"}, want: true},
		{name: "unknown code with not in the meeting msg", err: &botcard.APIError{Op: "bot events", Code: 199999, Msg: "bot is not in the meeting"}, want: true},
		{name: "unknown code with removed from meeting msg", err: &botcard.APIError{Op: "bot events", Code: 199999, Msg: "bot was removed from the meeting"}, want: true},
		{name: "unknown code with Chinese ended msg", err: &botcard.APIError{Op: "bot events", Code: 199999, Msg: "机器人不在会议中"}, want: true}, // i18n-ignore: third-party Feishu error fixture
		{name: "permission denied 99991672", err: &botcard.APIError{Op: "meeting get", Code: 99991672, Msg: "missing scope"}, want: false},
		{name: "rate limited 99991400", err: &botcard.APIError{Op: "bot events", Code: 99991400, Msg: "rate limit exceeded"}, want: false},
		{name: "token expired", err: &botcard.APIError{Op: "bot events", Code: 99991663, Msg: "invalid access token"}, want: false},
		{name: "131006 with explicit permission denied text", err: &botcard.APIError{Op: "meeting get", Code: 131006, Msg: "permission denied for scope"}, want: false},
		{name: "transient server 500", err: &botcard.APIError{Op: "bot events", Code: 500000, Msg: "internal server error"}, want: false},
		{name: "context deadline", err: context.DeadlineExceeded, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "network url error", err: &url.Error{Op: "Get", URL: "https://open.example.com/vc", Err: errors.New("connection reset")}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTerminalMeetingError(tc.err); got != tc.want {
				t.Fatalf("isTerminalMeetingError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestAutoLeaveTerminalAPIErrors(t *testing.T) {
	cases := []struct {
		name      string
		source    string // "events" or "meeting_get"
		code      int
		msg       string
		leaveCode int
	}{
		{name: "BotEvents 121104 bot removed", source: "events", code: 121104, msg: "bot not in meeting", leaveCode: 121104},
		{name: "BotEvents 131006 meeting not found", source: "events", code: 131006, msg: "meeting not found", leaveCode: 131006},
		{name: "BotEvents 121005 meeting not exist", source: "events", code: 121005, msg: "meeting not exist", leaveCode: 131006},
		{name: "BotEvents terminal message on other code", source: "events", code: 199001, msg: "bot is not in the meeting", leaveCode: 121104},
		{name: "MeetingGet 131006 meeting not found", source: "meeting_get", code: 131006, msg: "meeting not found", leaveCode: 131006},
		{name: "MeetingGet 121104 bot removed", source: "meeting_get", code: 121104, msg: "bot not in meeting", leaveCode: 121104},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			feishu := newFakeFeishuServer(t)
			feishu.leaveCode = tc.leaveCode
			feishu.eventPages = []map[string]any{
				{
					"code": 0,
					"data": map[string]any{
						"page_token": "tok_1",
						"events": []any{
							map[string]any{
								"event_type": "transcript_received",
								"payload": map[string]any{
									"transcript_received_items": []any{
										map[string]any{"speaker": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": "Discussed rollout.", "sentence_id": "s1", "start_time_ms": "1000"},
									},
								},
							},
						},
					},
				},
			}
			capPort := newFakeCapturePort(true)
			runCtx, cancel := context.WithCancel(t.Context())
			defer cancel()

			svc := NewService(&fakeHost{
				t: t, runCtx: runCtx, client: feishu.client(),
				ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
			})
			svc.SetIntervals(15*time.Millisecond, time.Hour)
			svc.Start(runCtx)

			svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "123123123", CallID: "c_term", Topic: "Rollout", InviterOpenID: "ou_owner"})
			waitUntil(t, "initial events poll", func() bool { return feishu.eventsHits.Load() >= 1 })

			if tc.source == "events" {
				feishu.setEventError(tc.code, tc.msg)
			} else {
				feishu.setMeetingError(tc.code, tc.msg)
			}

			waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
			defer waitCancel()
			if err := svc.Wait(waitCtx); err != nil {
				t.Fatalf("session did not end on %s: %v", tc.name, err)
			}
			assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
		})
	}

	t.Run("non-terminal BotEvents error does not block periodic MeetingGet end detection", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		capPort := newFakeCapturePort(true)
		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()

		svc := NewService(&fakeHost{
			t: t, runCtx: runCtx, client: feishu.client(),
			ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetIntervals(15*time.Millisecond, time.Hour)
		svc.SetStatusPollInterval(25 * time.Millisecond)
		svc.Start(runCtx)

		svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "321321321", CallID: "c_err", InviterOpenID: "ou_owner"})
		waitUntil(t, "initial poll", func() bool { return feishu.eventsHits.Load() >= 1 })

		// Inject a non-terminal transient error on BotEvents: session must stay alive while meeting is live,
		// and periodic MeetingGet must keep running and end the session once status flips to 3.
		feishu.setEventError(500001, "temporary upstream failure")
		beforeHits := feishu.meetingHits.Load()
		waitUntil(t, "MeetingGet polled despite BotEvents error", func() bool {
			return feishu.meetingHits.Load() >= beforeHits+2
		})
		if svc.findSession(feishu.joinMeetingID, "") == nil {
			t.Fatal("session prematurely ended on non-terminal BotEvents error")
		}

		feishu.setMeetingStatus(int(larkmeetingwire.MeetingStatusEnded))
		waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
		defer waitCancel()
		if err := svc.Wait(waitCtx); err != nil {
			t.Fatalf("session did not end via MeetingGet after non-terminal BotEvents error: %v", err)
		}
		assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
	})

	t.Run("restart recovery finalizes without rejoining when MeetingGet returns 131006", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		feishu.setMeetingError(131006, "meeting not found")
		feishu.leaveCode = 131006

		capPort := newFakeCapturePort(false)
		recID := RecordingID("7000131006")
		started := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
		capPort.revs[recID] = 2
		capPort.actives[recID] = recordingwire.ActiveCapture{
			ID:            recordingwire.ID(recID),
			Revision:      2,
			StartedAt:     started,
			Duration:      60,
			Title:         "Gone Meeting",
			Device:        recordingwire.DeviceLark,
			Attendance:    recordingwire.AttendanceListener,
			Transcription: recordingwire.TranscriptionDevice,
			Capture: recordingwire.MeetingCapture{
				Kind:      recordingwire.CaptureKindLark,
				MeetingID: "7000131006",
				MeetingNo: "131006000",
				BotOpenID: "ou_bot_self",
				JoinedAt:  started,
			},
			Segments: []kbwire.RecordingSegment{{Start: 1, End: 5, Text: "Last point."}},
		}

		svc := NewService(&fakeHost{
			t: t, runCtx: t.Context(), client: feishu.client(),
			ownerOpenID: "ou_owner", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(func() time.Time { return started.Add(5 * time.Minute) })
		svc.Start(t.Context())

		if feishu.joinCount() != 0 {
			t.Fatalf("joinCount = %d, want 0", feishu.joinCount())
		}
		finalUpload, ok := capPort.lastPut()
		if !ok || !finalUpload.Complete {
			t.Fatalf("expected finalized complete upload, got %+v (ok=%v)", finalUpload, ok)
		}
	})
}

func TestAutoLeavePeriodicStatusPollRegardlessOfContinuousNewEvents(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.eventPageFn = func(call int, _ string) map[string]any {
		return map[string]any{
			"code": 0,
			"data": map[string]any{
				"page_token": fmt.Sprintf("tok_%d", call),
				"events": []any{
					map[string]any{
						"event_type": "transcript_received",
						"payload": map[string]any{
							"transcript_received_items": []any{
								map[string]any{
									"speaker":       map[string]any{"user_name": "Alex", "id": "ou_owner"},
									"text":          fmt.Sprintf("Live sentence %d", call),
									"sentence_id":   fmt.Sprintf("s_%d", call),
									"start_time_ms": fmt.Sprintf("%d", call*1000),
								},
							},
						},
					},
				},
			},
		}
	}

	capPort := newFakeCapturePort(true)
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()

	svc := NewService(&fakeHost{
		t: t, runCtx: runCtx, client: feishu.client(),
		ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
	})
	svc.SetIntervals(15*time.Millisecond, time.Hour)
	svc.SetStatusPollInterval(30 * time.Millisecond)
	svc.Start(runCtx)

	svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "555444333", CallID: "c_periodic", InviterOpenID: "ou_owner"})
	waitUntil(t, "periodic MeetingGet runs despite continuous new events", func() bool {
		return feishu.eventsHits.Load() >= 3 && feishu.meetingHits.Load() >= 3
	})

	// Flip MeetingGet to status 3 while BotEvents keeps streaming new items: session must still end.
	feishu.setMeetingStatus(int(larkmeetingwire.MeetingStatusEnded))
	waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
	defer waitCancel()
	if err := svc.Wait(waitCtx); err != nil {
		t.Fatalf("session did not end on periodic MeetingGet status 3 while events streamed: %v", err)
	}
	assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
}

func TestAutoLeaveReplayedEventsDoNotCountAsNewOrDelayEnd(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	clk := newStepClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))

	replayedPage := map[string]any{
		"code": 0,
		"data": map[string]any{
			"page_token": "tok_stuck",
			"events": []any{
				map[string]any{
					"event_type": "transcript_received",
					"payload": map[string]any{
						"transcript_received_items": []any{
							map[string]any{"speaker": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": "Goodbye everyone.", "sentence_id": "s_bye", "start_time_ms": "1000"},
						},
					},
				},
				map[string]any{
					"event_type": "chat_received",
					"payload": map[string]any{
						"chat_received_items": []any{
							map[string]any{"sender": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": "See you", "msg_id": "m_bye", "time_ms": "2000"},
						},
					},
				},
				map[string]any{
					"event_type": "magic_share_started",
					"payload": map[string]any{
						"magic_share_started_items": []any{
							map[string]any{"share_id": "sh_bye", "operator": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "share_doc": map[string]any{"url": "https://docs.example.com/docx/notes", "title": "Notes"}},
						},
					},
				},
				map[string]any{
					"event_id":   "ev_p_join_1",
					"event_type": "participant_joined",
					"time_ms":    "1000",
					"payload": map[string]any{
						"participant_joined_items": []any{
							map[string]any{"participant": map[string]any{"id": "ou_owner", "user_name": "Alex"}},
						},
					},
				},
			},
		},
	}

	// Unit check directly on ingestPage: first ingest returns gotNew=true, replays return gotNew=false and leave lastSpeechAt untouched.
	capPort := newFakeCapturePort(false)
	host := &fakeHost{
		t: t, runCtx: t.Context(), client: feishu.client(),
		ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
	}
	svc := NewService(host)
	svc.SetClock(clk.Now)
	sess := newSession(svc, feishu.client(), capPort, "123", "70001", "Replay Unit")
	sess.botOpenID = "ou_bot_self"
	sess.sessionOpenedAt = clk.Now()
	sess.lastSpeechAt = clk.Now()

	page := larkmeetingwire.EventsPage{
		Transcripts: []larkmeetingwire.TranscriptItem{
			{Speaker: "Alex", SpeakerOpenID: "ou_owner", Text: "Goodbye.", SentenceID: "s1", StartTimeMs: 1000},
		},
		Chats: []larkmeetingwire.ChatItem{
			{Sender: "Alex", SenderOpenID: "ou_owner", Text: "Bye", MessageID: "m1", TimeMs: 2000},
		},
		Shares: []larkmeetingwire.ShareItem{
			{Action: larkmeetingwire.ShareStarted, ShareID: "sh1", URL: "https://docs.example.com/docx/1", SharedBy: "Alex", SharedByOpenID: "ou_owner"},
		},
		Participants: []larkmeetingwire.ParticipantEvent{
			{Action: larkmeetingwire.ParticipantJoined, UserName: "Alex", OpenID: "ou_owner", EventID: "ev_j1", TimeMs: 1000},
		},
	}
	if gotNew, _ := sess.ingestPage(page); !gotNew {
		t.Fatal("first ingestPage returned gotNew=false, want true")
	}
	speechAtFirst := sess.lastSpeechAt

	clk.Advance(5 * time.Minute)
	if gotNew, _ := sess.ingestPage(page); gotNew {
		t.Fatal("replayed ingestPage returned gotNew=true, want false")
	}
	if !sess.lastSpeechAt.Equal(speechAtFirst) {
		t.Fatalf("replayed transcript advanced lastSpeechAt from %v to %v", speechAtFirst, sess.lastSpeechAt)
	}

	// Replaying a [joined, left] participant pair without EventID/TimeMs after the user already left must also return gotNew=false.
	if gotNew, _ := sess.ingestPage(larkmeetingwire.EventsPage{
		Participants: []larkmeetingwire.ParticipantEvent{
			{Action: larkmeetingwire.ParticipantLeft, UserName: "Alex", OpenID: "ou_owner", EventID: "ev_l1", TimeMs: 3000},
		},
	}); !gotNew {
		t.Fatal("participant_left returned gotNew=false, want true")
	}
	// Replaying the earlier joined event (same EventID) must NOT resurrect Alex.
	if gotNew, _ := sess.ingestPage(larkmeetingwire.EventsPage{
		Participants: []larkmeetingwire.ParticipantEvent{
			{Action: larkmeetingwire.ParticipantJoined, UserName: "Alex", OpenID: "ou_owner", EventID: "ev_j1", TimeMs: 1000},
		},
	}); gotNew || len(sess.activeHumans) != 0 {
		t.Fatalf("replayed old participant_joined resurrected Alex: gotNew=%v active=%v", gotNew, sess.activeHumans)
	}
	// Replaying an untagged [joined, left] pair for already-left Alex must keep gotNew=false.
	if gotNew, _ := sess.ingestPage(larkmeetingwire.EventsPage{
		Participants: []larkmeetingwire.ParticipantEvent{
			{Action: larkmeetingwire.ParticipantJoined, UserName: "Alex", OpenID: "ou_owner"},
			{Action: larkmeetingwire.ParticipantLeft, UserName: "Alex", OpenID: "ou_owner"},
		},
	}); gotNew || len(sess.activeHumans) != 0 {
		t.Fatalf("replayed untagged [joined, left] pair marked new or altered presence: gotNew=%v active=%v", gotNew, sess.activeHumans)
	}

	// Live session check: continuous replayed pages neither keep inactivity alive nor suppress MeetingGet.
	feishu.eventPages = []map[string]any{replayedPage}
	feishu.repeatLastPage = true
	liveCap := newFakeCapturePort(true)
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()

	liveClk := newStepClock(time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC))
	liveSvc := NewService(&fakeHost{
		t: t, runCtx: runCtx, client: feishu.client(),
		ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: liveCap,
	})
	liveSvc.SetClock(liveClk.Now)
	liveSvc.SetIntervals(15*time.Millisecond, time.Hour)
	liveSvc.SetAutoLeaveTimeouts(-1, 15*time.Minute, 4*time.Hour)
	liveSvc.Start(runCtx)

	liveSvc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "777111222", CallID: "c_replay", InviterOpenID: "ou_owner"})
	waitUntil(t, "multiple replayed polls", func() bool { return feishu.eventsHits.Load() >= 4 })

	// Advance clock 16 minutes while replayed events keep arriving: must still end on inactivity_timeout.
	liveClk.Advance(16 * time.Minute)
	waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
	defer waitCancel()
	if err := liveSvc.Wait(waitCtx); err != nil {
		t.Fatalf("replayed events prevented inactivity auto-leave: %v", err)
	}
	assertWrappedUpLikeOwnerStop(t, feishu, liveCap, RecordingID(feishu.joinMeetingID), true)
}

func TestAutoLeaveAloneInMeeting(t *testing.T) {
	t.Run("MeetingGet final_leave_time and status=4 leaves after 2 minutes", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		clk := newStepClock(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
		capPort := newFakeCapturePort(true)
		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()

		svc := NewService(&fakeHost{
			t: t, runCtx: runCtx, client: feishu.client(),
			ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(clk.Now)
		svc.SetIntervals(15*time.Millisecond, time.Hour)
		svc.SetStatusPollInterval(20 * time.Millisecond)
		svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
		svc.Start(runCtx)

		svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "200100100", CallID: "c_alone1", InviterOpenID: "ou_owner"})
		waitUntil(t, "initial poll", func() bool { return feishu.eventsHits.Load() >= 1 })

		// Alex leaves in MeetingGet (status=4, final_leave_time set); bot remains active.
		feishu.setParticipants([]map[string]any{
			{"id": map[string]any{"open_id": "ou_owner"}, "user_name": "Alex", "status": 4, "first_join_time": "1700000000", "final_leave_time": "1700000600"},
			{"id": map[string]any{"open_id": "ou_bot_self"}, "user_name": "Persona Bot", "status": 2, "first_join_time": "1700000005"},
		})
		beforeHits := feishu.meetingHits.Load()
		waitUntil(t, "MeetingGet observes alone state", func() bool { return feishu.meetingHits.Load() >= beforeHits+2 })

		// At 1m50s alone, bot must NOT leave yet.
		clk.Advance(110 * time.Second)
		waitUntil(t, "poll at 1m50s", func() bool { return feishu.meetingHits.Load() >= beforeHits+4 })
		if svc.findSession(feishu.joinMeetingID, "") == nil {
			t.Fatal("bot left before the 2-minute alone timeout")
		}

		// Crossing 2 minutes alone -> bot wraps up and leaves.
		clk.Advance(15 * time.Second)
		waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
		defer waitCancel()
		if err := svc.Wait(waitCtx); err != nil {
			t.Fatalf("bot did not leave after 2 minutes alone: %v", err)
		}
		assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
	})

	t.Run("participant_left with static MeetingGet list leaves after 2 minutes and rejoin cancels timer", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		// MeetingGet returns a static cumulative participant list without status or leave_time.
		feishu.setParticipants([]map[string]any{
			{"id": map[string]any{"open_id": "ou_owner"}, "user_name": "Alex"},
			{"id": map[string]any{"open_id": "ou_bot_self"}, "user_name": "Persona Bot"},
		})
		clk := newStepClock(time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC))
		capPort := newFakeCapturePort(true)
		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()

		svc := NewService(&fakeHost{
			t: t, runCtx: runCtx, client: feishu.client(),
			ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(clk.Now)
		svc.SetIntervals(15*time.Millisecond, time.Hour)
		svc.SetStatusPollInterval(20 * time.Millisecond)
		svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
		svc.Start(runCtx)

		svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "200200200", CallID: "c_alone2", InviterOpenID: "ou_owner"})
		waitUntil(t, "initial poll", func() bool { return feishu.eventsHits.Load() >= 1 })

		// 1. Alex leaves via BotEvents; after 1 minute Alex rejoins via BotEvents -> timer must reset.
		feishu.appendEventPage(map[string]any{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_left_1",
				"events": []any{
					map[string]any{
						"event_id":   "ev_left_1",
						"event_type": "participant_left",
						"payload": map[string]any{
							"participant_left_items": []any{
								map[string]any{"participant": map[string]any{"id": "ou_owner", "user_name": "Alex"}},
							},
						},
					},
				},
			},
		})
		waitUntil(t, "first leave ingested", func() bool { return feishu.eventsHits.Load() >= 3 })
		clk.Advance(90 * time.Second)
		feishu.appendEventPage(map[string]any{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_rejoin",
				"events": []any{
					map[string]any{
						"event_id":   "ev_rejoin_1",
						"event_type": "participant_joined",
						"payload": map[string]any{
							"participant_joined_items": []any{
								map[string]any{"participant": map[string]any{"id": "ou_owner", "user_name": "Alex"}},
							},
						},
					},
				},
			},
		})
		beforeHits := feishu.eventsHits.Load()
		waitUntil(t, "rejoin ingested", func() bool { return feishu.eventsHits.Load() >= beforeHits+2 })
		clk.Advance(90 * time.Second)
		waitUntil(t, "still active after rejoin", func() bool { return feishu.eventsHits.Load() >= beforeHits+4 })
		if svc.findSession(feishu.joinMeetingID, "") == nil {
			t.Fatal("bot left even though human rejoined before 2 minutes")
		}

		// 2. Alex leaves again; static MeetingGet polls keep returning Alex without status/leave_time,
		//    which must NOT resurrect Alex, so the bot leaves 2 minutes later.
		feishu.appendEventPage(map[string]any{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_left_2",
				"events": []any{
					map[string]any{
						"event_id":   "ev_left_2",
						"event_type": "participant_left",
						"payload": map[string]any{
							"participant_left_items": []any{
								map[string]any{"participant": map[string]any{"id": "ou_owner", "user_name": "Alex"}},
							},
						},
					},
				},
			},
		})
		mh := feishu.meetingHits.Load()
		waitUntil(t, "static MeetingGet polled after second leave", func() bool { return feishu.meetingHits.Load() >= mh+2 })
		clk.Advance(125 * time.Second)

		waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
		defer waitCancel()
		if err := svc.Wait(waitCtx); err != nil {
			t.Fatalf("bot did not leave after second participant_left: %v", err)
		}
		assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
	})

	t.Run("empty participants from MeetingGet does not trigger false alone leave", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		feishu.setParticipants(nil)
		clk := newStepClock(time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC))
		capPort := newFakeCapturePort(true)
		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()

		svc := NewService(&fakeHost{
			t: t, runCtx: runCtx, client: feishu.client(),
			ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(clk.Now)
		svc.SetIntervals(15*time.Millisecond, time.Hour)
		svc.SetStatusPollInterval(20 * time.Millisecond)
		svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
		svc.Start(runCtx)

		svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "200300300", CallID: "c_noparts", InviterOpenID: "ou_owner"})
		waitUntil(t, "initial polls", func() bool { return feishu.meetingHits.Load() >= 2 })

		// Advance 5 minutes (past 2m alone, well under 15m inactivity): must stay active because presence is unknown.
		clk.Advance(5 * time.Minute)
		mh := feishu.meetingHits.Load()
		waitUntil(t, "polls at 5m", func() bool { return feishu.meetingHits.Load() >= mh+2 })
		if svc.findSession(feishu.joinMeetingID, "") == nil {
			t.Fatal("bot falsely left on alone timeout when MeetingGet returned no participants")
		}
		// Advancing past 15m inactivity cleanly falls back to inactivity_timeout.
		clk.Advance(11 * time.Minute)
		waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
		defer waitCancel()
		if err := svc.Wait(waitCtx); err != nil {
			t.Fatalf("bot did not fall back to inactivity timeout: %v", err)
		}
		assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
	})
}

func TestAutoLeaveInactivityWithAndWithoutAudio(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	clk := newStepClock(time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC))

	sendAudioCh := make(chan struct{}, 8)
	var audioReceived atomic.Int32
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFReady, Protocol: extwire.MeetingAudioProtocol})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)

		stopCh := make(chan struct{})
		go func() {
			defer close(stopCh)
			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var msg extwire.MeetingAudioFrame
				if json.Unmarshal(raw, &msg) == nil && msg.Type == extwire.MAFStop {
					doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
					_ = c.Write(ctx, websocket.MessageText, doneRaw)
					return
				}
			}
		}()

		chunk := make([]byte, 3200)
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-sendAudioCh:
				if err := c.Write(ctx, websocket.MessageBinary, chunk); err != nil {
					return
				}
				audioReceived.Add(1)
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	capPort := newFakeCapturePort(true)
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t: t, runCtx: runCtx, client: feishu.client(),
		ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		dialAudio: func(dctx context.Context, _ string) (meetingAudioConn, error) {
			wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
			c, _, err := websocket.Dial(dctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetClock(clk.Now)
	svc.SetIntervals(15*time.Millisecond, time.Hour)
	svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
	svc.Start(runCtx)

	svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "300100100", CallID: "c_inact", InviterOpenID: "ou_owner"})
	feed := <-capPort.lastFeedOpened

	// Advance 10 minutes and send a live audio chunk: audio keeps the session alive past 15m from start.
	clk.Advance(10 * time.Minute)
	sendAudioCh <- struct{}{}
	waitUntil(t, "audio forwarded into feed", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return len(feed.audio) >= 1 && audioReceived.Load() >= 1
	})

	// At +16m from start (16m no speech, only 6m since last audio): must stay active!
	clk.Advance(6 * time.Minute)
	eh := feishu.eventsHits.Load()
	waitUntil(t, "poll while audio recent", func() bool { return feishu.eventsHits.Load() >= eh+2 })
	if svc.findSession(feishu.joinMeetingID, "") == nil {
		t.Fatal("ended while audio was received less than 15 minutes ago")
	}

	// Advance 10 more minutes (now 26m since speech AND 16m since last audio): must auto-leave!
	clk.Advance(10 * time.Minute)
	waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
	defer waitCancel()
	if err := svc.Wait(waitCtx); err != nil {
		t.Fatalf("did not end after 15 minutes with no speech and no audio: %v", err)
	}
	assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
}

func TestAutoLeaveHardMaxDurationCapAndRecovery(t *testing.T) {
	t.Run("active meeting ends at hard total-duration cap", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		clk := newStepClock(time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC))
		capPort := newFakeCapturePort(true)
		runCtx, cancel := context.WithCancel(t.Context())
		defer cancel()

		svc := NewService(&fakeHost{
			t: t, runCtx: runCtx, client: feishu.client(),
			ownerOpenID: "ou_owner", ownerChatID: "oc_owner_dm", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(clk.Now)
		svc.SetIntervals(15*time.Millisecond, time.Hour)
		svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
		svc.Start(runCtx)

		svc.OnInvite(runCtx, larkmeetingwire.Invite{MeetingNo: "400100100", CallID: "c_maxdur", InviterOpenID: "ou_owner"})
		waitUntil(t, "initial poll", func() bool { return feishu.eventsHits.Load() >= 1 })

		// Keep speech fresh while stepping up to 3h55m -> must stay active.
		for i := 1; i <= 23; i++ {
			clk.Advance(10 * time.Minute)
			feishu.appendEventPage(map[string]any{
				"code": 0,
				"data": map[string]any{
					"page_token": fmt.Sprintf("tok_cap_%d", i),
					"events": []any{
						map[string]any{
							"event_type": "transcript_received",
							"payload": map[string]any{
								"transcript_received_items": []any{
									map[string]any{"speaker": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": fmt.Sprintf("Still talking %d", i), "sentence_id": fmt.Sprintf("s_cap_%d", i)},
								},
							},
						},
					},
				},
			})
			eh := feishu.eventsHits.Load()
			waitUntil(t, "speech poll", func() bool { return feishu.eventsHits.Load() >= eh+1 })
		}
		if svc.findSession(feishu.joinMeetingID, "") == nil {
			t.Fatal("ended before the 4-hour total-duration cap")
		}

		// Crossing 4 hours -> must leave even with active human and recent speech.
		clk.Advance(11 * time.Minute)
		waitCtx, waitCancel := context.WithTimeout(runCtx, 5*time.Second)
		defer waitCancel()
		if err := svc.Wait(waitCtx); err != nil {
			t.Fatalf("did not end at 4-hour hard duration cap: %v", err)
		}
		assertWrappedUpLikeOwnerStop(t, feishu, capPort, RecordingID(feishu.joinMeetingID), true)
	})

	t.Run("restart recovery finalizes capture already past max duration without rejoining", func(t *testing.T) {
		feishu := newFakeFeishuServer(t)
		capPort := newFakeCapturePort(false)
		recID := RecordingID("7000400400")
		started := time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)
		capPort.revs[recID] = 5
		capPort.actives[recID] = recordingwire.ActiveCapture{
			ID:            recordingwire.ID(recID),
			Revision:      5,
			StartedAt:     started,
			Duration:      600,
			Title:         "Runaway Meeting",
			Device:        recordingwire.DeviceLark,
			Attendance:    recordingwire.AttendanceListener,
			Transcription: recordingwire.TranscriptionDevice,
			Capture: recordingwire.MeetingCapture{
				Kind:      recordingwire.CaptureKindLark,
				MeetingID: "7000400400",
				MeetingNo: "400400400",
				BotOpenID: "ou_bot_self",
				JoinedAt:  started,
			},
			Segments: []kbwire.RecordingSegment{{Start: 1, End: 5, Text: "Old note."}},
		}

		svc := NewService(&fakeHost{
			t: t, runCtx: t.Context(), client: feishu.client(),
			ownerOpenID: "ou_owner", botOpenID: "ou_bot_self", enabled: true, cap: capPort,
		})
		svc.SetClock(func() time.Time { return started.Add(5 * time.Hour) })
		svc.Start(t.Context())

		if feishu.joinCount() != 0 {
			t.Fatalf("joinCount = %d, want 0 (already past max duration)", feishu.joinCount())
		}
		finalUpload, ok := capPort.lastPut()
		if !ok || !finalUpload.Complete {
			t.Fatalf("expected finalized complete upload, got %+v (ok=%v)", finalUpload, ok)
		}
		if feishu.leaveCount() != 1 {
			t.Fatalf("leaveCount = %d, want 1", feishu.leaveCount())
		}
	})
}
