package remotedriver

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Sentinel failures for a driver.descriptor.changed update. Callers classify
// with errors.Is; the node logs the wrapped detail and keeps the prior
// descriptor because every rejection happens before the table swap.
var (
	// ErrPeerNotAttached means the peer has no live bridged registration.
	ErrPeerNotAttached = errors.New("remotedriver: descriptor update from an unregistered peer")
	// ErrPeerSuperseded means a newer connection already owns the same key's
	// descriptor slot, so the sending peer is the replaced generation.
	ErrPeerSuperseded = errors.New("remotedriver: descriptor update from a superseded connection")
	// ErrDescriptorPayload means the event params are not the typed
	// {"descriptor": {...}} envelope or the JSON is malformed/wrong-typed.
	ErrDescriptorPayload = errors.New("remotedriver: invalid driver.descriptor.changed payload")
	// ErrDescriptorEmpty means the descriptor object carried no content.
	ErrDescriptorEmpty = errors.New("remotedriver: empty driver descriptor")
	// ErrDescriptorFamily means the payload explicitly claims a different
	// known canonical family than the peer was bound to at hello.
	ErrDescriptorFamily = errors.New("remotedriver: descriptor family contradicts the bound driver")
	// ErrRegistrationDetached means the registration was revoked before the
	// update could be applied.
	ErrRegistrationDetached = errors.New("remotedriver: descriptor update after registration detach")
)

// descriptorChangedParams is the strongly typed projection of the runtime SDK
// event DriverDescriptorChangedEvent
// (integrations/runtime-sdk-go/protocol.go): the notify params are exactly
// {"descriptor": <DriverDescriptor>}. The server module does not import the
// separate SDK module, so the field shape is mirrored onto proto's wire DTO.
type descriptorChangedParams struct {
	Descriptor *proto.DriverDescriptorWire `json:"descriptor"`
}

// UpdateDescriptor applies one driver.descriptor.changed event to the peer's
// already-bound descriptor slot. The payload is decoded into the closed-enum
// wire DTO (never a map[string]any), validated fail-closed, and swapped into
// the registry atomically under the table lock. The bound AdapterKey stays
// authoritative: the stored identity is forced to the peer's hello key, so a
// payload cannot move or hijack another driver's slot. The Driver instance and
// its session cache are untouched.
//
// A nil bridge/peer, an unknown peer, malformed/empty payload or a
// cross-family claim returns an error and leaves the current descriptor
// exactly as it was.
func (b *Bridge) UpdateDescriptor(peer *rpc.Peer, params json.RawMessage) error {
	if b == nil || b.registry == nil {
		return errors.New("remotedriver: bridge has no registry")
	}
	if peer == nil {
		return ErrPeerNotAttached
	}
	b.mu.Lock()
	reg := b.active[peer]
	b.mu.Unlock()
	if reg == nil {
		return ErrPeerNotAttached
	}

	var p descriptorChangedParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("%w: %v", ErrDescriptorPayload, err)
	}
	if p.Descriptor == nil {
		return fmt.Errorf("%w: missing descriptor object", ErrDescriptorPayload)
	}
	if descriptorWireEmpty(p.Descriptor) {
		return ErrDescriptorEmpty
	}
	if !descriptorFamilyMatchesBinding(reg.key.Family, p.Descriptor.Family) {
		return fmt.Errorf("%w: bound %q, payload %q", ErrDescriptorFamily, reg.key.Family, p.Descriptor.Family)
	}

	desc := agentexec.DriverDescriptorFromWire(p.Descriptor)
	// Mirror Attach: the resolved hello identity is authoritative for routing.
	desc.Identity.Family = reg.key.Family
	desc.Identity.Protocol = reg.key.Protocol
	desc.Identity.RuntimeID = agentexec.RuntimeID(reg.key.Family)
	// A sparse hot update must not blank the stable brand name the hello
	// established; fall back to the resolved display name Attach used.
	if desc.Presentation.DisplayName == "" {
		desc.Presentation.DisplayName = reg.displayName
	}

	// Commit the ownership check and the generation swap under one lock so a
	// reconnect cannot hand the key to a newer owner in between. A registration
	// that once claimed a dynamic descriptor slot must still be that slot's
	// current owner: either it was replaced by a newer connection (owner is
	// another registration) or the newer owner already detached and revoked the
	// key (the owner entry is absent). Both mean this connection is stale and
	// its update must be rejected; otherwise replaceDescriptor would mint a
	// fresh generation nothing revokes, leaking a ghost descriptor after this
	// registration's later leave. Builtin-owned registrations never claimed a
	// dynamic slot, so they fall through to replaceDescriptor and keep the
	// ErrBuiltinKey contract.
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.active[peer] != reg {
		return ErrPeerNotAttached
	}
	if reg.descriptorClaimed && b.descriptorOwners[reg.key] != reg {
		return ErrPeerSuperseded
	}
	if err := reg.replaceDescriptor(&b.registry.Descriptors, desc); err != nil {
		return err
	}
	return nil
}

// descriptorFamilyMatchesBinding reports whether the update's declared family
// is compatible with the family the peer bound to at hello.
//
// The bound key routes every slot, so this is a tamper guard rather than a
// routing decision: only an explicit claim of a *different known canonical*
// family is rejected. A ticket-less relay binds to an open ext.<ext>.<runtime>
// key while its descriptor still carries the inner canonical family (for
// example "traex"), so a non-canonical bound key is never compared as an
// equality. An unknown/omitted payload family degrades to the generic
// presentation and is accepted; the identity is forced to the binding.
func descriptorFamilyMatchesBinding(bound agentexec.Family, declared proto.DriverFamily) bool {
	boundCanonical := proto.ParseDriverFamily(string(bound))
	if !boundCanonical.Known() {
		return true
	}
	if !declared.Known() {
		return true
	}
	return string(boundCanonical) == string(declared)
}

// descriptorWireEmpty reports whether a descriptor carries no populated field.
// The event is a full snapshot, so an all-zero object is a malformed/empty
// update that must not replace the known-good descriptor.
func descriptorWireEmpty(w *proto.DriverDescriptorWire) bool {
	if w == nil {
		return true
	}
	return w.Version == 0 &&
		w.Family == "" && w.Protocol == "" && w.ExtID == "" && w.RuntimeID == "" &&
		w.DisplayName == "" && len(w.Aliases) == 0 && w.Icon == nil && w.Brand == nil &&
		len(w.SearchTerms) == 0 &&
		len(w.PermissionModes) == 0 && !w.RefusesStartPermissionModes &&
		len(w.ChatPermissionModes) == 0 && len(w.InboxPermissionModes) == 0 &&
		len(w.EffortLevels) == 0 && w.DefaultEffort == "" && !w.AllowAutoEffort &&
		w.ModeMapping == nil &&
		w.Uses == nil && w.Dispatch == nil && w.Runtime == nil && w.Behaviors == nil &&
		w.Takeover == nil && w.OriginAttestation == nil && !w.GuestIsolation &&
		w.Package == nil
}
