package driver

import (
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
