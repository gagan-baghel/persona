package supervisionstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	s "github.com/nwverse/persona/server/internal/assistant/supervisors"
	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisorsadapt"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/i18n"
)

type repository interface {
	Transaction(context.Context, func(pgx.Tx) error) error
	Tracks(context.Context) ([]db.Track, error)
}

type Directory struct {
	repo             repository
	cache            *Cache
	leaders          []string
	tracks           func(context.Context, func(string, string, string))
	changed          func(context.Context, []string, []string)
	main, background string
	restricted       func(context.Context, string) bool
}

func Persistent(store any) bool { _, ok := store.(repository); return ok }

func Open(store any, main, background string, restricted func(context.Context, string) bool) Directory {
	repo, _ := store.(repository)
	return Directory{repo: repo, main: main, background: background, restricted: restricted, cache: new(Cache)}
}

func conversation(raw string) s.SeatConversationID {
	id, failure := outcome.Unpack(supervisorsadapt.Conversation(raw))
	if failure != nil {
		// An absent assignment has no place in the chain and grants no authority.
		var absent s.SeatConversationID
		return absent
	}
	return id
}

func (d Directory) role(id string, v Record) s.Role {
	var active opt.Option[s.Seat]
	if seat, f := outcome.Unpack(supervisorsadapt.Restore(supervisorsadapt.Record(v))); f == nil {
		active = opt.Some(seat)
	}
	return s.RoleOf(conversation(id), conversation(d.main), conversation(d.background), active)
}

func (d Directory) SupervisionRoleOf(ctx context.Context, id string) supervisionrole.Role {
	snap, _ := d.read(ctx)
	v := snap.byID[id]
	switch d.role(id, v) {
	case s.RoleMain():
		return supervisionrole.RoleMain()
	case s.RoleLeader():
		return supervisionrole.RoleLeader()
	case s.RoleBackground():
		return supervisionrole.RoleBackground()
	default:
		return supervisionrole.RoleSide()
	}
}

func (d Directory) SupervisionChainAbove(ctx context.Context, id, slug string) []string {
	snap, _ := d.read(ctx)
	v, lead := snap.byID[id], snap.bySpace[slug]
	var p []string
	chain := s.EscalationChain(d.role(id, v), conversation(id), conversation(lead.ID), conversation(d.main))
	for _, hop := range supervisorsadapt.StoreChain(chain) {
		p = append(p, hop.ID)
	}
	return p
}

type Target struct {
	space, origin, supervisor string
	privacyBlocked            bool
}

func NewTarget(space, origin, supervisor string) Target {
	return Target{space: space, origin: origin, supervisor: supervisor}
}

func (t Target) WithPrivacyBlocked() Target {
	t.privacyBlocked = true
	return t
}

func (d Directory) CanGovern(ctx context.Context, id string, t Target) bool {
	if t.privacyBlocked {
		return false
	}
	snap, _ := d.read(ctx)
	v := snap.byID[id]
	home, f := outcome.Unpack(supervisorsadapt.Jurisdiction(v.Space))
	space, g := outcome.Unpack(supervisorsadapt.Jurisdiction(t.space))
	return f == nil && g == nil && d.role(id, v).CanGovern(conversation(id), home, s.NewTarget(space, conversation(t.origin), conversation(t.supervisor)))
}

var ErrAssignment = i18n.Err("assistant-supervisors.invalid")

func lockProjection(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT assistant_lock_supervisors()`)
	return err
}

// Lock in the same key order as settings CAS. Use a separate statement
// from validation so READ COMMITTED sees writers that finished during the wait.
func lockCandidates(ctx context.Context, tx pgx.Tx) error {
	for _, key := range []string{"assistant.archived", db.ConversationDeletionsKey, "assistant.external_agent_origins", "assistant.guests", "assistant.origins"} {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('assistant_supervisor_candidate:' || $1::text))`, key); err != nil {
			return err
		}
	}
	return nil
}

