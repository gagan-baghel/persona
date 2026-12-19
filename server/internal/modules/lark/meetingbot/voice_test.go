package meetingbot

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/modules/lark/feishubot"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

type testVoiceWSConn struct {
	conn *websocket.Conn
}

func (c *testVoiceWSConn) Read(ctx context.Context) (bool, []byte, error) {
	typ, data, err := c.conn.Read(ctx)
	return typ == websocket.MessageBinary, data, err
}

func (c *testVoiceWSConn) WriteText(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageText, data)
}

func (c *testVoiceWSConn) WriteBinary(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageBinary, data)
}

func (c *testVoiceWSConn) Close() error { return c.conn.CloseNow() }

func TestLinearPCMResampler16To24(t *testing.T) {
	r := newLinearPCMResampler(16000, 24000)
	// Feed 1600 samples (100 ms at 16 kHz) across two 50 ms chunks and verify 2400 samples (4800 B) output.
	chunk1 := make([]byte, 800*2)
	chunk2 := make([]byte, 800*2)
	for i := range 800 {
		binary.LittleEndian.PutUint16(chunk1[i*2:], uint16(int16(1000)))
		binary.LittleEndian.PutUint16(chunk2[i*2:], uint16(int16(1000)))
	}
	out1 := r.process(chunk1)
	out2 := r.process(chunk2)
	totalSamples := (len(out1) + len(out2)) / 2
	if totalSamples < 2398 || totalSamples > 2401 {
		t.Fatalf("resampled total samples = %d, want ~2400 (out1=%d B, out2=%d B)", totalSamples, len(out1), len(out2))
	}
	for i := 0; i+1 < len(out1); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(out1[i : i+2])); v != 1000 {
			t.Fatalf("constant signal distorted at out1[%d]=%d", i/2, v)
		}
	}
}

