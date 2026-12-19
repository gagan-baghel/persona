package db

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

// ErrInvalidTargetAlias is returned when a target alias edge or lookup fails closed
// because required scoping, kind, thread-isolation, or canonical ordering invariants do not hold.
var ErrInvalidTargetAlias = errors.New("invalid outbound target alias")

const (
	aliasMaxTokenBytes = 256
	aliasConflictNote  = "conflicting_peer_mapping"
)

// OutboundTargetAliasEndpoint identifies one connector-scoped destination within
// an (AccountScope, TargetKind) namespace. Thread is empty for chat-level aliases
// and non-empty for thread-level aliases.
type OutboundTargetAliasEndpoint struct {
	Connector string
	Target    string
	Thread    string
}

// OutboundTargetAlias is one canonical, scoped cross-connector alias edge persisted
// in outbound_target_aliases.
type OutboundTargetAlias struct {
	AccountScope   string
	Kind           connectorwire.TargetKind
	Left           OutboundTargetAliasEndpoint
	Right          OutboundTargetAliasEndpoint
	Status         connectorwire.AliasStatus
	EvidenceSource connectorwire.AliasEvidenceSource
	FirstSeenAt    time.Time
	LastVerifiedAt time.Time
	ConflictReason string
}

func cleanAliasToken(raw string) (string, bool) {
	val := strings.TrimSpace(raw)
	if val == "" || len(val) > aliasMaxTokenBytes || !utf8.ValidString(val) {
		return "", false
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 || isUnsafeSentAsUserBidi(r) {
			return "", false
		}
	}
	return val, true
}

func cleanOptionalAliasToken(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", true
	}
	return cleanAliasToken(raw)
}

func compareAliasEndpoint(a, b OutboundTargetAliasEndpoint) int {
	if c := cmp.Compare(a.Connector, b.Connector); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Target, b.Target); c != 0 {
		return c
	}
	return cmp.Compare(a.Thread, b.Thread)
}

// CanonicalizeOutboundTargetAlias validates all strict fail-closed invariants on edge
// and orders Left < Right deterministically so (A, B) and (B, A) share one primary key.
func CanonicalizeOutboundTargetAlias(edge OutboundTargetAlias) (OutboundTargetAlias, error) {
	acct, ok := cleanAliasToken(edge.AccountScope)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	if !edge.Kind.Valid() || !edge.EvidenceSource.Valid() {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	lc, ok := cleanAliasToken(edge.Left.Connector)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	lt, ok := cleanAliasToken(edge.Left.Target)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	lth, ok := cleanOptionalAliasToken(edge.Left.Thread)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	rc, ok := cleanAliasToken(edge.Right.Connector)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	rt, ok := cleanAliasToken(edge.Right.Target)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	rth, ok := cleanOptionalAliasToken(edge.Right.Thread)
	if !ok {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	// Strict thread isolation: chat-level requires both empty; thread-level requires both non-empty.
	if (lth == "") != (rth == "") {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	left := OutboundTargetAliasEndpoint{Connector: lc, Target: lt, Thread: lth}
	right := OutboundTargetAliasEndpoint{Connector: rc, Target: rt, Thread: rth}
	ord := compareAliasEndpoint(left, right)
	if ord == 0 {
		return OutboundTargetAlias{}, ErrInvalidTargetAlias
	}
	if ord > 0 {
		left, right = right, left
	}
	return OutboundTargetAlias{
		AccountScope:   acct,
		Kind:           edge.Kind,
		Left:           left,
		Right:          right,
		Status:         connectorwire.AliasStatusActive,
		EvidenceSource: edge.EvidenceSource,
	}, nil
}

func aliasEndpointLockKey(acct string, kind connectorwire.TargetKind, ep OutboundTargetAliasEndpoint) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("outbound_target_alias\x00"))
	_, _ = h.Write([]byte(acct))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(ep.Connector))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(ep.Target))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(ep.Thread))
	return int64(h.Sum64())
}

