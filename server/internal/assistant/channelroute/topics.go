package channelroute

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

func ThreadIdleTTL(hours int) time.Duration {
	if hours > 0 {
		return time.Duration(min(hours, channel.MaxThreadIdleHours)) * time.Hour
	}
	return ThreadsKeepFor
}

func BindingActive(b assistantwire.ChannelThreadBinding, now time.Time, ttl time.Duration) bool {
	return b.SessionID != "" && now.Sub(b.At) <= ttl
}

func topicReset(t assistantwire.ChannelTopic) bool {
	return t.Generation > 1 && t.Binding.SessionID == ""
}

func newTopics() *assistantwire.ChannelTopics {
	return &assistantwire.ChannelTopics{Entities: map[assistantwire.ChannelTopicID]assistantwire.ChannelTopic{}, Aliases: map[string]assistantwire.ChannelTopicID{}}
}

func CloneTopics(b *assistantwire.ChannelTopics) *assistantwire.ChannelTopics {
	next := newTopics()
	if b != nil {
		maps.Copy(next.Entities, b.Entities)
		maps.Copy(next.Aliases, b.Aliases)
	}
	return next
}

// MatchingKeys protects a different structured topic from an opaque key that the producer has reused.
func MatchingKeys(b *assistantwire.ChannelTopics, keys Keys) Keys {
	if keys.alias == "" || b == nil {
		return keys
	}
	legacy := keys.primary
	if legacy == keys.topic {
		legacy = keys.alias
	}
	if known := b.Entities[b.Aliases[legacy]].StructuredKey; known != "" && known != keys.topic {
		keys.alias = ""
		if keys.primary == legacy {
			keys.topic = ""
		}
	}
	return keys
}

func BindKeys(current *assistantwire.ChannelTopics, keys Keys, id assistantwire.ChannelTopicID, now time.Time, ttl time.Duration) *assistantwire.ChannelTopics {
	topics := CloneTopics(current)
	primary, alias := topics.Aliases[keys.primary], topics.Aliases[keys.alias]
	if primary == "" && alias == "" {
		topics.Entities[id] = assistantwire.ChannelTopic{Generation: 1, Binding: assistantwire.ChannelThreadBinding{At: now}}
	}
	if primary != "" && alias != "" && primary != alias {
		join(topics, primary, alias, now, ttl)
	}
	if keys.topic != "" {
		topic := topics.Entities[id]
		topic.StructuredKey = keys.topic
		topics.Entities[id] = topic
	}
	topics.Aliases[keys.primary] = id
	if keys.alias != "" {
		topics.Aliases[keys.alias] = id
	}
	return topics
}

func ResetBinding(current *assistantwire.ChannelTopics, id assistantwire.ChannelTopicID, now time.Time) *assistantwire.ChannelTopics {
	topics := CloneTopics(current)
	topic := topics.Entities[id]
	topic.Generation++
	topic.Binding = assistantwire.ChannelThreadBinding{At: now}
	topics.Entities[id] = topic
	return topics
}

// join folds two existing bindings after both queues have drained. The primary's live binding wins, with the
// same idle fallback used for older split rows. A reset is retained when it is newer than the competing binding.
func join(b *assistantwire.ChannelTopics, primary, alias assistantwire.ChannelTopicID, now time.Time, ttl time.Duration) {
	topic, other := b.Entities[primary], b.Entities[alias]
	if topicReset(other) && other.Binding.At.After(topic.Binding.At) ||
		!topicReset(topic) && !BindingActive(topic.Binding, now, ttl) && BindingActive(other.Binding, now, ttl) {
		topic.Binding = other.Binding
	}
	topic.Generation = max(topic.Generation, other.Generation) + 1
	b.Entities[primary] = topic
	delete(b.Entities, alias)
	for key, id := range b.Aliases {
		if id == alias {
			b.Aliases[key] = primary
		}
	}
}

const (
	ThreadsKeep    = 500
	ThreadsKeepFor = 30 * 24 * time.Hour
)

// Prune drops expired topics and then the oldest inactive topics until the routing key budget fits. A queued
// topic keeps all of its aliases and its identity until its delivery finishes.
func Prune(b *assistantwire.ChannelTopics, now time.Time, keepFor time.Duration, keep func(assistantwire.ChannelTopicID) bool) {
	maps.DeleteFunc(b.Entities, func(id assistantwire.ChannelTopicID, topic assistantwire.ChannelTopic) bool {
		return !keep(id) && now.Sub(topic.Binding.At) > keepFor
	})
	maps.DeleteFunc(b.Aliases, func(_ string, id assistantwire.ChannelTopicID) bool {
		_, ok := b.Entities[id]
		return !ok
	})
	if len(b.Aliases) <= ThreadsKeep {
		return
	}
	counts := make(map[assistantwire.ChannelTopicID]int)
	for _, id := range b.Aliases {
		counts[id]++
	}
	var candidates []assistantwire.ChannelTopicID
	for id := range b.Entities {
		if !keep(id) {
			candidates = append(candidates, id)
		}
	}
	slices.SortFunc(candidates, func(a, c assistantwire.ChannelTopicID) int {
		if n := b.Entities[a].Binding.At.Compare(b.Entities[c].Binding.At); n != 0 {
			return n
		}
		return cmp.Compare(a, c)
	})
	remaining := len(b.Aliases)
	for _, id := range candidates {
		if remaining <= ThreadsKeep {
			break
		}
		remaining -= counts[id]
		delete(b.Entities, id)
	}
	maps.DeleteFunc(b.Aliases, func(_ string, id assistantwire.ChannelTopicID) bool {
		_, ok := b.Entities[id]
		return !ok
	})
}
