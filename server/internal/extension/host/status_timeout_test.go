package host

import (
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/rpc"
)

// TestCallTimeoutSentinelDistinguishesProgramTimeoutCode holds the error-mapping boundary: the host's own bounded
// call timeout carries the ErrCallTimeout marker (and wraps the standard "timeout" rpc code), while a plugin
// program's ordinary rpc.Error with the same code but its own message does not.
func TestCallTimeoutSentinelDistinguishesProgramTimeoutCode(t *testing.T) {
	hostErr := newCallTimeout("mcptest", "mcp_tools.call", 2*time.Minute)
	if !IsCallTimeout(hostErr) {
		t.Fatalf("newCallTimeout error must be recognized as a host call timeout: %v", hostErr)
	}
	if !errors.Is(hostErr, ErrCallTimeout) {
		t.Fatal("newCallTimeout must wrap ErrCallTimeout")
	}
	var re *rpc.Error
	if !errors.As(hostErr, &re) || re.Code != extension.CodeTimeout {
		t.Fatalf("host timeout must still carry the CodeTimeout rpc error for observers: %+v", re)
	}

	programErr := &rpc.Error{Code: extension.CodeTimeout, Message: "backend queue expired"}
	if IsCallTimeout(programErr) {
		t.Fatal("a program-returned rpc.Error with code timeout must not be a host call timeout")
	}
	if errors.Is(programErr, ErrCallTimeout) {
		t.Fatal("a program timeout code must not wrap the host sentinel")
	}
	if programErr.Error() != "backend queue expired" {
		t.Fatalf("the program message must survive intact: %q", programErr.Error())
	}
}

// TestNonTimeoutCallFailureDoesNotCarryTimeoutSentinel holds the precision of the sentinel wiring: the shared
// callFailure wrapper is also used for host-side failures that are not deadlines (Proc.notRunningErr wraps
// ErrNotRunning). Such an error must not match ErrCallTimeout, or the extmgr mcp_tools mapping would report a stopped
// extension program as the fixed two-minute deadline. Only newCallTimeout marks its callFailure as a timeout.
func TestNonTimeoutCallFailureDoesNotCarryTimeoutSentinel(t *testing.T) {
	notRunning := &callFailure{
		message: errors.New("extension program is not running"),
		cause:   ErrNotRunning,
	}
	if IsCallTimeout(notRunning) {
		t.Fatal("a not-running callFailure must not be classified as a host call timeout")
	}
	if errors.Is(notRunning, ErrCallTimeout) {
		t.Fatal("a non-timeout callFailure must not wrap ErrCallTimeout")
	}
	if !errors.Is(notRunning, ErrNotRunning) {
		t.Fatal("the generic callFailure must still wrap its original cause (ErrNotRunning)")
	}

	timeout := newCallTimeout("mcptest", "mcp_tools.call", 2*time.Minute)
	if !IsCallTimeout(timeout) {
		t.Fatal("the timeout callFailure must still carry ErrCallTimeout")
	}
}
