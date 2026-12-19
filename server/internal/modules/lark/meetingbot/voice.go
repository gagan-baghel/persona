package meetingbot

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

const (
	voiceProtocolVersion   = 2
	voiceModeMeeting       = "meeting"
	voiceRetryBaseDelay    = 2 * time.Second
	voiceRetryMaxDelay     = 15 * time.Second
	voiceRoomPollInterval  = 1 * time.Second
	voiceDownlinkQueueCap  = 32 // ~3.2s of 100 ms chunks; drop-oldest keeps capture non-blocking
	voiceWriteTimeout      = 5 * time.Second
	voiceClearTimeout      = 2 * time.Second
	voiceIdleEndAudioDelay = 1500 * time.Millisecond
	// voiceFeatureMeetingDuplex is the feature a voice extension announces in its ready frame when it runs a
	// continuous full-duplex meeting call (start mode "meeting" with continuous: true, #27582). An extension without
	// it (an official voice package ported before #27582) runs a push-to-talk meeting call instead and drops every
	// frame sent outside a Talk span, so the bot would never be heard (#28665).
	voiceFeatureMeetingDuplex = "meeting_duplex"
)

var errVoiceFatalConfig = errors.New("voice session cannot start due to configuration or room state")

// voiceFeaturer is the host's read of the voice extension's GET /info features, which starts no call (the extension
// manager's host has it: extmgr's larkMeetingHost.VoiceFeatures). A host without it, or a read that fails, leaves the
// call's ready frame alone to decide.
type voiceFeaturer interface {
	VoiceFeatures(ctx context.Context) ([]string, error)
}

// errVoiceOutdated: the voice extension answered the start without voiceFeatureMeetingDuplex, so it cannot talk in a
// meeting; the call is ended before any meeting audio goes to it.
var errVoiceOutdated = errors.New("the voice extension has no continuous meeting mode (meeting_duplex)")

// defaultVoiceOutdatedDelays are the waits before asking an outdated voice extension again (the last one repeats): the
// hub upgrades a market package by itself when a newer version is published, also during a meeting.
var defaultVoiceOutdatedDelays = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}

// SetVoiceTimings overrides retry and room-ready poll delays (for tests).
func (s *Service) SetVoiceTimings(retry, roomPoll time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if retry > 0 {
		s.voiceRetry = retry
	}
	if roomPoll > 0 {
		s.voiceRoomPoll = roomPoll
	}
	s.mu.Unlock()
}

func (s *Service) voiceTimings() (retry, roomPoll time.Duration) {
	s.mu.Lock()
	retry, roomPoll = s.voiceRetry, s.voiceRoomPoll
	s.mu.Unlock()
	if retry <= 0 {
		retry = voiceRetryBaseDelay
	}
	if roomPoll <= 0 {
		roomPoll = voiceRoomPollInterval
	}
	return retry, roomPoll
}

func (sess *session) currentAttendance() string {
	sess.mu.Lock()
	att := sess.attendance
	sess.mu.Unlock()
	return att
}

// setAttendance updates the session's live attendance role ("participant" or "listener"),
// emits a mid-meeting CaptureFeed.Role frame when the feed is open, and immediately starts or
// tears down the full-duplex voice session.
func (sess *session) setAttendance(attendance string) {
	normalized := strings.ToLower(strings.TrimSpace(attendance))
	if normalized != recordingwire.AttendanceParticipant && normalized != recordingwire.AttendanceListener {
		return
	}
	sess.mu.Lock()
	changed := sess.attendance != normalized
	sess.attendance = normalized
	feed := sess.feed
	if changed {
		sess.dirty = true
	}
	sess.mu.Unlock()

	if changed && feed != nil {
		_ = feed.Role(sess.audioPositionSec(), normalized)
	}
	if normalized == recordingwire.AttendanceListener {
		// A listener makes no voice call, so nothing would ever find the extension updated: the reason is learned
		// again from the next call once Persona takes part.
		sess.forgetSpeakUnavailable(recordingwire.SpeakVoiceOutdated)
	}
	sess.reconcileVoice()
}