func TestMeetingBotFullDuplexParticipantSpeakSilenceAndBargeIn(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws"

	var (
		extMu        sync.Mutex
		speakStarts  []extwire.MeetingAudioFrame
		speakEnds    []extwire.MeetingAudioFrame
		clears       []extwire.MeetingAudioFrame
		uplinkAudio  int
		extConnReady = make(chan struct{}, 1)
		sendDownlink = make(chan []byte, 4)
	)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()

		_, _, err = c.Read(ctx) // start frame
		if err != nil {
			return
		}
		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
			Type:             extwire.MAFReady,
			Protocol:         extwire.MeetingAudioProtocolV2,
			UplinkSampleRate: 24000,
			UplinkFrameMs:    20,
		})
		if err := c.Write(ctx, websocket.MessageText, readyRaw); err != nil {
			return
		}
		select {
		case extConnReady <- struct{}{}:
		default:
		}

		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case pcm := <-sendDownlink:
					_ = c.Write(ctx, websocket.MessageBinary, pcm)
				}
			}
		}()

		var activeUtt extwire.MeetingAudioUtteranceID
		for {
			typ, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				extMu.Lock()
				uplinkAudio += len(raw)
				extMu.Unlock()
				continue
			}
			var f extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &f) != nil {
				continue
			}
			switch f.Type {
			case extwire.MAFSpeakStart:
				activeUtt = f.UtteranceID
				extMu.Lock()
				speakStarts = append(speakStarts, f)
				extMu.Unlock()
				ev, _ := json.Marshal(extwire.MeetingAudioFrame{
					Type:        extwire.MAFSpeakingStart,
					UtteranceID: f.UtteranceID,
				})
				_ = c.Write(ctx, websocket.MessageText, ev)
			case extwire.MAFSpeakEnd:
				extMu.Lock()
				speakEnds = append(speakEnds, f)
				extMu.Unlock()
				ev, _ := json.Marshal(extwire.MeetingAudioFrame{
					Type:        extwire.MAFSpeakingEnd,
					UtteranceID: f.UtteranceID,
					DurationMs:  400,
				})
				_ = c.Write(ctx, websocket.MessageText, ev)
				activeUtt = ""
			case extwire.MAFClear:
				extMu.Lock()
				clears = append(clears, f)
				extMu.Unlock()
				if activeUtt != "" {
					ev, _ := json.Marshal(extwire.MeetingAudioFrame{
						Type:        extwire.MAFSpeakingEnd,
						UtteranceID: activeUtt,
						Reason:      extwire.MAClearBargeIn,
					})
					_ = c.Write(ctx, websocket.MessageText, ev)
					activeUtt = ""
				}
			case extwire.MAFStop:
				doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, doneRaw)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	var (
		voiceMu        sync.Mutex
		gotVoiceStart  voiceStartFrame
		voiceDownBytes atomic.Int64
		voiceCmd       = make(chan func(*websocket.Conn), 8)
		voiceConnected = make(chan struct{}, 2)
	)
	voiceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		var st voiceStartFrame
		_ = json.Unmarshal(raw, &st)
		voiceMu.Lock()
		gotVoiceStart = st
		voiceMu.Unlock()

		readyRaw, _ := json.Marshal(map[string]any{
			"type":        "ready",
			"protocol":    2,
			"features":    []string{"meeting", "meeting_duplex"},
			"input_rate":  24000,
			"output_rate": 24000,
		})
		if err := c.Write(ctx, websocket.MessageText, readyRaw); err != nil {
			return
		}
		select {
		case voiceConnected <- struct{}{}:
		default:
		}

		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case fn := <-voiceCmd:
					fn(c)
				}
			}
		}()

		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				voiceDownBytes.Add(int64(len(data)))
			}
		}
	}))
	t.Cleanup(voiceSrv.Close)

	capPort := newFakeCapturePort(true)
	recID := RecordingID(feishu.joinMeetingID)
	capPort.liveRooms[recID] = &recordingwire.RoomView{
		State:     recordingwire.RoomReady,
		MachineID: "m1",
		SessionID: "room-sess-1",
	}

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
		prefTr:      recordingwire.TranscriptionHub,
		prefAtt:     recordingwire.AttendanceParticipant,
		dialAudio: func(dctx context.Context, _ string) (meetingAudioConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(extSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
		dialVoice: func(dctx context.Context) (meetingVoiceConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(voiceSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testVoiceWSConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.SetVoiceTimings(20*time.Millisecond, 20*time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_duplex_1",
		MeetingNo:     "111222333",
		CallID:        "call_duplex_1",
		Topic:         "Duplex Standup",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	feed := <-capPort.lastFeedOpened
	select {
	case <-voiceConnected:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice session to connect in participant mode")
	}

	// Verify start frame requested continuous meeting mode bound to the meeting room.
	voiceMu.Lock()
	st := gotVoiceStart
	voiceMu.Unlock()
	if st.Mode != voiceModeMeeting || !st.Continuous || st.RecordingID != recID ||
		st.Target == nil || st.Target.MachineID != "m1" || st.Target.SessionID != "room-sess-1" {
		t.Fatalf("unexpected voice start frame: %+v", st)
	}

	// Wait until the client has processed ready and installed the downlink audio tap.
	sess := svc.activeSessionForMeeting(feishu.joinMeetingID)
	waitUntil(t, "downlink audio tap installed", func() bool {
		return sess != nil && sess.audioTap() != nil
	})

	// Stream 100 ms of 16 kHz downlink PCM -> voice must receive ~24 kHz resampled PCM (4800 B).
	downChunk := make([]byte, 3200)
	for i := 0; i < len(downChunk); i += 2 {
		binary.LittleEndian.PutUint16(downChunk[i:], uint16(int16(500)))
	}
	sendDownlink <- downChunk
	waitUntil(t, "voice receives resampled downlink PCM", func() bool {
		return voiceDownBytes.Load() >= 4700
	})

	// 1) Normal spoken reply: reply:start -> transcript -> binary PCM -> reply:end.
	voiceCmd <- func(c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"start"}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"transcript","role":"assistant","text":"The launch is set for Friday.","final":false}`))
		_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 1920))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"transcript","role":"assistant","text":"The launch is set for Friday at 2 PM.","final":true}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"end"}`))
	}
	waitUntil(t, "speaking_start and speaking_end recorded with full text", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return len(feed.speaking) >= 2
	})
	feed.mu.Lock()
	sp0, sp1 := feed.speaking[0], feed.speaking[1]
	feed.mu.Unlock()
	if !sp0.on || sp1.on || sp1.text != "The launch is set for Friday at 2 PM." {
		t.Fatalf("speaking events = %+v, %+v", sp0, sp1)
	}

	// 2) Silent turn (remain_silent: reply:start + reply:end with zero audio) must NOT open speak_start.
	voiceCmd <- func(c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"start"}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"end"}`))
	}

	// 3) Barge-in turn: voice emits binary audio then clear -> audio_ext receives clear(barge_in).
	voiceCmd <- func(c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"start"}`))
		_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 960))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"clear"}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"end"}`))
	}
	waitUntil(t, "barge-in clear forwarded to audio_ext", func() bool {
		extMu.Lock()
		defer extMu.Unlock()
		return len(clears) >= 1 && len(speakStarts) == 2
	})
	extMu.Lock()
	if clears[0].Reason != extwire.MAClearBargeIn {
		t.Fatalf("clear reason = %q, want %q", clears[0].Reason, extwire.MAClearBargeIn)
	}
	if len(speakStarts) != 2 || len(speakEnds) != 1 || uplinkAudio != 1920+960 {
		t.Fatalf("speakStarts=%d speakEnds=%d uplinkAudio=%d", len(speakStarts), len(speakEnds), uplinkAudio)
	}
	extMu.Unlock()

	cancel()
	svc.Wait(t.Context())
}

func TestMeetingBotListenerModeAndMidMeetingAttendanceSwitch(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws"

	var (
		extMu        sync.Mutex
		clears       []extwire.MeetingAudioFrame
		extReadyDone = make(chan struct{}, 1)
	)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()

		_, _, err = c.Read(ctx)
		if err != nil {
			return
		}
		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
			Type:             extwire.MAFReady,
			Protocol:         extwire.MeetingAudioProtocolV2,
			UplinkSampleRate: 24000,
			UplinkFrameMs:    20,
		})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)
		select {
		case extReadyDone <- struct{}{}:
		default:
		}

		for {
			typ, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				continue
			}
			var f extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &f) != nil {
				continue
			}
			if f.Type == extwire.MAFClear {
				extMu.Lock()
				clears = append(clears, f)
				extMu.Unlock()
			}
			if f.Type == extwire.MAFStop {
				doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, doneRaw)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	var (
		voiceDials  atomic.Int32
		voiceClosed = make(chan struct{}, 2)
		voiceReady  = make(chan struct{}, 2)
	)
	voiceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			_ = c.CloseNow()
			select {
			case voiceClosed <- struct{}{}:
			default:
			}
		}()
		ctx := r.Context()
		_, _, err = c.Read(ctx)
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"ready","protocol":2,"features":["meeting","meeting_duplex"],"input_rate":16000,"output_rate":24000}`))
		select {
		case voiceReady <- struct{}{}:
		default:
		}
		// Start speaking immediately so switching to listener proves mid-utterance clear.
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"reply","state":"start"}`))
		_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 960))
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}))
	t.Cleanup(voiceSrv.Close)

	capPort := newFakeCapturePort(true)
	recID := RecordingID(feishu.joinMeetingID)
	capPort.liveRooms[recID] = &recordingwire.RoomView{
		State:     recordingwire.RoomReady,
		MachineID: "m1",
		SessionID: "room-sess-2",
	}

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
		prefTr:      recordingwire.TranscriptionHub,
		prefAtt:     recordingwire.AttendanceListener,
		dialAudio: func(dctx context.Context, _ string) (meetingAudioConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(extSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
		dialVoice: func(dctx context.Context) (meetingVoiceConn, error) {
			voiceDials.Add(1)
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(voiceSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testVoiceWSConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.SetVoiceTimings(20*time.Millisecond, 20*time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_switch_1",
		MeetingNo:     "444555666",
		CallID:        "call_switch_1",
		Topic:         "Switch Test",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	feed := <-capPort.lastFeedOpened
	select {
	case <-extReadyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for protocol 2 audio extension")
	}

	// Wait until session recognizes protocol 2 uplink; in listener mode it must NOT dial voice.
	sess := svc.activeSessionForMeeting(feishu.joinMeetingID)
	waitUntil(t, "protocol 2 uplink active", func() bool { return sess.SupportsSpeak() })
	select {
	case <-voiceReady:
		t.Fatal("listener mode must never dial voice")
	case <-time.After(100 * time.Millisecond):
	}
	if voiceDials.Load() != 0 {
		t.Fatalf("voiceDials in listener mode = %d, want 0", voiceDials.Load())
	}

	// Switch listener -> participant: emits Role frame and starts voice session.
	sess.setAttendance(recordingwire.AttendanceParticipant)
	select {
	case <-voiceReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice session after switching to participant")
	}

	// Switch participant -> listener: emits Role frame, immediately sends clear(listener), and closes voice.
	sess.setAttendance(recordingwire.AttendanceListener)
	select {
	case <-voiceClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice session to close on listener switch")
	}
	waitUntil(t, "listener clear sent to audio_ext", func() bool {
		extMu.Lock()
		defer extMu.Unlock()
		return len(clears) >= 1 && clears[0].Reason == extwire.MAClearListener
	})
	feed.mu.Lock()
	roles := append([]fakeRoleEvent(nil), feed.roles...)
	feed.mu.Unlock()
	if len(roles) < 2 || roles[0].attendance != recordingwire.AttendanceParticipant || roles[1].attendance != recordingwire.AttendanceListener {
		t.Fatalf("mid-meeting role frames = %+v, want [participant listener]", roles)
	}

	cancel()
	svc.Wait(t.Context())
}

func TestMeetingBotProtocol1ExtensionNeverDialsVoice(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws"

	extReadyDone := make(chan struct{}, 1)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_, _, err = c.Read(ctx)
		if err != nil {
			return
		}
		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
			Type:     extwire.MAFReady,
			Protocol: extwire.MeetingAudioProtocol,
		})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)
		select {
		case extReadyDone <- struct{}{}:
		default:
		}
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var f extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &f) == nil && f.Type == extwire.MAFStop {
				doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, doneRaw)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	capPort := newFakeCapturePort(true)
	recID := RecordingID(feishu.joinMeetingID)
	capPort.liveRooms[recID] = &recordingwire.RoomView{
		State:     recordingwire.RoomReady,
		MachineID: "m1",
		SessionID: "room-sess-p1",
	}

	var voiceDials atomic.Int32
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
		prefTr:      recordingwire.TranscriptionHub,
		prefAtt:     recordingwire.AttendanceParticipant,
		dialAudio: func(dctx context.Context, _ string) (meetingAudioConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(extSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
		dialVoice: func(context.Context) (meetingVoiceConn, error) {
			voiceDials.Add(1)
			return nil, context.Canceled
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.SetVoiceTimings(20*time.Millisecond, 20*time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_p1_1",
		MeetingNo:     "777888999",
		CallID:        "call_p1_1",
		Topic:         "Protocol 1 Only",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	<-capPort.lastFeedOpened
	select {
	case <-extReadyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for protocol 1 audio extension")
	}
	sess := svc.activeSessionForMeeting(feishu.joinMeetingID)
	if sess.SupportsSpeak() {
		t.Fatal("protocol 1 extension must report SupportsSpeak() == false")
	}
	select {
	case <-time.After(100 * time.Millisecond):
	}
	if voiceDials.Load() != 0 {
		t.Fatalf("protocol 1 extension dialed voice %d times, want 0", voiceDials.Load())
	}

	cancel()
	svc.Wait(t.Context())
}

func (s *Service) activeSessionForMeeting(meetingID string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byMeetingID[meetingID]
}

type scriptedVoiceConn struct {
	mu            sync.Mutex
	readySent     bool
	readCh        chan scriptedVoiceFrame
	writeBinCh    chan []byte
	closeEntered  chan struct{}
	allowClose    chan struct{}
	closeOnce     sync.Once
	closed        chan struct{}
	readyReturned chan struct{}
}

type scriptedVoiceFrame struct {
	isBin bool
	data  []byte
	err   error
}

func newScriptedVoiceConn(allowClose chan struct{}) *scriptedVoiceConn {
	return &scriptedVoiceConn{
		readCh:        make(chan scriptedVoiceFrame, 8),
		writeBinCh:    make(chan []byte, 8),
		closeEntered:  make(chan struct{}, 1),
		allowClose:    allowClose,
		closed:        make(chan struct{}),
		readyReturned: make(chan struct{}, 1),
	}
}

func (c *scriptedVoiceConn) Read(ctx context.Context) (bool, []byte, error) {
	c.mu.Lock()
	sendReady := !c.readySent
	c.readySent = true
	c.mu.Unlock()
	if sendReady {
		select {
		case c.readyReturned <- struct{}{}:
		default:
		}
		return false, []byte(`{"type":"ready","protocol":2,"features":["meeting","meeting_duplex"],"input_rate":16000,"output_rate":24000}`), nil
	}
	select {
	case f := <-c.readCh:
		return f.isBin, f.data, f.err
	case <-c.closed:
		return false, nil, errors.New("closed")
	case <-ctx.Done():
		return false, nil, ctx.Err()
	}
}

func (c *scriptedVoiceConn) WriteText(context.Context, []byte) error { return nil }

func (c *scriptedVoiceConn) WriteBinary(ctx context.Context, data []byte) error {
	cp := append([]byte(nil), data...)
	select {
	case c.writeBinCh <- cp:
		return nil
	case <-c.closed:
		return errors.New("closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *scriptedVoiceConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		select {
		case c.closeEntered <- struct{}{}:
		default:
		}
		if c.allowClose != nil {
			<-c.allowClose
		}
	})
	return nil
}

type recordingAudioConn struct {
	mu          sync.Mutex
	frames      []extwire.MeetingAudioFrame
	failType    extwire.MeetingAudioFrameType
	failErr     error
	speakFailed chan struct{}
}

func (c *recordingAudioConn) Read(context.Context) (bool, []byte, error) { return false, nil, nil }
func (c *recordingAudioConn) WriteBinary(context.Context, []byte) error  { return nil }
func (c *recordingAudioConn) Close() error                               { return nil }
func (c *recordingAudioConn) WriteText(_ context.Context, raw []byte) error {
	var f extwire.MeetingAudioFrame
	if json.Unmarshal(raw, &f) == nil {
		c.mu.Lock()
		c.frames = append(c.frames, f)
		fail := c.failType != "" && f.Type == c.failType
		err := c.failErr
		c.mu.Unlock()
		if fail {
			if c.speakFailed != nil {
				select {
				case c.speakFailed <- struct{}{}:
				default:
				}
			}
			return err
		}
	}
	return nil
}

func TestMeetingBotVoiceLifecycleRestartAndSelfExit(t *testing.T) {
	newVoiceTestSession := func(t *testing.T, dialVoice func(context.Context) (meetingVoiceConn, error), audioConn meetingAudioConn) (*session, *audioUplink, context.CancelFunc) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		capPort := newFakeCapturePort(true)
		recID := "rec_voice_lc"
		capPort.liveRooms[recID] = &recordingwire.RoomView{
			State:     recordingwire.RoomReady,
			MachineID: "m1",
			SessionID: "room-lc",
		}
		host := &fakeHost{
			t:         t,
			runCtx:    ctx,
			enabled:   true,
			cap:       capPort,
			dialVoice: dialVoice,
		}
		svc := NewService(host)
		svc.SetVoiceTimings(5*time.Millisecond, 5*time.Millisecond)
		feed := &fakeCaptureFeed{done: make(chan struct{})}
		var writeMu sync.Mutex
		up := newAudioUplink(audioConn, &writeMu, feed, extwire.MeetingAudioFrame{
			Type:     extwire.MAFReady,
			Protocol: extwire.MeetingAudioProtocolV2,
		})
		sess := &session{
			svc:            svc,
			capture:        capPort,
			recordingID:    recID,
			meetingID:      "m_voice_lc",
			attendance:     recordingwire.AttendanceParticipant,
			feed:           feed,
			voiceParentCtx: ctx,
			audioUplink:    up,
		}
		t.Cleanup(func() {
			sess.stopVoiceSession(extwire.MAClearStop)
			cancel()
		})
		return sess, up, cancel
	}

	t.Run("self-exit clears voiceCancel so reconnect restarts voice", func(t *testing.T) {
		conn1 := newScriptedVoiceConn(nil)
		conn2 := newScriptedVoiceConn(nil)
		dialed := make(chan int, 4)
		var dialN atomic.Int32
		sess, up, _ := newVoiceTestSession(t, func(context.Context) (meetingVoiceConn, error) {
			n := int(dialN.Add(1))
			dialed <- n
			if n == 1 {
				return conn1, nil
			}
			return conn2, nil
		}, &recordingAudioConn{})

		sess.reconcileVoice()
		select {
		case n := <-dialed:
			if n != 1 {
				t.Fatalf("first dial = %d, want 1", n)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial voice dial")
		}
		waitUntil(t, "initial downlink tap installed", func() bool { return sess.audioTap() != nil })

		// Simulate transient uplink loss without reconcileVoice cancelling first, then voice conn drops.
		sess.mu.Lock()
		sess.audioUplink = nil
		sess.mu.Unlock()
		conn1.readCh <- scriptedVoiceFrame{err: errors.New("voice eof")}

		// Wait for runVoiceLoop to exit on its own via !SupportsSpeak().
		sess.voiceWG.Wait()

		// Uplink reconnects and reconcileVoice runs: voice must start again.
		sess.setAudioUplink(up)
		sess.reconcileVoice()

		select {
		case n := <-dialed:
			if n != 2 {
				t.Fatalf("second dial = %d, want 2", n)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("reconcileVoice did not restart voice after runVoiceLoop exited on its own")
		}
	})

	t.Run("rapid toggle serializes teardown so old loop cannot clobber new downlink tap", func(t *testing.T) {
		allowClose1 := make(chan struct{})
		conn1 := newScriptedVoiceConn(allowClose1)
		conn2 := newScriptedVoiceConn(nil)
		dialed := make(chan int, 4)
		var dialN atomic.Int32
		sess, _, _ := newVoiceTestSession(t, func(context.Context) (meetingVoiceConn, error) {
			n := int(dialN.Add(1))
			dialed <- n
			if n == 1 {
				return conn1, nil
			}
			return conn2, nil
		}, &recordingAudioConn{})

		sess.reconcileVoice()
		select {
		case <-dialed:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first voice dial")
		}
		waitUntil(t, "conn1 downlink tap installed", func() bool { return sess.audioTap() != nil })

		// Switch to listener; conn1 blocks inside Close() before its deferred setAudioDownlinkTap(nil).
		sess.setAttendance(recordingwire.AttendanceListener)
		select {
		case <-conn1.closeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("conn1.Close() was not entered on listener switch")
		}

		// Immediately switch back to participant while conn1 is still unwinding.
		sess.setAttendance(recordingwire.AttendanceParticipant)

		// The replacement loop must not start dialing until the previous loop finishes teardown.
		select {
		case n := <-dialed:
			close(allowClose1)
			t.Fatalf("second voice loop dialed (#%d) concurrently while first loop was still tearing down", n)
		case <-time.After(50 * time.Millisecond):
		}

		// Unblock conn1 teardown; gen 2 must now dial cleanly and own the downlink tap.
		close(allowClose1)

		select {
		case n := <-dialed:
			if n != 2 {
				t.Fatalf("second dial = %d, want 2", n)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for second voice dial")
		}
		select {
		case <-conn2.readyReturned:
		case <-time.After(2 * time.Second):
			t.Fatal("conn2 never became ready")
		}
		waitUntil(t, "conn1 finished teardown and conn2 holds active tap", func() bool {
			tap := sess.audioTap()
			if tap == nil {
				return false
			}
			tap([]byte{1, 2, 3, 4})
			select {
			case got := <-conn2.writeBinCh:
				return len(got) == 4
			default:
				return false
			}
		})
	})

	t.Run("double rapid toggle preserves transitive serialization across canceled middle generation", func(t *testing.T) {
		allowClose1 := make(chan struct{})
		conn1 := newScriptedVoiceConn(allowClose1)
		conn3 := newScriptedVoiceConn(nil)
		dialed := make(chan int, 4)
		var dialN atomic.Int32
		sess, _, _ := newVoiceTestSession(t, func(context.Context) (meetingVoiceConn, error) {
			n := int(dialN.Add(1))
			dialed <- n
			if n == 1 {
				return conn1, nil
			}
			return conn3, nil
		}, &recordingAudioConn{})

		sess.reconcileVoice()
		select {
		case <-dialed:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first voice dial")
		}
		waitUntil(t, "conn1 downlink tap installed", func() bool { return sess.audioTap() != nil })

		// Gen 1 -> off (blocked in conn1.Close) -> Gen 2 (waiting on done1) -> off (cancels Gen 2) -> Gen 3 (waiting on done2).
		sess.setAttendance(recordingwire.AttendanceListener)
		select {
		case <-conn1.closeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("conn1.Close() was not entered on listener switch")
		}
		sess.setAttendance(recordingwire.AttendanceParticipant) // Gen 2
		sess.setAttendance(recordingwire.AttendanceListener)    // cancels Gen 2
		sess.setAttendance(recordingwire.AttendanceParticipant) // Gen 3

		// Gen 3 must still wait until Gen 1 finishes tearing down even though Gen 2 was canceled.
		select {
		case n := <-dialed:
			close(allowClose1)
			t.Fatalf("Gen 3 dialed (#%d) concurrently while Gen 1 was still tearing down", n)
		case <-time.After(50 * time.Millisecond):
		}

		close(allowClose1)

		select {
		case n := <-dialed:
			if n != 2 {
				t.Fatalf("post-teardown dial = %d, want 2", n)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Gen 3 voice dial after Gen 1 closed")
		}
		select {
		case <-conn3.readyReturned:
		case <-time.After(2 * time.Second):
			t.Fatal("conn3 never became ready")
		}
		waitUntil(t, "Gen 3 owns active downlink tap", func() bool {
			tap := sess.audioTap()
			if tap == nil {
				return false
			}
			tap([]byte{5, 6, 7, 8})
			select {
			case got := <-conn3.writeBinCh:
				return len(got) == 4
			default:
				return false
			}
		})
	})

	t.Run("failed SpeakStart does not trigger spurious Clear on attempt exit", func(t *testing.T) {
		audioConn := &recordingAudioConn{
			failType:    extwire.MAFSpeakStart,
			failErr:     errors.New("uplink write failed"),
			speakFailed: make(chan struct{}, 1),
		}
		conn1 := newScriptedVoiceConn(nil)
		conn1.readCh <- scriptedVoiceFrame{isBin: true, data: make([]byte, 320)}
		var dialN atomic.Int32
		sess, _, _ := newVoiceTestSession(t, func(ctx context.Context) (meetingVoiceConn, error) {
			if dialN.Add(1) == 1 {
				return conn1, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}, audioConn)

		sess.reconcileVoice()
		select {
		case <-audioConn.speakFailed:
		case <-time.After(2 * time.Second):
			t.Fatal("SpeakStart was never attempted")
		}
		select {
		case <-conn1.closeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("conn1 did not close after SpeakStart failure")
		}
		// Wait until attempt 1 has completely unwound (second dial attempt entered or tap cleared).
		waitUntil(t, "attempt 1 unwound", func() bool {
			return dialN.Load() >= 2
		})

		audioConn.mu.Lock()
		frames := append([]extwire.MeetingAudioFrame(nil), audioConn.frames...)
		audioConn.mu.Unlock()
		for _, f := range frames {
			if f.Type == extwire.MAFClear {
				t.Fatalf("unexpected MAFClear sent after failed SpeakStart: %+v", frames)
			}
		}
	})
}

func TestMeetingBotCardSetAttendanceAndWebSync(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws"

	var (
		extMu        sync.Mutex
		clears       []extwire.MeetingAudioFrame
		extReadyDone = make(chan struct{}, 1)
	)
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_, _, err = c.Read(ctx)
		if err != nil {
			return
		}
		readyRaw, _ := json.Marshal(extwire.MeetingAudioFrame{
			Type:             extwire.MAFReady,
			Protocol:         extwire.MeetingAudioProtocolV2,
			UplinkSampleRate: 24000,
			UplinkFrameMs:    20,
		})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)
		select {
		case extReadyDone <- struct{}{}:
		default:
		}
		for {
			typ, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				continue
			}
			var f extwire.MeetingAudioFrame
			if json.Unmarshal(raw, &f) != nil {
				continue
			}
			if f.Type == extwire.MAFClear {
				extMu.Lock()
				clears = append(clears, f)
				extMu.Unlock()
			}
			if f.Type == extwire.MAFStop {
				doneRaw, _ := json.Marshal(extwire.MeetingAudioFrame{Type: extwire.MAFDone})
				_ = c.Write(ctx, websocket.MessageText, doneRaw)
				return
			}
		}
	}))
	t.Cleanup(extSrv.Close)

	voiceReady := make(chan struct{}, 2)
	voiceClosed := make(chan struct{}, 2)
	voiceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			_ = c.CloseNow()
			select {
			case voiceClosed <- struct{}{}:
			default:
			}
		}()
		ctx := r.Context()
		_, _, err = c.Read(ctx)
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"ready","protocol":2,"features":["meeting","meeting_duplex"],"input_rate":16000,"output_rate":24000}`))
		select {
		case voiceReady <- struct{}{}:
		default:
		}
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}))
	t.Cleanup(voiceSrv.Close)

	capPort := newFakeCapturePort(true)
	recID := RecordingID(feishu.joinMeetingID)
	capPort.liveRooms[recID] = &recordingwire.RoomView{
		State:     recordingwire.RoomReady,
		MachineID: "m1",
		SessionID: "room-card-1",
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	host := &fakeHost{
		t:           t,
		runCtx:      ctx,
		client:      feishu.client(),
		ownerOpenID: "ou_owner",
		ownerChatID: "oc_owner_dm",
		botOpenID:   "ou_bot_self",
		enabled:     true,
		cap:         capPort,
		prefTr:      recordingwire.TranscriptionHub,
		prefAtt:     recordingwire.AttendanceListener,
		webBase:     "https://hub.example.com",
		dialAudio: func(dctx context.Context, _ string) (meetingAudioConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(extSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testWSMeetingAudioConn{conn: c}, nil
		},
		dialVoice: func(dctx context.Context) (meetingVoiceConn, error) {
			c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(voiceSrv.URL, "http"), nil)
			if err != nil {
				return nil, err
			}
			return &testVoiceWSConn{conn: c}, nil
		},
	}

	svc := NewService(host)
	svc.SetIntervals(20*time.Millisecond, 50*time.Millisecond)
	svc.SetAudioRetryDelay(20 * time.Millisecond)
	svc.SetVoiceTimings(20*time.Millisecond, 20*time.Millisecond)
	svc.SetCardInterval(20 * time.Millisecond)
	svc.Start(ctx)

	svc.OnInvite(ctx, larkmeetingwire.Invite{
		EventID:       "evt_card_switch_1",
		MeetingNo:     "555666777",
		CallID:        "call_card_switch_1",
		Topic:         "Card Switch Sync",
		InviterOpenID: "ou_owner",
		InviterName:   "Alex",
	})

	feed := <-capPort.lastFeedOpened
	select {
	case <-extReadyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for protocol 2 audio extension")
	}
	sess := svc.activeSessionForMeeting(feishu.joinMeetingID)
	waitUntil(t, "feed canSpeak propagated", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return sess.SupportsSpeak() && feed.canSpeak
	})

	// 1) Owner clicks "Switch to Participant" on the Feishu DM card.
	resp, err := svc.SetAttendance(ctx, recID, recordingwire.AttendanceParticipant)
	if err != nil || resp == nil || resp.Toast == nil || resp.Toast.Type != "success" || resp.Card == nil {
		t.Fatalf("SetAttendance(participant) = %+v, err=%v", resp, err)
	}
	cardJSON, _ := json.Marshal(resp.Card.Data)
	if !strings.Contains(string(cardJSON), `"to":"listener"`) {
		t.Fatalf("updated card should offer switch back to listener: %s", cardJSON)
	}
	select {
	case <-voiceReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice to start after card switch to participant")
	}
	capPort.mu.Lock()
	persisted := capPort.attendanceSet[recID]
	capPort.mu.Unlock()
	if persisted != recordingwire.AttendanceParticipant {
		t.Fatalf("persisted attendance = %q, want participant", persisted)
	}

	// 2) Web meeting page switches back to listener via OnAttendance callback -> clears uplink + stops voice.
	if feed.cb.OnAttendance == nil {
		t.Fatal("CaptureCallbacks.OnAttendance was not wired")
	}
	feed.cb.OnAttendance(recordingwire.AttendanceListener)
	select {
	case <-voiceClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice to stop after Web OnAttendance(listener)")
	}
	waitUntil(t, "listener clear sent after Web switch", func() bool {
		extMu.Lock()
		defer extMu.Unlock()
		return len(clears) >= 1 && clears[0].Reason == extwire.MAClearListener
	})

	cancel()
	svc.Wait(t.Context())
}

