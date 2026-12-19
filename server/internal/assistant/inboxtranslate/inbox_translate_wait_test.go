package inboxtranslate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// The wait never outlasts the request: a deadline before the pause ends, or a request already given up, answers at
// once with the busy pause; a used-up quota is never waited for.
func TestTranslateWaitEndsWithTheRequest(t *testing.T) {
	s := New(fakeHost{FakeBase: platformtest.NewBase(t)})
	busy := &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonBusy, Until: time.Now().Add(5 * time.Second)}}
	quota := &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonQuota, Until: time.Now().Add(5 * time.Second)}}
	deadline, cancelDeadline := context.WithTimeout(context.Background(), time.Second)
	defer cancelDeadline()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
	}{
		{"a deadline before the pause ends", deadline, busy},
		{"a request already given up", gone, busy},
		{"a used-up quota", context.Background(), quota},
	} {
		runs := 0
		_, err := translateWaitingOut(c.ctx, s, "message", func() (string, error) {
			runs++
			return "", c.err
		})
		if runs != 1 || !errors.Is(err, c.err) {
			t.Errorf("%s: %d run(s), %v; want one run and its pause", c.name, runs, err)
		}
	}
}
