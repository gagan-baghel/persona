// Package imessageport is how the built-in Messages reader reaches the node (docs/architecture/core-and-modules.md
// "Provider seams"): the node's composition root (internal/modules/all/node) provides the reader's handler of the hub's
// connector.* RPCs, and the node answers them with it. A build without the module (persona_without_imessage,
// persona_core_only) provides none, and neither does a node whose hub announced the module switched off
// (moduleswitch.FromFeatures): the node answers as on a computer with no Messages, an empty connector.list and no
// connector to read. It is its own package so that the composition root need not import the node.
package imessageport

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/rpc"
)

var port = moduleswitch.NewPort[imessagewire.LocalConnector]("node/imessageport")

// Provide adapts the program's SDK errors to the node RPC transport. Older
// managers rely on the error codes to distinguish a denial from a missing chat.
func Provide(handler imessagewire.LocalConnector) {
	port.Provide(imessagewire.ID, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		result, err := handler(ctx, method, params)
		var failure *ext.Error
		if errors.As(err, &failure) {
			return nil, &rpc.Error{Code: failure.Code, Message: failure.Message, Data: failure.Data}
		}
		return result, err
	})
}

// Serve is the reader's handler, nil when this build has no iMessage module or s switched it off.
func Serve(s moduleswitch.Set) imessagewire.LocalConnector {
	f, _ := port.Get(s)
	return f
}
