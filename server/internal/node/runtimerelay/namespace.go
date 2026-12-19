package runtimerelay

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// NamespacePrefix prefixes runtime ids that reach the host through a relay but
// cannot prove a signed ticket. It keeps an untrusted extension runtime from
// occupying a built-in family identity. The separator is a dot so the result
// stays inside the runtime id grammar (no ":" or "/" characters).
const NamespacePrefix = "ext."

// maxRuntimeIDLength is the exact protocol bound runtimeIDRe enforces
// ("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$": at most 128 characters total).
const maxRuntimeIDLength = 128

// namespaceHashLength is the short deterministic hash appended when a
// namespaced id has to be truncated. 16 hex chars (64 bits) distinguish the
// unbounded original pairs the truncation collapses.
const namespaceHashLength = 16

// runtimeIDPattern is the package-local mirror of the node runtime id grammar.
// The host re-checks the resolved id with its own runtimeIDRe; this copy lets
// the namespace builder prove its output is already legal.
var runtimeIDPattern = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// reservedFamilies are the canonical identities only a verified ticket (or a
// direct, lineage-checked built-in runtime) may claim. The set is the closed
// built-in agent family vocabulary the design names.
var reservedFamilies = map[string]bool{
	"claude": true,
	"codex":  true,
	"agy":    true,
	"traex":  true,
}

// IsReservedFamily reports whether runtimeID is one of the built-in canonical
// family identities (case-insensitive, separator-tolerant).
func IsReservedFamily(runtimeID string) bool {
	return reservedFamilies[normalizeFamily(runtimeID)]
}

