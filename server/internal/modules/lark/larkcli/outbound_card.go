package larkcli

import "github.com/nwverse/persona/server/extensions/lark/formats"

// Send and reply share the same encoding after the caller has selected the identity.
func marshalOutboundMessage(identity, text string) (string, string, error) {
	return formats.MarshalOutboundMessage(identity, text)
}
