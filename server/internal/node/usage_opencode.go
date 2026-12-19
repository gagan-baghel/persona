package node

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/node/opencodeusage"
	"github.com/nwverse/persona/server/internal/tokenuse"
	usagemeterlocal "github.com/nwverse/persona/server/internal/usagemeter/local"
)

// opencode's token usage (docs/server/machines.md "Token usage"): it keeps its sessions in a SQLite database, a row a
// step (tokenuse.OpencodeRow), so its adapter reads by query instead of by line, with the system sqlite3 as the Codex
// App's database is read (querySQLite): the live meter the rows added since its last read and the unfinished ones
// again, nothing while the database has not changed; the backfill a week's rows by their time (the database indexes
// it). Without sqlite3, or with a database of another schema (an older opencode), opencode is not metered.

// usageQuery is an agent whose usage is in a database. A value keeps what its live reads need between sweeps.
type usageQuery interface {
	agent() string
	// poll is what finished since the last poll (the first: since cutoff).
	poll(ctx context.Context, n *Node, cutoff time.Time) []tokenuse.Record
	// between is what finished from start to end, by the time a request began.
	between(ctx context.Context, n *Node, start, end time.Time) ([]tokenuse.Record, error)
	// first is the time of the earliest request it holds (zero: none, or unknown).
	first(ctx context.Context, n *Node) time.Time
	// dir is the directory session started in, as the database says ("" when it does not): read with the rows that
	// name the session (usage_dirs.go).
	dir(session string) string
}

// usageQueries are the agents this node meters by query (new values: a live meter keeps its own).
func (n *Node) usageQueries() []usageQuery { return []usageQuery{&opencodeUsage{}} }

// opencodeDB is opencode's database: PERSONA_OPENCODE_DB (the opencode runtime's too), else opencode's own place under
// XDG_DATA_HOME (default <home>/.local/share); "" for a node bound to a session scope.
func (n *Node) opencodeDB() string {
	if n.sessionScope != nil {
		return ""
	}
	return usagemeterlocal.OpencodeDB(n.home)
}

// opencodeUsage reads opencode's steps.
type opencodeUsage struct {
	stamp      string          // the database's and its WAL's sizes and times at the last read
	last       int64           // the highest rowid read
	pending    map[int64]int64 // rows read before they finished: rowid → when the step began (Unix ms)
	started    bool
	failed     string // the last read's error, logged once
	failCount  int
	retryAfter time.Time
	// dirs: each session's directory (session.directory), read once for the sessions the rows name; "" for one
	// the database does not say (an older schema, a session gone).
	dirs map[string]string
}

func (o *opencodeUsage) dir(session string) string { return o.dirs[session] }

// readDirs reads the directories of the sessions recs name that it has not read, apart from the usage query: a
// database without a session table still has its usage read.
func (o *opencodeUsage) readDirs(ctx context.Context, n *Node, recs []tokenuse.Record) {
	if o.dirs == nil {
		o.dirs = map[string]string{}
	}
	var ids []string
	for _, r := range recs {
		if _, ok := o.dirs[r.Session]; !ok && opencodeusage.SessionIDValid(r.Session) && !slices.Contains(ids, r.Session) {
			ids = append(ids, r.Session)
		}
	}
	if len(ids) == 0 || n.opencodeDB() == "" {
		return
	}
	for _, id := range ids {
		o.dirs[id] = ""
	}
	var rows []struct {
		ID        string `json:"id"`
		Directory string `json:"directory"`
	}
	if err := querySQLite(ctx, n.opencodeDB(), opencodeusage.SessionDirsSQL("session", ids), &rows); err != nil {
		if querySQLite(ctx, n.opencodeDB(), opencodeusage.SessionDirsSQL("session_v2", ids), &rows) != nil {
			return
		}
	}
	for _, r := range rows {
		o.dirs[r.ID] = r.Directory
	}
}

func (*opencodeUsage) agent() string { return tokenuse.Opencode }

