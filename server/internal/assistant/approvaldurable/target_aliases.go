package approvaldurable

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
)

// ErrInvalidTargetAlias is returned when a scoped target key or alias edge fails closed.
var ErrInvalidTargetAlias = db.ErrInvalidTargetAlias

// ErrTargetAliasStoreUnavailable is returned when the configured store does not persist target aliases.
var ErrTargetAliasStoreUnavailable = errors.New("outbound target alias store is unavailable")

const maxScopedTokenBytes = 256

type targetAliasStore interface {
	UpsertOutboundTargetAlias(ctx context.Context, edge db.OutboundTargetAlias) (connectorwire.AliasStatus, bool, error)
	ExpandOutboundTargetAliases(ctx context.Context, accountScope string, kind connectorwire.TargetKind, connector, target, thread string) ([]db.OutboundTargetAliasEndpoint, error)
}

type defaultAccountAliasStore interface {
	ExpandOutboundTargetAliasesForDefaultAccount(ctx context.Context, kind connectorwire.TargetKind, connector, target, thread string) ([]db.OutboundTargetAlias, error)
}

var (
	_ targetAliasStore         = (*db.DB)(nil)
	_ defaultAccountAliasStore = (*db.DB)(nil)
)

// TargetKey is the canonical scoped destination key (account_scope, target_kind, connector, target_id, thread_id).
// All fields are unexported to satisfy application-layer invariants.
type TargetKey struct {
	accountScope string
	kind         connectorwire.TargetKind
	connector    string
	target       string
	thread       string
}

// NewTargetKey constructs a trimmed TargetKey. Call Valid() to verify fail-closed scoping invariants.
func NewTargetKey(accountScope string, kind connectorwire.TargetKind, connector, target, thread string) TargetKey {
	return TargetKey{
		accountScope: strings.TrimSpace(accountScope),
		kind:         kind,
		connector:    strings.TrimSpace(connector),
		target:       strings.TrimSpace(target),
		thread:       strings.TrimSpace(thread),
	}
}

func (k TargetKey) AccountScope() string           { return k.accountScope }
func (k TargetKey) Kind() connectorwire.TargetKind { return k.kind }
func (k TargetKey) Connector() string              { return k.connector }
func (k TargetKey) Target() string                 { return k.target }
func (k TargetKey) Thread() string                 { return k.thread }
func (k TargetKey) IsThreadScoped() bool           { return k.thread != "" }

// ChatOnly returns a copy of k scoped at the chat level (empty thread).
func (k TargetKey) ChatOnly() TargetKey {
	k.thread = ""
	return k
}

// Valid reports whether k satisfies non-empty account_scope, closed target_kind,
// non-empty connector/target, and safe token character bounds.
func (k TargetKey) Valid() bool {
	if !k.kind.Valid() {
		return false
	}
	if !validScopedToken(k.accountScope) || !validScopedToken(k.connector) || !validScopedToken(k.target) {
		return false
	}
	if k.thread != "" && !validScopedToken(k.thread) {
		return false
	}
	return true
}

func validScopedToken(s string) bool {
	if s == "" || len(s) > maxScopedTokenBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 ||
			r == 0x061C || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return false
		}
	}
	return true
}

func compareTargetKey(a, b TargetKey) int {
	if c := cmp.Compare(a.connector, b.connector); c != 0 {
		return c
	}
	if c := cmp.Compare(a.target, b.target); c != 0 {
		return c
	}
	return cmp.Compare(a.thread, b.thread)
}

// TargetAliasEdge is a validated, canonically ordered (left < right) trusted target alias edge.
type TargetAliasEdge struct {
	accountScope string
	kind         connectorwire.TargetKind
	left         TargetKey
	right        TargetKey
	evidence     connectorwire.AliasEvidenceSource
}

// NewTargetAliasEdge validates all strict fail-closed invariants:
//   - both endpoints must be Valid() with identical non-empty AccountScope and identical valid TargetKind;
//   - thread isolation must hold: either both endpoints are chat-level or both are thread-level;
//   - endpoints must be distinct (no self-loop) and evidence must be a closed AliasEvidenceSource;
//   - left and right are deterministically ordered (left < right) so (A, B) and (B, A) share one canonical edge.
func NewTargetAliasEdge(left, right TargetKey, evidence connectorwire.AliasEvidenceSource) (TargetAliasEdge, error) {
	if !left.Valid() || !right.Valid() || !evidence.Valid() {
		return TargetAliasEdge{}, ErrInvalidTargetAlias
	}
	if left.accountScope != right.accountScope || left.kind != right.kind {
		return TargetAliasEdge{}, ErrInvalidTargetAlias
	}
	if left.IsThreadScoped() != right.IsThreadScoped() {
		return TargetAliasEdge{}, ErrInvalidTargetAlias
	}
	ord := compareTargetKey(left, right)
	if ord == 0 {
		return TargetAliasEdge{}, ErrInvalidTargetAlias
	}
	if ord > 0 {
		left, right = right, left
	}
	return TargetAliasEdge{
		accountScope: left.accountScope,
		kind:         left.kind,
		left:         left,
		right:        right,
		evidence:     evidence,
	}, nil
}