type stubIdleAudioConn struct {
	mu           sync.Mutex
	frames       []extwire.MeetingAudioFrame
	writeEntered chan struct{}
	writeOnce    sync.Once
}

func (c *stubIdleAudioConn) Read(ctx context.Context) (bool, []byte, error) {
	<-ctx.Done()
	return false, nil, ctx.Err()
}

func (c *stubIdleAudioConn) WriteText(_ context.Context, data []byte) error {
	var f extwire.MeetingAudioFrame
	if json.Unmarshal(data, &f) == nil {
		c.mu.Lock()
		c.frames = append(c.frames, f)
		c.mu.Unlock()
	}
	return nil
}

func (c *stubIdleAudioConn) WriteBinary(_ context.Context, _ []byte) error {
	c.writeOnce.Do(func() {
		if c.writeEntered != nil {
			close(c.writeEntered)
		}
	})
	return nil
}

func (c *stubIdleAudioConn) Close() error { return nil }

func (c *stubIdleAudioConn) speakEndCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, f := range c.frames {
		if f.Type == extwire.MAFSpeakEnd {
			n++
		}
	}
	return n
}

type stubIdleVoiceConn struct {
	reads        int
	read3Entered chan struct{}
	releaseRead3 chan struct{}
	read3Once    sync.Once
	closeEntered chan struct{}
	releaseClose chan struct{}
	closeOnce    sync.Once
}

