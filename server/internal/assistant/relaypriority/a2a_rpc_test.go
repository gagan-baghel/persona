package relaypriority

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// rpcErrs stands in for the root package's six session sentinels. The root
// injects its own identities because they live beside the A2A task machinery.
var (
	errNotFound    = errors.New("A2A task not found")
	errUnavailable = errors.New("A2A is unavailable for this session")
	errCancel      = errors.New("the A2A task cannot be canceled while its turn may be running")
	errInvalid     = errors.New("invalid A2A request")
	errDuplicate   = errors.New("message_id already identifies a different A2A message")
	errConflict    = errors.New("A2A task changed, retry with the same message_id")
	rpcErrs        = NewRPCErrors(errNotFound, errUnavailable, errCancel, errInvalid, errDuplicate, errConflict)
)

func TestHTTPRequestAllowed(t *testing.T) {
	cases := []struct {
		name   string
		role   string
		scopes string
		want   bool
	}{
		{"full role", RoleFull, "", true},
		{"scoped with a2a scope", RoleScoped, assistantwire.ScopeA2A, true},
		{"scoped among other scopes", RoleScoped, "agents.read," + assistantwire.ScopeA2A + ",agents.write", true},
		{"scoped without a2a scope", RoleScoped, "agents.read", false},
		{"scoped empty scopes", RoleScoped, "", false},
		{"answer role", "answer", assistantwire.ScopeA2A, false},
		{"empty role", "", assistantwire.ScopeA2A, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTTPRequestAllowed(tc.role, tc.scopes); got != tc.want {
				t.Fatalf("HTTPRequestAllowed(%q, %q) = %v, want %v", tc.role, tc.scopes, got, tc.want)
			}
		})
	}
}

func TestValidRequestID(t *testing.T) {
	valid := []string{`"abc"`, `"a-b_c"`, `1`, `-3`, `0`, `12345678901234567890`}
	for _, raw := range valid {
		if !ValidRequestID(json.RawMessage(raw)) {
			t.Errorf("ValidRequestID(%s) = false, want true", raw)
		}
	}
	invalid := []string{``, `null`, `true`, `{}`, `[]`, `{"x":1}`, `[1]`}
	for _, raw := range invalid {
		if ValidRequestID(json.RawMessage(raw)) {
			t.Errorf("ValidRequestID(%s) = true, want false", raw)
		}
	}
}

func TestValidHistoryLength(t *testing.T) {
	nonNegative := 0
	if !ValidHistoryLength(&nonNegative) {
		t.Fatal("zero history length must be valid")
	}
	positive := 5
	if !ValidHistoryLength(&positive) {
		t.Fatal("positive history length must be valid")
	}
	if !ValidHistoryLength(nil) {
		t.Fatal("absent history length must be valid")
	}
	negative := -1
	if ValidHistoryLength(&negative) {
		t.Fatal("negative history length must be rejected")
	}
}

func TestSettled(t *testing.T) {
	for _, state := range []string{"completed", "failed", "canceled", "input_required", "auth_required"} {
		if !Settled(state) {
			t.Errorf("Settled(%q) = false, want true", state)
		}
	}
	for _, state := range []string{"", "working", "submitted", "queued"} {
		if Settled(state) {
			t.Errorf("Settled(%q) = true, want false", state)
		}
	}
}

func TestRPCFailureCodes(t *testing.T) {
	want := []struct {
		err  error
		code int
		msg  string
	}{
		{errNotFound, CodeTaskNotFound, errNotFound.Error()},
		{errUnavailable, CodeTaskNotFound, errUnavailable.Error()},
		{errCancel, CodeTaskCancel, errCancel.Error()},
		{ErrPush, CodePushUnsupported, ErrPush.Error()},
		{ErrUnsupported, CodeOperationBusy, ErrUnsupported.Error()},
		{db.ErrA2ATargetBusy, CodeOperationBusy, db.ErrA2ATargetBusy.Error()},
		{ErrContent, CodeContentRejected, ErrContent.Error()},
		{errInvalid, CodeInvalidParams, errInvalid.Error()},
		{errDuplicate, CodeInvalidParams, errDuplicate.Error()},
		{errConflict, CodeInternal, errConflict.Error()},
		{errors.New("some unexpected transport detail"), CodeInternal, "Internal error"},
	}
	for _, tc := range want {
		code, msg := RPCFailure(tc.err, rpcErrs)
		if code != tc.code || msg != tc.msg {
			t.Errorf("RPCFailure(%v) = (%d, %q), want (%d, %q)", tc.err, code, msg, tc.code, tc.msg)
		}
	}
}

func TestRPCFailureUnwrapsWrappedSentinels(t *testing.T) {
	wrapped := errors.Join(errNotFound, errors.New("context"))
	code, _ := RPCFailure(wrapped, rpcErrs)
	if code != CodeTaskNotFound {
		t.Fatalf("wrapped not-found code = %d, want %d", code, CodeTaskNotFound)
	}
}

func TestProtocolConstants(t *testing.T) {
	if ProtocolVersion != "1.0" {
		t.Fatalf("ProtocolVersion = %q", ProtocolVersion)
	}
	if JSONRPCVersion != "2.0" {
		t.Fatalf("JSONRPCVersion = %q", JSONRPCVersion)
	}
}
