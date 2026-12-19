package devicewire_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The sharing contracts keep their named wire types (typed core, #15397):
// assigning a field back to a plain string breaks this file at compile time,
// and every named type still crosses the wire as a plain string.
var (
	_ devicewire.CallerKind         = devicewire.Caller{}.Kind
	_ devicewire.CredentialID       = devicewire.Caller{}.CredentialID
	_ devicewire.AdmissionID        = devicewire.Caller{}.AdmissionID
	_ devicewire.SubmissionID       = devicewire.Submission{}.ID
	_ devicewire.SubmissionKind     = devicewire.Submission{}.Kind
	_ devicewire.ShareMessageID     = devicewire.ShareSelection{}.FromMessageID
	_ []devicewire.ShareMessageID   = devicewire.ShareSelection{}.MessageIDs
	_ devicewire.ShareExecutionKind = devicewire.ShareExecution{}.Kind
	_ devicewire.ShareToolID        = devicewire.ShareExecution{}.ToolID
	_ wireids.SessionID             = devicewire.ShareProjectionRequest{}.SessionID
	_ wireids.HubID                 = devicewire.AssistantShareAuthority{}.Issuer
	_ devicewire.ManagerShareID     = devicewire.AssistantShareAuthority{}.Manager
	_ devicewire.OwnerSubjectID     = devicewire.AssistantShareAuthority{}.OwnerSubject
)

func TestCallerKindClosedSet(t *testing.T) {
	for _, k := range []devicewire.CallerKind{
		devicewire.CallerKindDevice, devicewire.CallerKindSystem,
		devicewire.CallerKindAdmin, devicewire.CallerKindAnonymous,
	} {
		if !k.Valid() {
			t.Errorf("Valid(%q) = false, want true", k)
		}
	}
	for _, k := range []devicewire.CallerKind{"", "Device", "DEVICE", "manager", "future_kind"} {
		if k.Valid() {
			t.Errorf("Valid(%q) = true, want false", k)
		}
	}
}

func TestSubmissionKindClosedSet(t *testing.T) {
	for _, k := range []devicewire.SubmissionKind{
		devicewire.SubmissionKindHumanInput, devicewire.SubmissionKindRelay,
		devicewire.SubmissionKindOwner, devicewire.SubmissionApprovalClarification,
	} {
		if !k.Valid() {
			t.Errorf("Valid(%q) = false, want true", k)
		}
	}
	for _, k := range []devicewire.SubmissionKind{"", "HUMAN_INPUT", "approval", "future_kind"} {
		if k.Valid() {
			t.Errorf("Valid(%q) = true, want false", k)
		}
	}
}

func TestShareExecutionKindClosedSet(t *testing.T) {
	for _, k := range []devicewire.ShareExecutionKind{
		devicewire.ShareExecutionKindText, devicewire.ShareExecutionKindTool,
	} {
		if !k.Valid() {
			t.Errorf("Valid(%q) = false, want true", k)
		}
	}
	for _, k := range []devicewire.ShareExecutionKind{"", "Text", "TOOL", "reasoning", "future_kind"} {
		if k.Valid() {
			t.Errorf("Valid(%q) = true, want false", k)
		}
	}
}

func TestSharingIDValid(t *testing.T) {
	zero := []interface{ Valid() bool }{
		devicewire.CredentialID(""), devicewire.AdmissionID(""), devicewire.SubmissionID(""),
		devicewire.ShareMessageID(""), devicewire.ShareToolID(""),
		devicewire.OwnerSubjectID(""), devicewire.ManagerShareID(""),
	}
	for _, id := range zero {
		if id.Valid() {
			t.Errorf("the zero ID must not be Valid: %#v", id)
		}
	}
	assigned := []interface{ Valid() bool }{
		devicewire.CredentialID("cred-1"), devicewire.AdmissionID("adm-1"),
		devicewire.SubmissionID("sub-1"), devicewire.ShareMessageID("msg-1"),
		devicewire.ShareToolID("tool-1"),
		devicewire.OwnerSubjectID("sub-owner-1"), devicewire.ManagerShareID("assistant"),
	}
	for _, id := range assigned {
		if !id.Valid() {
			t.Errorf("an assigned ID must be Valid: %#v", id)
		}
	}
}

func TestCallerJSONKeepsLegacyBytes(t *testing.T) {
	full := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          "hub-1",
		CredentialID:    devicewire.CredentialID("cred-1"),
		OwnerSubject:    "subject-1",
		BindingRevision: 3,
		AdmissionID:     devicewire.AdmissionID("adm-1"),
	}
	want := `{"kind":"device","issuer":"hub-1","credential_id":"cred-1","owner_subject":"subject-1","binding_revision":3,"admission_id":"adm-1"}`
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != want {
		t.Errorf("marshal = %s, want the legacy bytes %s", raw, want)
	}
	var back devicewire.Caller
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal round trip: %v", err)
	}
	if !reflect.DeepEqual(back, full) {
		t.Errorf("round trip = %+v, want %+v", back, full)
	}
	if got, err := json.Marshal(devicewire.Caller{Kind: devicewire.CallerKindAnonymous}); err != nil ||
		string(got) != `{"kind":"anonymous"}` {
		t.Errorf("minimal caller = %s, err = %v", got, err)
	}
	// A kind a newer peer made up still decodes, is not Valid, and re-encodes
	// as the very same bytes.
	var odd devicewire.Caller
	if err := json.Unmarshal([]byte(`{"kind":"future_kind","credential_id":"cred-9"}`), &odd); err != nil {
		t.Fatalf("unknown caller kind must still decode: %v", err)
	}
	if odd.Kind.Valid() || odd.CredentialID != devicewire.CredentialID("cred-9") {
		t.Errorf("unknown caller kind decoded wrong: %+v", odd)
	}
	out, err := json.Marshal(odd)
	if err != nil {
		t.Fatalf("re-marshal: %v", err)
	}
	if string(out) != `{"kind":"future_kind","credential_id":"cred-9"}` {
		t.Errorf("unknown caller kind re-encoded as %s, want the original string preserved", out)
	}
}

