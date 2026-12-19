package meetingbot

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/modules/lark/feishubot"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

type testWSMeetingAudioConn struct {
	conn *websocket.Conn
}

func (c *testWSMeetingAudioConn) Read(ctx context.Context) (bool, []byte, error) {
	typ, data, err := c.conn.Read(ctx)
	return typ == websocket.MessageBinary, data, err
}

func (c *testWSMeetingAudioConn) WriteText(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageText, data)
}

func (c *testWSMeetingAudioConn) WriteBinary(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageBinary, data)
}

func (c *testWSMeetingAudioConn) Close() error { return c.conn.CloseNow() }

func TestAudioExtensionStreamEndpointsPCMSeekStopAndNoURLLogged(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	const secretTicket = "super-secret-ticket-never-log"
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws?ticket=" + secretTicket

	var (
		mu             sync.Mutex
		gotStart       extwire.MeetingAudioFrame
		gotEndpointURL string
		gotStop        atomic.Bool
		pcmSent        atomic.Bool
	)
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
		if err := json.Unmarshal(raw, &start); err != nil {
			return
		}
		mu.Lock()
		gotStart = start
		mu.Unlock()

		// Request a fresh endpoint from the manager.
		reqRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFGetEndpoint, RequestID: "ep-1"})
		if err := c.Write(ctx, websocket.MessageText, reqRaw); err != nil {
			return
		}
		_, raw, err = c.Read(ctx)
		if err != nil {
			return
		}
		var epResp extwire.MeetingAudioFrame
		if err := json.Unmarshal(raw, &epResp); err != nil {
			return
		}
		mu.Lock()
		gotEndpointURL = epResp.URL
		mu.Unlock()

		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFReady, Protocol: extwire.MeetingAudioProtocol})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)

		// Stream two 100ms 16 kHz mono PCM16LE chunks separated by a seek.
		chunk := make([]byte, 3200)
		chunk[0], chunk[1] = 0x10, 0x20
		_ = c.Write(ctx, websocket.MessageBinary, chunk)
		seekPos := 5.5
		seekRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFSeek, At: &seekPos})
		_ = c.Write(ctx, websocket.MessageText, seekRaw)
		_ = c.Write(ctx, websocket.MessageBinary, chunk)
		pcmSent.Store(true)

		// Wait for graceful stop and reply done.
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var msg extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &msg) == nil && msg.Type == extwire.MAFStop {
				gotStop.Store(true)
				doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, doneRaw)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	capPort := newFakeCapturePort(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t:           t,
		runCtx:      ctx,
		client:      feishu.client(),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_self",
		enabled:     true,
		cap:         capPort,
		dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
			wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
			c, _, err := websocket.Dial(dctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_audio_1",
		MeetingNo:     "123456789",
		CallID:        "call_audio_1",
		Topic:         "Audio Ext Sync",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	feed := <-capPort.lastFeedOpened
	waitUntil(t, "PCM and seek forwarded to capture feed", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return pcmSent.Load() && len(feed.audio) >= 2 && len(feed.seeks) == 1
	})

	svc.OnEnded(ctx, larkmeetingwire.Ended{MeetingID: larkmeetingwire.MeetingID(feishu.joinMeetingID)})
	if err := svc.Wait(ctx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}

	mu.Lock()
	start := gotStart
	epURL := gotEndpointURL
	mu.Unlock()
	if start.Type != extwire.MAFStart || start.Protocol != extwire.MeetingAudioProtocol ||
		string(start.Kind) != string(recordingwire.CaptureKindLark) || start.SampleRate != 16000 ||
		string(start.MeetingID) != feishu.joinMeetingID {
		t.Fatalf("unexpected start frame: %+v", start)
	}
	if epURL != feishu.realtimeEndpoint {
		t.Fatalf("endpoint URL = %q, want %q", epURL, feishu.realtimeEndpoint)
	}
	if !gotStop.Load() {
		t.Fatal("extension did not receive graceful stop frame on wrap-up")
	}

	feed.mu.Lock()
	audioCount := len(feed.audio)
	seeks := append([]float64(nil), feed.seeks...)
	ended := feed.ended
	feed.mu.Unlock()
	if audioCount < 2 {
		t.Fatalf("feed audio chunks = %d, want >= 2", audioCount)
	}
	if len(seeks) != 1 || seeks[0] != 5.5 {
		t.Fatalf("feed seeks = %v, want [5.5]", seeks)
	}
	if !ended {
		t.Fatal("capture feed was not ended on wrap-up")
	}

	host.logMu.Lock()
	allLogs := strings.Join(host.logs, "\n")
	host.logMu.Unlock()
	if strings.Contains(allLogs, secretTicket) || strings.Contains(allLogs, "realtime.example.com") {
		t.Fatalf("realtime endpoint URL leaked into logs:\n%s", allLogs)
	}
}

