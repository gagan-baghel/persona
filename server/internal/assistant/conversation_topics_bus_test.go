//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestConversationTopicsBusHelloCapability(t *testing.T) {
	b := NewBusHub(BusOptions{Hub: "http://127.0.0.1:1", Token: "t"})
	params, _ := b.client.HelloParams().(map[string]any)
	capabilities, _ := params["capabilities"].([]string)
	if !slices.Contains(capabilities, assistantwire.CapabilityConversationTopics) {
		t.Fatalf("manager capabilities omit conversation topics: %v", capabilities)
	}
}
