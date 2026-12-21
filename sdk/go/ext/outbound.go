package ext

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
)

// OutboundNamespace is the outbound extension point's namespace: the hub calls
// outbound.prepare and outbound.observe (schema/extension/outbound.schema.json).
//
// A program registers its strongly typed handlers through the generic Methods
// table under this namespace, as with the other hub-to-program points:
//
//	Namespaces: map[string]ext.Handler{
//	    ext.OutboundNamespace: ext.Methods{
//	        "prepare": ext.Method(h.Prepare),
//	        "observe": ext.Method(h.Observe),
//	    }.For("outbound-style"),
//	}
//
// The contract is domain-neutral: the hub maps its own surfaces and intents onto
// these fields. A prepare result is a candidate only; the hub re-validates any
// candidate text through its visible-write airlock and fails open on a missing,
// timed-out or invalid response. Observe is best effort.
const OutboundNamespace = "outbound"

// OutboundPrepareFunc answers outbound.prepare for one request. It returns an
// optional candidate result; an empty OutboundPrepareResult.Text means "keep the
// original text". The handler must respect ctx and must not send or mutate
// anything.
type OutboundPrepareFunc func(ctx context.Context, params wire.OutboundPrepareParams) (wire.OutboundPrepareResult, error)

// OutboundObserveFunc answers outbound.observe with a best-effort delivery
// observation. It must not return an error to signal the send itself failed:
// the send already happened; the hub only records the observation.
type OutboundObserveFunc func(ctx context.Context, params wire.OutboundObserveParams) error
