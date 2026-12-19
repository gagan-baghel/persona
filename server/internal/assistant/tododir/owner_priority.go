package tododir

import (
	"errors"
	"strings"
)

var (
	// ErrOwnerProvenanceForbidden is returned when a non-owner caller attempts to set or spoof
	// hub-verified owner_requested provenance or owner_priority_override flags.
	ErrOwnerProvenanceForbidden = errors.New("only the owner can manage owner-request priority metadata")
	// ErrOwnerProvenanceImmutable is returned when a PATCH attempts to alter hub-verified owner_requested provenance.
	ErrOwnerProvenanceImmutable = errors.New("owner_requested provenance is set by the hub at creation time and cannot be forged")
)

// PriorityDemoted reports whether an explicit priority value represents an owner demotion to normal ("") or low.
func PriorityDemoted(priority string) bool {
	switch strings.ToLower(strings.TrimSpace(priority)) {
	case "", "normal", "low":
		return true
	default:
		return false
	}
}

// CreateOwnerProvenance resolves hub-verified owner_requested and owner_priority_override on HTTP todo creation.
// Non-owner callers (e.g., extensions) cannot claim owner_requested or owner_priority_override; attempting to set
// them returns ErrOwnerProvenanceForbidden. Authenticated owner callers always record owner_requested=true; if the
// owner explicitly creates the to-do with "low" priority, owner_priority_override is set to true so the system never
// auto-elevates it.
func CreateOwnerProvenance(isOwner bool, rawOwnerReq, rawOverride *bool, normalizedPriority string) (ownerReq, override bool, err error) {
	if !isOwner {
		if (rawOwnerReq != nil && *rawOwnerReq) || rawOverride != nil {
			return false, false, ErrOwnerProvenanceForbidden
		}
		return false, false, nil
	}
	ownerReq = true
	if rawOverride != nil {
		override = *rawOverride
	} else if strings.EqualFold(strings.TrimSpace(normalizedPriority), "low") {
		override = true
	}
	return ownerReq, override, nil
}

// EditOwnerOverride resolves owner_priority_override on HTTP todo PATCH while rejecting spoofing attempts.
// Non-owner callers cannot set owner_requested or owner_priority_override. When the owner explicitly lowers priority
// to normal ("") or low on an owner-requested to-do, owner_priority_override is recorded as true so the system never
// re-elevates it.
func EditOwnerOverride(isOwner, curOwnerReq bool, rawOwnerReq, rawOverride *bool, newPriority *string) (*bool, error) {
	if !isOwner {
		if (rawOwnerReq != nil && (*rawOwnerReq || *rawOwnerReq != curOwnerReq)) || rawOverride != nil {
			return nil, ErrOwnerProvenanceForbidden
		}
		return nil, nil
	}
	if rawOwnerReq != nil && *rawOwnerReq != curOwnerReq {
		return nil, ErrOwnerProvenanceImmutable
	}
	if rawOverride != nil {
		v := *rawOverride
		return &v, nil
	}
	if curOwnerReq && newPriority != nil && PriorityDemoted(*newPriority) {
		v := true
		return &v, nil
	}
	return nil, nil
}
