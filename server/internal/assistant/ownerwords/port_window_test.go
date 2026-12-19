package ownerwords_test

import (
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/progresstest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The port starts a window run only through the triage while its loop runs: a queue without a triage (Words.Port),
// or one whose loop no module runs, answers unavailable and has no latest run.
func TestThePortsWindowRunNeedsTheTriagesLoop(t *testing.T) {
	st := &ownerwordstest.Store{}
	host := progresstest.New(platformtest.NewBase(t), st)
	w := modapi.OwnerUtteranceWindow{Since: time.Now().Add(-48 * time.Hour), Until: time.Now()}
	for name, port := range map[string]modapi.OwnerUtterancePort{
		"without a triage": ownerwords.New(platformtest.NewBase(t)).Port(),
		"without its loop": ownerwords.NewPort(host, host),
	} {
		if _, err := port.TriageOwnerUtteranceWindow(t.Context(), w); !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
			t.Errorf("%s: %v, want unavailable", name, err)
		}
		if _, ok := port.LatestOwnerUtteranceWindow(t.Context(), true); ok {
			t.Errorf("%s: a latest window run", name)
		}
	}
}
