//go:build !persona_without_lark && !persona_without_recording && !persona_without_voice && !persona_core_only

package all

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/modules/lark/feishubot"
	"github.com/nwverse/persona/server/internal/modules/lark/meetingbot"
	"github.com/nwverse/persona/server/internal/modules/voice"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

type larkMeetingE2EPlatform struct {
	srv *httptest.Server

	mu               sync.Mutex
	meetingID        string
	meetingStatus    int
	topic            string
	participants     []map[string]any
	eventPages       []map[string]any
	eventCursor      int
	eventErrCode     int
	eventErrMsg      string
	joinCalls        []map[string]any
	leaveCalls       []string
	eventTokens      []string
	eventsHits       atomic.Int32
	realtimeEndpoint string
	endpointHits     atomic.Int32
	sentCards        []string
	updatedCards     []struct{ messageID, content string }
}

func newLarkMeetingE2EPlatform(t *testing.T, meetingID, topic string) *larkMeetingE2EPlatform {
	t.Helper()
	p := &larkMeetingE2EPlatform{
		meetingID:     meetingID,
		meetingStatus: int(larkmeetingwire.MeetingStatusInProgress),
		topic:         topic,
		participants: []map[string]any{
			{"id": map[string]any{"open_id": "ou_owner"}, "user_name": "Alex"},
			{"id": map[string]any{"open_id": "ou_bot_e2e"}, "user_name": "Persona Bot"},
		},
	}
	p.srv = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *larkMeetingE2EPlatform) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "tok", "expire": 7200})
	case r.URL.Path == "/open-apis/bot/v3/info":
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "bot": map[string]any{"open_id": "ou_bot_e2e", "app_name": "Persona"}})
	case r.Method == http.MethodPost && r.URL.Path == "/open-apis/vc/v1/bots/join":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.mu.Lock()
		p.joinCalls = append(p.joinCalls, body)
		mid := p.meetingID
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"meeting_id": mid}})
	case r.Method == http.MethodPost && r.URL.Path == "/open-apis/vc/v1/bots/leave":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mid, _ := body["meeting_id"].(string)
		p.mu.Lock()
		p.leaveCalls = append(p.leaveCalls, mid)
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{}})
	case r.Method == http.MethodGet && r.URL.Path == "/open-apis/vc/v1/bots/events":
		p.eventsHits.Add(1)
		tok := r.URL.Query().Get("page_token")
		p.mu.Lock()
		p.eventTokens = append(p.eventTokens, tok)
		errCode, errMsg := p.eventErrCode, p.eventErrMsg
		var resp map[string]any
		if errCode == 0 && p.eventCursor < len(p.eventPages) {
			resp = p.eventPages[p.eventCursor]
			p.eventCursor++
		}
		p.mu.Unlock()
		if errCode != 0 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": errCode, "msg": errMsg})
			return
		}
		if resp == nil {
			resp = map[string]any{"code": 0, "data": map[string]any{"events": []any{}, "has_more": false}}
		}
		_ = json.NewEncoder(w).Encode(resp)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/open-apis/vc/v1/meetings/"):
		mid := strings.TrimPrefix(r.URL.Path, "/open-apis/vc/v1/meetings/")
		p.mu.Lock()
		status := p.meetingStatus
		topic := p.topic
		parts := slices.Clone(p.participants)
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"meeting": map[string]any{
					"id":           mid,
					"topic":        topic,
					"status":       status,
					"participants": parts,
				},
			},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/open-apis/vc/v1/realtime/endpoint":
		p.endpointHits.Add(1)
		p.mu.Lock()
		ep := p.realtimeEndpoint
		p.mu.Unlock()
		if ep == "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 9999, "msg": "no realtime endpoint"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"websocket_url": ep},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages":
		var body struct {
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.mu.Lock()
		p.sentCards = append(p.sentCards, body.Content)
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"message_id": "om_e2e_card", "chat_id": "oc_p2p"},
		})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages/"):
		msgID := strings.TrimPrefix(r.URL.Path, "/open-apis/im/v1/messages/")
		var body struct {
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.mu.Lock()
		p.updatedCards = append(p.updatedCards, struct{ messageID, content string }{msgID, body.Content})
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{}})
	default:
		http.NotFound(w, r)
	}
}

type larkMeetingE2EHost struct {
	t           *testing.T
	runCtx      context.Context
	client      *feishubot.Client
	ownerOpenID string
	botOpenID   string
	enabled     bool
	cap         recordingwire.Capture
	prefTr      string
	prefAtt     string
	dialAudio   func(ctx context.Context, kind string) (botport.MeetingAudioConn, error)
	dialVoice   func(ctx context.Context) (botport.MeetingVoiceConn, error)
	logMu       sync.Mutex
	logs        []string
}

