package eventbus

import (
	"sort"

	"github.com/nwverse/persona/server/internal/extension"
)

// IsHostTopic says whether topic is one of the host's own events. The first
// version of durable subscriptions covers exactly these topics; an extension
// cannot add a topic of its own. extension.EventTopics is the one truth, so a
// topic added to the host's events is offered here without a second list.
func IsHostTopic(topic string) bool { return extension.EventTopics[topic] }

// HostTopicScopes are the hub scopes a subscriber may hold for topic besides
// its subscription (empty for a topic that needs none).
func HostTopicScopes(topic string) []string {
	return append([]string(nil), extension.EventScopes[topic]...)
}

// HostTopics returns the host topics, sorted.
func HostTopics() []string {
	out := make([]string, 0, len(extension.EventTopics))
	for topic := range extension.EventTopics {
		out = append(out, topic)
	}
	sort.Strings(out)
	return out
}