func TestCallerJSONNullClears(t *testing.T) {
	// An explicit null clears the field to its zero value, exactly as it did
	// for the plain-string fields; omitempty fields then drop on re-encode.
	var c devicewire.Caller
	if err := json.Unmarshal([]byte(`{"kind":null,"issuer":"hub-1","credential_id":null}`), &c); err != nil {
		t.Fatalf("null must decode: %v", err)
	}
	if c.Kind != "" || c.CredentialID != "" || c.Issuer != "hub-1" {
		t.Errorf("null did not clear to zero: %+v", c)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != `{"kind":"","issuer":"hub-1"}` {
		t.Errorf("cleared caller = %s, want kind kept as required empty string and null fields dropped", raw)
	}
}

func TestSubmissionJSONKeepsLegacyBytes(t *testing.T) {
	full := devicewire.Submission{
		ID:           devicewire.SubmissionID("sub-1"),
		Kind:         devicewire.SubmissionKindHumanInput,
		OriginalText: "merge it",
	}
	want := `{"submission_id":"sub-1","kind":"human_input","original_text":"merge it"}`
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != want {
		t.Errorf("marshal = %s, want the legacy bytes %s", raw, want)
	}
	var back devicewire.Submission
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal round trip: %v", err)
	}
	if !reflect.DeepEqual(back, full) {
		t.Errorf("round trip = %+v, want %+v", back, full)
	}
	// Required fields keep emitting their zero value, including after a null.
	var cleared devicewire.Submission
	if err := json.Unmarshal([]byte(`{"submission_id":null,"kind":"relay","original_text":null}`), &cleared); err != nil {
		t.Fatalf("null must decode: %v", err)
	}
	if cleared.ID != "" || cleared.OriginalText != "" || cleared.Kind != devicewire.SubmissionKindRelay {
		t.Errorf("null did not clear to zero: %+v", cleared)
	}
	out, err := json.Marshal(cleared)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(out) != `{"submission_id":"","kind":"relay","original_text":""}` {
		t.Errorf("cleared submission = %s, want required empty strings preserved", out)
	}
	var odd devicewire.Submission
	if err := json.Unmarshal([]byte(`{"submission_id":"sub-9","kind":"future_kind","original_text":""}`), &odd); err != nil {
		t.Fatalf("unknown submission kind must still decode: %v", err)
	}
	if odd.Kind.Valid() {
		t.Error("Valid(future_kind) = true, want false")
	}
	out, err = json.Marshal(odd)
	if err != nil || string(out) != `{"submission_id":"sub-9","kind":"future_kind","original_text":""}` {
		t.Errorf("unknown submission kind re-encoded as %s, err = %v", out, err)
	}
}