func (d Directory) validate(ctx context.Context, tx pgx.Tx, slug, id string) error {
	if id == "" {
		return nil
	}
	seat, f := outcome.Unpack(supervisorsadapt.Restore(supervisorsadapt.Record{ID: id, Scope: "space", Space: slug}))
	if f != nil {
		return ErrAssignment
	}
	var space, origin string
	var blocked bool
	err := tx.QueryRow(ctx, `WITH registrations AS MATERIALIZED (
 SELECT space FROM assistant_conversation_spaces WHERE session_id=$1 FOR SHARE
 ), profile AS (SELECT value FROM settings WHERE key='assistant')
 SELECT coalesce((SELECT min(nullif(space,'')) FROM registrations),''),
 coalesce((SELECT value->($1::text)->>'origin' FROM settings WHERE key='assistant.origins'),''),
 EXISTS(SELECT FROM profile WHERE value->>'main'=$1 OR value->>'background_supervisor'=$1)
 OR EXISTS(SELECT FROM settings WHERE key IN ('assistant.archived','assistant.guests') AND nullif(value->($1::text),'null'::jsonb) IS NOT NULL)
 OR EXISTS(SELECT FROM settings s CROSS JOIN LATERAL jsonb_each(s.value) e
           WHERE s.key='assistant.external_agent_origins' AND (e.value->>'session_id'=$1 OR e.key=$1))
 OR EXISTS(SELECT FROM todo_agents a JOIN todos t ON t.id=a.todo_id WHERE a.session_id=$1 AND a.released_at IS NULL AND t.done_at IS NULL)
 OR EXISTS(SELECT FROM settings CROSS JOIN LATERAL jsonb_each(settings.value) e WHERE settings.key=$2 AND e.value->>'session_id'=$1)`, id, db.ConversationDeletionsKey).Scan(&space, &origin, &blocked)
	if err != nil {
		return err
	}
	home, h := outcome.Unpack(supervisorsadapt.Jurisdiction(space))
	if blocked || RestrictedOrigin(origin) || h != nil || !s.ValidateAssign(seat, d.role(id, Record{}), home).IsOk() {
		return ErrAssignment
	}
	return nil
}

func RestrictedOrigin(origin string) bool {
	switch origin {
	case "inbox", "meeting", "weekly_review", "channel", "lark_agent", "extension", "aside", "settings_assist", "subagent", "task", "spawned":
		return true
	}
	return false
}

// EndSpaceSupervisorTx uses the track writer's transaction. Its caller invalidates the cache after commit.
func EndSpaceSupervisorTx(ctx context.Context, tx pgx.Tx, slug string) error {
	_, err := tx.Exec(ctx, `UPDATE assistant_supervisors SET ended_at=now(),updated_at=now(),end_reason='space change'
 WHERE scope='space' AND space_slug=$1 AND ended_at IS NULL`, slug)
	return err
}

func (d Directory) committed(ctx context.Context, old, next string) {
	if old != "" && old != next {
		d.cache.Forget(old)
	} else {
		d.cache.Invalidate()
	}
	if d.changed != nil && old != next {
		var before, after []string
		if old != "" {
			before = []string{old}
		}
		if next != "" {
			after = []string{next}
		}
		notify := context.WithoutCancel(ctx)
		if deadline, ok := ctx.Deadline(); ok {
			bounded, cancel := context.WithDeadline(notify, deadline)
			defer cancel()
			notify = bounded
		}
		d.changed(notify, before, after)
	}
}

// ReconcileSpaces retries cleanup after interrupted archive and delete requests.
// Compare durable registrations, never an incomplete node inventory.
func (d Directory) ReconcileSpaces(ctx context.Context) error {
	if d.repo == nil {
		return nil
	}
	var stale []string
	err := d.repo.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT conversation_id FROM assistant_supervisors s WHERE scope='space' AND ended_at IS NULL AND (`+invalidSpaceSeat+`)`, db.ConversationDeletionsKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			stale = append(stale, id)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, id := range stale {
		if err := d.EndSpaceConversation(ctx, id, "detached"); err != nil {
			return err
		}
	}
	return nil
}

const invalidSpaceSeat = `NOT EXISTS(SELECT FROM assistant_conversation_spaces c WHERE c.session_id=s.conversation_id AND c.space=s.space_slug)
 OR EXISTS(SELECT FROM settings WHERE key='assistant.archived' AND nullif(value->s.conversation_id,'null'::jsonb) IS NOT NULL)
 OR EXISTS(SELECT FROM jsonb_each((SELECT value FROM settings WHERE key=$1)) e WHERE e.value->>'session_id'=s.conversation_id)`

// EndSpaceConversation cannot revoke a direction that has since claimed the same ID.
func (d Directory) EndSpaceConversation(ctx context.Context, id, reason string) error {
	if d.repo == nil {
		return nil
	}
	return d.endSupervisor(ctx, id, reason, true)
}
func (d Directory) EndSupervisor(ctx context.Context, id, reason string) error {
	return d.endSupervisor(ctx, id, reason, false)
}
func (d Directory) endSupervisor(ctx context.Context, id, reason string, spaceOnly bool) error {
	if d.repo == nil {
		return i18n.Err("http-status.unavailable")
	}
	var ended bool
	err := d.repo.Transaction(ctx, func(tx pgx.Tx) error {
		if err := lockProjection(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE assistant_supervisors s SET ended_at=now(),updated_at=now(),end_reason=$3
 WHERE conversation_id=$2 AND ended_at IS NULL AND (NOT $4::boolean OR (scope='space' AND (`+invalidSpaceSeat+`)))`, db.ConversationDeletionsKey, id, reason, spaceOnly)
		ended = tag.RowsAffected() > 0
		return err
	})
	if err == nil && ended {
		d.committed(ctx, id, "")
	}
	return err
}

