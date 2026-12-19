package knowledge

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// Module is the knowledge base as a module of the assistant's kernel (kernel/seam; docs/server/architecture.md "The
// assistant root package"): the component, built with New, registers its routes, the hub's kb.* calls and events, its
// loops and its handshake and end hooks through the Kernel the registry gives it, so they are this module's: the
// routes are served under the kernel's catch site, and the rest run where the assistant's central lines for them ran.
// The route handlers read Full and BodyError from the same Kernel, so the component asks its Host for nothing the
// kernel offers.
//
// What does not come through the kernel yet, and why: the internal path-only fallbacks (Host.HandleFallback), since
// seam.NewRoute takes only a pattern the hub relays. The root still builds the component (its newKnowledge) and its
// features call it directly, as the port it is (Get, Dir, Writable, AgentTurn for a turn the manager saw end, Wake).
//
// The zero Module has no component; only NewModule makes one.
type Module struct{ c *Component }

// NewModule is the knowledge base c as a module of the kernel. A nil c is a defect.
func NewModule(c *Component) Module {
	if c == nil {
		defect.Raise("knowledge.NewModule", "the component is nil: build it with New")
	}
	return Module{c: c}
}

// Name is the knowledge base's name in the kernel.
func (Module) Name() seam.ModuleName { return seam.NewModuleName("knowledge") }

// Register adds the knowledge base's entries through k. A zero Module, or a second Register, is a defect.
func (m Module) Register(k seam.Kernel) {
	const op = "knowledge.Module.Register"
	if m.c == nil {
		defect.Raise(op, "a Module comes from NewModule")
	}
	if m.c.kernel != nil {
		defect.Raise(op, "the knowledge base registered through a kernel already")
	}
	m.c.kernel = &k
	m.c.routes()
	m.c.bus(k)
	k.Loop(seam.NewLoopName("knowledge-archive"), m.c.loop)        // archiving, compressing and keeping it up (kb.go)
	k.Loop(seam.NewLoopName("knowledge-history"), m.c.historyLoop) // importing chats' older history, off by default
	k.Helloed(m.c.fileWaiting)                                     // the agents' turns that wait for the hub's kb settings
	k.Stopped(m.c.End)                                             // the data directory goes for good
}

// bus registers through k the hub's kb.* calls and events (assistantwire lists them as this module's, kb.go), each
// answered by the function Request and Event answer it with, so the bus and the tests that still call those test hooks
// (kb_bus.go) reach the same code.
func (c *Component) bus(k seam.Kernel) {
	// The calls that share the apps' and MCP's strict decoder (DecodeParams), as RPCRequest answers them (kb_rpc.go).
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBProviderCheckpointMethod,
		strict(assistantwire.MethodKBProviderCheckpoint, deref(c.kbProviderCheckpointRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBProviderSentMarkersMethod,
		strict(assistantwire.MethodKBProviderSentMarkers, deref(c.kbProviderSentMarkersRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBBodylessItemsMethod,
		strict(assistantwire.MethodKBBodylessItems, deref(c.kbBodylessItemsRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBListMethod, strict(assistantwire.MethodKBList, deref(c.kbListRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBRecentMethod, strict(assistantwire.MethodKBRecent, deref(c.kbRecentRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBGetMethod, strict(assistantwire.MethodKBGet, deref(c.kbGetRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBDayMethod, strict(assistantwire.MethodKBDay, deref(c.kbDayOwnRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionDayMethod,
		strict(assistantwire.MethodKBDay, deref(c.kbDaySentRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBSearchMethod, strict(assistantwire.MethodKBSearch, deref(c.kbSearchRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBUpdateMethod, deref(c.kbUpdateCall)))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionUpdateMethod,
		strict(assistantwire.MethodKBExtensionUpdate, deref(c.kbExtensionUpdateRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionPutRecordingMethod,
		strict(assistantwire.MethodKBPutRecording, deref(c.kbPutRecording))))
	k.Bus(seam.NewRawBusMethod(assistantwire.MethodKBPutRecording, deref(c.kbBarePutRecording)))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionPutDocMethod,
		strict(assistantwire.MethodKBPutDoc, deref(c.kbPutDoc))))
	k.Bus(seam.NewRawBusMethod(assistantwire.MethodKBPutDoc, deref(c.kbBarePutDoc)))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionPutSpeakerTurnsMethod,
		strictLimit(assistantwire.MethodKBPutSpeakerTurns, maxSpeakerEnvelope, deref(c.kbExtensionPutSpeakerTurnsRPC))))
	k.Bus(seam.NewRawBusMethod(assistantwire.MethodKBPutSpeakerTurns, deref(c.kbBarePutSpeakerTurns)))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBReadRecordingAudioMethod,
		strict(assistantwire.MethodKBReadRecordingAudio, deref(c.kbReadRecordingAudioRPC))))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionAckRecordingAudioMethod,
		strict(assistantwire.MethodKBAckRecordingAudio, deref(c.kbExtensionAckRecordingAudioRPC))))
	k.Bus(seam.NewRawBusMethod(assistantwire.MethodKBAckRecordingAudio, deref(c.kbBareAckRecordingAudio)))
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBExtensionRegenerateRecapMethod,
		strict(assistantwire.MethodKBRegenerateRecap, deref(c.kbExtensionRegenerateRecapRPC))))
	k.Bus(seam.NewRawBusMethod(assistantwire.MethodKBRegenerateRecap, deref(c.kbBareRegenerateRecap)))
	// `personad kb put-doc` reaches the kernel through the node link's generic module fallback
	// (assistant/fleet_events.go nodeRequest); it is the owner's user-write path, not an extension envelope.
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBCLIPutDocMethod,
		strict(assistantwire.MethodKBCLIPutDoc, deref(c.kbCLIPutDocRPC))))
	// kb.owner decodes strictly too; the other calls Request answers decode as encoding/json does, as the kernel's
	// own decoder does (kb_bus.go).
	k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBOwnerMethod, strict(assistantwire.MethodKBOwner, c.kbOwnerCall)))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBContextMethod, c.kbContextCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBProjectsMethod, c.kbProjectsCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBForgetMethod, c.kbForgetCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBPostsPutMethod, c.kbPostsPutCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBItemsPutMethod, c.kbItemsPutCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBPostsCommentsMethod, c.kbPostsCommentsCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBPostsPendingMethod, c.kbPostsPendingCall))
	k.Bus(seam.NewTypedBusMethod(assistantwire.KBArchivedChatsMethod, c.kbArchivedChatsCall))
	k.Event(seam.NewBusEvent(assistantwire.EventKBKick, c.kickEvent))
	k.Event(seam.NewBusEvent(assistantwire.EventKBAgentTurn, c.agentTurnEvent))
}