func (c *stubIdleVoiceConn) Read(ctx context.Context) (bool, []byte, error) {
	c.reads++
	switch c.reads {
	case 1:
		return false, []byte(`{"type":"ready","protocol":2,"features":["meeting","meeting_duplex"],"input_rate":24000,"output_rate":24000}`), nil
	case 2:
		return true, make([]byte, 480), nil
	default:
		c.read3Once.Do(func() {
			if c.read3Entered != nil {
				close(c.read3Entered)
			}
		})
		if c.releaseRead3 != nil {
			<-c.releaseRead3
			return false, nil, ctx.Err()
		}
		<-ctx.Done()
		return false, nil, ctx.Err()
	}
}

func (c *stubIdleVoiceConn) WriteText(_ context.Context, _ []byte) error   { return nil }
func (c *stubIdleVoiceConn) WriteBinary(_ context.Context, _ []byte) error { return nil }

func (c *stubIdleVoiceConn) Close() error {
	c.closeOnce.Do(func() {
		if c.closeEntered != nil {
			close(c.closeEntered)
		}
	})
	if c.releaseClose != nil {
		<-c.releaseClose
	}
	return nil
}

func TestRunVoiceAttemptIdleTimerDoesNotSpeakEndAfterCancel(t *testing.T) {
	room := recordingwire.RoomView{
		State:     recordingwire.RoomReady,
		MachineID: "m1",
		SessionID: "room-sess-idle",
	}

	t.Run("during_close_teardown", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			audioConn := &stubIdleAudioConn{
				writeEntered: make(chan struct{}),
			}
			voiceConn := &stubIdleVoiceConn{
				closeEntered: make(chan struct{}),
				releaseClose: make(chan struct{}),
			}
			svc := NewService(&fakeHost{
				t: t,
				dialVoice: func(context.Context) (meetingVoiceConn, error) {
					return voiceConn, nil
				},
			})
			sess := &session{
				svc:         svc,
				recordingID: "rec-idle-close",
				attendance:  recordingwire.AttendanceParticipant,
			}
			var writeMu sync.Mutex
			sess.setAudioUplink(newAudioUplink(audioConn, &writeMu, nil, extwire.MeetingAudioFrame{
				Protocol:         extwire.MeetingAudioProtocolV2,
				UplinkSampleRate: 24000,
			}))

			vctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				done <- sess.runVoiceAttempt(vctx, room)
			}()

			<-audioConn.writeEntered
			synctest.Wait()

			// Cancel voice attempt as stopVoiceSession/reconcileVoice does after clearing uplink.
			cancel()
			<-voiceConn.closeEntered

			// Advance virtual time past voiceIdleEndAudioDelay while conn.Close is still unwinding.
			<-time.After(voiceIdleEndAudioDelay + 100*time.Millisecond)
			synctest.Wait()

			close(voiceConn.releaseClose)
			if err := <-done; err != nil {
				t.Fatalf("runVoiceAttempt returned %v, want nil on cancel", err)
			}
			synctest.Wait()

			if n := audioConn.speakEndCount(); n != 0 {
				t.Fatalf("idleTimer emitted %d SpeakEnd frame(s) after context cancel during teardown, want 0", n)
			}
		})
	})

	t.Run("after_cancel_before_defer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			audioConn := &stubIdleAudioConn{
				writeEntered: make(chan struct{}),
			}
			voiceConn := &stubIdleVoiceConn{
				read3Entered: make(chan struct{}),
				releaseRead3: make(chan struct{}),
			}
			svc := NewService(&fakeHost{
				t: t,
				dialVoice: func(context.Context) (meetingVoiceConn, error) {
					return voiceConn, nil
				},
			})
			sess := &session{
				svc:         svc,
				recordingID: "rec-idle-cancel",
				attendance:  recordingwire.AttendanceParticipant,
			}
			var writeMu sync.Mutex
			sess.setAudioUplink(newAudioUplink(audioConn, &writeMu, nil, extwire.MeetingAudioFrame{
				Protocol:         extwire.MeetingAudioProtocolV2,
				UplinkSampleRate: 24000,
			}))

			vctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				done <- sess.runVoiceAttempt(vctx, room)
			}()

			<-voiceConn.read3Entered
			synctest.Wait()

			// Cancel voice attempt before Read unwinds into defer while idleTimer is armed.
			cancel()
			<-time.After(voiceIdleEndAudioDelay + 100*time.Millisecond)
			synctest.Wait()

			close(voiceConn.releaseRead3)
			if err := <-done; err != nil {
				t.Fatalf("runVoiceAttempt returned %v, want nil on cancel", err)
			}
			synctest.Wait()

			if n := audioConn.speakEndCount(); n != 0 {
				t.Fatalf("idleTimer emitted %d SpeakEnd frame(s) after context cancel before defer, want 0", n)
			}
		})
	})
}