// normalizeFamily folds case and the separators families vary on.
func normalizeFamily(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	var b strings.Builder
	for _, r := range id {
		switch r {
		case '_', '-', '.', ' ':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanitizeNamespaceSegment maps every character outside the runtime id body
// alphabet to "-". The result is pure ASCII because any non-ASCII rune is one
// replacement rune, so byte length equals the regex's rune count.
func sanitizeNamespaceSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// NamespacedRuntime returns the safe identity for an unverified relay runtime:
// ext.<sanitized-extension-id>.<sanitized-runtime-id>. Every illegal character
// becomes "-"; an over-long pair is deterministically truncated and suffixed
// with a hash of the original inputs so the result stays within 128 characters
// and distinct long inputs do not collapse. The leading "ext." segment means
// the result can never equal a reserved built-in family.
func NamespacedRuntime(extID, runtimeID string) string {
	extID = strings.TrimSpace(extID)
	runtimeID = strings.TrimSpace(runtimeID)
	if runtimeID == "" {
		runtimeID = extID
	}
	extPart := sanitizeNamespaceSegment(extID)
	runtimePart := sanitizeNamespaceSegment(runtimeID)

	candidate := NamespacePrefix + extPart + "." + runtimePart
	if len(candidate) <= maxRuntimeIDLength && runtimeIDPattern.MatchString(candidate) {
		return candidate
	}

	// Over-long (or otherwise unrepresentable): keep a bounded, readable prefix
	// of each segment and append a deterministic hash of the originals.
	sum := sha256.Sum256([]byte(extID + "\x00" + runtimeID))
	hash := hex.EncodeToString(sum[:])[:namespaceHashLength]
	// Fixed cost: "ext." (4) + the "." between segments (1) + the "-" before the
	// hash (1) + hash. The remaining budget is shared by the two segments.
	segmentBudget := maxRuntimeIDLength - len(NamespacePrefix) - 1 - 1 - namespaceHashLength
	if segmentBudget < 4 {
		segmentBudget = 4
	}
	half := segmentBudget / 2
	if half < 1 {
		half = 1
	}
	extPart = truncateSegment(extPart, half)
	runtimePart = truncateSegment(runtimePart, segmentBudget-len(extPart))
	out := NamespacePrefix + extPart + "." + runtimePart + "-" + hash
	if len(out) > maxRuntimeIDLength || !runtimeIDPattern.MatchString(out) {
		// Defensive floor: the arithmetic above always fits, but never return an
		// id the host would reject. A pure hashed id is still grammar-legal.
		fallback := NamespacePrefix + hash
		if len(fallback) > maxRuntimeIDLength {
			fallback = fallback[:maxRuntimeIDLength]
		}
		return fallback
	}
	return out
}

// truncateSegment keeps at most max bytes of s (s is ASCII after sanitization).
func truncateSegment(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// Identity is the resolved hello identity after the ticket policy is applied.
// Its fields are unexported with read accessors; construction goes through
// ResolveIdentity so the namespace policy cannot be bypassed.
type Identity struct {
	runtimeID  string
	extID      string
	authorized bool
}

// RuntimeID is the id the host should register: the declared canonical id for a
// verified ticket, otherwise the ext-namespaced id.
func (i Identity) RuntimeID() string { return i.runtimeID }

// ExtID is the ticket's bound extension, empty for an unverified hello.
func (i Identity) ExtID() string { return i.extID }

// Authorized is true only when a valid ticket matched the active grant.
func (i Identity) Authorized() bool { return i.authorized }

// ResolveIdentity applies the w7-f3 identity rule to one relay hello.
//
//   - A valid ticket allows the declared runtime id to participate as a
//     canonical family.
//   - A ticket that was presented but fails verification (forged, expired or
//     wrong grant) is rejected fail closed rather than silently downgraded.
//   - No ticket at all degrades to the ext namespace. The forced
//     "ext.<ext-id>.<runtime>" prefix means even a declared reserved name such
//     as "claude" can never occupy the built-in identity; it becomes
//     "ext.<ext-id>.claude" and cannot win built-in arbitration.
func ResolveIdentity(extID, declaredRuntime string, ticket Claims, ticketPresent, ticketValid bool) (Identity, error) {
	if ticketPresent && !ticketValid {
		return Identity{}, fmt.Errorf("%w: relay ticket was presented but is invalid", ErrTicket)
	}
	if ticketPresent && ticketValid {
		if declaredRuntime == "" {
			declaredRuntime = ticket.ExtID()
		}
		return Identity{runtimeID: declaredRuntime, extID: ticket.ExtID(), authorized: true}, nil
	}
	if extID == "" {
		return Identity{}, fmt.Errorf("%w: cannot namespace a relay runtime without an extension id", ErrTicket)
	}
	return Identity{runtimeID: NamespacedRuntime(extID, declaredRuntime), extID: extID, authorized: false}, nil
}

// ResolveHello applies the w7-f3 identity policy to one runtime.hello and
// returns the runtime id the host should register.
//
// relayExt is the trusted extension id the node's relay upstream attributes to
// the connection; it is "" for a direct built-in/daemon/in-process-bridge
// connection. A presented ticket is verified against the active grant and is
// fail-closed: a forged/expired/stale ticket returns an error. A valid ticket
// for the same extension lets the declared canonical id through. A ticket-less
// relay connection is forced under ext.<ext-id>.<runtime>, so it can never
// occupy a reserved built-in family. A ticket-less direct connection keeps its
// declared id (the built-in runtimes and bridges).
func ResolveHello(relayExt, declaredRuntime, ticket string) (string, error) {
	return resolveHello(DefaultAuthority, relayExt, declaredRuntime, ticket)
}

func resolveHello(a *Authority, relayExt, declaredRuntime, ticket string) (string, error) {
	if ticket != "" {
		claims, err := a.Verify(ticket)
		if err != nil {
			return "", err
		}
		if relayExt != "" && claims.ExtID() != relayExt {
			return "", fmt.Errorf("%w: ticket extension %q does not match relay %q", ErrTicket, claims.ExtID(), relayExt)
		}
		if strings.TrimSpace(declaredRuntime) == "" {
			return claims.ExtID(), nil
		}
		return declaredRuntime, nil
	}
	if relayExt == "" {
		return declaredRuntime, nil
	}
	return NamespacedRuntime(relayExt, declaredRuntime), nil
}