// strict is run behind DecodeParams, the decoder the knowledge base shares with the apps' and MCP's entry, as the
// kernel answers a call with it: params it refuses are answered invalid_params naming errorMethod.
func strict[P, R any](errorMethod string, run func(context.Context, P) (R, error)) func(context.Context, json.RawMessage) (R, error) {
	return strictLimit(errorMethod, defaultRPCParamsLimit, run)
}

// strictLimit is strict with a larger raw-object budget for a speaker timeline envelope.
func strictLimit[P, R any](errorMethod string, limit int64, run func(context.Context, P) (R, error)) func(context.Context, json.RawMessage) (R, error) {
	return func(ctx context.Context, raw json.RawMessage) (R, error) {
		var p P
		if err := DecodeParamsLimit(errorMethod, raw, &p, limit); err != nil {
			var none R
			return none, err
		}
		return run(ctx, p)
	}
}

// deref is run with its result as a value, the zero R without one (then with an error, which the kernel answers
// instead): the kernel encodes a value where RPCRequest hands on a pointer's.
func deref[A, R any](run func(context.Context, A) (*R, error)) func(context.Context, A) (R, error) {
	return func(ctx context.Context, a A) (R, error) {
		out, err := run(ctx, a)
		if out == nil {
			var none R
			return none, err
		}
		return *out, err
	}
}

// kern is the Kernel the component registered through. Reaching it before Register is a defect: the component's
// routes and its route handlers only exist once the registry has given it one.
func (c *Component) kern(op string) seam.Kernel {
	if c.kernel == nil {
		defect.Raise(op, "the knowledge base reaches its kernel only once the assistant registered its Module "+
			"(knowledge.NewModule)")
	}
	return *c.kernel
}

// route serves one of the routes the hub relays, as this module's, under the kernel's catch site.
func (c *Component) route(pattern string, fn http.HandlerFunc) {
	c.kern("knowledge.Component.route").Route(seam.NewRoute(pattern, fn))
}

// full says whether r came from a device that may do everything (assistantwire.RoleHeader).
func (c *Component) full(r *http.Request) bool { return c.kern("knowledge.Component.full").Full(r) }

// bodyError answers a request body that could not be read: 413 for one over the limit, else 400 with bad.
func (c *Component) bodyError(w http.ResponseWriter, err, bad error) {
	c.kern("knowledge.Component.bodyError").BodyError(w, err, bad)
}
