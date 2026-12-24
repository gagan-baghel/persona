package codexdaemon

import (
	"context"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// RetryTTL bounds how long a captured provider retry stays relevant to the
// live tool state. The same window bounds the diagnostics SQL lookback.
const RetryTTL = 2 * time.Minute

// ActivityPosition identifies the tool activity a retry sample must belong to.
type ActivityPosition = activityPosition

type activityPosition struct {
	Thread string
	Turn   string
	After  time.Time
}

// RetrySample is one parsed codex_core::responses_retry diagnostic row.
type retrySample struct {
	Seconds int64
	Nanos   int64
	Attempt int
	Maximum int
}

// RetryPorts supplies the node-local database and id validation pieces the
// reader needs; the node adapter binds the concrete SQLite and path helpers.
type RetryPorts = retryPorts

type retryPorts struct {
	NumberedDB func(home, prefix string) string
	FileStamp  func(path string) string
	Query      func(ctx context.Context, db, query string, into any) error
	ValidID    func(id string) bool
}

// RetryReader keeps the per-target stamp and latest parsed sample for one
// provider activity. Its zero value is ready to use.
type RetryReader struct {
	home   string
	thread string
	turn   string
	stamp  string
	next   time.Time
	sample retrySample
}

// Apply refreshes the sample when due and projects it onto the live tool state
// when it still belongs to the open turn.
func (r *RetryReader) Apply(ctx context.Context, ports RetryPorts, home string, pos ActivityPosition, now time.Time, state *proto.LiveToolState) {
	if !state.Active || home == "" || !ports.ValidID(pos.Thread) || !ports.ValidID(pos.Turn) {
		*r = RetryReader{}
		return
	}
	if r.home != home || r.thread != pos.Thread || r.turn != pos.Turn {
		*r = RetryReader{home: home, thread: pos.Thread, turn: pos.Turn}
	}
	if !now.Before(r.next) {
		r.next = now.Add(3 * time.Second)
		db := ports.NumberedDB(home, "logs_")
		if db == "" {
			r.stamp, r.sample = "", retrySample{}
			return
		}
		stamp := db + ports.FileStamp(db) + ports.FileStamp(db+"-wal")
		if stamp != r.stamp {
			sample, err := readRetry(ctx, ports, db, pos, now)
			if err == nil {
				r.stamp, r.sample = stamp, sample
			}
		}
	}
	at := time.Unix(r.sample.Seconds, r.sample.Nanos)
	if r.sample.Attempt > 0 && r.sample.Attempt <= r.sample.Maximum && !at.After(now) && now.Sub(at) < RetryTTL && at.After(pos.After) {
		state.RetryAttempt, state.RetryMax = r.sample.Attempt, r.sample.Maximum
	}
}

func readRetry(ctx context.Context, ports RetryPorts, db string, pos ActivityPosition, now time.Time) (retrySample, error) {
	var rows []retrySample
	// The thread/time index bounds this read to recent diagnostics for the one
	// watch. Neither log bodies, span fields, nor upstream error details leave SQLite.
	const query = `SELECT ts AS seconds, ts_nanos AS nanos,
	CAST(substr(feedback_log_body,instr(feedback_log_body,' retries=')+9) AS INTEGER) AS attempt,
	CAST(substr(feedback_log_body,instr(feedback_log_body,' max_retries=')+13) AS INTEGER) AS maximum
	FROM logs WHERE thread_id='%s' AND ts>=%d AND (ts,ts_nanos)<=(%d,%d) AND target='codex_core::responses_retry' AND level='WARN'
	AND instr(feedback_log_body,'stream disconnected - retrying')>0
	AND (instr(feedback_log_body,'turn_id=%s ')>0 OR instr(feedback_log_body,'turn_id=%s}')>0)
	AND instr(feedback_log_body,' retries=')>0 AND instr(feedback_log_body,' max_retries=')>0
	ORDER BY ts DESC,ts_nanos DESC,id DESC LIMIT 1`
	if !ports.ValidID(pos.Thread) || !ports.ValidID(pos.Turn) {
		return retrySample{}, nil
	}
	sql := fmt.Sprintf(query, pos.Thread, now.Add(-RetryTTL).Unix(), now.Unix(), now.Nanosecond(), pos.Turn, pos.Turn)
	if err := ports.Query(ctx, db, sql, &rows); err != nil || len(rows) == 0 {
		return retrySample{}, err
	}
	return rows[0], nil
}