// reconcileVoice starts the full-duplex voice loop when attendance is participant and the meeting_audio
// extension negotiated protocol 2; otherwise it immediately clears active uplink speech and stops voice.
func (sess *session) reconcileVoice() {
	if sess == nil || sess.svc == nil || sess.svc.host == nil {
		return
	}
	sess.voiceMu.Lock()
	sess.mu.Lock()
	stopping := sess.voiceStopping
	want := !stopping &&
		sess.capture != nil &&
		sess.attendance == recordingwire.AttendanceParticipant &&
		sess.audioUplink != nil && sess.audioUplink.SupportsSpeak()
	parentCtx := sess.voiceParentCtx
	sess.mu.Unlock()

	if want {
		if sess.voiceCancel == nil && parentCtx != nil && parentCtx.Err() == nil {
			prevDone := sess.voiceDone
			vctx, cancel := context.WithCancel(parentCtx)
			done := make(chan struct{})
			sess.voiceCancel = cancel
			sess.voiceDone = done
			sess.voiceWG.Add(1)
			go func() {
				defer sess.voiceWG.Done()
				var shouldReconcile bool
				defer func() {
					sess.voiceMu.Lock()
					if sess.voiceDone == done {
						sess.voiceCancel = nil
						sess.voiceDone = nil
						shouldReconcile = vctx.Err() == nil
					}
					sess.voiceMu.Unlock()
					close(done)
					if shouldReconcile {
						sess.reconcileVoice()
					}
				}()
				if prevDone != nil {
					<-prevDone
				}
				if vctx.Err() != nil {
					return
				}
				sess.runVoiceLoop(vctx)
			}()
		}
		sess.voiceMu.Unlock()
		return
	}

	cancel := sess.voiceCancel
	sess.voiceCancel = nil
	sess.voiceMu.Unlock()

	if cancel != nil {
		if up := sess.currentAudioUplink(); up != nil && up.SupportsSpeak() {
			cctx, ccancel := context.WithTimeout(context.Background(), voiceClearTimeout)
			_ = up.Clear(cctx, "", extwire.MAClearListener)
			ccancel()
		}
		cancel()
	}
}

// stopVoiceSession permanently disables voice for this session (on wrap-up or shutdown), clears any active
// uplink audio, and waits for the voice goroutine to exit.
func (sess *session) stopVoiceSession(reason extwire.MeetingAudioClearReason) {
	if sess == nil {
		return
	}
	sess.voiceMu.Lock()
	sess.mu.Lock()
	sess.voiceStopping = true
	sess.mu.Unlock()
	cancel := sess.voiceCancel
	sess.voiceCancel = nil
	sess.voiceMu.Unlock()

	if cancel != nil {
		if up := sess.currentAudioUplink(); up != nil && up.SupportsSpeak() {
			cctx, ccancel := context.WithTimeout(context.Background(), voiceClearTimeout)
			_ = up.Clear(cctx, "", reason)
			ccancel()
		}
		cancel()
	}
	sess.voiceWG.Wait()
}

