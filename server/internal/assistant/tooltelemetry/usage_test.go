package tooltelemetry

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func TestUsageVisibilityUnknown(t *testing.T) {
	catalog := NewCatalog([]proto.Tool{{Name: "ask_user"}}, nil, nil, true, false, "exclude", nil)
	reply := summarizeUsage(assistantwire.CapabilityUsage{}, capabilityScope{scene: toolfold.SceneMain}, nil, catalog, nil, nil, time.Now())
	if len(reply.Items) != 1 || reply.Items[0].Visibility != "" {
		t.Fatalf("unreadable visibility policy = %+v", reply.Items)
	}
}