// Switching from listener to participant after wall-clock time has elapsed but before the first
// downlink audio frame arrives must record the role transition at 0 on the audio timeline rather
// than jumping forward onto wall-clock seconds (which would place early speech before the role flip).
func TestRoleSwitchBeforeFirstAudioStaysAtZeroOnAudioTimeline(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	svc := NewService(&fakeHost{t: t})
	svc.now = func() time.Time { return now }

	feed := newFakeCaptureFeed(recordingwire.CaptureCallbacks{})
	sess := &session{
		svc:         svc,
		recordingID: "rec-role-before-audio",
		attendance:  recordingwire.AttendanceListener,
		startedAt:   now,
		feed:        feed,
	}

	// Advance wall clock 15 seconds while no audio frame has arrived yet.
	now = now.Add(15 * time.Second)
	if got := sess.audioPositionSec(); got != 0 {
		t.Fatalf("audioPositionSec before first audio = %v, want 0", got)
	}

	// Owner flips role to participant before the first audio frame arrives.
	sess.setAttendance(recordingwire.AttendanceParticipant)
	feed.mu.Lock()
	roles := append([]fakeRoleEvent(nil), feed.roles...)
	feed.mu.Unlock()
	if len(roles) != 1 || roles[0].at != 0 || roles[0].attendance != recordingwire.AttendanceParticipant {
		t.Fatalf("feed.roles = %+v, want [{at:0 attendance:participant}]", roles)
	}

	// First audio arrives (11.7 s of 16 kHz PCM16 mono): audio timeline advances monotonically from 0.
	sess.advanceAudioSamples(int(11.7 * audioSampleRateHz * 2))
	if got := sess.audioPositionSec(); got < 11.69 || got > 11.71 {
		t.Fatalf("audioPositionSec after 11.7s audio = %v, want ~11.7", got)
	}

	// On resume before first audio, OnReady seeds audioPositionSec from ready.From.
	resumed := &session{
		svc:         svc,
		recordingID: "rec-role-resume",
		attendance:  recordingwire.AttendanceListener,
		startedAt:   now.Add(-60 * time.Second),
		feed:        newFakeCaptureFeed(recordingwire.CaptureCallbacks{}),
	}
	resumed.seedAudioPosition(42.5)
	if got := resumed.audioPositionSec(); got != 42.5 {
		t.Fatalf("resumed audioPositionSec = %v, want 42.5", got)
	}
	// Once real audio arrives, subsequent seed calls are ignored.
	resumed.advanceAudioSamples(16000 * 2) // +1.0 s -> 43.5 s
	resumed.seedAudioPosition(10.0)
	if got := resumed.audioPositionSec(); got != 43.5 {
		t.Fatalf("audioPositionSec after audio + stale seed = %v, want 43.5", got)
	}
}

