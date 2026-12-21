package nodekit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func shellEnv(env map[string]string, err error) func(context.Context) (map[string]string, error) {
	return func(context.Context) (map[string]string, error) { return env, err }
}

// A shell launcher's probe of this same start already saw the login shell: it answers, and the kept shell probe is not
// asked, so a cold one runs no login shell for the start (#34479). Without one, the kept shell probe's value wins over
// the service's, a shell that exports none means none, and one that cannot be read for another reason than time leaves
// the service's own value.
func TestLegacyShellConfigDirReadsTheShell(t *testing.T) {
	ctx := context.Background()
	unasked := func(context.Context) (map[string]string, error) {
		t.Fatal("the kept shell probe was asked although the start's launcher probe saw the shell")
		return nil, nil
	}
	for _, tc := range []struct {
		name, want string
		started    map[string]string
		shell      func(context.Context) (map[string]string, error)
	}{
		{"seen by the launcher probe", "/profiles/launcher", map[string]string{"CLAUDE_CONFIG_DIR": "/profiles/launcher"}, unasked},
		{"none seen by the launcher probe", "", map[string]string{"PATH": "/usr/bin"}, unasked},
		{"kept shell probe", "/profiles/shell", nil, shellEnv(map[string]string{"CLAUDE_CONFIG_DIR": "/profiles/shell"}, nil)},
		{"none exported", "", nil, shellEnv(map[string]string{"PATH": "/usr/bin"}, nil)},
		{"unreadable", "/profiles/service", nil, shellEnv(nil, errors.New("exit status 1"))},
	} {
		if got, err := LegacyShellConfigDir(ctx, tc.started, tc.shell, "/profiles/service"); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

// preparationRefusalOf fails t unless err is the coded refusal of a start whose preparation ran out of time: nothing
// sent, retryable, still a context.DeadlineExceeded for the node's own checks.
func preparationRefusalOf(t *testing.T, err error) *rpc.Error {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != devicewire.CodeDeadline {
		t.Fatalf("%v, want a coded %s refusal", err, devicewire.CodeDeadline)
	}
	var data struct {
		Delivered string `json:"delivered"`
		Retryable bool   `json:"retryable"`
	}
	if json.Unmarshal(re.Data, &data) != nil || data.Delivered != "none" || !data.Retryable {
		t.Fatalf("refusal data %s, want delivered none and retryable", re.Data)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("refusal %v does not match context.DeadlineExceeded", err)
	}
	return re
}

// A kept shell probe that runs out of time refuses the start as not sent and retryable, which the scheduler retries; a
// bare deadline would read to the hub as an answer lost after the conversation may have started (#34479). A caller that
// gave up gets its own cancellation.
func TestLegacyShellConfigDirTimeoutIsAPreDeliveryRefusal(t *testing.T) {
	_, err := LegacyShellConfigDir(context.Background(), nil, shellEnv(nil, errors.Join(context.DeadlineExceeded, errors.New("signal: killed"))), "/x")
	preparationRefusalOf(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LegacyShellConfigDir(ctx, nil, shellEnv(nil, context.Canceled), "/x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a caller that gave up: %v, want its cancellation", err)
	}
}

// A launcher probe that runs out of time keeps its words (which launcher, which step) and becomes the same refusal;
// any other probe failure, a cancellation included, is left as it is.
func TestPreparationFailedCodesOnlyATimeout(t *testing.T) {
	probe := fmt.Errorf("launcher %q probe did not answer; refusing to start a session: %w", "work", context.DeadlineExceeded)
	re := preparationRefusalOf(t, PreparationFailed(probe))
	if re.Message != probe.Error() {
		t.Fatalf("message %q, want the probe's %q", re.Message, probe.Error())
	}
	for _, err := range []error{nil, errors.New("launcher missing"), fmt.Errorf("probe: %w", context.Canceled)} {
		if got := PreparationFailed(err); got != err {
			t.Fatalf("PreparationFailed(%v) = %v, want it unchanged", err, got)
		}
	}
}
