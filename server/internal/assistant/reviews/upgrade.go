package reviews

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extwire"
)

const (
	WeeklyID       = "weekly-review"
	weeklyMarker   = "migrations.weekly_review.v1"
	digestKeptDays = 35
	fixedEntries   = 5
	keptReviews    = min(26, storage.BlobsMost, storage.EntriesMost-digestKeptDays-fixedEntries)
)

var digestNow = time.Now

type reviewBlob struct {
	Handle string `json:"blob"`
	Bytes  int    `json:"bytes"`
}

type meetingClock struct {
	Review   assistantwire.WeeklyReviewID          `json:"review"`
	At       string                                `json:"at"`
	Reminded bool                                  `json:"reminded,omitempty"`
	Call     wire.AppointmentCallReceipt           `json:"call,omitempty"`
	State    assistantwire.WeeklyReviewMeetingCall `json:"state,omitempty"`
}

func WeeklyBootstrap(zone *time.Location) extension.BuiltinBootstrap {
	if zone == nil {
		zone = time.UTC
	}
	return extmgr.BuiltinSeed(weeklyMarker, func(ctx context.Context, tx pgx.Tx, row extension.Record, seed *storage.Seed) (bool, error) {
		if row.ID != WeeklyID {
			return false, extension.ErrIdentity
		}
		return importWeekly(ctx, tx, row, seed, zone)
	}, retireWeekly)
}

