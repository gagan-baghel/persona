package wire

import (
	"encoding/json"
	"testing"
)

func TestMeetingAudioFrameRoundTrip(t *testing.T) {
	pos := 12.5
	in := MeetingAudioFrame{
		Type:        MAFSeek,
		Protocol:    MeetingAudioProtocol,
		Kind:        MeetingAudioKind("lark"),
		MeetingID:   MeetingAudioMeetingID("m-1"),
		RecordingID: MeetingAudioRecordingID("rec-1"),
		SampleRate:  16000,
		RequestID:   MeetingAudioRequestID("req-1"),
		Code:        MACodeEndpointUnavailable,
		At:          &pos,
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var out MeetingAudioFrame
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if out.Type != MAFSeek || out.Protocol != MeetingAudioProtocol || out.Kind != "lark" ||
		out.MeetingID != "m-1" || out.RecordingID != "rec-1" || out.SampleRate != 16000 ||
		out.RequestID != "req-1" || out.Code != MACodeEndpointUnavailable || out.At == nil || *out.At != 12.5 {
		t.Fatalf("round-trip mismatch: %+v", out)
	}
}

func TestMeetingAudioProtocol2FrameRoundTrip(t *testing.T) {
	in := MeetingAudioFrame{
		Type:             MAFSpeakingEnd,
		Protocol:         MeetingAudioProtocolV2,
		MaxProtocol:      MeetingAudioProtocolV2,
		UplinkSampleRate: 24000,
		UplinkFrameMs:    20,
		UtteranceID:      MeetingAudioUtteranceID("utt-42"),
		Reason:           MAClearBargeIn,
		Aborted:          true,
		DurationMs:       640,
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var out MeetingAudioFrame
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if out.Type != MAFSpeakingEnd || out.Protocol != MeetingAudioProtocolV2 || out.MaxProtocol != MeetingAudioProtocolV2 ||
		out.UplinkSampleRate != 24000 || out.UplinkFrameMs != 20 || out.UtteranceID != "utt-42" ||
		out.Reason != MAClearBargeIn || !out.Aborted || out.DurationMs != 640 {
		t.Fatalf("v2 round-trip mismatch: %+v", out)
	}
}