func (h *larkMeetingE2EHost) BotClient() (botport.MeetingClient, string, string, string, bool) {
	return h.client, h.ownerOpenID, "oc_p2p", h.botOpenID, true
}
func (h *larkMeetingE2EHost) MeetingsEnabled() bool          { return h.enabled }
func (h *larkMeetingE2EHost) Capture() recordingwire.Capture { return h.cap }
func (h *larkMeetingE2EHost) HasMeetingAudio(kind string) bool {
	return h.dialAudio != nil && kind == string(recordingwire.CaptureKindLark)
}
func (h *larkMeetingE2EHost) DialMeetingAudio(ctx context.Context, kind string) (botport.MeetingAudioConn, error) {
	if h.dialAudio == nil {
		return nil, errors.New("no meeting audio provider")
	}
	return h.dialAudio(ctx, kind)
}
func (h *larkMeetingE2EHost) DialVoice(ctx context.Context) (botport.MeetingVoiceConn, error) {
	if h.dialVoice == nil {
		return nil, errors.New("no voice extension")
	}
	return h.dialVoice(ctx)
}
func (h *larkMeetingE2EHost) MeetingPreferences(context.Context) (string, string) {
	return h.prefTr, h.prefAtt
}
func (h *larkMeetingE2EHost) RunContext() context.Context { return h.runCtx }
func (h *larkMeetingE2EHost) Logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	h.logMu.Lock()
	h.logs = append(h.logs, msg)
	h.logMu.Unlock()
	h.t.Log(msg)
}
func (h *larkMeetingE2EHost) UserLang() i18n.Lang          { return i18n.En }
func (h *larkMeetingE2EHost) UserLocation() *time.Location { return time.UTC }
func (h *larkMeetingE2EHost) WebBase() string              { return "https://hub.example.test" }
func (h *larkMeetingE2EHost) DecorateOwnerCard(_ context.Context, c string) string {
	return c
}
func (h *larkMeetingE2EHost) Audit(context.Context, string, map[string]any) {}
func (h *larkMeetingE2EHost) IsMember() bool                                { return false }

type e2eWSMeetingAudioConn struct {
	conn *websocket.Conn
}

func (c *e2eWSMeetingAudioConn) Read(ctx context.Context) (bool, []byte, error) {
	typ, data, err := c.conn.Read(ctx)
	return typ == websocket.MessageBinary, data, err
}

func (c *e2eWSMeetingAudioConn) WriteText(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageText, data)
}

func (c *e2eWSMeetingAudioConn) WriteBinary(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageBinary, data)
}

func (c *e2eWSMeetingAudioConn) Close() error { return c.conn.CloseNow() }

type e2eIdleMeetingAudioConn struct {
	closed chan struct{}
	once   sync.Once
}

func newE2EIdleMeetingAudioConn() *e2eIdleMeetingAudioConn {
	return &e2eIdleMeetingAudioConn{closed: make(chan struct{})}
}

func (c *e2eIdleMeetingAudioConn) Read(ctx context.Context) (bool, []byte, error) {
	select {
	case <-c.closed:
		return false, nil, errors.New("closed")
	case <-ctx.Done():
		return false, nil, ctx.Err()
	}
}

func (c *e2eIdleMeetingAudioConn) WriteText(_ context.Context, data []byte) error {
	var f extwire.MeetingAudioFrame
	if json.Unmarshal(data, &f) == nil && f.Type == extwire.MAFStop {
		_ = c.Close()
	}
	return nil
}

func (c *e2eIdleMeetingAudioConn) WriteBinary(context.Context, []byte) error { return nil }

