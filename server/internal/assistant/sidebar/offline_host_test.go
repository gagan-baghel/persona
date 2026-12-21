package sidebar

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestOfflinePreserveHostFailsClosedWhenIncomplete(t *testing.T) {
	host := NewOfflinePreserveHost(nil, nil, nil, nil, nil)
	pins := []assistantwire.ConversationPin{{ConversationID: wireids.ConversationID("pin"), MachineID: wireids.MachineID("host")}}
	got := PreserveOffline(t.Context(), "", "host", "", "", pins, nil, host)
	if len(got) != 0 {
		t.Fatalf("incomplete host emitted placeholders: %+v", got)
	}
}