func TestShareSelectionJSONKeepsLegacyBytes(t *testing.T) {
	cases := []struct {
		name string
		in   devicewire.ShareSelection
		want string
	}{
		{"all", devicewire.ShareSelection{Mode: "all"}, `{"mode":"all"}`},
		{"from", devicewire.ShareSelection{Mode: "from", FromMessageID: devicewire.ShareMessageID("m1")},
			`{"mode":"from","from_message_id":"m1"}`},
		{"individual",
			devicewire.ShareSelection{Mode: "individual", MessageIDs: []devicewire.ShareMessageID{"a", "b"}},
			`{"mode":"individual","message_ids":["a","b"]}`},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(tc.in)
		if err != nil {
			t.Fatalf("%s marshal: %v", tc.name, err)
		}
		if string(raw) != tc.want {
			t.Errorf("%s marshal = %s, want the legacy bytes %s", tc.name, raw, tc.want)
		}
		var back devicewire.ShareSelection
		if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, tc.in) {
			t.Errorf("%s round trip = %+v, err = %v", tc.name, back, err)
		}
	}
	// An explicit null clears the optional typed IDs and they drop on re-encode.
	var s devicewire.ShareSelection
	if err := json.Unmarshal([]byte(`{"mode":"from","from_message_id":null,"message_ids":null}`), &s); err != nil {
		t.Fatalf("null must decode: %v", err)
	}
	if s.FromMessageID != "" || s.MessageIDs != nil {
		t.Errorf("null did not clear selection IDs: %+v", s)
	}
	raw, err := json.Marshal(s)
	if err != nil || string(raw) != `{"mode":"from"}` {
		t.Errorf("cleared selection = %s, err = %v", raw, err)
	}
}

func TestShareExecutionJSONKeepsLegacyBytes(t *testing.T) {
	tool := devicewire.ShareExecution{
		Kind:      devicewire.ShareExecutionKindTool,
		ToolID:    devicewire.ShareToolID("t-1"),
		Name:      "command",
		Arguments: "ls",
		Results:   []devicewire.ShareResult{{Text: "ok"}},
	}
	want := `{"kind":"tool","tool_id":"t-1","name":"command","arguments":"ls","results":[{"text":"ok"}]}`
	raw, err := json.Marshal(tool)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != want {
		t.Errorf("marshal = %s, want the legacy bytes %s", raw, want)
	}
	var back devicewire.ShareExecution
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, tool) {
		t.Errorf("round trip = %+v, err = %v", back, err)
	}
	if got, err := json.Marshal(devicewire.ShareExecution{Kind: devicewire.ShareExecutionKindText, Text: "hi"}); err != nil ||
		string(got) != `{"kind":"text","text":"hi"}` {
		t.Errorf("text execution = %s, err = %v", got, err)
	}
	// An explicit null clears the optional tool ID; the unknown kind is preserved.
	var odd devicewire.ShareExecution
	if err := json.Unmarshal([]byte(`{"kind":"future_kind","tool_id":null,"name":""}`), &odd); err != nil {
		t.Fatalf("unknown execution kind must still decode: %v", err)
	}
	if odd.Kind.Valid() || odd.ToolID != "" {
		t.Errorf("unknown execution decoded wrong: %+v", odd)
	}
	out, err := json.Marshal(odd)
	if err != nil || string(out) != `{"kind":"future_kind"}` {
		t.Errorf("unknown execution re-encoded as %s, err = %v", out, err)
	}
}