func TestAudioExtensionReconnectsAfterTransientDrop(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	var dials atomic.Int32
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := dials.Add(1)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		chunk := make([]byte, 3200)
		chunk[0] = byte(n)
		_ = c.Write(ctx, websocket.MessageBinary, chunk)
		if n == 1 {
			// Simulate unexpected drop on first connection.
			return
		}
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
	}))
	t.Cleanup(extSrv.Close)

	capPort := newFakeCapturePort(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t:           t,
		runCtx:      ctx,
		client:      feishu.client(),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_self",
		enabled:     true,
		cap:         capPort,
		dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
			wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
			c, _, err := websocket.Dial(dctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_reconnect_1",
		MeetingNo:     "222333444",
		CallID:        "call_reconnect_1",
		InviterOpenID: "ou_owner",
	})

	feed := <-capPort.lastFeedOpened
	waitUntil(t, "second extension connection delivers audio", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return dials.Load() >= 2 && len(feed.audio) >= 2
	})

	svc.OnEnded(ctx, larkmeetingwire.Ended{MeetingID: larkmeetingwire.MeetingID(feishu.joinMeetingID)})
	if err := svc.Wait(ctx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}
}

func TestNoMeetingAudioExtensionFallsBackToDeviceCaptions(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	capPort := newFakeCapturePort(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t:              t,
		runCtx:         ctx,
		client:         feishu.client(),
		ownerOpenID:    "ou_owner",
		botOpenID:      "ou_bot_self",
		enabled:        true,
		cap:            capPort,
		prefTr:         recordingwire.TranscriptionHub,
		noMeetingAudio: true,
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_fallback_noext",
		MeetingNo:     "555666777",
		CallID:        "call_fallback_noext",
		InviterOpenID: "ou_owner",
	})

	waitUntil(t, "initial upload completed", func() bool {
		return len(capPort.allPuts()) >= 1
	})

	first := capPort.allPuts()[0]
	if first.Transcription != recordingwire.TranscriptionDevice {
		t.Fatalf("initial transcription = %q, want device fallback without meeting_audio extension", first.Transcription)
	}

	svc.OnEnded(ctx, larkmeetingwire.Ended{MeetingID: larkmeetingwire.MeetingID(feishu.joinMeetingID)})
	if err := svc.Wait(ctx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}
}