// UpsertOutboundTargetAlias durably records a verified cross-connector target alias edge
// under strict conflict quarantine. If either endpoint already maps to a different target
// or thread in the peer connector within the same (account_scope, target_kind), both the
// conflicting existing edge(s) and the incoming edge are quarantined as 'conflicted' so
// transitive cliques can never form.
func (d *DB) UpsertOutboundTargetAlias(ctx context.Context, edge OutboundTargetAlias) (status connectorwire.AliasStatus, conflicted bool, err error) {
	canon, err := CanonicalizeOutboundTargetAlias(edge)
	if err != nil {
		return "", false, err
	}
	now := time.Now().UTC()

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Acquire deterministic sorted advisory locks on both endpoints to guarantee deadlock-free
	// serialization of conflict detection across concurrent upserts.
	lockA := aliasEndpointLockKey(canon.AccountScope, canon.Kind, canon.Left)
	lockB := aliasEndpointLockKey(canon.AccountScope, canon.Kind, canon.Right)
	if lockA > lockB {
		lockA, lockB = lockB, lockA
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockA); err != nil {
		return "", false, err
	}
	if lockB != lockA {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockB); err != nil {
			return "", false, err
		}
	}

	// Check whether the exact canonical PK already exists.
	var existingStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM outbound_target_aliases
		WHERE account_scope = $1 AND target_kind = $2
		  AND left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5
		  AND right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8`,
		canon.AccountScope, string(canon.Kind),
		canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
		canon.Right.Connector, canon.Right.Target, canon.Right.Thread,
	).Scan(&existingStatus)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if exists && existingStatus == string(connectorwire.AliasStatusConflicted) {
		// Never resurrect a previously quarantined conflict.
		if _, err := tx.Exec(ctx, `UPDATE outbound_target_aliases
			SET last_verified_at = $9
			WHERE account_scope = $1 AND target_kind = $2
			  AND left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5
			  AND right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8`,
			canon.AccountScope, string(canon.Kind),
			canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
			canon.Right.Connector, canon.Right.Target, canon.Right.Thread, now,
		); err != nil {
			return "", false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", false, err
		}
		return connectorwire.AliasStatusConflicted, true, nil
	}

	// Detect any existing mapping for Left in Right.Connector pointing elsewhere,
	// or for Right in Left.Connector pointing elsewhere (same account_scope + target_kind).
	var conflictCount int
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM outbound_target_aliases
		WHERE account_scope = $1 AND target_kind = $2
		  AND NOT (
		      left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5
		      AND right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8
		  )
		  AND (
		      (left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5 AND right_connector = $6)
		      OR (right_connector = $3 AND right_target_id = $4 AND right_thread_id = $5 AND left_connector = $6)
		      OR (left_connector = $6 AND left_target_id = $7 AND left_thread_id = $8 AND right_connector = $3)
		      OR (right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8 AND left_connector = $3)
		  )`,
		canon.AccountScope, string(canon.Kind),
		canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
		canon.Right.Connector, canon.Right.Target, canon.Right.Thread,
	).Scan(&conflictCount)
	if err != nil {
		return "", false, err
	}

	if conflictCount > 0 {
		// Quarantine all conflicting sibling edges so active lookups return neither side.
		if _, err := tx.Exec(ctx, `UPDATE outbound_target_aliases
			SET status = 'conflicted',
				conflict_reason = CASE WHEN conflict_reason = '' THEN $9 ELSE conflict_reason END,
				last_verified_at = $10
			WHERE account_scope = $1 AND target_kind = $2
			  AND (
			      (left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5 AND right_connector = $6)
			      OR (right_connector = $3 AND right_target_id = $4 AND right_thread_id = $5 AND left_connector = $6)
			      OR (left_connector = $6 AND left_target_id = $7 AND left_thread_id = $8 AND right_connector = $3)
			      OR (right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8 AND left_connector = $3)
			  )`,
			canon.AccountScope, string(canon.Kind),
			canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
			canon.Right.Connector, canon.Right.Target, canon.Right.Thread,
			aliasConflictNote, now,
		); err != nil {
			return "", false, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO outbound_target_aliases (
				account_scope, target_kind,
				left_connector, left_target_id, left_thread_id,
				right_connector, right_target_id, right_thread_id,
				status, evidence_source, first_seen_at, last_verified_at, conflict_reason
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'conflicted', $9, $10, $10, $11)
			ON CONFLICT (account_scope, target_kind, left_connector, left_target_id, left_thread_id, right_connector, right_target_id, right_thread_id)
			DO UPDATE SET status = 'conflicted',
				last_verified_at = EXCLUDED.last_verified_at,
				conflict_reason = CASE WHEN outbound_target_aliases.conflict_reason = '' THEN EXCLUDED.conflict_reason ELSE outbound_target_aliases.conflict_reason END`,
			canon.AccountScope, string(canon.Kind),
			canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
			canon.Right.Connector, canon.Right.Target, canon.Right.Thread,
			string(canon.EvidenceSource), now, aliasConflictNote,
		); err != nil {
			return "", false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", false, err
		}
		return connectorwire.AliasStatusConflicted, true, nil
	}

	if exists {
		if _, err := tx.Exec(ctx, `UPDATE outbound_target_aliases
			SET last_verified_at = $9
			WHERE account_scope = $1 AND target_kind = $2
			  AND left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5
			  AND right_connector = $6 AND right_target_id = $7 AND right_thread_id = $8`,
			canon.AccountScope, string(canon.Kind),
			canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
			canon.Right.Connector, canon.Right.Target, canon.Right.Thread, now,
		); err != nil {
			return "", false, err
		}
	} else {
		if _, err := tx.Exec(ctx, `INSERT INTO outbound_target_aliases (
				account_scope, target_kind,
				left_connector, left_target_id, left_thread_id,
				right_connector, right_target_id, right_thread_id,
				status, evidence_source, first_seen_at, last_verified_at, conflict_reason
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'active', $9, $10, $10, '')`,
			canon.AccountScope, string(canon.Kind),
			canon.Left.Connector, canon.Left.Target, canon.Left.Thread,
			canon.Right.Connector, canon.Right.Target, canon.Right.Thread,
			string(canon.EvidenceSource), now,
		); err != nil {
			return "", false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	return connectorwire.AliasStatusActive, false, nil
}

// ExpandOutboundTargetAliases returns the direct 1-hop active peer endpoints matching
// (accountScope, kind, connector, target, thread). It fails closed on empty accountScope,
// invalid kind, or empty connector/target, never drops thread on thread-scoped queries,
// and never returns conflicted edges or transitive cliques.
func (d *DB) ExpandOutboundTargetAliases(
	ctx context.Context,
	accountScope string,
	kind connectorwire.TargetKind,
	connector, target, thread string,
) ([]OutboundTargetAliasEndpoint, error) {
	acct, ok := cleanAliasToken(accountScope)
	if !ok || !kind.Valid() {
		return nil, ErrInvalidTargetAlias
	}
	conn, ok := cleanAliasToken(connector)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	tgt, ok := cleanAliasToken(target)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	th, ok := cleanOptionalAliasToken(thread)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	rows, err := d.pool.Query(ctx, `
		SELECT right_connector, right_target_id, right_thread_id
		FROM outbound_target_aliases
		WHERE account_scope = $1 AND target_kind = $2 AND status = 'active'
		  AND left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5
		UNION ALL
		SELECT left_connector, left_target_id, left_thread_id
		FROM outbound_target_aliases
		WHERE account_scope = $1 AND target_kind = $2 AND status = 'active'
		  AND right_connector = $3 AND right_target_id = $4 AND right_thread_id = $5`,
		acct, string(kind), conn, tgt, th,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var peers []OutboundTargetAliasEndpoint
	for rows.Next() {
		var ep OutboundTargetAliasEndpoint
		if err := rows.Scan(&ep.Connector, &ep.Target, &ep.Thread); err != nil {
			return nil, err
		}
		peers = append(peers, ep)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(peers, compareAliasEndpoint)
	return slices.Compact(peers), nil
}

// ExpandOutboundTargetAliasesForDefaultAccount looks up active 1-hop alias edges touching
// (kind, connector, target, thread) when the caller starts from a single-account ("default")
// connector. It fails closed (returns nil, nil) whenever more than one distinct non-"default"
// account_scope claims the same endpoint so distinct accounts can never cross-leak.
func (d *DB) ExpandOutboundTargetAliasesForDefaultAccount(
	ctx context.Context,
	kind connectorwire.TargetKind,
	connector, target, thread string,
) ([]OutboundTargetAlias, error) {
	if !kind.Valid() {
		return nil, ErrInvalidTargetAlias
	}
	conn, ok := cleanAliasToken(connector)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	tgt, ok := cleanAliasToken(target)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	th, ok := cleanOptionalAliasToken(thread)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	rows, err := d.pool.Query(ctx, `
		SELECT account_scope, target_kind,
		       left_connector, left_target_id, left_thread_id,
		       right_connector, right_target_id, right_thread_id,
		       status, evidence_source, first_seen_at, last_verified_at, conflict_reason
		FROM outbound_target_aliases
		WHERE target_kind = $1 AND status = 'active'
		  AND (
		      (left_connector = $2 AND left_target_id = $3 AND left_thread_id = $4)
		      OR (right_connector = $2 AND right_target_id = $3 AND right_thread_id = $4)
		  )
		ORDER BY account_scope, left_connector, left_target_id, left_thread_id, right_connector, right_target_id, right_thread_id`,
		string(kind), conn, tgt, th,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboundTargetAlias
	nonDefaultAcct := ""
	for rows.Next() {
		var row OutboundTargetAlias
		var k, st, ev string
		if err := rows.Scan(
			&row.AccountScope, &k,
			&row.Left.Connector, &row.Left.Target, &row.Left.Thread,
			&row.Right.Connector, &row.Right.Target, &row.Right.Thread,
			&st, &ev, &row.FirstSeenAt, &row.LastVerifiedAt, &row.ConflictReason,
		); err != nil {
			return nil, err
		}
		row.Kind = connectorwire.TargetKind(k)
		row.Status = connectorwire.AliasStatus(st)
		row.EvidenceSource = connectorwire.AliasEvidenceSource(ev)
		if row.AccountScope != "" && row.AccountScope != "default" {
			if nonDefaultAcct != "" && nonDefaultAcct != row.AccountScope {
				// Fail closed: multiple distinct non-default accounts claim this endpoint.
				return nil, nil
			}
			nonDefaultAcct = row.AccountScope
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListOutboundTargetAliases returns all alias rows (active and conflicted) touching
// the given scoped endpoint for diagnostics and verification.
func (d *DB) ListOutboundTargetAliases(
	ctx context.Context,
	accountScope string,
	kind connectorwire.TargetKind,
	connector, target, thread string,
) ([]OutboundTargetAlias, error) {
	acct, ok := cleanAliasToken(accountScope)
	if !ok || !kind.Valid() {
		return nil, ErrInvalidTargetAlias
	}
	conn, ok := cleanAliasToken(connector)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	tgt, ok := cleanAliasToken(target)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	th, ok := cleanOptionalAliasToken(thread)
	if !ok {
		return nil, ErrInvalidTargetAlias
	}
	rows, err := d.pool.Query(ctx, `
		SELECT account_scope, target_kind,
		       left_connector, left_target_id, left_thread_id,
		       right_connector, right_target_id, right_thread_id,
		       status, evidence_source, first_seen_at, last_verified_at, conflict_reason
		FROM outbound_target_aliases
		WHERE account_scope = $1 AND target_kind = $2
		  AND (
		      (left_connector = $3 AND left_target_id = $4 AND left_thread_id = $5)
		      OR (right_connector = $3 AND right_target_id = $4 AND right_thread_id = $5)
		  )
		ORDER BY left_connector, left_target_id, left_thread_id, right_connector, right_target_id, right_thread_id`,
		acct, string(kind), conn, tgt, th,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboundTargetAlias
	for rows.Next() {
		var row OutboundTargetAlias
		var k, st, ev string
		if err := rows.Scan(
			&row.AccountScope, &k,
			&row.Left.Connector, &row.Left.Target, &row.Left.Thread,
			&row.Right.Connector, &row.Right.Target, &row.Right.Thread,
			&st, &ev, &row.FirstSeenAt, &row.LastVerifiedAt, &row.ConflictReason,
		); err != nil {
			return nil, err
		}
		row.Kind = connectorwire.TargetKind(k)
		row.Status = connectorwire.AliasStatus(st)
		row.EvidenceSource = connectorwire.AliasEvidenceSource(ev)
		out = append(out, row)
	}
	return out, rows.Err()
}