func (c *e2eIdleMeetingAudioConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func startMinutesAndFinalWorkers(env *captureE2EEnv) {
	env.workers.Go(func() { env.layer.FinalPasses(env.host.runCtx) })
	env.workers.Go(func() {
		for {
			select {
			case <-env.host.runCtx.Done():
				return
			case <-env.host.wakeCh:
				env.host.eng.RecordingProvider().WriteMinutes(env.host.runCtx, 10)
			}
		}
	})
}

func TestLarkMeetingEndToEndCaptionsToMinutes(t *testing.T) {
	env := newCaptureE2EEnv(t,
		voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
		`{"title":"Q4 Planning","decisions":[{"text":"Keep meeting bot gated off by default","line":1}],"actions":[{"who":"Bo","what":"Review recovery logs","line":2}]}`)
	startMinutesAndFinalWorkers(env)

	plat := newLarkMeetingE2EPlatform(t, "7000100200300", "Q4 Planning")
	started := time.Now().UTC()
	plat.eventPages = []map[string]any{
		{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_e2e_1",
				"events": []any{
					map[string]any{
						"event_type": "transcript_received",
						"payload": map[string]any{
							"transcript_received_items": []any{
								map[string]any{
									"speaker":       map[string]any{"user_name": "Alex", "id": "ou_owner"},
									"text":          "We will keep the meeting bot gated off by default.",
									"sentence_id":   "s1",
									"start_time_ms": fmt.Sprintf("%d", started.Add(1*time.Second).UnixMilli()),
									"end_time_ms":   fmt.Sprintf("%d", started.Add(4*time.Second).UnixMilli()),
								},
								map[string]any{
									"speaker":       map[string]any{"user_name": "Persona Bot", "id": "ou_bot_e2e"},
									"text":          "Bot self echo that must never enter minutes.",
									"sentence_id":   "s_echo",
									"start_time_ms": fmt.Sprintf("%d", started.Add(5*time.Second).UnixMilli()),
								},
								map[string]any{
									"speaker":       map[string]any{"user_name": "Bo", "id": "ou_bo"},
									"text":          "I will review the recovery logs after rollout.",
									"sentence_id":   "s2",
									"start_time_ms": "6000",
									"end_time_ms":   "9000",
								},
							},
						},
					},
				},
			},
		},
	}

	host := &larkMeetingE2EHost{
		t:           t,
		runCtx:      env.host.runCtx,
		client:      feishubot.New("cli_e2e", "secret", plat.srv.URL),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_e2e",
		enabled:     true,
		cap:         env.cap,
	}
	rawSvc := botport.NewMeetingService(host)
	svc, ok := rawSvc.(*meetingbot.Service)
	if !ok {
		t.Fatalf("botport.NewMeetingService returned %T, want *meetingbot.Service", rawSvc)
	}
	svc.SetIntervals(20*time.Millisecond, 60*time.Millisecond)
	svc.Start(env.host.runCtx)

	svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{
		EventID:       "evt_e2e_1",
		MeetingNo:     "987654321",
		CallID:        "call_e2e_1",
		Topic:         "Q4 Planning",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	recID := meetingbot.RecordingID("7000100200300")
	waitUntil(t, "initial poll processed", func() bool {
		return plat.eventsHits.Load() >= 1
	})

	// End via vc.bot.meeting_ended_v1.
	svc.OnEnded(env.host.runCtx, larkmeetingwire.Ended{MeetingID: "7000100200300", MeetingNo: "987654321"})
	if err := svc.Wait(env.host.runCtx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}

	waitUntil(t, "minutes generated from captions", func() bool {
		r, ok := env.host.eng.Store.Recording(recID)
		return ok && r.MinutesState == recordingwire.MinutesReady
	})

	prompt := env.host.model.lastPrompt()
	if !strings.Contains(prompt, "We will keep the meeting bot gated off by default.") {
		t.Fatalf("minutes prompt missing first caption:\n%s", prompt)
	}
	if !strings.Contains(prompt, "I will review the recovery logs after rollout.") {
		t.Fatalf("minutes prompt missing second caption:\n%s", prompt)
	}
	if strings.Contains(prompt, "Bot self echo") {
		t.Fatalf("minutes prompt must not contain bot self-echo:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Bo") {
		t.Fatalf("minutes prompt missing attendee Bo:\n%s", prompt)
	}

	plat.mu.Lock()
	leaves := slices.Clone(plat.leaveCalls)
	plat.mu.Unlock()
	if len(leaves) != 1 || leaves[0] != "7000100200300" {
		t.Fatalf("leaveCalls = %v, want [7000100200300]", leaves)
	}
}

func TestLarkMeetingEndToEndHubUnavailableFallbackAndOwnerStopAndRecovery(t *testing.T) {
	t.Run("hub unavailable falls back to captions and generates minutes", func(t *testing.T) {
		env := newCaptureE2EEnv(t,
			voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
			`{"title":"Fallback Standup","decisions":[{"text":"Use captions when hub transcription is offline","line":1}]}`)
		env.host.infoErr = errors.New("transcription provider offline")
		startMinutesAndFinalWorkers(env)

		plat := newLarkMeetingE2EPlatform(t, "7000333444555", "Fallback Standup")
		plat.eventPages = []map[string]any{
			{
				"code": 0,
				"data": map[string]any{
					"page_token": "tok_fb_1",
					"events": []any{
						map[string]any{
							"payload": map[string]any{
								"activity_event_type": "transcript_received",
								"transcript_received_items": []any{
									map[string]any{"speaker": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": "Use captions when hub transcription is offline.", "sentence_id": "s_fb_1", "start_time_ms": "1000", "end_time_ms": "4000"},
								},
							},
						},
					},
				},
			},
		}

		svc := meetingbot.NewService(&larkMeetingE2EHost{
			t: t, runCtx: env.host.runCtx, client: feishubot.New("cli_fb", "secret", plat.srv.URL),
			ownerOpenID: "ou_owner", botOpenID: "ou_bot_e2e", enabled: true, cap: env.cap,
		})
		svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
		svc.Start(env.host.runCtx)

		svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{MeetingNo: "333444555", CallID: "c_fb", InviterOpenID: "ou_owner"})
		waitUntil(t, "fallback poll", func() bool { return plat.eventsHits.Load() >= 1 })
		plat.mu.Lock()
		plat.eventErrCode, plat.eventErrMsg = 20001, "meeting has ended"
		plat.mu.Unlock()

		if err := svc.Wait(env.host.runCtx); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		recID := meetingbot.RecordingID("7000333444555")
		waitUntil(t, "minutes generated in device fallback mode", func() bool {
			r, ok := env.host.eng.Store.Recording(recID)
			return ok && r.MinutesState == recordingwire.MinutesReady
		})
		if !strings.Contains(env.host.model.lastPrompt(), "Use captions when hub transcription is offline.") {
			t.Fatalf("minutes prompt missing fallback caption: %s", env.host.model.lastPrompt())
		}
	})

	t.Run("owner stop via real Capture.Stop wraps up and leaves", func(t *testing.T) {
		env := newCaptureE2EEnv(t,
			voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
			`{"title":"Stop Test","decisions":[{"text":"Stop frame ends capture cleanly","line":1}]}`)
		startMinutesAndFinalWorkers(env)

		plat := newLarkMeetingE2EPlatform(t, "7000666777888", "Stop Test")
		plat.eventPages = []map[string]any{
			{
				"code": 0,
				"data": map[string]any{
					"page_token": "tok_stop_1",
					"events": []any{
						map[string]any{
							"event_type": "transcript_received",
							"payload": map[string]any{
								"transcript_received_items": []any{
									map[string]any{"speaker": map[string]any{"user_name": "Alex", "id": "ou_owner"}, "text": "Stop frame ends capture cleanly.", "sentence_id": "s_st_1", "start_time_ms": "1000", "end_time_ms": "3000"},
								},
							},
						},
					},
				},
			},
		}

		svc := meetingbot.NewService(&larkMeetingE2EHost{
			t: t, runCtx: env.host.runCtx, client: feishubot.New("cli_st", "secret", plat.srv.URL),
			ownerOpenID: "ou_owner", botOpenID: "ou_bot_e2e", enabled: true, cap: env.cap,
			dialAudio: func(context.Context, string) (botport.MeetingAudioConn, error) {
				return newE2EIdleMeetingAudioConn(), nil
			},
		})
		svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
		svc.Start(env.host.runCtx)

		svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{MeetingNo: "666777888", CallID: "c_st", InviterOpenID: "ou_owner"})
		waitUntil(t, "poll before stop", func() bool { return plat.eventsHits.Load() >= 1 })

		recID := meetingbot.RecordingID("7000666777888")
		state, err := env.cap.Stop(env.host.runCtx, recID)
		if err != nil || state != recordingwire.CaptureStopStopping {
			t.Fatalf("Capture.Stop = (%q, %v), want (stopping, nil)", state, err)
		}
		if err := svc.Wait(env.host.runCtx); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		waitUntil(t, "minutes after owner stop", func() bool {
			r, ok := env.host.eng.Store.Recording(recID)
			return ok && r.MinutesState == recordingwire.MinutesReady
		})
		plat.mu.Lock()
		leaves := len(plat.leaveCalls)
		plat.mu.Unlock()
		if leaves != 1 {
			t.Fatalf("leaveCalls = %d, want 1", leaves)
		}
	})

	t.Run("restart recovery resumes active lark capture and triggers minutes", func(t *testing.T) {
		env := newCaptureE2EEnv(t,
			voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
			`{"title":"Recovered Meeting","decisions":[{"text":"Gap captions continue seamlessly","line":1}]}`)
		startMinutesAndFinalWorkers(env)

		meetingID := "7000999111222"
		recID := meetingbot.RecordingID(meetingID)
		started := time.Now().UTC().Add(-2 * time.Minute)
		seed := recordingwire.RecordingUpload{
			Revision:      2,
			StartedAt:     started,
			Duration:      20,
			Device:        recordingwire.DeviceLark,
			Title:         "Recovered Meeting",
			Kind:          recordingwire.RecordingMeeting,
			Calendar:      &recordingwire.RecordingCalendar{Title: "Recovered Meeting", Attendees: []string{"Alex"}},
			Segments:      []kbwire.RecordingSegment{{Start: 1, End: 4, Text: "Line before restart."}},
			Transcription: recordingwire.TranscriptionDevice,
			Capture: &recordingwire.MeetingCapture{
				Kind:      recordingwire.CaptureKindLark,
				MeetingID: recordingwire.CaptureMeetingID(meetingID),
				MeetingNo: "999111222",
				BotOpenID: "ou_bot_e2e",
				PageToken: "tok_before_crash",
				JoinedAt:  started,
			},
		}
		seed.SetRoom(recordingwire.AttendanceListener)
		if _, err := env.cap.Put(env.host.runCtx, recID, seed); err != nil {
			t.Fatalf("seed Put: %v", err)
		}

		plat := newLarkMeetingE2EPlatform(t, meetingID, "Recovered Meeting")
		plat.eventPages = []map[string]any{
			{
				"code": 0,
				"data": map[string]any{
					"page_token": "tok_after_crash",
					"events": []any{
						map[string]any{
							"event_type": "transcript_received",
							"payload": map[string]any{
								"transcript_received_items": []any{
									map[string]any{"speaker": map[string]any{"user_name": "Bo", "id": "ou_bo"}, "text": "Gap captions continue seamlessly.", "sentence_id": "s_rec_2", "start_time_ms": "25000", "end_time_ms": "29000"},
								},
							},
						},
					},
				},
			},
		}

		svc := meetingbot.NewService(&larkMeetingE2EHost{
			t: t, runCtx: env.host.runCtx, client: feishubot.New("cli_rec", "secret", plat.srv.URL),
			ownerOpenID: "ou_owner", botOpenID: "ou_bot_e2e", enabled: true, cap: env.cap,
		})
		svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
		svc.Start(env.host.runCtx)

		waitUntil(t, "recovery poll with saved token", func() bool { return plat.eventsHits.Load() >= 1 })
		plat.mu.Lock()
		plat.meetingStatus = int(larkmeetingwire.MeetingStatusEnded)
		plat.mu.Unlock()

		if err := svc.Wait(env.host.runCtx); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		waitUntil(t, "minutes after recovery", func() bool {
			r, ok := env.host.eng.Store.Recording(recID)
			return ok && r.MinutesState == recordingwire.MinutesReady
		})
		prompt := env.host.model.lastPrompt()
		if !strings.Contains(prompt, "Line before restart.") || !strings.Contains(prompt, "Gap captions continue seamlessly.") {
			t.Fatalf("recovered minutes prompt missing expected lines:\n%s", prompt)
		}
		plat.mu.Lock()
		firstTok := ""
		if len(plat.eventTokens) > 0 {
			firstTok = plat.eventTokens[0]
		}
		plat.mu.Unlock()
		if firstTok != "tok_before_crash" {
			t.Fatalf("first recovery token = %q, want tok_before_crash", firstTok)
		}
	})
}

func TestLarkMeetingEndToEndAudioExtensionAndCaptionsToFinalPassAndMinutes(t *testing.T) {
	scriptJSON, err := json.Marshal([]map[string]any{
		{"start": 0.2, "end": 0.6, "text": "Audio extension live line one."},
		{"start": 0.7, "end": 1.1, "text": "Audio extension final line two."},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERSONA_VOICE_FAKE_TRANSCRIPT", string(scriptJSON))

	env := newCaptureE2EEnv(t,
		voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
		`{"title":"Live Audio Sync","decisions":[{"text":"Use meeting_audio extension point for realtime audio","line":1}],"actions":[{"who":"Alex","what":"Validate final pass","line":2}]}`)
	startMinutesAndFinalWorkers(env)

	plat := newLarkMeetingE2EPlatform(t, "7000777888999", "Live Audio Sync")
	const secretTicket = "e2e-live-ticket-do-not-log"
	plat.realtimeEndpoint = "wss://realtime.example.com/stream?ticket=" + secretTicket
	started := time.Now().UTC()
	plat.eventPages = []map[string]any{
		{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_audio_1",
				"events": []any{
					map[string]any{
						"event_type": "transcript_received",
						"payload": map[string]any{
							"transcript_received_items": []any{
								map[string]any{
									"speaker":       map[string]any{"user_name": "Alex", "id": "ou_owner"},
									"text":          "Caption reference line from Feishu.",
									"sentence_id":   "s_ref_1",
									"start_time_ms": fmt.Sprintf("%d", started.Add(1*time.Second).UnixMilli()),
									"end_time_ms":   fmt.Sprintf("%d", started.Add(3*time.Second).UnixMilli()),
								},
							},
						},
					},
				},
			},
		},
	}

	var audioStreamed atomic.Bool
	var extGotEndpoint atomic.Bool
	var extGotStop atomic.Bool
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()

		_, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		var start extwire.MeetingAudioFrame
		if err := json.Unmarshal(raw, &start); err != nil || start.Type != extwire.MAFStart || string(start.Kind) != string(recordingwire.CaptureKindLark) {
			return
		}

		// Ask manager for a fresh per-meeting endpoint and confirm it arrives.
		getEP, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFGetEndpoint, RequestID: "e2e-ep-1"})
		if err := c.Write(ctx, websocket.MessageText, getEP); err != nil {
			return
		}
		_, raw, err = c.Read(ctx)
		if err != nil {
			return
		}
		var ep extwire.MeetingAudioFrame
		if json.Unmarshal(raw, &ep) == nil && ep.Type == extwire.MAFEndpoint && ep.URL == plat.realtimeEndpoint {
			extGotEndpoint.Store(true)
		}

		ready, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFReady, Protocol: extwire.MeetingAudioProtocol})
		_ = c.Write(ctx, websocket.MessageText, ready)

		// Stream 1.2s of non-silent 16 kHz mono PCM16LE audio in 100ms chunks so the fake transcriber emits sentences.
		pcmChunk := make([]byte, 3200)
		for i := 0; i < len(pcmChunk); i += 2 {
			pcmChunk[i] = 0x40
			pcmChunk[i+1] = 0x01
		}
		for range 12 {
			if err := c.Write(ctx, websocket.MessageBinary, pcmChunk); err != nil {
				return
			}
		}
		audioStreamed.Store(true)

		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var msg extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &msg) == nil && msg.Type == extwire.MAFStop {
				extGotStop.Store(true)
				done, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, done)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	host := &larkMeetingE2EHost{
		t:           t,
		runCtx:      env.host.runCtx,
		client:      feishubot.New("cli_e2e_audio", "secret", plat.srv.URL),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_e2e",
		enabled:     false, // Verify default-off feature switch ignores invites completely.
		cap:         env.cap,
		prefTr:      recordingwire.TranscriptionHub,
		dialAudio: func(dctx context.Context, kind string) (botport.MeetingAudioConn, error) {
			wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
			c, _, err := websocket.Dial(dctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &e2eWSMeetingAudioConn{conn: c}, nil
		},
	}

	svc := botport.NewMeetingService(host).(*meetingbot.Service)
	svc.SetIntervals(20*time.Millisecond, 60*time.Millisecond)
	svc.Start(env.host.runCtx)

	// While the feature switch is off, an owner invite does nothing.
	svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{
		EventID:       "evt_off_1",
		MeetingNo:     "777888999",
		CallID:        "call_off_1",
		Topic:         "Live Audio Sync",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})
	plat.mu.Lock()
	joinsWhileOff := len(plat.joinCalls)
	plat.mu.Unlock()
	if joinsWhileOff != 0 {
		t.Fatalf("joinCalls while feature switch off = %d, want 0", joinsWhileOff)
	}

	// Enable the feature switch and invite again.
	host.enabled = true
	svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{
		EventID:       "evt_audio_e2e_1",
		MeetingNo:     "777888999",
		CallID:        "call_audio_e2e_1",
		Topic:         "Live Audio Sync",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	recID := meetingbot.RecordingID("7000777888999")
	waitUntil(t, "audio streamed and captions polled", func() bool {
		return audioStreamed.Load() && plat.eventsHits.Load() >= 1
	})

	// End meeting via vc.bot.meeting_ended_v1; triggers stop/done, feed.End, final pass, and minutes.
	svc.OnEnded(env.host.runCtx, larkmeetingwire.Ended{MeetingID: "7000777888999", MeetingNo: "777888999"})
	if err := svc.Wait(env.host.runCtx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}

	waitUntil(t, "final pass and minutes ready", func() bool {
		r, ok := env.host.eng.Store.Recording(recID)
		if !ok || r.Conv == nil || r.Conv.Transcription == nil {
			return false
		}
		return r.Conv.Transcription.State == recordingwire.TranscriptionFinal &&
			r.MinutesState == recordingwire.MinutesReady
	})

	ht, err := env.host.eng.HubTranscript(recID)
	if err != nil || ht.Pass != recordingwire.HubPassFinal || len(ht.Segments) == 0 {
		t.Fatalf("final hub transcript: %+v %v", ht, err)
	}

	if !extGotEndpoint.Load() || plat.endpointHits.Load() < 1 {
		t.Fatalf("extension endpoint handshake failed: extGotEndpoint=%v endpointHits=%d", extGotEndpoint.Load(), plat.endpointHits.Load())
	}
	if !extGotStop.Load() {
		t.Fatal("extension did not receive stop frame on meeting end")
	}

	prompt := env.host.model.lastPrompt()
	if !strings.Contains(prompt, "Audio extension live line one.") {
		t.Fatalf("minutes prompt missing transcribed audio line:\n%s", prompt)
	}

	host.logMu.Lock()
	allLogs := strings.Join(host.logs, "\n")
	host.logMu.Unlock()
	if strings.Contains(allLogs, secretTicket) || strings.Contains(allLogs, "realtime.example.com") {
		t.Fatalf("realtime endpoint URL leaked into logs:\n%s", allLogs)
	}
}