func TestFormatRealtimeEndpointFailureSanitized(t *testing.T) {
	const secret = "secret-live-ticket-xyz"
	const secretHost = "wss://secret.example.com/ws?token=" + secret
	cases := []struct {
		name string
		ep   larkmeetingwire.RealtimeEndpoint
		err  error
		want string
	}{
		{
			name: "permission denied api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 99991672, Msg: "missing scope " + secretHost},
			want: " category=permission_denied code=99991672",
		},
		{
			name: "token invalid api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 99991663, Msg: "token expired " + secret},
			want: " category=token_invalid code=99991663",
		},
		{
			name: "rate limited api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 99991400, Msg: "rate limit"},
			want: " category=rate_limited code=99991400",
		},
		{
			name: "meeting state api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 121104, Msg: "bot not in meeting"},
			want: " category=meeting_state code=121104",
		},
		{
			// From the realtime endpoint 121005 is Feishu refusing the meeting's live audio (#28501), not a
			// meeting that does not exist (BotJoin's reading).
			name: "realtime refused api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 121005, Msg: "no permission"},
			want: " category=permission_denied code=121005",
		},
		{
			name: "other api code",
			err:  &botcard.APIError{Op: "realtime endpoint", Code: 125432, Msg: "tenant policy " + secretHost},
			want: " category=api_error code=125432",
		},
		{
			name: "http 403",
			err:  feishubot.NewHTTPStatusError("realtime endpoint", http.StatusForbidden, nil),
			want: " category=permission_denied http_status=403",
		},
		{
			name: "http 429",
			err:  feishubot.NewHTTPStatusError("realtime endpoint", http.StatusTooManyRequests, nil),
			want: " category=rate_limited http_status=429",
		},
		{
			name: "http 502",
			err:  feishubot.NewHTTPStatusError("realtime endpoint", http.StatusBadGateway, nil),
			want: " category=http_error http_status=502",
		},
		{
			name: "http decode error",
			err:  feishubot.NewHTTPStatusError("realtime endpoint", http.StatusOK, &json.SyntaxError{Offset: 1}),
			want: " category=decode http_status=200",
		},
		{
			name: "timeout",
			err:  context.DeadlineExceeded,
			want: " category=timeout",
		},
		{
			name: "canceled",
			err:  context.Canceled,
			want: " category=canceled",
		},
		{
			name: "network url error does not leak url",
			err:  &url.Error{Op: "Get", URL: secretHost, Err: errors.New("connection refused " + secret)},
			want: " category=network",
		},
		{
			name: "missing url reports safe keys only",
			err:  feishubot.NewMissingRealtimeEndpointError([]string{"endpoint_status", secretHost, "expire_at"}),
			want: " category=empty_url keys=endpoint_status,expire_at",
		},
		{
			name: "empty endpoint with nil error",
			ep:   larkmeetingwire.NewRealtimeEndpoint("   "),
			want: " category=empty_url",
		},
		{
			name: "unknown error never leaks text",
			err:  errors.New("unexpected " + secretHost),
			want: " category=unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatRealtimeEndpointFailure(tc.ep, tc.err)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(got, secret) || strings.Contains(got, "secret.example.com") {
				t.Fatalf("sanitized failure leaked secret: %q", got)
			}
		})
	}
}

func TestAudioExtensionLogsSanitizedRealtimeEndpointError(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	const secretMsg = "access denied for wss://leak.example.com/ws?ticket=secret-token-999"
	feishu.realtimeEndpoint = ""
	feishu.realtimeErrCode = 99991672
	feishu.realtimeErrMsg = secretMsg

	var gotCode atomic.Value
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
		reqRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFGetEndpoint, RequestID: "ep-fail"})
		if err := c.Write(ctx, websocket.MessageText, reqRaw); err != nil {
			return
		}
		_, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		var epResp extwire.MeetingAudioFrame
		if json.Unmarshal(raw, &epResp) == nil {
			gotCode.Store(epResp.Code)
		}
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
	}))
	t.Cleanup(extSrv.Close)

	capPort := newFakeCapturePort(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t:           t,
		runCtx:      ctx,
		client:      feishu.client(),
		ownerOpenID: "ou_owner",
		botOpenID:   "ou_bot_self",
		enabled:     true,
		cap:         capPort,
		dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
			wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
			c, _, err := websocket.Dial(dctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_audio_err_1",
		MeetingNo:     "777888999",
		CallID:        "call_audio_err_1",
		Topic:         "Permission Check",
		InviterOpenID: "ou_owner",
	})

	waitUntil(t, "endpoint_unavailable returned", func() bool {
		v := gotCode.Load()
		return v != nil && v.(extwire.MeetingAudioCode) == extwire.MACodeEndpointUnavailable
	})

	svc.OnEnded(ctx, larkmeetingwire.Ended{MeetingID: larkmeetingwire.MeetingID(feishu.joinMeetingID)})
	if err := svc.Wait(ctx); err != nil {
		t.Fatalf("svc.Wait: %v", err)
	}

	host.logMu.Lock()
	allLogs := strings.Join(host.logs, "\n")
	host.logMu.Unlock()
	if !strings.Contains(allLogs, "meetingbot: fetch realtime endpoint failed") ||
		!strings.Contains(allLogs, "category=permission_denied code=99991672") {
		t.Fatalf("expected sanitized category and code in logs:\n%s", allLogs)
	}
	if strings.Contains(allLogs, "secret-token-999") || strings.Contains(allLogs, "leak.example.com") {
		t.Fatalf("logs leaked raw upstream error message or URL:\n%s", allLogs)
	}
}

