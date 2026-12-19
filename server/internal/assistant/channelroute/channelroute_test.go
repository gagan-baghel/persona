package channelroute_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestChannelThreadIdleHoursClampsLoadedValue(t *testing.T) {
	if got := channelroute.ThreadIdleTTL(channel.MaxThreadIdleHours + 1); got != channel.MaxThreadIdleHours*time.Hour {
		t.Errorf("loaded idle timeout = %v", got)
	}
}

func TestChannelRouteKeyPartialClassification(t *testing.T) {
	for _, tc := range []struct {
		name              string
		kind              channel.ChatKind
		chat, topic, want string
	}{
		{"direct with stray topic", channel.ChatKindDirect, "chat", "topic", ""},
		{"topic without chat", channel.ChatKindTopic, " ", "topic", "legacy"},
		{"chat alone", "", "chat", "", "legacy"},
		{"future kind", "future", "chat", "", "legacy"},
		{"topic without topic ID", channel.ChatKindTopic, "chat", "", "legacy"},
		{"topic pair without kind", "", "chat", "topic", channelroute.TopicKey("chat", "topic")},
	} {
		for _, mode := range []channel.ThreadMode{channel.ThreadModePerTopic, channel.ThreadModePerGroupAndTopic} {
			routing := channelroute.For(channel.View{}, mode)
			msg := channel.Message{ChatKind: tc.kind, ChatID: tc.chat, TopicID: tc.topic, Thread: " legacy "}
			if got := routing.Keys(msg).Primary(); got != tc.want {
				t.Errorf("%s (%s): got %q, want %q", tc.name, mode, got, tc.want)
			}
			msg.Thread = ""
			if tc.want == "legacy" && routing.Keys(msg).Primary() != "" {
				t.Errorf("%s (%s): incomplete route without a legacy thread must use the default target", tc.name, mode)
			}
		}
	}
}

func TestLegacyTopicsPruneExpiredAndOldestBindings(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	threads := map[string]*assistantwire.ChannelThreadBinding{"stale": {SessionID: "stale", At: now.Add(-channelroute.ThreadsKeepFor - time.Hour)}}
	threads["stale-alias"] = threads["stale"]
	for i := range channelroute.ThreadsKeep + 2 {
		threads[fmt.Sprintf("t%d", i)] = &assistantwire.ChannelThreadBinding{SessionID: wireids.SessionID(fmt.Sprintf("s%d", i)), At: now.Add(time.Duration(i) * time.Minute)}
	}
	topics := channelroute.RestoreTopics(threads, "seed")
	staleID := topics.Aliases["stale"]
	channelroute.Prune(topics, now, channelroute.ThreadsKeepFor, func(assistantwire.ChannelTopicID) bool { return false })
	if len(topics.Entities) != channelroute.ThreadsKeep || topics.Aliases["stale"] != "" || topics.Aliases["stale-alias"] != "" ||
		topics.Entities[staleID].Generation != 0 || topics.Aliases["t0"] != "" || topics.Aliases["t1"] != "" || topics.Aliases["t2"] == "" {
		t.Fatalf("pruning kept %d entities and %d aliases with an unexpected route", len(topics.Entities), len(topics.Aliases))
	}
}

// per_chat_and_topic keeps one conversation per direct chat and per topic inside one; the other modes keep sending
// direct chats to the channel's target.
func TestChannelRouteKeysPerChatAndTopic(t *testing.T) {
	direct := channelroute.DirectKey("dm")
	for _, tc := range []struct {
		name              string
		kind              channel.ChatKind
		chat, topic, want string
	}{
		{"direct chat", channel.ChatKindDirect, "dm", "", direct},
		{"topic in a direct chat", channel.ChatKindDirect, "dm", "root", channelroute.TopicKey("dm", "root")},
		{"group", channel.ChatKindGroup, "group", "", channelroute.GroupKey("group")},
		{"group topic", channel.ChatKindTopic, "group", "root", channelroute.TopicKey("group", "root")},
		{"direct without chat", channel.ChatKindDirect, " ", "", "legacy"},
		{"topic without topic ID", channel.ChatKindTopic, "group", "", "legacy"},
		{"future kind", "future", "chat", "", "legacy"},
	} {
		routing := channelroute.For(channel.View{}, channel.ThreadModePerChatAndTopic)
		m := channel.Message{ChatKind: tc.kind, ChatID: tc.chat, TopicID: tc.topic, Thread: " legacy "}
		if got := routing.Keys(m).Primary(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if channelroute.DirectKey("x") == channelroute.GroupKey("x") {
		t.Fatal("a direct chat and a group with the same id must not share a conversation")
	}
	m := channel.Message{ChatKind: channel.ChatKindDirect, ChatID: "dm", TopicID: "root", Thread: "dm:root"}
	for _, mode := range []channel.ThreadMode{channel.ThreadModePerTopic, channel.ThreadModePerGroupAndTopic, channel.ThreadModeChannelDefault} {
		if got := channelroute.For(channel.View{}, mode).Keys(m); got.Primary() != "" || got.Alias() != "" || got.Topic() != "" {
			t.Errorf("%s: direct chat routed to %+v, want the channel's target", mode, got)
		}
	}
	if got := channelroute.For(channel.View{}, channel.ThreadModePerChatAndTopic).Keys(m); got.Alias() != "dm:root" || got.Topic() != got.Primary() {
		t.Errorf("topic in a direct chat keeps the plugin's thread as an alias: %+v", got)
	}
}