func TestShareProjectionRequestJSONKeepsLegacyBytes(t *testing.T) {
	req := devicewire.ShareProjectionRequest{
		SessionID:   wireids.SessionID("sess-1"),
		Incarnation: "inc-1",
	}
	want := `{"session_id":"sess-1","incarnation":"inc-1"}`
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != want {
		t.Errorf("marshal = %s, want the legacy bytes %s", raw, want)
	}
	var back devicewire.ShareProjectionRequest
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, req) {
		t.Errorf("round trip = %+v, err = %v", back, err)
	}
	withInspect := devicewire.ShareProjectionRequest{Inspect: true, SessionID: wireids.SessionID("sess-1"), Incarnation: "inc-1"}
	if got, err := json.Marshal(withInspect); err != nil ||
		string(got) != `{"inspect":true,"session_id":"sess-1","incarnation":"inc-1"}` {
		t.Errorf("inspect request = %s, err = %v", got, err)
	}
	// An explicit null clears the required typed session ID, which keeps its
	// place as an empty string on re-encode, exactly like the plain-string field.
	var cleared devicewire.ShareProjectionRequest
	if err := json.Unmarshal([]byte(`{"session_id":null,"incarnation":"inc-1"}`), &cleared); err != nil {
		t.Fatalf("null must decode: %v", err)
	}
	if cleared.SessionID != "" {
		t.Errorf("null did not clear session id: %+v", cleared)
	}
	out, err := json.Marshal(cleared)
	if err != nil || string(out) != `{"session_id":"","incarnation":"inc-1"}` {
		t.Errorf("cleared request = %s, err = %v", out, err)
	}
}

func TestAssistantShareAuthorityJSON(t *testing.T) {
	auth := devicewire.AssistantShareAuthority{
		Issuer:          wireids.HubID("hub-1"),
		Manager:         devicewire.ManagerShareID("assistant"),
		OwnerSubject:    devicewire.OwnerSubjectID("00000000-0000-4000-8000-000000000001"),
		BindingRevision: 2,
	}
	want := `{"issuing_authority":"hub-1","manager_id":"assistant","owner_subject":"00000000-0000-4000-8000-000000000001","binding_revision":2}`
	raw, err := json.Marshal(auth)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != want {
		t.Errorf("marshal = %s, want %s", raw, want)
	}
	var back devicewire.AssistantShareAuthority
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, auth) {
		t.Errorf("round trip = %+v, err = %v", back, err)
	}
}

func TestShareProjectionOmissionCountsJSON(t *testing.T) {
	proj := devicewire.ShareProjection{
		Complete:       true,
		Messages:       []devicewire.ShareProjectionMessage{},
		Omitted:        2,
		Omissions:      []string{"relayed_turn", "unfinished_turn"},
		OmissionCounts: map[string]int{"relayed_turn": 1, "unfinished_turn": 1},
	}
	raw, err := json.Marshal(proj)
	if err != nil {
		t.Fatalf("marshal projection: %v", err)
	}
	var decoded devicewire.ShareProjection
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal projection: %v", err)
	}
	if decoded.OmissionCounts["relayed_turn"] != 1 || decoded.OmissionCounts["unfinished_turn"] != 1 {
		t.Fatalf("omission_counts round-trip mismatch: %+v", decoded.OmissionCounts)
	}
}
