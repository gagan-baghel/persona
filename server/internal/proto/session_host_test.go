package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/sessionhost"
)

func TestSessionHostFeatureAndNodeInfoHandoverWire(t *testing.T) {
	if FeatureSessionHost != nodeproto.SessionHost {
		t.Fatalf("FeatureSessionHost = %q, want %q", FeatureSessionHost, nodeproto.SessionHost)
	}
	if FeatureSessionHost != "session_host_v1" {
		t.Fatalf("FeatureSessionHost = %q, want session_host_v1", FeatureSessionHost)
	}
	if !slices.Contains(Features, FeatureSessionHost) {
		t.Fatalf("Features missing %q", FeatureSessionHost)
	}

	// Older nodes omit handover and decode with a nil report.
	var old NodeInfo
	if err := json.Unmarshal([]byte(`{"version":"old"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Handover != nil {
		t.Fatalf("legacy node gained handover report: %+v", old.Handover)
	}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"handover"`) {
		t.Fatalf("nil handover emitted on wire: %s", raw)
	}

	digest := "sha256:" + strings.Repeat("a", 64)
	info := NodeInfo{
		Version:      "v2",
		Protocol:     nodeproto.Version,
		Capabilities: []string{nodeproto.Sessions, nodeproto.SessionHost},
		Handover: &sessionhost.Report{
			Update:        "update-1",
			Generation:    2,
			Before:        3,
			Reattached:    2,
			Finished:      1,
			DigestBefore:  digest,
			DigestAfter:   digest,
			Missing:       []sessionhost.ConvID{"c-miss"},
			Unexpected:    []sessionhost.ConvID{"c-extra"},
			Outcome:       sessionhost.OutcomeRolledBack,
			FailedStage:   sessionhost.StageVerify,
			Cause:         "mismatch",
			RollbackCause: "reattach failed",
		},
	}
	raw, err = json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var decoded NodeInfo
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Handover == nil {
		t.Fatalf("decoded NodeInfo lost handover: %s", raw)
	}
	if decoded.Handover.Update != "update-1" ||
		decoded.Handover.Generation != 2 ||
		decoded.Handover.Before != 3 ||
		decoded.Handover.Reattached != 2 ||
		decoded.Handover.Finished != 1 ||
		decoded.Handover.DigestBefore != digest ||
		decoded.Handover.DigestAfter != digest ||
		!slices.Equal(decoded.Handover.Missing, []sessionhost.ConvID{"c-miss"}) ||
		!slices.Equal(decoded.Handover.Unexpected, []sessionhost.ConvID{"c-extra"}) ||
		decoded.Handover.Outcome != sessionhost.OutcomeRolledBack ||
		decoded.Handover.FailedStage != sessionhost.StageVerify ||
		decoded.Handover.Cause != "mismatch" ||
		decoded.Handover.RollbackCause != "reattach failed" {
		t.Fatalf("decoded handover mismatch: %+v", decoded.Handover)
	}

	// Older hubs ignore the additive handover field; newer handover fields are ignored on decode.
	var legacy struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil || legacy.Version != "v2" {
		t.Fatalf("legacy decode failed: %+v %v", legacy, err)
	}
	var newer NodeInfo
	if err := json.Unmarshal([]byte(`{"version":"v3","handover":{"generation":4,"before":1,"reattached":1,"finished":0,"digest_before":"`+digest+`","digest_after":"`+digest+`","outcome":"committed","future_field":123}}`), &newer); err != nil {
		t.Fatal(err)
	}
	if newer.Handover == nil || newer.Handover.Generation != 4 || !newer.Handover.Committed() {
		t.Fatalf("forward-compat handover decode failed: %+v", newer.Handover)
	}
}
