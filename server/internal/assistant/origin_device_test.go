package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestConnectorCallContextOriginDeviceLifecycle(t *testing.T) {
	ctx := context.Background()
	s, _, _ := infoUseService(t)

	// Initially empty
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "" {
		t.Fatalf("initial OriginDeviceID = %q, want empty", got.OriginDeviceID)
	}

	// Turn 1 from Android phone A via SendParams
	if _, err := s.SendParams(ctx, SendParams{
		MachineID:      "m1",
		SessionID:      "qa-main",
		Params:         map[string]any{"text": "check battery"},
		Human:          true,
		OriginDeviceID: "dev_android_a",
	}); err != nil {
		t.Fatalf("turn 1 SendParams: %v", err)
	}
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "dev_android_a" || got.Track != "main" {
		t.Fatalf("after turn 1: %+v", got)
	}

	// Node empty-params probe (!said) must NOT clobber the current turn's origin device
	if _, err := s.SendParams(ctx, SendParams{
		MachineID: "m1",
		SessionID: "qa-main",
		Params:    map[string]any{},
	}); err != nil {
		t.Fatalf("probe SendParams: %v", err)
	}
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "dev_android_a" {
		t.Fatalf("empty probe clobbered OriginDeviceID: got %q, want dev_android_a", got.OriginDeviceID)
	}

	// Turn 2 from Android phone B replaces phone A immediately
	if _, err := s.SendParams(ctx, SendParams{
		MachineID:      "m1",
		SessionID:      "qa-main",
		Params:         map[string]any{"text": "take screenshot"},
		Human:          true,
		OriginDeviceID: "dev_android_b",
	}); err != nil {
		t.Fatalf("turn 2 SendParams: %v", err)
	}
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "dev_android_b" {
		t.Fatalf("after turn 2: got %q, want dev_android_b", got.OriginDeviceID)
	}

	// Turn 3 from Web (paired non-Android device) replaces phone B so Android-only connectors fall back to default_device
	if _, err := s.SendParams(ctx, SendParams{
		MachineID:      "m1",
		SessionID:      "qa-main",
		Params:         map[string]any{"text": "run task on default phone"},
		Human:          true,
		OriginDeviceID: "dev_web_browser1",
	}); err != nil {
		t.Fatalf("turn 3 SendParams: %v", err)
	}
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "dev_web_browser1" {
		t.Fatalf("after turn 3: got %q, want dev_web_browser1", got.OriginDeviceID)
	}

	// Turn 4 from channel / non-device trigger (OriginDeviceID == "") clears previous device (zero staleness)
	if _, err := s.SendParams(ctx, SendParams{
		MachineID: "m1",
		SessionID: "qa-main",
		Params:    map[string]any{"text": "message from channel"},
	}); err != nil {
		t.Fatalf("turn 4 SendParams: %v", err)
	}
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "" {
		t.Fatalf("after channel turn: got %q, want empty", got.OriginDeviceID)
	}

	// Re-set to phone A, then simulate background/scheduled/supervision relay clearing it
	s.setConversationOriginDevice("qa-main", "dev_android_a")
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "dev_android_a" {
		t.Fatalf("re-set: got %q", got.OriginDeviceID)
	}
	s.clearConversationOriginDevice("qa-main")
	if got := s.connectorCallContext(ctx, "qa-main"); got.OriginDeviceID != "" {
		t.Fatalf("after clearConversationOriginDevice: got %q, want empty", got.OriginDeviceID)
	}

	// Unknown conversation still returns empty CallContext even if an ID was set
	s.setConversationOriginDevice("qa-nowhere", "dev_android_a")
	if got := s.connectorCallContext(ctx, "qa-nowhere"); got.Track != "" || got.OriginDeviceID != "" {
		t.Fatalf("unknown conversation: %+v", got)
	}
}

