package larkcli

import (
	"github.com/nwverse/persona/server/extensions/lark/formats"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

func sourceAppLink(m adapter.Message) string {
	return formats.SourceAppLink(m.MessageAppLink)
}

func threadMessageChatID(m adapter.Message) string {
	return formats.ThreadMessageChatID(m.ChatID, m.MessageAppLink)
}
