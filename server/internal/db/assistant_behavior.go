package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/proto"
)

type behaviorEvent struct {
	Cursor   int64  `json:"cursor"`
	Actor    string `json:"actor"`
	Entity   string `json:"entity"`
	Target   string `json:"target"`
	Version  int64  `json:"version"`
	Event    string `json:"event"`
	Exposure int64  `json:"exposure,omitempty"`
	AskRound string `json:"ask_round,omitempty"`
}

func behaviorID(parts ...string) string {
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func appendBehavior(ctx context.Context, tx pgx.Tx, event behaviorEvent) (int64, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('assistant_behavior_events'))`); err != nil {
		return 0, err
	}
	var cursor int64
	err := tx.QueryRow(ctx, `INSERT INTO assistant_behavior_events(actor,entity,target,version,event,exposure,ask_round)
		VALUES ($1,$2,$3,$4,$5,(SELECT cursor FROM assistant_behavior_events
		WHERE cursor=$6 AND event='exposure' AND entity=$2 AND target=$3 AND version=$4),$7)
		ON CONFLICT DO NOTHING RETURNING cursor`, event.Actor, event.Entity, behaviorID(event.Entity, event.Target), event.Version, event.Event, event.Exposure, event.AskRound).Scan(&cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return cursor, err
}

func (database *DB) RecordPageExposure(ctx context.Context, id string, version int64) (int64, error) {
	var cursor int64
	err := database.Transaction(ctx, func(tx pgx.Tx) error {
		var err error
		cursor, err = appendBehavior(ctx, tx, behaviorEvent{Actor: "system", Entity: "page", Target: id, Version: version, Event: "exposure"})
		return err
	})
	return cursor, err
}

func (database *DB) RecordAskBehavior(ctx context.Context, machine, session, card, actor string) error {
	round := behaviorID(machine, session, card)
	return database.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := appendBehavior(ctx, tx, behaviorEvent{Actor: actor, Entity: "ask", Target: round, Version: 1, Event: "answer", AskRound: round})
		return err
	})
}

func recordEntryBehavior(ctx context.Context, tx pgx.Tx, entry proto.AssistantEntry) error {
	event := behaviorEvent{Actor: "agent", Entity: "entry", Target: string(entry.ID), Version: 1, Event: "record"}
	if entry.By == "user" {
		event.Actor = "owner"
	}
	if entry.By == "system" {
		event.Actor = "system"
	}
	if entry.Source.Card != "" {
		event.AskRound = behaviorID(entry.Source.Machine, entry.Source.Session, string(entry.Source.Card))
	}
	if entry.Supersedes != "" {
		event.Target = entry.Supersedes
		event.Event = "superseded"
		if entry.Status == "wrong" {
			event.Actor, event.Event = "owner", "wrong"
		}
	}
	_, err := appendBehavior(ctx, tx, event)
	return err
}

func (database *DB) AssistantBehavior(ctx context.Context, after int64, limit int) (json.RawMessage, error) {
	if after < 0 || limit < 1 || limit > 200 {
		return nil, errors.New("invalid behavior cursor or limit")
	}
	rows, err := database.pool.Query(ctx, `SELECT cursor,actor,entity,target,version,event,COALESCE(exposure,0),ask_round
		FROM assistant_behavior_events WHERE cursor>$1 ORDER BY cursor LIMIT $2`, after, limit+1)
	if err != nil {
		return nil, err
	}
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[behaviorEvent])
	if err != nil {
		return nil, err
	}
	more := len(events) > limit
	if more {
		events = events[:limit]
	}
	if len(events) > 0 {
		after = events[len(events)-1].Cursor
	}
	return json.Marshal(map[string]any{"events": events, "after": after, "has_more": more})
}
