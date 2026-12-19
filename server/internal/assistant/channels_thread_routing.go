package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type (
	channelTopicID      = assistantwire.ChannelTopicID
	channelThread       = assistantwire.ChannelThreadBinding
	channelTopic        = assistantwire.ChannelTopic
	channelThreadTopics = assistantwire.ChannelTopics
)

const channelThreadsKeepFor = channelroute.ThreadsKeepFor

func newChannelTopicID() channelTopicID { return channelTopicID(randomHex(16)) }

func channelTopicRouteKey(chatID, topicID string) string {
	return channelroute.TopicKey(chatID, topicID)
}

func channelGroupRouteKey(chatID string) string { return channelroute.GroupKey(chatID) }

func channelDirectRouteKey(chatID string) string { return channelroute.DirectKey(chatID) }