func TestMeetingBotVoiceWakeNamesAndLiveContextUpdates(t *testing.T) {
	feishu := newFakeFeishuServer(t)
	feishu.botName = "Meeting Helper"
	feishu.realtimeEndpoint = "wss://realtime.example.com/ws"

	var (
		voiceMu      sync.Mutex
		gotStart     voiceStartFrame
		gotContexts  []voiceMeetingContextFrame
		voiceStarted = make(chan struct{}, 1)
	)
	voiceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		var sf voiceStartFrame
		_ = json.Unmarshal(raw, &sf)
		voiceMu.Lock()
		gotStart = sf
		voiceMu.Unlock()

		readyRaw, _ := json.Marshal(voiceServerFrame{
			Type:       "ready",
			Protocol:   2,
			Features:   []string{"meeting", "meeting_duplex", "reply"},
			InputRate:  16000,
			OutputRate: 24000,
		})
		_ = c.Write(ctx, websocket.MessageText, readyRaw)
		select {
		case voiceStarted <- struct{}{}:
		default:
		}

		for {
			typ, msg, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				continue
			}
			var cf voiceMeetingContextFrame
			if json.Unmarshal(msg, &cf) == nil && cf.Type == "meeting_context" {
				voiceMu.Lock()
				gotContexts = append(gotContexts, cf)
				voiceMu.Unlock()
			}
		}
	}))
	t.Cleanup(voiceSrv.Close)

	capPort := newFakeCapturePort(true)
	svc := NewService(&fakeHost{
		t: t,
		dialVoice: func(ctx context.Context) (meetingVoiceConn, error) {
			wsURL := "ws" + strings.TrimPrefix(voiceSrv.URL, "http")
			c, _, err := websocket.Dial(ctx, wsURL, nil)
			if err != nil {
				return nil, err
			}
			return &testVoiceWSConn{conn: c}, nil
		},
	})
	client := feishu.client()
	sess := newSession(svc, client, capPort, "123456789", "mtg_ctx", "Weekly Sync")
	sess.recordingID = "rec-ctx-1"
	sess.attendance = recordingwire.AttendanceParticipant
	sess.startedAt = time.Now().UTC()

	vctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- sess.runVoiceAttempt(vctx, recordingwire.RoomView{
			State:     recordingwire.RoomReady,
			MachineID: "server",
			SessionID: "room-1",
		})
	}()

	select {
	case <-voiceStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice start")
	}

	voiceMu.Lock()
	wake := slices.Clone(gotStart.WakeNames)
	voiceMu.Unlock()
	wantWake := []string{"Meeting Helper"}
	if !slices.Equal(wake, wantWake) {
		t.Fatalf("start.wake_names = %v, want %v", wake, wantWake)
	}

	// Share a document mid-meeting and verify a live meeting_context frame reaches the voice session.
	sess.persistShareMaterial(vctx, "rec-ctx-1", larkmeetingwire.ShareItem{
		ShareID:  "sh-1",
		Action:   larkmeetingwire.ShareStarted,
		Title:    "Release Checklist",
		SharedBy: "Sam",
		URL:      "https://example.com/docx/abc",
	}, time.Now().UTC())

	waitUntil(t, "active shared doc pushed to voice session", func() bool {
		voiceMu.Lock()
		defer voiceMu.Unlock()
		return len(gotContexts) >= 1
	})
	voiceMu.Lock()
	first := gotContexts[0]
	voiceMu.Unlock()
	if len(first.Artifacts) != 1 || first.Artifacts[0].Title != "Release Checklist" || !first.Artifacts[0].Active || first.Artifacts[0].Sharer != "Sam" {
		t.Fatalf("first meeting_context = %+v", first)
	}

	// Ending the share pushes an update marking Active = false.
	sess.persistShareMaterial(vctx, "rec-ctx-1", larkmeetingwire.ShareItem{
		ShareID:  "sh-1",
		Action:   larkmeetingwire.ShareEnded,
		Title:    "Release Checklist",
		SharedBy: "Sam",
		URL:      "https://example.com/docx/abc",
	}, time.Now().UTC())

	waitUntil(t, "ended share pushed to voice session", func() bool {
		voiceMu.Lock()
		defer voiceMu.Unlock()
		return len(gotContexts) >= 2
	})
	voiceMu.Lock()
	second := gotContexts[len(gotContexts)-1]
	voiceMu.Unlock()
	if len(second.Artifacts) != 1 || second.Artifacts[0].Active {
		t.Fatalf("ended meeting_context = %+v, want Active=false", second)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("runVoiceAttempt returned %v, want nil", err)
	}
}