type failingAudioFeed struct {
	audioErr  error
	done      chan struct{}
	closeOnce sync.Once
}

func newFailingAudioFeed(audioErr error) *failingAudioFeed {
	return &failingAudioFeed{audioErr: audioErr, done: make(chan struct{})}
}

func (f *failingAudioFeed) closeDone() {
	f.closeOnce.Do(func() { close(f.done) })
}

func (f *failingAudioFeed) Start(*recordingwire.Timeline) error                { return nil }
func (f *failingAudioFeed) Seek(float64) error                                 { return f.audioErr }
func (f *failingAudioFeed) Role(float64, string) error                         { return nil }
func (f *failingAudioFeed) Speaking(bool, float64, string) error               { return nil }
func (f *failingAudioFeed) SetCanSpeak(bool)                                   {}
func (f *failingAudioFeed) SetSpeakUnavailable(recordingwire.SpeakUnavailable) {}
func (f *failingAudioFeed) End(float64) error                                  { f.closeDone(); return nil }
func (f *failingAudioFeed) Close() error                                       { f.closeDone(); return nil }
func (f *failingAudioFeed) Done() <-chan struct{}                              { return f.done }
func (f *failingAudioFeed) Audio([]byte) error {
	if f.audioErr != nil {
		f.closeDone()
		return f.audioErr
	}
	return nil
}