type opencodeRow struct {
	RowID int64 `json:"rowid"`
	tokenuse.OpencodeRow
}

func (o *opencodeUsage) querySQL(ctx context.Context, n *Node, sql string) ([]opencodeRow, bool) {
	db := n.opencodeDB()
	if db == "" {
		return nil, false
	}
	if _, err := os.Stat(db); err != nil {
		return nil, false
	}
	var rows []opencodeRow
	if err := querySQLite(ctx, db, sql, &rows); err != nil {
		if msg := err.Error(); msg != o.failed && ctx.Err() == nil {
			o.failed = msg
			n.logger.Printf("usage: opencode's database not read: %v", err)
		}
		return nil, false
	}
	o.failed = ""
	return rows, true
}

func (o *opencodeUsage) seedMaxRowID(ctx context.Context, db string) int64 {
	var rows []struct {
		Last int64 `json:"last"`
	}
	if querySQLite(ctx, db, opencodeusage.MaxRowIDSQL, &rows) == nil && len(rows) > 0 {
		return rows[0].Last
	}
	return 0
}

func (o *opencodeUsage) poll(ctx context.Context, n *Node, cutoff time.Time) []tokenuse.Record {
	db := n.opencodeDB()
	if db == "" {
		return nil
	}
	stamp := fileStamp(db) + fileStamp(db+"-wal")
	if stamp == o.stamp {
		return nil
	}
	now := time.Now()
	if !o.retryAfter.IsZero() && now.Before(o.retryAfter) {
		return nil
	}
	pending := make([]int64, 0, len(o.pending))
	for id := range o.pending {
		pending = append(pending, id)
	}
	rows, ok := o.querySQL(ctx, n, opencodeusage.PollSQL(o.started, o.last, pending, cutoff.UnixMilli()))
	if !ok {
		if ctx.Err() == nil {
			o.failCount++
			o.retryAfter = now.Add(opencodeusage.Backoff(o.failCount))
		}
		return nil
	}
	o.failCount, o.retryAfter = 0, time.Time{}
	if !o.started && len(rows) == 0 {
		o.last = max(o.last, o.seedMaxRowID(ctx, db))
	}
	o.stamp, o.started = stamp, true
	if o.pending == nil {
		o.pending = map[int64]int64{}
	}
	var out []tokenuse.Record
	for _, r := range rows {
		o.last = max(o.last, r.RowID)
		if !r.Finished() {
			o.pending[r.RowID] = r.Created
			continue
		}
		delete(o.pending, r.RowID)
		if rec, ok := r.Record(); ok {
			out = append(out, rec)
		}
	}
	for id, created := range o.pending { // a step that never finished (opencode stopped) leaves with the window
		if created < cutoff.UnixMilli() {
			delete(o.pending, id)
		}
	}
	o.readDirs(ctx, n, out)
	return out
}

func (o *opencodeUsage) between(ctx context.Context, n *Node, start, end time.Time) ([]tokenuse.Record, error) {
	rows, _ := o.querySQL(ctx, n, opencodeusage.BetweenSQL(start.UnixMilli(), end.UnixMilli()))
	var out []tokenuse.Record
	for _, r := range rows {
		if rec, ok := r.Record(); ok {
			out = append(out, rec)
		}
	}
	o.readDirs(ctx, n, out)
	return out, ctx.Err()
}

func (o *opencodeUsage) first(ctx context.Context, n *Node) time.Time {
	db := n.opencodeDB()
	if db == "" {
		return time.Time{}
	}
	if _, err := os.Stat(db); err != nil {
		return time.Time{}
	}
	var rows []struct {
		First *int64 `json:"first"`
	}
	if querySQLite(ctx, db, `SELECT min(time_created) AS first FROM session_message WHERE type IN ('assistant', 'compaction')`, &rows) != nil ||
		len(rows) == 0 || rows[0].First == nil {
		return time.Time{}
	}
	return time.UnixMilli(*rows[0].First)
}