func TestResolveBotDisplayNameShortTimeoutAndNegativeCache(t *testing.T) {
	prevTimeout, prevTTL := botDisplayNameTimeout, botDisplayNameNegTTL
	botDisplayNameTimeout = 40 * time.Millisecond
	botDisplayNameNegTTL = 5 * time.Minute
	t.Cleanup(func() {
		botDisplayNameTimeout = prevTimeout
		botDisplayNameNegTTL = prevTTL
	})

	var hits atomic.Int32
	var slow atomic.Bool
	slow.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "tok", "expire": 7200})
		case "/open-apis/bot/v3/info":
			hits.Add(1)
			if slow.Load() {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "bot": map[string]any{"open_id": "ou_bot", "app_name": "Desk Bot"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	svc := NewService(&fakeHost{t: t})
	svc.SetClock(func() time.Time { return now })
	client := feishubot.New("cli_test", "secret", srv.URL)

	start := time.Now()
	if got := svc.resolveBotDisplayName(context.Background(), client); got != "" {
		t.Fatalf("slow BotInfo returned %q, want empty", got)
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("slow BotInfo took %v, expected bounded short timeout", elapsed)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after first timeout = %d, want 1", hits.Load())
	}

	// Second call within negative TTL returns immediately without hitting BotInfo again.
	slow.Store(false)
	if got := svc.resolveBotDisplayName(context.Background(), client); got != "" {
		t.Fatalf("cached negative lookup returned %q, want empty", got)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits during negative cache = %d, want 1", hits.Load())
	}

	// After negative TTL expires, BotInfo succeeds and caches the display name.
	now = now.Add(6 * time.Minute)
	if got := svc.resolveBotDisplayName(context.Background(), client); got != "Desk Bot" {
		t.Fatalf("after negative TTL = %q, want Desk Bot", got)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after expiry = %d, want 2", hits.Load())
	}
	if got := svc.resolveBotDisplayName(context.Background(), client); got != "Desk Bot" || hits.Load() != 2 {
		t.Fatalf("cached positive lookup = %q (hits=%d), want Desk Bot (hits=2)", got, hits.Load())
	}
}

type filteringCapturePort struct {
	*fakeCapturePort
	upsertFn func(context.Context, string, recordingwire.ArtifactUpsert) (recordingwire.Artifact, bool, error)
}

func (p *filteringCapturePort) UpsertArtifact(ctx context.Context, id string, in recordingwire.ArtifactUpsert) (recordingwire.Artifact, bool, error) {
	if p.upsertFn != nil {
		return p.upsertFn(ctx, id, in)
	}
	return p.fakeCapturePort.UpsertArtifact(ctx, id, in)
}

func TestVoiceArtifactSeedAndFilteredSnippet(t *testing.T) {
	baseCap := newFakeCapturePort(true)
	capPort := &filteringCapturePort{fakeCapturePort: baseCap}
	svc := NewService(&fakeHost{t: t, cap: capPort})
	sess := &session{
		svc:         svc,
		capture:     capPort,
		recordingID: "rec-art-voice",
	}

	// 1) seedArtifactsLocked must still populate voiceArtifacts for recovered readable docs (no early continue).
	sess.mu.Lock()
	sess.seedArtifactsLocked([]recordingwire.Artifact{{
		N:       1,
		ID:      "share:sh-seed",
		Kind:    recordingwire.ArtifactDoc,
		Source:  recordingwire.ArtifactSourceMagicShare,
		ShareID: "sh-seed",
		Title:   "Recovered Spec",
		Sharer:  "Alex",
		Content: "Recovered specification summary.",
	}})
	seeded := slices.Clone(sess.voiceArtifacts)
	sess.mu.Unlock()
	if len(seeded) != 1 || seeded[0].Title != "Recovered Spec" || seeded[0].Snippet != "Recovered specification summary." || !seeded[0].Active {
		t.Fatalf("seeded voiceArtifacts = %+v", seeded)
	}

	// 2) Sensitive owner-token content stripped by UpsertArtifact must never enter voiceArtifacts.
	capPort.upsertFn = func(_ context.Context, _ string, in recordingwire.ArtifactUpsert) (recordingwire.Artifact, bool, error) {
		return recordingwire.Artifact{
			N:                2,
			ID:               in.ID,
			Kind:             in.Kind,
			Source:           in.Source,
			Title:            in.Title,
			Sharer:           in.Sharer,
			Caption:          in.Caption,
			Content:          "",
			UnreadableReason: "sensitive content withheld from meeting room",
		}, true, nil
	}
	sess.upsertArtifactBestEffort(t.Context(), "rec-art-voice", recordingwire.ArtifactUpsert{
		ID:             "share:sh-secret",
		Kind:           recordingwire.ArtifactDoc,
		Source:         recordingwire.ArtifactSourceMagicShare,
		Title:          "Private Note",
		Content:        "TOP-SECRET-OWNER-CONTENT",
		Caption:        "Shared doc",
		UsedOwnerToken: true,
	})
	sess.mu.Lock()
	gotFiltered := slices.Clone(sess.voiceArtifacts)
	sess.mu.Unlock()
	if len(gotFiltered) != 2 || strings.Contains(gotFiltered[1].Snippet, "TOP-SECRET-OWNER-CONTENT") || gotFiltered[1].Snippet != "Shared doc" {
		t.Fatalf("filtered voiceArtifacts[1] = %+v, want caption only without stripped secret", gotFiltered)
	}

	// 3) Persist failure on UsedOwnerToken doc must also avoid leaking raw upsert.Content.
	capPort.upsertFn = func(_ context.Context, _ string, _ recordingwire.ArtifactUpsert) (recordingwire.Artifact, bool, error) {
		return recordingwire.Artifact{}, false, errors.New("store unavailable")
	}
	sess.upsertArtifactBestEffort(t.Context(), "rec-art-voice", recordingwire.ArtifactUpsert{
		ID:             "share:sh-err",
		Kind:           recordingwire.ArtifactDoc,
		Source:         recordingwire.ArtifactSourceMagicShare,
		Title:          "Errored Owner Doc",
		Content:        "UNFILTERED-OWNER-SECRET",
		UsedOwnerToken: true,
	})
	sess.mu.Lock()
	gotErr := slices.Clone(sess.voiceArtifacts)
	sess.mu.Unlock()
	if len(gotErr) != 3 || strings.Contains(gotErr[2].Snippet, "UNFILTERED-OWNER-SECRET") || gotErr[2].Snippet != "" {
		t.Fatalf("errored owner-token voiceArtifacts[2] = %+v, want empty snippet", gotErr)
	}
}