// SetSpaceSupervisor applies an optional legacy track edit in the same transaction.
// The row lock serializes replacements and the unique index arbitrates competing spaces.
func (d Directory) SetSpaceSupervisor(ctx context.Context, slug, id string, edit *db.Track) error {
	return d.change(ctx, slug, id, edit, false, nil)
}

func (d Directory) change(ctx context.Context, slug, id string, edit *db.Track, migrate bool, invalid error) error {
	if d.repo == nil {
		return i18n.Err("http-status.unavailable")
	}
	if invalid == nil && id != "" && (d.restricted == nil || d.restricted(ctx, id)) {
		invalid = ErrAssignment
	}
	if invalid != nil && (!migrate || !errors.Is(invalid, ErrAssignment)) {
		return invalid
	}
	var current string
	err := d.repo.Transaction(ctx, func(tx pgx.Tx) error {
		if err := lockProjection(ctx, tx); err != nil {
			return err
		}
		if id != "" && invalid == nil {
			if err := lockCandidates(ctx, tx); err != nil {
				return err
			}
		}
		var archived bool
		var rev int64
		err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL,revision FROM assistant_tracks WHERE slug=$1 FOR UPDATE`, slug).Scan(&archived, &rev)
		if errors.Is(err, pgx.ErrNoRows) {
			return db.ErrTrackNotFound
		}
		if err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT coalesce((SELECT conversation_id FROM assistant_supervisors WHERE scope='space' AND space_slug=$1 AND ended_at IS NULL),'')`, slug).Scan(&current); err != nil {
			return err
		}
		if edit != nil && rev != edit.Revision {
			return db.ErrTrackRevision
		}
		if edit != nil {
			archived = edit.ArchivedAt != nil
		}
		if invalid == nil {
			invalid = d.validate(ctx, tx, slug, id)
			if invalid != nil && !errors.Is(invalid, ErrAssignment) {
				return invalid
			}
		}
		if archived && id != "" {
			invalid = ErrAssignment
		}
		if !migrate && invalid != nil {
			return invalid
		}
		if migrate {
			if current != "" && current != id {
				invalid = ErrAssignment
			}
			if _, err = tx.Exec(ctx, `UPDATE assistant_tracks SET config_override=config_override-'supervisor',revision=revision+1 WHERE slug=$1`, slug); err != nil {
				return err
			}
		} else if edit != nil {
			if _, err = db.UpdateTrackTx(ctx, tx, *edit, rev); err != nil {
				return err
			}
		}
		if invalid != nil || current == id {
			return nil
		}
		if current != "" {
			if err = EndSpaceSupervisorTx(ctx, tx, slug); err != nil {
				return err
			}
		}
		if id == "" {
			return nil
		}
		tag, err := tx.Exec(ctx, `INSERT INTO assistant_supervisors(conversation_id,scope,space_slug,name) SELECT $1,'space',slug,coalesce(nullif(title,''),slug) FROM assistant_tracks WHERE slug=$2 ON CONFLICT DO NOTHING`, id, slug)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if migrate {
				invalid = ErrAssignment
				return nil
			}
			return ErrAssignment
		}
		return nil
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrAssignment
	}
	if err != nil {
		return err
	}
	if invalid == nil {
		d.committed(ctx, current, id)
	}
	return invalid
}

// directionTerm is the authoritative part of a legacy leader view.
type directionTerm struct {
	ID, Name, Notes, MachineID string
	Binding                    *db.OutsideDirection
	CreatedAt                  time.Time
	EndedAt                    *time.Time
}

// Directions returns one term per conversation for the legacy leader list.
// Historical terms remain in storage even after a conversation returns to office.
// A nil map identifies a store without a supervisor table.
func (d Directory) Directions(ctx context.Context, legacy []string) (map[string]directionTerm, map[string]int, error) {
	rank := make(map[string]int)
	if d.repo == nil {
		for _, id := range legacy {
			if _, ok := rank[id]; !ok && id != "" && id != d.main && id != d.background {
				rank[id] = len(rank)
			}
		}
		return nil, rank, nil
	}
	terms := make(map[string]directionTerm)
	err := d.repo.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT conversation_id,name,notes,machine_id,outside_json,created_at,ended_at
 FROM (SELECT DISTINCT ON (conversation_id) conversation_id,name,notes,machine_id,outside_json,created_at,ended_at,sort_order,seat_id
 FROM assistant_supervisors WHERE scope='direction'
 ORDER BY conversation_id,(ended_at IS NULL) DESC,seat_id DESC) latest ORDER BY sort_order,seat_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v directionTerm
			if err := rows.Scan(&v.ID, &v.Name, &v.Notes, &v.MachineID, &v.Binding, &v.CreatedAt, &v.EndedAt); err != nil {
				return err
			}
			terms[v.ID] = v
			if v.EndedAt == nil {
				rank[v.ID] = len(rank)
			}
		}
		return rows.Err()
	})
	return terms, rank, err
}