// TestLarkMeetingLiveCardToFinalMinutesE2E verifies the complete end-to-end live-to-final card flow
// over a real KB and recording module: live card sent on join -> persisted in meeting.json -> updated
// in place with shared docs -> transcribing on end -> transformed in place into final minutes card
// without triggering the legacy generic ChannelsPushed Feishu push.
func TestLarkMeetingLiveCardToFinalMinutesE2E(t *testing.T) {
	env := newCaptureE2EEnv(t,
		voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
		`{"title":"Architecture Sync","headline":"Aligned on live-to-final card delivery","conclusions":[{"text":"Ship the live card next week","line":1}],"topics":[{"title":"Live Card","group":"Delivery","icon":"progress","decisions":[{"text":"Use in-place PATCH card updates instead of streaming","line":1,"artifact":"A1"}]}],"actions":[{"who":"Alex","what":"Publish rollout checklist","by":"Friday","line":1}]}`)
	startMinutesAndFinalWorkers(env)

	plat := newLarkMeetingE2EPlatform(t, "7000888111222", "Architecture Sync")
	plat.eventPages = []map[string]any{
		{
			"code": 0,
			"data": map[string]any{
				"has_more":   false,
				"page_token": "tok_1",
				"events": []any{
					map[string]any{
						"event_type": "transcript_received",
						"transcript_received_items": []any{
							map[string]any{
								"sentence_id":   "s1",
								"speaker":       map[string]any{"id": map[string]any{"open_id": "ou_owner"}, "user_name": "Alex"},
								"text":          "We agreed to ship the new live card next week.",
								"start_time_ms": 1000,
								"end_time_ms":   5000,
							},
						},
					},
					map[string]any{
						"event_type": "magic_share_started",
						"magic_share_started_items": []any{
							map[string]any{
								"share_id":   "sh_e2e_1",
								"start_time": 2000,
								"sharer":     map[string]any{"id": map[string]any{"open_id": "ou_owner"}, "user_name": "Alex"},
								"share_doc": map[string]any{
									"title":      "Live Card Spec",
									"url":        "https://docs.example.test/docx/design",
									"obj_type":   "docx",
									"file_token": "doxcnDesign",
								},
							},
						},
					},
				},
			},
		},
	}

	host := &larkMeetingE2EHost{
		t:           t,
		runCtx:      env.host.runCtx,
		client:      feishubot.New("cli_e2e", "secret_e2e", plat.srv.URL),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_e2e",
		enabled:     true,
		cap:         env.cap,
		prefTr:      recordingwire.TranscriptionDevice,
	}
	svc := botport.NewMeetingService(host).(*meetingbot.Service)
	svc.SetIntervals(15*time.Millisecond, 60*time.Millisecond)
	svc.SetCardInterval(30 * time.Millisecond)

	svc.Start(env.host.runCtx)
	svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{
		EventID:       "evt_card_e2e_1",
		MeetingNo:     "888111222",
		Topic:         "Architecture Sync",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	recID := meetingbot.RecordingID("7000888111222")

	// Live card sent once on join, then updated in place with shared document.
	waitUntil(t, "live card sent and updated with shared spec", func() bool {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		if len(plat.sentCards) != 1 || len(plat.updatedCards) == 0 {
			return false
		}
		last := plat.updatedCards[len(plat.updatedCards)-1]
		return last.messageID == "om_e2e_card" && strings.Contains(last.content, "Live Card Spec")
	})

	// Verify persisted card ID in real KB meeting.json via ActiveCaptures.
	actives, err := env.cap.ActiveCaptures(env.host.runCtx, recordingwire.CaptureKindLark)
	if err != nil || len(actives) != 1 || actives[0].Capture.CardMessageID != "om_e2e_card" {
		t.Fatalf("persisted active capture missing CardMessageID: %+v %v", actives, err)
	}

	// End meeting -> minutes written -> same card updated in place to Final Minutes.
	svc.OnEnded(env.host.runCtx, larkmeetingwire.Ended{MeetingID: "7000888111222"})
	if err := svc.Wait(env.host.runCtx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}

	waitUntil(t, "minutes ready and final card delivered in place", func() bool {
		r, ok := env.host.eng.Store.Recording(recID)
		if !ok || r.MinutesState != recordingwire.MinutesReady {
			return false
		}
		plat.mu.Lock()
		defer plat.mu.Unlock()
		if len(plat.updatedCards) == 0 {
			return false
		}
		last := plat.updatedCards[len(plat.updatedCards)-1]
		return last.messageID == "om_e2e_card" &&
			strings.Contains(last.content, "Aligned on live-to-final card delivery") &&
			strings.Contains(last.content, "Ship the live card next week") &&
			strings.Contains(last.content, "Publish rollout checklist") &&
			strings.Contains(last.content, "Open full minutes") &&
			strings.Contains(last.content, "Live Card Spec")
	})

	plat.mu.Lock()
	sentCount := len(plat.sentCards)
	plat.mu.Unlock()
	if sentCount != 1 {
		t.Fatalf("expected exactly 1 Feishu card sent (in-place updates only), got %d", sentCount)
	}
	env.host.mu.Lock()
	legacyPushes := env.host.channelsPushedCnt
	env.host.mu.Unlock()
	if legacyPushes != 0 {
		t.Fatalf("legacy ChannelsPushed called %d times, want 0 (replaced by live-to-final card)", legacyPushes)
	}
}

// End-to-end auto-leave when everyone leaves a hub-mode Lark meeting that received zero audio bytes:
// with real finalGapWait (30 minutes), the bot auto-leaves once alone, finalizes the recording,
// leaves Lark, skips the 30-minute gap hold, ends the transcription final from its captions, generates
// minutes promptly from them, and updates the live card into the final minutes card in place.
func TestLarkMeetingEndToEndAutoLeaveAloneNoAudioMinutesPromptly(t *testing.T) {
	env := newCaptureE2EEnv(t,
		voice.Config{Providers: []voice.Provider{{ID: "dev", Dialect: voice.DialectFake}}},
		`{"title":"Stability Review","headline":"Reviewed cache stability and next steps.","conclusions":[{"text":"Add auto-leave safeguards","line":1}],"topics":[{"title":"Auto-leave","group":"Reliability","icon":"progress","decisions":[{"text":"Finalize no-audio meetings promptly","line":1}]}],"actions":[{"who":"Alex","what":"Roll out the meeting bot fix","line":1}]}`)
	env.host.knobs.MergeTimings(map[string]time.Duration{"finalGapWait": 30 * time.Minute}, nil)
	startMinutesAndFinalWorkers(env)

	plat := newLarkMeetingE2EPlatform(t, "7000999888111", "Stability Review")
	plat.eventPages = []map[string]any{
		{
			"code": 0,
			"data": map[string]any{
				"page_token": "tok_noaudio_1",
				"events": []any{
					map[string]any{
						"event_type": "transcript_received",
						"payload": map[string]any{
							"transcript_received_items": []any{
								map[string]any{
									"speaker":       map[string]any{"user_name": "Alex", "id": "ou_owner"},
									"text":          "Add auto-leave safeguards and finalize no-audio meetings promptly.",
									"sentence_id":   "s_na_1",
									"start_time_ms": "1000",
									"end_time_ms":   "4000",
								},
							},
						},
					},
				},
			},
		},
	}

	var clkMu sync.Mutex
	curNow := time.Now().UTC().Add(-2 * time.Minute)
	nowFn := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		clkMu.Lock()
		curNow = curNow.Add(d)
		clkMu.Unlock()
	}

	// Hub transcription mode is selected (dialAudio != nil) while the audio stream sends 0 bytes of PCM.
	host := &larkMeetingE2EHost{
		t:           t,
		runCtx:      env.host.runCtx,
		client:      feishubot.New("cli_e2e", "secret_e2e", plat.srv.URL),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_e2e",
		enabled:     true,
		cap:         env.cap,
		prefTr:      recordingwire.TranscriptionHub,
		dialAudio: func(ctx context.Context, _ string) (botport.MeetingAudioConn, error) {
			return &e2eIdleAudioConn{closed: make(chan struct{})}, nil
		},
	}
	svc := botport.NewMeetingService(host).(*meetingbot.Service)
	svc.SetClock(nowFn)
	svc.SetIntervals(15*time.Millisecond, 50*time.Millisecond)
	svc.SetStatusPollInterval(20 * time.Millisecond)
	svc.SetAutoLeaveTimeouts(2*time.Minute, 15*time.Minute, 4*time.Hour)
	svc.SetCardInterval(30 * time.Millisecond)

	svc.Start(env.host.runCtx)
	svc.OnInvite(env.host.runCtx, larkmeetingwire.Invite{
		EventID:       "evt_na_e2e",
		MeetingNo:     "999888111",
		Topic:         "Stability Review",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	recID := meetingbot.RecordingID("7000999888111")
	waitUntil(t, "initial caption poll", func() bool { return plat.eventsHits.Load() >= 2 })

	// Everyone leaves via participant_left (meeting status remains 2 = in progress because bot is still inside).
	plat.mu.Lock()
	plat.eventPages = append(plat.eventPages, map[string]any{
		"code": 0,
		"data": map[string]any{
			"page_token": "tok_noaudio_2",
			"events": []any{
				map[string]any{
					"event_id":   "ev_alex_left",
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
	plat.mu.Unlock()

	beforeHits := plat.eventsHits.Load()
	waitUntil(t, "participant_left ingested", func() bool { return plat.eventsHits.Load() >= beforeHits+2 })

	// Advance clock past the 2-minute alone timeout -> bot auto-leaves, finalizes recording, leaves Lark,
	// FinalPasses does not hold 30 minutes, minutes generate promptly, and live card becomes Final Minutes.
	advance(2*time.Minute + 5*time.Second)

	waitCtx, waitCancel := context.WithTimeout(env.host.runCtx, 10*time.Second)
	defer waitCancel()
	if err := svc.Wait(waitCtx); err != nil {
		t.Fatalf("bot did not auto-leave when alone: %v", err)
	}

	waitUntil(t, "no-audio minutes ready promptly without 30m wait", func() bool {
		r, ok := env.host.eng.Store.Recording(recID)
		if !ok || !r.Complete || r.MinutesState != recordingwire.MinutesReady {
			return false
		}
		// Its captions are its transcript: final with no gaps (#28501), not failed with a gap over the whole meeting.
		if r.Conv == nil || r.Conv.Transcription == nil || r.Conv.Transcription.State != recordingwire.TranscriptionFinal ||
			len(r.Conv.Transcription.Gaps) != 0 {
			return false
		}
		plat.mu.Lock()
		defer plat.mu.Unlock()
		if len(plat.updatedCards) == 0 {
			return false
		}
		last := plat.updatedCards[len(plat.updatedCards)-1]
		return last.messageID == "om_e2e_card" && strings.Contains(last.content, "Add auto-leave safeguards")
	})

	plat.mu.Lock()
	leaves := slices.Clone(plat.leaveCalls)
	plat.mu.Unlock()
	if len(leaves) != 1 || leaves[0] != "7000999888111" {
		t.Fatalf("leaveCalls = %v, want [7000999888111]", leaves)
	}
}

type e2eIdleAudioConn struct {
	closed chan struct{}
	once   sync.Once
}

func (c *e2eIdleAudioConn) Read(ctx context.Context) (bool, []byte, error) {
	select {
	case <-c.closed:
		return false, nil, errors.New("closed")
	case <-ctx.Done():
		return false, nil, ctx.Err()
	}
}

func (c *e2eIdleAudioConn) WriteText(_ context.Context, data []byte) error {
	var f extwire.MeetingAudioFrame
	if json.Unmarshal(data, &f) == nil && f.Type == extwire.MAFStop {
		_ = c.Close()
	}
	return nil
}

func (c *e2eIdleAudioConn) WriteBinary(context.Context, []byte) error { return nil }

func (c *e2eIdleAudioConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
