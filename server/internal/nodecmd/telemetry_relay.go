package nodecmd

import (
	"log"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/telemetry"
)

// bindTelemetryRelay answers the manager's proto.MethodTelemetrySpans with the spans this node kept for it
// (telemetry/relay.go, docs/protocol/protocol.md "Spans a node relays"): bound here, beside the machine probes, so the
// node's root package stays as it is.
func bindTelemetryRelay(methods *node.Methods, _, _ string, _ *log.Logger) {
	node.Bind(methods, proto.MethodTelemetrySpans, telemetry.TakeRelayed)
}