func (sess *session) runVoiceLoop(ctx context.Context) {
	retryBase, roomPoll := sess.svc.voiceTimings()
	delay := retryBase
	outdated := 0 // attempts in a row the voice extension answered without meeting_duplex

	for ctx.Err() == nil {
		if sess.currentAttendance() != recordingwire.AttendanceParticipant || !sess.SupportsSpeak() {
			return
		}
		room, ok := sess.waitForReadyRoom(ctx, roomPoll)
		if !ok || ctx.Err() != nil {
			return
		}
		err := sess.voiceFeaturesOutdated(ctx)
		if err == nil {
			err = sess.runVoiceAttempt(ctx, room)
		}
		if ctx.Err() != nil {
			return
		}
		wait := delay
		switch {
		case errors.Is(err, errVoiceOutdated):
			// Not a push-to-talk fallback: the bot stays silent, says why on the meeting page and the live card, and
			// asks again later, since the hub may upgrade the extension during the meeting.
			wait = sess.svc.voiceOutdatedDelay(outdated)
			if outdated == 0 {
				sess.svc.logf("meetingbot: the voice extension cannot talk in meetings recording=%s: %v; "+
					"the bot only listens until the voice extension is updated (asking again in %s)", sess.recordingID, err, wait)
			}
			outdated++
			sess.setSpeakUnavailable(recordingwire.SpeakVoiceOutdated)
		case errors.Is(err, errVoiceFatalConfig):
			sess.svc.logf("meetingbot: full-duplex voice paused recording=%s: %v", sess.recordingID, err)
			delay = voiceRetryMaxDelay
			wait = delay
		case err != nil:
			sess.svc.logf("meetingbot: full-duplex voice ended recording=%s: %v", sess.recordingID, err)
		}
		if !errors.Is(err, errVoiceOutdated) {
			outdated = 0
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay *= 2
		if delay > voiceRetryMaxDelay {
			delay = voiceRetryMaxDelay
		}
	}
}

// voiceFeaturesOutdated reads the voice extension's features before a call is dialed (#28665): a voice call starts an
// upstream session before its ready frame comes, so an extension whose /info has no meeting_duplex is not called at all
// (errVoiceOutdated). nil when it has it, or when they cannot be read: the ready frame still has the last word.
func (sess *session) voiceFeaturesOutdated(ctx context.Context) error {
	vf, ok := sess.svc.host.(voiceFeaturer)
	if !ok {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, meetingCallTimeout)
	features, err := vf.VoiceFeatures(rctx)
	cancel()
	if err != nil || slices.Contains(features, voiceFeatureMeetingDuplex) {
		return nil
	}
	return fmt.Errorf("%w: its /info lists features %v", errVoiceOutdated, features)
}

func (sess *session) waitForReadyRoom(ctx context.Context, poll time.Duration) (recordingwire.RoomView, bool) {
	if sess.capture == nil {
		return recordingwire.RoomView{}, false
	}
	sess.mu.Lock()
	recID := sess.recordingID
	sess.mu.Unlock()

	for {
		if ctx.Err() != nil {
			return recordingwire.RoomView{}, false
		}
		sctx, cancel := context.WithTimeout(ctx, meetingCallTimeout)
		snap, err := sess.capture.LiveSnapshot(sctx, recID)
		cancel()
		if err == nil && snap.Room != nil &&
			snap.Room.State == recordingwire.RoomReady &&
			snap.Room.MachineID != "" && snap.Room.SessionID != "" {
			return *snap.Room, true
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return recordingwire.RoomView{}, false
		case <-timer.C:
		}
	}
}

type voiceStartTarget struct {
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
}

type voiceStartFrame struct {
	Type             string            `json:"type"`
	Protocol         int               `json:"protocol"`
	Mode             string            `json:"mode"`
	Continuous       bool              `json:"continuous"`
	RecordingID      string            `json:"recording_id"`
	Target           *voiceStartTarget `json:"target"`
	EchoCancellation *bool             `json:"echo_cancellation"`
	WakeNames        []string          `json:"wake_names,omitempty"`
}

type voiceMeetingArtifact struct {
	N       int    `json:"n,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Source  string `json:"source,omitempty"`
	Title   string `json:"title,omitempty"`
	Sharer  string `json:"sharer,omitempty"`
	Active  bool   `json:"active,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

type voiceMeetingContextFrame struct {
	Type      string                 `json:"type"`
	Artifacts []voiceMeetingArtifact `json:"artifacts"`
}

// buildVoiceWakeNames returns the Feishu bot's own display name when known. The voice extension merges it with
// the configured assistant name and "Persona"; when unknown, nil is sent so the voice prompt uses its default.
func (sess *session) buildVoiceWakeNames(ctx context.Context) []string {
	if sess == nil || sess.svc == nil {
		return nil
	}
	name := strings.TrimSpace(sess.svc.resolveBotDisplayName(ctx, sess.client))
	if name == "" {
		return nil
	}
	return []string{name}
}

func (sess *session) setVoiceContextSink(fn func(raw []byte)) {
	sess.mu.Lock()
	sess.voiceContextSink = fn
	sess.mu.Unlock()
}

func (sess *session) pushVoiceContextLocked() {
	if sess.voiceContextSink == nil || len(sess.voiceArtifacts) == 0 {
		return
	}
	frame, err := json.Marshal(voiceMeetingContextFrame{
		Type:      "meeting_context",
		Artifacts: slices.Clone(sess.voiceArtifacts),
	})
	if err != nil {
		return
	}
	sink := sess.voiceContextSink
	sink(frame)
}

type voiceServerFrame struct {
	Type       string   `json:"type"`
	Protocol   int      `json:"protocol"`
	Features   []string `json:"features"`
	InputRate  int      `json:"input_rate"`
	OutputRate int      `json:"output_rate"`
	State      string   `json:"state"`
	Role       string   `json:"role"`
	Text       string   `json:"text"`
	Final      bool     `json:"final"`
	Code       string   `json:"code"`
	Message    string   `json:"message"`
	Fatal      bool     `json:"fatal"`
}

func (sess *session) runVoiceAttempt(ctx context.Context, room recordingwire.RoomView) error {
	dialCtx, cancelDial := context.WithTimeout(ctx, meetingCallTimeout)
	conn, err := sess.svc.host.DialVoice(dialCtx)
	cancelDial()
	if err != nil {
		return err
	}
	defer conn.Close()

	sess.mu.Lock()
	recID := sess.recordingID
	sess.mu.Unlock()

	echoCancel := true
	startRaw, err := json.Marshal(voiceStartFrame{
		Type:             "start",
		Protocol:         voiceProtocolVersion,
		Mode:             voiceModeMeeting,
		Continuous:       true,
		RecordingID:      recID,
		Target:           &voiceStartTarget{MachineID: room.MachineID, SessionID: room.SessionID},
		EchoCancellation: &echoCancel,
		WakeNames:        sess.buildVoiceWakeNames(ctx),
	})
	if err != nil {
		return err
	}
	wctx, cancelW := context.WithTimeout(ctx, voiceWriteTimeout)
	err = conn.WriteText(wctx, startRaw)
	cancelW()
	if err != nil {
		return err
	}

	// Wait for the voice extension's ready frame.
	inputRate := audioSampleRateHz
	outputRate := defaultUplinkSampleRate
	for {
		isBin, raw, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if isBin {
			continue
		}
		var frame voiceServerFrame
		if json.Unmarshal(raw, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "ready":
			if !slices.Contains(frame.Features, voiceFeatureMeetingDuplex) {
				// An extension from before continuous meeting calls ignored continuous: true and started a
				// push-to-talk meeting call: end it before any meeting audio goes up (#28665).
				return fmt.Errorf("%w: its ready frame says protocol %d, features %v", errVoiceOutdated, frame.Protocol, frame.Features)
			}
			sess.clearSpeakUnavailable(recordingwire.SpeakVoiceOutdated)
			if frame.InputRate > 0 {
				inputRate = frame.InputRate
			}
			if frame.OutputRate > 0 {
				outputRate = frame.OutputRate
			}
			goto connected
		case "error":
			if frame.Fatal {
				if frame.Code == "no_upstream" || frame.Code == "not_meeting_room" || frame.Code == "target_gone" {
					return fmt.Errorf("%w: %s (%s)", errVoiceFatalConfig, frame.Code, frame.Message)
				}
				return fmt.Errorf("voice fatal error %s: %s", frame.Code, frame.Message)
			}
		}
	}

connected:
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()

	// Tap downlink 16 kHz PCM non-blockingly so transcription is never delayed by voice I/O.
	downlinkCh := make(chan []byte, voiceDownlinkQueueCap)
	contextCh := make(chan []byte, 4)
	sess.setVoiceContextSink(func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		cp := make([]byte, len(raw))
		copy(cp, raw)
		select {
		case contextCh <- cp:
		default:
			select {
			case <-contextCh:
			default:
			}
			select {
			case contextCh <- cp:
			default:
			}
		}
	})
	defer sess.setVoiceContextSink(nil)
	sess.mu.Lock()
	sess.pushVoiceContextLocked()
	sess.mu.Unlock()

	sess.setAudioDownlinkTap(func(pcm []byte) {
		if len(pcm) == 0 {
			return
		}
		cp := make([]byte, len(pcm))
		copy(cp, pcm)
		select {
		case downlinkCh <- cp:
		default:
			select {
			case <-downlinkCh:
			default:
			}
			select {
			case downlinkCh <- cp:
			default:
			}
		}
	})
	defer sess.setAudioDownlinkTap(nil)

	var pumpWG sync.WaitGroup
	pumpWG.Add(1)
	go func() {
		defer pumpWG.Done()
		var resampler *linearPCMResampler
		if inputRate != audioSampleRateHz {
			resampler = newLinearPCMResampler(audioSampleRateHz, inputRate)
		}
		for {
			select {
			case <-attemptCtx.Done():
				return
			case frame := <-contextCh:
				pctx, cancelP := context.WithTimeout(attemptCtx, voiceWriteTimeout)
				werr := conn.WriteText(pctx, frame)
				cancelP()
				if werr != nil {
					cancelAttempt()
					return
				}
			case pcm := <-downlinkCh:
				out := pcm
				if resampler != nil {
					out = resampler.process(pcm)
				}
				if len(out) == 0 {
					continue
				}
				pctx, cancelP := context.WithTimeout(attemptCtx, voiceWriteTimeout)
				werr := conn.WriteBinary(pctx, out)
				cancelP()
				if werr != nil {
					cancelAttempt()
					return
				}
			}
		}
	}()

	var (
		uttSeq       atomic.Uint64
		stateMu      sync.Mutex
		curUttID     string
		speakOpened  bool
		curText      string
		sawReplyCtrl bool
		idleTimer    *time.Timer
		closed       bool
	)

	nextUttID := func() string {
		return fmt.Sprintf("utt-%d", uttSeq.Add(1))
	}

	stopIdleTimerLocked := func() {
		if idleTimer != nil {
			idleTimer.Stop()
			idleTimer = nil
		}
	}

	finishUtteranceLocked := func(clear bool, reason extwire.MeetingAudioClearReason) {
		stopIdleTimerLocked()
		id := curUttID
		opened := speakOpened
		text := curText
		curUttID = ""
		speakOpened = false
		curText = ""
		if !opened && !clear {
			return
		}
		up := sess.currentAudioUplink()
		if up == nil || !up.SupportsSpeak() {
			return
		}
		baseCtx := context.Background()
		if !clear {
			baseCtx = attemptCtx
		}
		uctx, ucancel := context.WithTimeout(baseCtx, voiceClearTimeout)
		defer ucancel()
		if clear {
			_ = up.Clear(uctx, id, reason)
		} else if opened && id != "" {
			_ = up.SpeakEnd(uctx, id, text)
		}
	}

	defer func() {
		cancelAttempt()
		stateMu.Lock()
		closed = true
		stopIdleTimerLocked()
		if ctx.Err() != nil {
			curUttID = ""
			speakOpened = false
			curText = ""
		}
		stateMu.Unlock()
		_ = conn.Close()
		pumpWG.Wait()
		stateMu.Lock()
		if speakOpened && ctx.Err() == nil {
			finishUtteranceLocked(true, extwire.MAClearStop)
		} else {
			curUttID = ""
			speakOpened = false
			curText = ""
		}
		stateMu.Unlock()
	}()

	for {
		isBin, raw, err := conn.Read(attemptCtx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if isBin {
			if len(raw) == 0 || attemptCtx.Err() != nil {
				continue
			}
			up := sess.currentAudioUplink()
			if up == nil || !up.SupportsSpeak() {
				continue
			}
			stateMu.Lock()
			if !speakOpened {
				if curUttID == "" {
					curUttID = nextUttID()
				}
				id := curUttID
				text := curText
				speakOpened = true
				stateMu.Unlock()

				sctx, scancel := context.WithTimeout(attemptCtx, voiceWriteTimeout)
				serr := up.SpeakStart(sctx, id, outputRate, text)
				scancel()
				if serr != nil {
					stateMu.Lock()
					speakOpened = false
					stateMu.Unlock()
					return serr
				}
				stateMu.Lock()
			}
			if !sawReplyCtrl {
				stopIdleTimerLocked()
				expectedID := curUttID
				idleTimer = time.AfterFunc(voiceIdleEndAudioDelay, func() {
					stateMu.Lock()
					if !closed && attemptCtx.Err() == nil && speakOpened && curUttID == expectedID {
						finishUtteranceLocked(false, "")
					}
					stateMu.Unlock()
				})
			}
			stateMu.Unlock()

			actx, acancel := context.WithTimeout(attemptCtx, voiceWriteTimeout)
			aerr := up.WriteAudio(actx, raw)
			acancel()
			if aerr != nil {
				return aerr
			}
			continue
		}

		var frame voiceServerFrame
		if json.Unmarshal(raw, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "reply":
			stateMu.Lock()
			sawReplyCtrl = true
			switch frame.State {
			case "start":
				if speakOpened {
					finishUtteranceLocked(false, "")
				}
				curUttID = nextUttID()
				curText = ""
				speakOpened = false
			case "end":
				finishUtteranceLocked(false, "")
			}
			stateMu.Unlock()
		case "transcript":
			if frame.Role != "assistant" {
				continue
			}
			text := strings.TrimSpace(frame.Text)
			if text == "" {
				continue
			}
			stateMu.Lock()
			curText = text
			id := curUttID
			opened := speakOpened
			stateMu.Unlock()
			if opened && id != "" {
				if up := sess.currentAudioUplink(); up != nil {
					up.UpdateText(id, text)
				}
			}
		case "clear":
			stateMu.Lock()
			finishUtteranceLocked(true, extwire.MAClearBargeIn)
			stateMu.Unlock()
		case "error":
			if frame.Fatal {
				return fmt.Errorf("voice fatal error %s: %s", frame.Code, frame.Message)
			}
		}
	}
}

// linearPCMResampler performs streaming mono PCM16LE linear interpolation resampling (e.g. 16 kHz -> 24 kHz)
// while carrying exact rational phase across chunks.
type linearPCMResampler struct {
	inRate     int64
	outRate    int64
	posSample  int64
	posFrac    int64
	prevSample int16
}

func newLinearPCMResampler(inRate, outRate int) *linearPCMResampler {
	return &linearPCMResampler{inRate: int64(inRate), outRate: int64(outRate)}
}

func (r *linearPCMResampler) process(pcm []byte) []byte {
	if len(pcm) < 2 || r.inRate <= 0 || r.outRate <= 0 || r.inRate == r.outRate {
		return pcm
	}
	inSamples := int64(len(pcm) / 2)
	estOut := (inSamples*r.outRate)/r.inRate + 4
	out := make([]byte, 0, estOut*2)

	sampleAt := func(idx int64) int16 {
		if idx == -1 {
			return r.prevSample
		}
		off := int(idx) * 2
		return int16(binary.LittleEndian.Uint16(pcm[off : off+2]))
	}

	for {
		if r.posFrac == 0 {
			if r.posSample >= inSamples {
				break
			}
			out = binary.LittleEndian.AppendUint16(out, uint16(sampleAt(r.posSample)))
		} else {
			if r.posSample+1 >= inSamples {
				break
			}
			s0 := sampleAt(r.posSample)
			s1 := sampleAt(r.posSample + 1)
			v := float64(s0) + float64(int32(s1)-int32(s0))*float64(r.posFrac)/float64(r.outRate)
			if v > math.MaxInt16 {
				v = math.MaxInt16
			} else if v < math.MinInt16 {
				v = math.MinInt16
			}
			out = binary.LittleEndian.AppendUint16(out, uint16(int16(math.Round(v))))
		}
		total := r.posFrac + r.inRate
		r.posSample += total / r.outRate
		r.posFrac = total % r.outRate
	}

	r.prevSample = sampleAt(inSamples - 1)
	r.posSample -= inSamples
	return out
}