func TestSanitizeOriginDeviceID(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"dev_0123456789ab", "dev_0123456789ab"},
		{"  dev_trimmed  ", "dev_trimmed"},
		{"", ""},
		{"   ", ""},
		{"dev with space", ""},
		{"dev\nnewline", ""},
		{"dev\x00nul", ""},
		{strings.Repeat("a", 129), ""},
		{strings.Repeat("a", 128), strings.Repeat("a", 128)},
	}
	for _, tc := range cases {
		if got := sanitizeOriginDeviceID(tc.in); got != tc.want {
			t.Errorf("sanitizeOriginDeviceID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestConversationOriginDeviceConcurrent(t *testing.T) {
	s := withKnowledge(&Service{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				sid := fmt.Sprintf("conv-%d", j%4)
				dev := fmt.Sprintf("dev_%d_%d", worker, j)
				s.setConversationOriginDevice(sid, dev)
				_ = s.conversationOriginDevice(sid)
				if j%5 == 0 {
					s.clearConversationOriginDevice(sid)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestDeliverKeptOriginDeviceIDExcludesPairingCode(t *testing.T) {
	ctx := context.Background()
	s, _ := newQuietServiceOn(t, &memStore{})
	s.noteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: "conv1", Space: ""}})

	// 1. Paired device kept message: redelivery sets OriginDeviceID.
	if _, err := s.keptMessages().KeepUndelivered(ctx, assistantwire.KeepUndeliveredParams{
		MachineID:      "server",
		SessionID:      "conv1",
		Params:         map[string]any{"client_msg_id": "kept-dev-1", "text": "from paired phone"},
		Human:          true,
		CredentialID:   "dev_android_kept",
		OriginDeviceID: "dev_android_kept",
		Code:           assistantwire.CodeConversationBusy,
	}); err != nil {
		t.Fatalf("KeepUndelivered paired device: %v", err)
	}
	kDev := undeliveredOf(t, s, "conv1")[0]
	if doubt, err := s.keptMessages().DeliverKeptNow(ctx, kDev); err != nil || doubt {
		t.Fatalf("deliverKept paired device: doubt=%v err=%v", doubt, err)
	}
	if got := s.connectorCallContext(ctx, "conv1"); got.OriginDeviceID != "dev_android_kept" {
		t.Fatalf("after paired device deliverKept: OriginDeviceID = %q, want dev_android_kept", got.OriginDeviceID)
	}

	// 2. Pairing-code kept message (CredentialID = pair_..., OriginDeviceID = ""):
	//    redelivery preserves revocation checks on CredentialID and clears OriginDeviceID.
	if _, err := s.keptMessages().KeepUndelivered(ctx, assistantwire.KeepUndeliveredParams{
		MachineID:      "server",
		SessionID:      "conv1",
		Params:         map[string]any{"client_msg_id": "kept-pair-1", "text": "from pairing token"},
		Human:          true,
		CredentialID:   "pair_deadbeef",
		OriginDeviceID: "",
		Code:           assistantwire.CodeConversationBusy,
	}); err != nil {
		t.Fatalf("KeepUndelivered pairing code: %v", err)
	}
	kPair := undeliveredOf(t, s, "conv1")[1]
	if kPair.CredentialID != "pair_deadbeef" || kPair.OriginDeviceID != "" {
		t.Fatalf("kept pairing message = (cred=%q, origin=%q), want (pair_deadbeef, empty)", kPair.CredentialID, kPair.OriginDeviceID)
	}
	if doubt, err := s.keptMessages().DeliverKeptNow(ctx, kPair); err != nil || doubt {
		t.Fatalf("deliverKept pairing code: doubt=%v err=%v", doubt, err)
	}
	if got := s.connectorCallContext(ctx, "conv1"); got.OriginDeviceID != "" {
		t.Fatalf("after pairing code deliverKept: OriginDeviceID = %q, want empty", got.OriginDeviceID)
	}

	// 3. Revoking the pairing-code CredentialID still blocks redelivery (errKeptSignedOut).
	s.keptMessages().RecordRevocationOnly("pair_deadbeef")
	if _, err := s.keptMessages().DeliverKeptNow(ctx, kPair); !errors.Is(err, s.keptMessages().KeptSignedOutErr()) {
		t.Fatalf("deliverKept revoked pairing code err = %v, want errKeptSignedOut", err)
	}
}

func TestScheduledTurnClearsOriginDeviceOnReusedConversation(t *testing.T) {
	ctx := context.Background()
	s, _ := newQuietServiceOn(t, &memStore{})
	s.noteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: "conv1", Space: ""}})

	// 1. resumeOwn into a conversation previously used by a paired phone clears origin_device_id.
	s.setConversationOriginDevice("conv1", "dev_phone_a")
	if got := s.connectorCallContext(ctx, "conv1"); got.OriginDeviceID != "dev_phone_a" {
		t.Fatalf("setup OriginDeviceID = %q, want dev_phone_a", got.OriginDeviceID)
	}
	if err := s.schedule().ResumeOwn(ctx, "server", "conv1", map[string]any{
		"session_id": "conv1",
		"text":       "scheduled follow-up",
	}, false); err != nil {
		t.Fatalf("resumeOwn: %v", err)
	}
	if got := s.connectorCallContext(ctx, "conv1"); got.OriginDeviceID != "" {
		t.Fatalf("after resumeOwn: OriginDeviceID = %q, want empty", got.OriginDeviceID)
	}

	// 2. Direct DeviceAssistantSend into an existing session_id (e.g. runTask) also clears origin_device_id.
	s.setConversationOriginDevice("conv1", "dev_phone_b")
	if err := s.call(ctx, "server", DeviceAssistantSend, map[string]any{
		"session_id": "conv1",
		"text":       "scheduled task run",
	}, nil); err != nil {
		t.Fatalf("DeviceAssistantSend: %v", err)
	}
	if got := s.connectorCallContext(ctx, "conv1"); got.OriginDeviceID != "" {
		t.Fatalf("after DeviceAssistantSend to existing session: OriginDeviceID = %q, want empty", got.OriginDeviceID)
	}
}