func retireWeekly(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `WITH retired AS (
		DELETE FROM settings WHERE starts_with(key, $2) RETURNING key, value
	), preferences AS (
		SELECT value->'weekly_review' AS value FROM settings WHERE key='assistant' AND value ? 'weekly_review' FOR UPDATE
	), cleared AS (
		UPDATE settings SET value=value-'weekly_review', updated_at=now() WHERE key='assistant' AND EXISTS (SELECT FROM preferences)
	)
	INSERT INTO extension_import_sources(extension_key, setting, value)
	SELECT $1, key, value FROM retired WHERE value <> 'null'
	UNION ALL SELECT $1, 'assistant.weekly_review', value FROM preferences WHERE value <> 'null'
	ON CONFLICT (extension_key, setting) DO UPDATE SET value=excluded.value, retained_installed_at=NULL`, WeeklyID, weeklyReviewKeys)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO settings(key,value,updated_at) VALUES ($1,jsonb_build_object('disabled',jsonb_build_array($2::text)),now())
		ON CONFLICT (key) DO UPDATE SET value = (coalesce(nullif(settings.value,'null'),'{}') - 'enabled' - 'disabled')
		|| jsonb_build_object('disabled', (coalesce(nullif(settings.value->'disabled','null'),'[]') - $2) || jsonb_build_array($2::text),
			'enabled', coalesce(nullif(settings.value->'enabled','null'),'[]') - $2), updated_at=now()
		WHERE NOT coalesce(settings.value->'disabled' ? $2,false) OR coalesce(settings.value->'enabled' ? $2,false)`, db.ModulesSettingKey, WeeklyID)
	return err
}

func importWeekly(ctx context.Context, tx pgx.Tx, row extension.Record, seed *storage.Seed, zone *time.Location) (bool, error) {
	today := digestNow().In(zone)
	firstDay := today.AddDate(0, 0, 1-digestKeptDays)
	rows, err := tx.Query(ctx, `SELECT key, CASE WHEN key='assistant' THEN value->'weekly_review' ELSE value END,
		(value->>'state'='preparing' OR value#>>'{meeting,state}'='booked') IS TRUE AS active
		FROM settings WHERE value <> 'null' AND (key IN ('assistant','modules','weekly_review.index','weekly_review.schedule',
		'weekly_review.pushed','weekly_review.meeting') OR (key=$3 AND value='true')
		OR starts_with(key,'weekly_review.review.') OR key BETWEEN $1 AND $2)
		ORDER BY CASE WHEN starts_with(key,'weekly_review.digest.') THEN 2
			WHEN starts_with(key,'weekly_review.review.') THEN 1 ELSE 0 END,
			active DESC,
			(key='weekly_review.review.' || (SELECT value->>'review' FROM settings WHERE key='weekly_review.meeting')) DESC,
			key COLLATE "C" DESC FOR SHARE`, weeklyReviewKeys+"digest."+firstDay.Format(time.DateOnly), weeklyReviewKeys+"digest."+today.Format(time.DateOnly), db.BuiltinPriorManagerKey)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var clock meetingClock
	var priorManager, enabled, disabled, invalidHistory bool
	const indexAndClock = 2 * storage.ValueMost
	const keysRevisionsAndBlobRefs = storage.ValueMost
	remaining := storage.DataMost - indexAndClock - keysRevisionsAndBlobRefs
	index := assistantwire.WeeklyReviewList{Reviews: []assistantwire.WeeklyReviewSummary{}}
	omitted := make(map[string]string)
	var bookings []assistantwire.WeeklyReview
	for rows.Next() {
		var key string
		var raw json.RawMessage
		var active bool
		if err := rows.Scan(&key, &raw, &active); err != nil {
			return false, err
		}
		if key == db.BuiltinPriorManagerKey {
			priorManager = true
			continue
		}
		if key == db.ModulesSettingKey {
			// Only a direct choice can override the pre-bootstrap snapshot.
			var switches db.ModuleSwitch
			if err := json.Unmarshal(raw, &switches); err != nil {
				disabled = true
				continue
			}
			disabled = disabled || slices.Contains(switches.Disabled, WeeklyID)
			enabled = slices.Contains(switches.Enabled, WeeklyID)
			continue
		}
		if len(raw) == 0 || key == "assistant" && string(raw) == "null" {
			continue
		}
		priorManager = true
		key = strings.TrimPrefix(key, weeklyReviewKeys)
		kind, suffix, _ := strings.Cut(key, ".")
		size := len(raw)
		if kind != "review" && size > min(remaining, storage.ValueMost) {
			disabled = disabled || kind == "assistant"
			continue
		}
		switch kind {
		case "assistant":
			var preferences assistantwire.WeeklyReviewSettings
			if err := json.Unmarshal(raw, &preferences); err != nil {
				disabled = true
				continue
			}
			key = "settings"
		case "meeting":
			if json.Unmarshal(raw, &clock) != nil || !extwire.ValidReviewWeek(clock.Review.String()) {
				clock = meetingClock{}
			}
			continue
		case "schedule", "pushed":
			var mark struct {
				Week string `json:"week"`
			}
			if json.Unmarshal(raw, &mark) != nil || !extwire.ValidReviewWeek(mark.Week) {
				continue
			}
		case "digest":
			if _, err := time.Parse(time.DateOnly, suffix); err != nil {
				continue
			}
			var digest struct {
				Date string `json:"date"`
			}
			if json.Unmarshal(raw, &digest) != nil || digest.Date != suffix {
				continue
			}
		case "review":
			review, reason := indexReview(&index, suffix, raw, remaining)
			if reason != "" {
				if active {
					if reason == "invalid_week" {
						return false, errors.New("cannot import active weekly review with invalid week")
					}
					return false, fmt.Errorf("cannot import active weekly review %s: %s", suffix, reason)
				}
				invalidHistory = invalidHistory || reason == "invalid_review"
				omitted[suffix] = reason
				continue
			}
			if review.Meeting != nil && review.Meeting.State == assistantwire.WeeklyReviewMeetingStateBooked {
				bookings = append(bookings, review)
			}
			if len(raw) > storage.ValueMost {
				handle, err := seed.Blob(key, raw)
				if err != nil {
					return false, err
				}
				raw, _ = json.Marshal(reviewBlob{Handle: handle, Bytes: len(raw)})
			}
		default:
			continue
		}
		remaining -= size
		if err := seed.Put(key, raw); err != nil {
			return false, err
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if invalidHistory && len(index.Reviews) == 0 {
		return false, errors.New("no readable historical review")
	}
	// Keep recovery metadata beside the originals. It shares their transaction
	// and purge lifetime without competing for the extension's storage budget.
	if len(omitted) > 0 {
		_, err := tx.Exec(ctx, `INSERT INTO extension_import_sources(extension_key,setting,value)
			VALUES ($1,$2,jsonb_build_object('imported',$3::int,'omitted',$4::jsonb))`,
			WeeklyID, weeklyMarker+".history", len(index.Reviews), omitted)
		if err != nil {
			return false, err
		}
	}
	legacyCall := assistantwire.UrgentCallID(clock.Call)
	clock.Call = ""
	for _, review := range bookings {
		if err := adoptBooking(ctx, tx, row, review, &clock, legacyCall, zone); err != nil {
			return false, err
		}
	}
	if clock.Review != "" {
		raw, _ := json.Marshal(clock)
		if len(raw) <= storage.ValueMost {
			if err := seed.Put("meeting", raw); err != nil {
				return false, err
			}
		}
	}
	slices.SortFunc(index.Reviews, func(left, right assistantwire.WeeklyReviewSummary) int {
		return strings.Compare(right.ID.String(), left.ID.String())
	})
	raw, _ := json.Marshal(index)
	return (enabled || priorManager) && !disabled, seed.Put("index", raw)
}

func indexReview(index *assistantwire.WeeklyReviewList, week string, raw json.RawMessage, remaining int) (assistantwire.WeeklyReview, string) {
	var review assistantwire.WeeklyReview
	switch {
	case !extwire.ValidReviewWeek(week):
		return review, "invalid_week"
	case len(index.Reviews) >= keptReviews:
		return review, "history_limit"
	case len(raw) > remaining:
		return review, "data_limit"
	case json.Unmarshal(raw, &review) != nil || review.ID.String() != week || !review.State.Valid():
		return review, "invalid_review"
	}
	candidate := append(index.Reviews, assistantwire.WeeklyReviewSummary{ID: review.ID, State: review.State,
		From: review.From, To: review.To, Version: review.Version, Title: review.Title, UpdatedAt: review.UpdatedAt})
	encoded, _ := json.Marshal(assistantwire.WeeklyReviewList{Reviews: candidate})
	if len(encoded) > storage.ValueMost {
		return review, "index_limit"
	}
	index.Reviews = candidate
	return review, ""
}

func adoptBooking(ctx context.Context, tx pgx.Tx, row extension.Record, review assistantwire.WeeklyReview, clock *meetingClock, legacyCall assistantwire.UrgentCallID, zone *time.Location) error {
	var due time.Time
	err := tx.QueryRow(ctx, `SELECT due_at FROM todos WHERE id=$1 AND done_at IS NULL AND due_at IS NOT NULL
		AND item_type='personal' AND origin='' FOR UPDATE`, review.Meeting.TodoID).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	at := due.In(zone).Format(time.RFC3339)
	previous, _ := time.Parse(time.RFC3339, clock.At)
	var recorded assistantwire.UrgentCallID
	sameOccurrence := clock.Review == review.ID && previous.Equal(due.Truncate(time.Second))
	if sameOccurrence {
		recorded = legacyCall
	}
	var call assistantwire.UrgentCallID
	var state string
	var claimed bool
	err = tx.QueryRow(ctx, `SELECT id,state,EXISTS(SELECT 1 FROM appointment_call_receipts WHERE call_id=urgent_calls.id)
		FROM urgent_calls WHERE why=$1 AND matter=$2 AND
		(id=$3 OR (id<>$7 AND ((created_at >= $4 AND created_at < $4 + interval '10 minutes') OR state IN ($5,$6))))
		ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE`, urgentcall.WhyReview, urgentcall.ReviewMatterPrefix+review.ID.String(), recorded, due,
		urgentcall.CallRinging, urgentcall.CallAnswered, legacyCall).Scan(&call, &state, &claimed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if claimed || recorded != "" && call == "" {
		return nil
	}
	binding := wire.AppointmentBinding(rand.Text())
	inserted, err := tx.Exec(ctx, `INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,todo_id)
		VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (todo_id) DO NOTHING`, row.StorageKey(), row.InstalledAt, review.ID, binding, rand.Text(), review.Meeting.TodoID)
	if err != nil || inserted.RowsAffected() == 0 {
		return err
	}
	if sameOccurrence {
		clock.At = at
	}
	if call == "" {
		return nil
	}
	receipt := wire.AppointmentCallReceipt(rand.Text())
	_, err = tx.Exec(ctx, `INSERT INTO appointment_call_receipts(binding,due_at,approval_id,outcome,receipt,call_id)
		VALUES($1,$2,'','accepted',$3,$4)`, binding, due, receipt, call)
	if err != nil {
		return err
	}
	if review.ID >= clock.Review {
		if call == recorded && (clock.State == assistantwire.WeeklyReviewMeetingCallMissed || clock.State == assistantwire.WeeklyReviewMeetingCallEnded) {
			clock.Call = receipt
			return nil
		}
		*clock = meetingClock{Review: review.ID, At: at, Reminded: true, Call: receipt, State: assistantwire.WeeklyReviewMeetingCallRinging}
		if state == urgentcall.CallAnswered {
			clock.State = assistantwire.WeeklyReviewMeetingCallAnswered
		}
	}
	return nil
}