func TestRunAudioStreamStopsWhenCaptureFeedTerminates(t *testing.T) {
	t.Run("stops after terminal feed error without reconnecting", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"feed_closed", recordingwire.ErrFeedClosed},
			{"audio_full", &recordingwire.CaptureFeedError{Code: "audio_full", Err: recordingwire.ErrAudioFull}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var dials atomic.Int32
				extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					dials.Add(1)
					c, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer c.CloseNow()
					ctx := r.Context()
					if _, _, err := c.Read(ctx); err != nil {
						return
					}
					_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 320))
					_, _, _ = c.Read(ctx)
				}))
				defer extSrv.Close()

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				host := &fakeHost{
					t:       t,
					runCtx:  ctx,
					enabled: true,
					dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
						wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
						c, _, err := websocket.Dial(dctx, wsURL, nil)
						if err != nil {
							return nil, err
						}
						return &testWSMeetingAudioConn{conn: c}, nil
					},
				}
				svc := NewService(host)
				svc.SetAudioRetryDelay(5 * time.Millisecond)
				sess := &session{svc: svc, meetingID: "m1", recordingID: "rec_1"}
				feed := newFailingAudioFeed(tc.err)

				done := make(chan struct{})
				go func() {
					defer close(done)
					sess.runAudioStream(ctx, feed)
				}()

				select {
				case <-done:
				case <-time.After(2 * time.Second):
					cancel()
					<-done
					t.Fatalf("runAudioStream did not stop after %s (dials=%d)", tc.name, dials.Load())
				}
				if got := dials.Load(); got != 1 {
					t.Fatalf("dials = %d, want 1", got)
				}
			})
		}
	})

	t.Run("stops idle connection gracefully when feed Done closes", func(t *testing.T) {
		var (
			dials     atomic.Int32
			gotStop   atomic.Bool
			connected = make(chan struct{})
		)
		extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			dials.Add(1)
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			ctx := r.Context()
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
			select {
			case <-connected:
			default:
				close(connected)
			}
			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var msg extwire.MeetingAudioFrame
				if json.Unmarshal(raw, &msg) == nil && msg.Type == extwire.MAFStop {
					gotStop.Store(true)
					doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
					_ = c.Write(ctx, websocket.MessageText, doneRaw)
					return
				}
			}
		}))
		defer extSrv.Close()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := &fakeHost{
			t:       t,
			runCtx:  ctx,
			enabled: true,
			dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
				wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
				c, _, err := websocket.Dial(dctx, wsURL, nil)
				if err != nil {
					return nil, err
				}
				return &testWSMeetingAudioConn{conn: c}, nil
			},
		}
		svc := NewService(host)
		svc.SetAudioRetryDelay(5 * time.Millisecond)
		sess := &session{svc: svc, meetingID: "m1", recordingID: "rec_idle"}
		feed := newFailingAudioFeed(nil)

		done := make(chan struct{})
		go func() {
			defer close(done)
			sess.runAudioStream(ctx, feed)
		}()

		select {
		case <-connected:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("audio extension did not connect")
		}
		feed.closeDone()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("runAudioStream did not exit when feed.Done() closed while idle")
		}
		if !gotStop.Load() {
			t.Fatal("extension did not receive MAFStop when feed.Done() closed")
		}
		if got := dials.Load(); got != 1 {
			t.Fatalf("dials = %d, want 1", got)
		}
	})

	t.Run("exits retry backoff immediately when feed Done closes", func(t *testing.T) {
		var (
			dials        atomic.Int32
			firstDialHit = make(chan struct{})
		)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := &fakeHost{
			t:       t,
			runCtx:  ctx,
			enabled: true,
			dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
				if dials.Add(1) == 1 {
					close(firstDialHit)
				}
				return nil, errors.New("temporary dial failure")
			},
		}
		svc := NewService(host)
		svc.SetAudioRetryDelay(10 * time.Second)
		sess := &session{svc: svc, meetingID: "m1", recordingID: "rec_backoff"}
		feed := newFailingAudioFeed(nil)

		done := make(chan struct{})
		go func() {
			defer close(done)
			sess.runAudioStream(ctx, feed)
		}()

		select {
		case <-firstDialHit:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("first dial was not attempted")
		}
		feed.closeDone()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("runAudioStream did not abort retry backoff when feed.Done() closed")
		}
		if got := dials.Load(); got != 1 {
			t.Fatalf("dials = %d, want 1", got)
		}
	})
}