func TestVoiceDelegatedTurnAttendedThenClearedByUnattendedTurn(t *testing.T) {
	ctx := context.Background()
	s, _, _ := infoUseService(t)

	// 1. Live voice delegation carries verified paired OriginDeviceID with Human=false (voice is not Human-elevated).
	if _, err := s.SendParams(ctx, SendParams{
		MachineID:      "m1",
		SessionID:      "qa-main",
		Params:         map[string]any{"text": "帮我给 Claude Duet 发消息", "client_msg_id": "voice-1122334455667788"},
		Human:          false,
		OriginDeviceID: "dev_phone_voice",
	}); err != nil {
		t.Fatalf("voice SendParams: %v", err)
	}
	got := s.connectorCallContext(ctx, "qa-main")
	if got.Track != "main" || got.TrackKind != "" || got.OriginDeviceID != "dev_phone_voice" {
		t.Fatalf("after voice turn: connectorCallContext = %+v, want track=main track_kind=\"\" origin_device_id=dev_phone_voice", got)
	}

	// 2. Subsequent unattended / scheduled / channel turn (empty OriginDeviceID) immediately clears origin_device_id
	//    so Ensemble and other connectors continue blocking unattended background writes.
	if _, err := s.SendParams(ctx, SendParams{
		MachineID: "m1",
		SessionID: "qa-main",
		Params:    map[string]any{"text": "定时巡检任务"},
	}); err != nil {
		t.Fatalf("unattended SendParams: %v", err)
	}
	got = s.connectorCallContext(ctx, "qa-main")
	if got.OriginDeviceID != "" {
		t.Fatalf("after unattended turn: OriginDeviceID = %q, want empty", got.OriginDeviceID)
	}
}
