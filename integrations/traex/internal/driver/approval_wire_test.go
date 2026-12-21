package driver

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
)

func TestMapResolution(t *testing.T) {
	cases := []struct {
		name    string
		res     wireResolution
		want    ApprovalDecision
		wantErr bool
	}{
		{name: "allow", res: wireResolution{Allow: boolPtr(true)}, want: DecisionAccept},
		{name: "approve", res: wireResolution{Approve: boolPtr(true)}, want: DecisionAccept},
		{name: "deny explicit false", res: wireResolution{Allow: boolPtr(false), Message: "no"}, want: DecisionDecline},
		{name: "cancel flag", res: wireResolution{Cancel: true}, want: DecisionCancel},
		{name: "cancel action", res: wireResolution{Action: "cancel"}, want: DecisionCancel},
		{name: "dismiss declines", res: wireResolution{Dismiss: true}, want: DecisionDecline},
		{name: "empty fails closed", res: wireResolution{}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := mapResolution(tc.res)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error for undecidable resolution")
				}
				if got != DecisionDecline {
					t.Fatalf("undecidable decision = %d, want fail-closed decline", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decision = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestApprovalInteractionIDStable(t *testing.T) {
	req := &appserver.ApprovalRequest{TurnID: "turn-1", ItemID: "cmd-1"}
	id1 := approvalInteractionID(req)
	id2 := approvalInteractionID(req)
	if id1 == "" || id1 != id2 {
		t.Fatalf("interaction id not stable: %q %q", id1, id2)
	}
	if id1 != "traex-turn-1-cmd-1" {
		t.Fatalf("id = %q", id1)
	}
}

func TestMapResolutionWireAlwaysAndFeedback(t *testing.T) {
	cases := []struct {
		name       string
		wireJSON   string
		want       ApprovalDecision
		wantReason string
	}{
		{
			name:     "allow always maps to accept for session",
			wireJSON: `{"allow":true,"always":true}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "approve always maps to accept for session",
			wireJSON: `{"approve":true,"always":true}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "allow with always_allow choice maps to accept for session",
			wireJSON: `{"allow":true,"always_allow":{"scope":"session"}}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "allow with null always_allow stays one-shot accept",
			wireJSON: `{"allow":true,"always_allow":null}`,
			want:     DecisionAccept,
		},
		{
			name:       "deny with always still declines and preserves feedback",
			wireJSON:   `{"allow":false,"always":true,"feedback":"use --dry-run instead"}`,
			want:       DecisionDecline,
			wantReason: "use --dry-run instead",
		},
		{
			name:       "deny preserves feedback reason",
			wireJSON:   `{"allow":false,"feedback":"avoid modifying production"}`,
			want:       DecisionDecline,
			wantReason: "avoid modifying production",
		},
		{
			name:       "deny falls back to receipt_message",
			wireJSON:   `{"allow":false,"receipt_message":"denied by owner"}`,
			want:       DecisionDecline,
			wantReason: "denied by owner",
		},
		{
			name:       "dismiss preserves reason",
			wireJSON:   `{"dismiss":true,"reason":"dismissed_in_chat"}`,
			want:       DecisionDecline,
			wantReason: "dismissed_in_chat",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var res wireResolution
			if err := json.Unmarshal([]byte(tc.wireJSON), &res); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, reason, err := mapResolution(res)
			if err != nil {
				t.Fatalf("mapResolution: unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decision = %d, want %d", got, tc.want)
			}
			if reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
		})
	}
}