func (e TargetAliasEdge) AccountScope() string                              { return e.accountScope }
func (e TargetAliasEdge) Kind() connectorwire.TargetKind                    { return e.kind }
func (e TargetAliasEdge) Left() TargetKey                                   { return e.left }
func (e TargetAliasEdge) Right() TargetKey                                  { return e.right }
func (e TargetAliasEdge) EvidenceSource() connectorwire.AliasEvidenceSource { return e.evidence }

// RecordTargetAlias validates and durably upserts edge into outbound_target_aliases under conflict quarantine.
func (c *Component) RecordTargetAlias(ctx context.Context, edge TargetAliasEdge) (connectorwire.AliasStatus, bool, error) {
	canon, err := NewTargetAliasEdge(edge.left, edge.right, edge.evidence)
	if err != nil {
		return "", false, err
	}
	st, ok := c.host.Store().(targetAliasStore)
	if !ok {
		return "", false, ErrTargetAliasStoreUnavailable
	}
	return st.UpsertOutboundTargetAlias(ctx, db.OutboundTargetAlias{
		AccountScope: canon.accountScope,
		Kind:         canon.kind,
		Left: db.OutboundTargetAliasEndpoint{
			Connector: canon.left.connector,
			Target:    canon.left.target,
			Thread:    canon.left.thread,
		},
		Right: db.OutboundTargetAliasEndpoint{
			Connector: canon.right.connector,
			Target:    canon.right.target,
			Thread:    canon.right.thread,
		},
		EvidenceSource: canon.evidence,
	})
}

// ExpandTargetAliases returns target together with its direct active scoped peer aliases
// within the exact same (account_scope, target_kind, thread_id scope). Empty account_scope
// or invalid target_kind fails closed; a thread-scoped target never drops thread_id.
func (c *Component) ExpandTargetAliases(ctx context.Context, target TargetKey) ([]TargetKey, error) {
	if !target.Valid() {
		return nil, ErrInvalidTargetAlias
	}
	out := []TargetKey{target}
	st, ok := c.host.Store().(targetAliasStore)
	if !ok {
		return out, nil
	}
	peers, err := st.ExpandOutboundTargetAliases(ctx, target.accountScope, target.kind, target.connector, target.target, target.thread)
	if err != nil {
		return nil, err
	}
	for _, ep := range peers {
		peer := NewTargetKey(target.accountScope, target.kind, ep.Connector, ep.Target, ep.Thread)
		if !peer.Valid() || peer.IsThreadScoped() != target.IsThreadScoped() {
			continue
		}
		if !slices.Contains(out, peer) {
			out = append(out, peer)
		}
	}
	return out, nil
}

// ExpandTargetAliasesSymmetric expands target within its exact account_scope and, when
// target.AccountScope() == "default", also resolves corroborated active aliases from an
// unambiguous single non-default account scope touching (kind, connector, target, thread).
// If two or more distinct non-default accounts claim the same endpoint, expansion fails closed
// and returns only the exact-scope peers (never merging distinct accounts).
func (c *Component) ExpandTargetAliasesSymmetric(ctx context.Context, target TargetKey) ([]TargetKey, error) {
	out, err := c.ExpandTargetAliases(ctx, target)
	if err != nil {
		return nil, err
	}
	if target.accountScope != "default" {
		return out, nil
	}
	st, ok := c.host.Store().(defaultAccountAliasStore)
	if !ok {
		return out, nil
	}
	rows, err := st.ExpandOutboundTargetAliasesForDefaultAccount(ctx, target.kind, target.connector, target.target, target.thread)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		for _, ep := range [2]db.OutboundTargetAliasEndpoint{row.Left, row.Right} {
			peer := NewTargetKey(row.AccountScope, row.Kind, ep.Connector, ep.Target, ep.Thread)
			if !peer.Valid() || peer.IsThreadScoped() != target.IsThreadScoped() {
				continue
			}
			if !slices.Contains(out, peer) {
				out = append(out, peer)
			}
		}
	}
	return out, nil
}

// ResolveChatPeers expands a chat-level TargetKey (thread_id must be empty) to its direct active peers.
func (c *Component) ResolveChatPeers(ctx context.Context, chatKey TargetKey) ([]TargetKey, error) {
	if !chatKey.Valid() || chatKey.IsThreadScoped() {
		return nil, ErrInvalidTargetAlias
	}
	return c.ExpandTargetAliases(ctx, chatKey)
}
