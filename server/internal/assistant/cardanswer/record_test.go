package cardanswer

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestResolutionAnswer(t *testing.T) {
	yes, no := true, false
	q := proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "怎么改？"}}}
	for _, c := range []struct {
		ix   proto.Interaction
		r    proto.Resolution
		want string
	}{
		{q, proto.Resolution{Answers: map[string]string{"怎么改？": "B"}}, "B"},
		{q, proto.Resolution{Dismiss: true}, "忽略了"},
		{proto.Interaction{Kind: proto.IxPlan}, proto.Resolution{Approve: &yes}, "批准了"},
		{proto.Interaction{Kind: proto.IxPermission}, proto.Resolution{Allow: &no, Message: "先别跑"}, "拒绝了：先别跑"},
	} {
		if got := Answer("", c.ix, c.r); got != c.want {
			t.Errorf("Answer(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
	if got := Question("", proto.Interaction{Kind: proto.IxPlan}); got != "批准计划" {
		t.Errorf("plan question = %q", got)
	}
}

func TestHonestPlanApprovalUsesRecordedMode(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name, kind, recorded, clientMode, want string
		approve                                *bool
	}{
		{"recorded mode overrides the client", proto.IxPlan, "acceptEdits", proto.ModeBypass, "acceptEdits", &yes},
		{"recorded mode fills an omitted client mode", proto.IxPlan, proto.ModeBypass, "", proto.ModeBypass, &yes},
		{"legacy plan keeps the client mode", proto.IxPlan, "", "acceptEdits", "acceptEdits", &yes},
		{"legacy plan keeps an omitted mode omitted", proto.IxPlan, "", "", "", &yes},
		{"unknown recorded mode keeps the client's choice", proto.IxPlan, "futureMode", "default", "default", &yes},
		{"recorded plan keeps the client's choice", proto.IxPlan, "plan", "acceptEdits", "acceptEdits", &yes},
		{"rejection is not rewritten", proto.IxPlan, "acceptEdits", proto.ModeBypass, proto.ModeBypass, &no},
		{"an unanswered plan is not rewritten", proto.IxPlan, "acceptEdits", proto.ModeBypass, proto.ModeBypass, nil},
		{"another kind of approval is not rewritten", proto.IxPermission, "acceptEdits", proto.ModeBypass, proto.ModeBypass, &yes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{Kind: tc.kind, PlanThen: tc.recorded}
			got := Honest(ix, proto.Resolution{Approve: tc.approve, Mode: tc.clientMode})
			if got.Mode != tc.want {
				t.Fatalf("Honest(%+v, mode %q) = mode %q, want %q", ix, tc.clientMode, got.Mode, tc.want)
			}
		})
	}
}

func TestRedacted(t *testing.T) {
	r := proto.Resolution{Values: map[string]string{"code": "example-password", "api_key": "example-key", "name": "example"}}
	kept := Redacted(proto.Interaction{Fields: []proto.Field{{Key: "code", Secret: true}}}, r)
	if kept.Values["code"] != RedactedValue || kept.Values["api_key"] != RedactedValue || kept.Values["name"] != "example" || r.Values["code"] != "example-password" || r.Values["api_key"] != "example-key" {
		t.Fatal("redaction changed the answer or leaked a secret")
	}
}

func TestRedactedText(t *testing.T) {
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
		want string
	}{
		{"secret", proto.Interaction{Secret: true}, RedactedValue},
		{"secret terminal", proto.Interaction{Secret: true, Dialog: &dialogwire.Dialog{}}, RedactedValue},
		{"terminal", proto.Interaction{Dialog: &dialogwire.Dialog{}}, "synthetic input"},
		{"ordinary", proto.Interaction{}, "synthetic input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := proto.Resolution{Text: "synthetic input"}
			if kept := Redacted(tc.ix, r); kept.Text != tc.want || r.Text != "synthetic input" {
				t.Fatal("text redaction changed the answer or kept the wrong value")
			}
			if kept := Redacted(tc.ix, proto.Resolution{}); kept.Text != "" {
				t.Fatal("empty text was changed")
			}
		})
	}
}

func TestRedactedContent(t *testing.T) {
	ix := proto.Interaction{Elicitation: &proto.Elicitation{RequestedSchema: json.RawMessage(`{"properties":{"code":{"format":"password"},"hidden":{"writeOnly":true},"label":{"type":"string"}}}`)}}
	content := map[string]any{"code": "example-code", "hidden": "example-hidden", "access_token": "example-token", "label": "example", "count": float64(3), "enabled": true}
	r := proto.Resolution{Content: content}
	kept := Redacted(ix, r)
	want := map[string]any{"code": RedactedValue, "hidden": RedactedValue, "access_token": RedactedValue, "label": "example", "count": float64(3), "enabled": true}
	if !reflect.DeepEqual(kept.Content, want) || r.Content["code"] != "example-code" || r.Content["hidden"] != "example-hidden" || r.Content["access_token"] != "example-token" {
		t.Fatal("content redaction changed the answer or kept the wrong values")
	}
	for _, elicitation := range []*proto.Elicitation{nil, {RequestedSchema: json.RawMessage(`invalid`)}} {
		kept := Redacted(proto.Interaction{Elicitation: elicitation}, r)
		if kept.Content["access_token"] != RedactedValue || kept.Content["label"] != "example" {
			t.Fatal("credential names were not redacted without a valid schema")
		}
	}
}
