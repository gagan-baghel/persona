package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/nwverse/persona/sdk/go/wire"
)

// surfaceRelayKey scopes stream protocol 2 state to a single conversation and surface_id.
type surfaceRelayKey struct {
	conversation string
	surfaceID    wire.SurfaceID
}

// SurfaceRegisterFunc persists a validated UI v14 View upon surface_commit and returns its durable card key and version.
type SurfaceRegisterFunc func(ctx context.Context, conversation, surfaceID string, view *wire.View) (viewKey string, version int64, err error)

// surfaceRelay enforces stream protocol 2 sequencing, schema/CheckAssistantView validation, and the read-only lock on
// persistent reply/open actions until surface_commit passes both CheckAssistantView and durable registration.
type surfaceRelay struct {
	mu       sync.Mutex
	surfaces map[surfaceRelayKey]*wire.SurfaceReducer
}

func newSurfaceRelay() *surfaceRelay {
	return &surfaceRelay{surfaces: map[surfaceRelayKey]*wire.SurfaceReducer{}}
}

// ProcessFrame validates and advances one stream protocol 2 frame, returning the authoritative Hub-stamped
// SurfaceStreamEnvelope to broadcast to clients.
//
// Invariants enforced:
//   - Incoming frames cannot self-assert registered:true; only the Hub sets registered:true and readonly:false after
//     CheckAssistantView and register() both succeed.
//   - A surface_commit that fails CheckAssistantView or register() is converted into a surface_abort envelope with
//     readonly:true and the surface's fallback text.
//   - Out-of-order or malformed frames are rejected without relaxing readonly.
func (sr *surfaceRelay) ProcessFrame(ctx context.Context, conversation string, rawFrame []byte, register SurfaceRegisterFunc) (wire.SurfaceStreamEnvelope, error) {
	if conversation == "" {
		return wire.SurfaceStreamEnvelope{}, errors.New("surface stream: conversation is required")
	}
	if err := wire.ValidateJSON("SurfaceStreamFrame", rawFrame); err != nil {
		return wire.SurfaceStreamEnvelope{}, err
	}
	var frame wire.SurfaceStreamFrame
	if err := json.Unmarshal(rawFrame, &frame); err != nil {
		return wire.SurfaceStreamEnvelope{}, err
	}
	if frame.Protocol != wire.SurfaceStreamProtocol {
		return wire.SurfaceStreamEnvelope{}, fmt.Errorf("surface stream: unsupported protocol %d", frame.Protocol)
	}
	// Never trust producer-claimed registration before Hub verification.
	frame.Registered = false
	frame.ViewKey = ""
	frame.Version = 0

	key := surfaceRelayKey{conversation: conversation, surfaceID: frame.SurfaceID}

	sr.mu.Lock()
	if sr.surfaces == nil {
		sr.surfaces = map[surfaceRelayKey]*wire.SurfaceReducer{}
	}
	red := sr.surfaces[key]
	if red == nil {
		if frame.Op != wire.SurfaceStreamFrameSurfaceBegin {
			sr.mu.Unlock()
			return wire.SurfaceStreamEnvelope{}, fmt.Errorf("surface stream: surface %q not begun", frame.SurfaceID)
		}
		red = wire.NewSurfaceReducer(frame.SurfaceID)
		sr.surfaces[key] = red
	}
	err := red.Apply(frame)
	fallback := red.Fallback()
	committedView := red.CommittedView()
	sr.mu.Unlock()

	if err != nil {
		if frame.Op == wire.SurfaceStreamFrameSurfaceCommit {
			// Failed CheckAssistantView on commit aborts safely to plain-text fallback while staying locked.
			abort := wire.SurfaceStreamFrame{
				Op:        wire.SurfaceStreamFrameSurfaceAbort,
				Protocol:  wire.SurfaceStreamProtocol,
				SurfaceID: frame.SurfaceID,
				Seq:       frame.Seq,
				Reason:    err.Error(),
				Fallback:  fallback,
			}
			return wire.SurfaceStreamEnvelope{
				Type:         wire.SurfaceStreamEnvelopeTypeAssistantSurfaceStream,
				Conversation: conversation,
				SurfaceID:    frame.SurfaceID,
				Readonly:     true,
				Frame:        &abort,
			}, err
		}
		return wire.SurfaceStreamEnvelope{}, err
	}

	if frame.Op == wire.SurfaceStreamFrameSurfaceCommit {
		if register == nil {
			abort := wire.SurfaceStreamFrame{
				Op:        wire.SurfaceStreamFrameSurfaceAbort,
				Protocol:  wire.SurfaceStreamProtocol,
				SurfaceID: frame.SurfaceID,
				Seq:       frame.Seq,
				Reason:    "registration handler unavailable",
				Fallback:  fallback,
			}
			sr.mu.Lock()
			delete(sr.surfaces, key)
			sr.mu.Unlock()
			return wire.SurfaceStreamEnvelope{
				Type:         wire.SurfaceStreamEnvelopeTypeAssistantSurfaceStream,
				Conversation: conversation,
				SurfaceID:    frame.SurfaceID,
				Readonly:     true,
				Frame:        &abort,
			}, errors.New("surface stream: registration handler unavailable")
		}
		viewKey, version, regErr := register(ctx, conversation, frame.SurfaceID.String(), committedView)
		if regErr != nil {
			abort := wire.SurfaceStreamFrame{
				Op:        wire.SurfaceStreamFrameSurfaceAbort,
				Protocol:  wire.SurfaceStreamProtocol,
				SurfaceID: frame.SurfaceID,
				Seq:       frame.Seq,
				Reason:    regErr.Error(),
				Fallback:  fallback,
			}
			sr.mu.Lock()
			delete(sr.surfaces, key)
			sr.mu.Unlock()
			return wire.SurfaceStreamEnvelope{
				Type:         wire.SurfaceStreamEnvelopeTypeAssistantSurfaceStream,
				Conversation: conversation,
				SurfaceID:    frame.SurfaceID,
				Readonly:     true,
				Frame:        &abort,
			}, regErr
		}
		sr.mu.Lock()
		if err := red.MarkRegistered(viewKey, version); err != nil {
			sr.mu.Unlock()
			return wire.SurfaceStreamEnvelope{}, err
		}
		sr.mu.Unlock()
		frame.Registered = true
		frame.ViewKey = viewKey
		frame.Version = version
		return wire.SurfaceStreamEnvelope{
			Type:         wire.SurfaceStreamEnvelopeTypeAssistantSurfaceStream,
			Conversation: conversation,
			SurfaceID:    frame.SurfaceID,
			Readonly:     false,
			Frame:        &frame,
		}, nil
	}

	if frame.Op == wire.SurfaceStreamFrameSurfaceAbort {
		sr.mu.Lock()
		delete(sr.surfaces, key)
		sr.mu.Unlock()
	}

	return wire.SurfaceStreamEnvelope{
		Type:         wire.SurfaceStreamEnvelopeTypeAssistantSurfaceStream,
		Conversation: conversation,
		SurfaceID:    frame.SurfaceID,
		Readonly:     true,
		Frame:        &frame,
	}, nil
}

// CanExecutePersistentAction reports whether persistent reply/open actions are unlocked for (conversation, surfaceID).
func (sr *surfaceRelay) CanExecutePersistentAction(conversation, surfaceID string) bool {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	red := sr.surfaces[surfaceRelayKey{conversation: conversation, surfaceID: wire.SurfaceID(surfaceID)}]
	return red != nil && !red.ReadOnly()
}
