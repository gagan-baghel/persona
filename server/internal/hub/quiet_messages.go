package hub

import "github.com/nwverse/persona/server/internal/assistantwire"

// featureQuietExternalMessages: the default manager accepts external quiet bookkeeping notes on
// POST /api/v1/assistant/conversations/{id}/quiet-messages and conversation.quiet_send without waking the
// model. Its hello alone decides; an extension's report cannot add the feature.
const featureQuietExternalMessages = assistantwire.CapabilityExternalQuietMessages

// quietExternalMessagesFeatures advertises quiet_external_messages only while the default manager is
// connected and names CapabilityExternalQuietMessages in its hello.
func (h *Hub) quietExternalMessagesFeatures() []string {
	if !h.defaultManagerNames(assistantwire.CapabilityExternalQuietMessages) {
		return nil
	}
	return []string{featureQuietExternalMessages}
}