func TestAudioExtensionProtocol2UplinkSpeakingAndProtocol1Compat(t *testing.T) {
	t.Run("protocol 1 extension stays downlink-only and disables speaking", func(t *testing.T) {
		var gotStart extwire.MeetingAudioFrame
		var startMu sync.Mutex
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
			var st extwire.MeetingAudioFrame
			_ = json.Unmarshal(raw, &st)
			startMu.Lock()
			gotStart = st
			startMu.Unlock()

			// Protocol 1 extension ignores max_protocol and responds protocol=1.
			readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFReady, Protocol: extwire.MeetingAudioProtocol})
			_ = c.Write(ctx, websocket.MessageText, readyRaw)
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
		}))
		t.Cleanup(extSrv.Close)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := &fakeHost{
			t:       t,
			runCtx:  ctx,
			enabled: true,
			dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
				wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
				c, _, err := websocket.Dial(dctx, wsURL, nil)
				if err != nil {
					return nil, err
				}
				return &testWSMeetingAudioConn{conn: c}, nil
			},
		}
		svc := NewService(host)
		sess := &session{svc: svc, meetingID: "m_v1", recordingID: "rec_v1"}
		feed := &fakeCaptureFeed{done: make(chan struct{})}

		done := make(chan struct{})
		go func() {
			defer close(done)
			sess.runAudioStream(ctx, feed)
		}()

		waitUntil(t, "v1 uplink attached", func() bool {
			return sess.currentAudioUplink() != nil
		})
		if sess.SupportsSpeak() {
			t.Fatal("SupportsSpeak() = true for protocol 1 extension, want false")
		}
		if err := sess.currentAudioUplink().SpeakStart(ctx, "u1", 24000, ""); !errors.Is(err, errUplinkUnsupported) {
			t.Fatalf("SpeakStart on v1 = %v, want errUplinkUnsupported", err)
		}
		startMu.Lock()
		st := gotStart
		startMu.Unlock()
		if st.Protocol != extwire.MeetingAudioProtocol || st.MaxProtocol != extwire.MeetingAudioProtocolV2 {
			t.Fatalf("start negotiation = (protocol=%d, max=%d), want (1, 2)", st.Protocol, st.MaxProtocol)
		}

		cancel()
		<-done
	})

	t.Run("protocol 2 uplink forwards PCM, clear, and speaking_start/end to CaptureFeed.Speaking", func(t *testing.T) {
		var (
			extMu        sync.Mutex
			extFrames    []extwire.MeetingAudioFrame
			extAudioLen  int
			uplinkReady  = make(chan struct{}, 1)
			clearArrived = make(chan struct{}, 1)
		)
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
			var st extwire.MeetingAudioFrame
			_ = json.Unmarshal(raw, &st)
			if st.MaxProtocol < extwire.MeetingAudioProtocolV2 {
				return
			}
			readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
				Type:             extwire.MAFReady,
				Protocol:         extwire.MeetingAudioProtocolV2,
				UplinkSampleRate: 24000,
				UplinkFrameMs:    20,
			})
			_ = c.Write(ctx, websocket.MessageText, readyRaw)
			// Send 1 second of 16 kHz downlink PCM so audioPositionSec advances to 1.0s.
			_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 32000))

			for {
				typ, data, err := c.Read(ctx)
				if err != nil {
					return
				}
				if typ == websocket.MessageBinary {
					extMu.Lock()
					extAudioLen += len(data)
					extMu.Unlock()
					continue
				}
				var msg extwire.MeetingAudioFrame
				if json.Unmarshal(data, &msg) != nil {
					continue
				}
				extMu.Lock()
				extFrames = append(extFrames, msg)
				extMu.Unlock()
				switch msg.Type {
				case extwire.MAFSpeakStart:
					ssRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
						Type:        extwire.MAFSpeakingStart,
						UtteranceID: msg.UtteranceID,
					})
					_ = c.Write(ctx, websocket.MessageText, ssRaw)
				case extwire.MAFSpeakEnd:
					seRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
						Type:        extwire.MAFSpeakingEnd,
						UtteranceID: msg.UtteranceID,
						DurationMs:  400,
					})
					_ = c.Write(ctx, websocket.MessageText, seRaw)
				case extwire.MAFClear:
					seRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
						Type:        extwire.MAFSpeakingEnd,
						UtteranceID: msg.UtteranceID,
						Aborted:     true,
						DurationMs:  100,
					})
					_ = c.Write(ctx, websocket.MessageText, seRaw)
					select {
					case clearArrived <- struct{}{}:
					default:
					}
				case extwire.MAFStop:
					doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
					_ = c.Write(ctx, websocket.MessageText, doneRaw)
					return
				}
			}
		}))
		t.Cleanup(extSrv.Close)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := &fakeHost{
			t:       t,
			runCtx:  ctx,
			enabled: true,
			dialAudio: func(dctx context.Context, kind string) (meetingAudioConn, error) {
				wsURL := "ws" + strings.TrimPrefix(extSrv.URL, "http")
				c, _, err := websocket.Dial(dctx, wsURL, nil)
				if err != nil {
					return nil, err
				}
				return &testWSMeetingAudioConn{conn: c}, nil
			},
		}
		svc := NewService(host)
		sess := &session{
			svc:         svc,
			meetingID:   "m_v2",
			recordingID: "rec_v2",
			onUplinkChange: func(canSpeak bool) {
				if canSpeak {
					select {
					case uplinkReady <- struct{}{}:
					default:
					}
				}
			},
		}
		var tapBytes atomic.Int64
		sess.setAudioDownlinkTap(func(pcm []byte) {
			tapBytes.Add(int64(len(pcm)))
		})
		feed := &fakeCaptureFeed{done: make(chan struct{})}

		done := make(chan struct{})
		go func() {
			defer close(done)
			sess.runAudioStream(ctx, feed)
		}()

		select {
		case <-uplinkReady:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for protocol 2 uplink ready callback")
		}
		waitUntil(t, "downlink audio reached tap and feed", func() bool {
			return tapBytes.Load() == 32000 && sess.audioPositionSec() == 1.0
		})
		if !sess.SupportsSpeak() {
			t.Fatal("SupportsSpeak() = false on protocol 2 extension")
		}

		up := sess.currentAudioUplink()
		// Utterance 1: normal completion with streamed final text.
		if err := up.SpeakStart(ctx, "utt-1", 24000, ""); err != nil {
			t.Fatalf("SpeakStart u1: %v", err)
		}
		if err := up.WriteAudio(ctx, make([]byte, 1920)); err != nil {
			t.Fatalf("WriteAudio u1: %v", err)
		}
		if err := up.SpeakEnd(ctx, "utt-1", "The release ships Friday."); err != nil {
			t.Fatalf("SpeakEnd u1: %v", err)
		}
		waitUntil(t, "u1 speaking_start and speaking_end forwarded to feed", func() bool {
			feed.mu.Lock()
			defer feed.mu.Unlock()
			return len(feed.speaking) >= 2
		})

		// Utterance 2: interrupted by barge-in clear.
		if err := up.SpeakStart(ctx, "utt-2", 24000, "Let me check"); err != nil {
			t.Fatalf("SpeakStart u2: %v", err)
		}
		if err := up.Clear(ctx, "utt-2", extwire.MAClearBargeIn); err != nil {
			t.Fatalf("Clear u2: %v", err)
		}
		select {
		case <-clearArrived:
		case <-time.After(2 * time.Second):
			t.Fatal("extension never received clear frame")
		}
		waitUntil(t, "u2 speaking_end forwarded to feed", func() bool {
			feed.mu.Lock()
			defer feed.mu.Unlock()
			return len(feed.speaking) >= 4
		})

		cancel()
		<-done

		feed.mu.Lock()
		evs := append([]fakeSpeakingEvent(nil), feed.speaking...)
		feed.mu.Unlock()
		if len(evs) != 4 {
			t.Fatalf("feed.Speaking events = %d (%+v), want 4", len(evs), evs)
		}
		if !evs[0].on || evs[0].at != 1.0 || evs[1].on || evs[1].at < 1.4 || evs[1].text != "The release ships Friday." {
			t.Fatalf("unexpected u1 speaking events: %+v", evs[:2])
		}
		if !evs[2].on || evs[2].text != "Let me check" || evs[3].on || evs[3].text != "Let me check" {
			t.Fatalf("unexpected u2 speaking events: %+v", evs[2:4])
		}

		extMu.Lock()
		gotAudioLen := extAudioLen
		gotFrames := append([]extwire.MeetingAudioFrame(nil), extFrames...)
		extMu.Unlock()
		if gotAudioLen != 1920 {
			t.Fatalf("uplink binary PCM received by extension = %d bytes, want 1920", gotAudioLen)
		}
		var sawClear bool
		for _, f := range gotFrames {
			if f.Type == extwire.MAFClear && f.UtteranceID == "utt-2" && f.Reason == extwire.MAClearBargeIn {
				sawClear = true
			}
		}
		if !sawClear {
			t.Fatalf("clear frame missing from extension log: %+v", gotFrames)
		}
	})
}

type noopMeetingAudioConn struct {
	writeErr error
}

func (c *noopMeetingAudioConn) Read(context.Context) (bool, []byte, error) { return false, nil, nil }
func (c *noopMeetingAudioConn) WriteText(context.Context, []byte) error    { return c.writeErr }
func (c *noopMeetingAudioConn) WriteBinary(context.Context, []byte) error  { return c.writeErr }
func (c *noopMeetingAudioConn) Close() error                               { return nil }

func TestAudioUplinkSupersededSpeakingEndDoesNotCloseActive(t *testing.T) {
	feed := &fakeCaptureFeed{done: make(chan struct{})}
	var writeMu sync.Mutex
	conn := &noopMeetingAudioConn{}
	up := newAudioUplink(conn, &writeMu, feed, extwire.MeetingAudioFrame{
		Type:     extwire.MAFReady,
		Protocol: extwire.MeetingAudioProtocolV2,
	})

	ctx := t.Context()
	if err := up.SpeakStart(ctx, "utt-1", 24000, "first"); err != nil {
		t.Fatalf("SpeakStart utt-1: %v", err)
	}
	if err := up.onSpeakingStart("utt-1", 10.0); err != nil {
		t.Fatalf("onSpeakingStart utt-1: %v", err)
	}
	if err := up.SpeakStart(ctx, "utt-2", 24000, "second"); err != nil {
		t.Fatalf("SpeakStart utt-2: %v", err)
	}
	if err := up.onSpeakingStart("utt-2", 12.0); err != nil {
		t.Fatalf("onSpeakingStart utt-2: %v", err)
	}
	// Delayed speaking_end for the superseded utterance must not close utt-2.
	if err := up.onSpeakingEnd("utt-1", 12.5, 400); err != nil {
		t.Fatalf("onSpeakingEnd utt-1: %v", err)
	}
	// Empty utterance ID must not match idle activeSpeaking == "".
	if err := up.onSpeakingEnd("", 13.0, 0); err != nil {
		t.Fatalf("onSpeakingEnd empty: %v", err)
	}
	if err := up.onSpeakingEnd("utt-2", 18.0, 6000); err != nil {
		t.Fatalf("onSpeakingEnd utt-2: %v", err)
	}

	// Empty utterance ID on idle uplink must also emit nothing.
	if err := up.onSpeakingEnd("", 19.0, 0); err != nil {
		t.Fatalf("onSpeakingEnd empty idle: %v", err)
	}

	feed.mu.Lock()
	evs := append([]fakeSpeakingEvent(nil), feed.speaking...)
	feed.mu.Unlock()

	want := []fakeSpeakingEvent{
		{on: true, at: 10.0, text: "first"},
		{on: false, at: 12.0, text: "first"},
		{on: true, at: 12.0, text: "second"},
		{on: false, at: 18.0, text: "second"},
	}
	if len(evs) != len(want) {
		t.Fatalf("feed.Speaking events = %+v, want %+v", evs, want)
	}
	for i := range want {
		if evs[i] != want[i] {
			t.Fatalf("event[%d] = %+v, want %+v (all=%+v)", i, evs[i], want[i], evs)
		}
	}

	// Failed SpeakStart must not leak an unstarted entry into u.utterances.
	conn.writeErr = errors.New("broken pipe")
	if err := up.SpeakStart(ctx, "utt-failed", 24000, "lost"); err == nil {
		t.Fatal("SpeakStart with writeErr succeeded, want error")
	}
	up.mu.Lock()
	_, leaked := up.utterances["utt-failed"]
	up.mu.Unlock()
	if leaked {
		t.Fatal("failed SpeakStart leaked utt-failed in audioUplink.utterances")
	}
}
