package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func directionCounts(n int64) devicewire.UsageTokens {
	return devicewire.UsageTokens{Input: n, Output: 2 * n, CacheRead: 3 * n, CacheWrite: 4 * n, Requests: int(n)}
}

func directionBucket(at time.Time, dir string, sessions map[string]int64) proto.UsageReportBucket {
	b := proto.UsageReportBucket{UsageBucket: proto.UsageBucket{Minute: at.Unix(), Dir: dir, Model: "gateway/model-20261001", Launcher: "fast", Agent: "claude"}, Sessions: map[string]proto.UsageCounts{}}
	for id, n := range sessions {
		c := directionCounts(n)
		b.Input += c.Input
		b.Output += c.Output
		b.CacheRead += c.CacheRead
		b.CacheWrite += c.CacheWrite
		b.Requests += c.Requests
		b.Sessions[id] = proto.UsageCounts(c)
	}
	return b
}

func TestUsageDirectionPartition(t *testing.T) {
	owner := devicewire.UsageOwner{DirectionID: "a", Role: devicewire.UsageWorker}
	lookup := func(machine, id string, minute int64) devicewire.UsageOwner { return owner }
	b := directionBucket(time.Now(), "~/repo", map[string]int64{"worker1": 1, "worker2": 2, "": 3})
	got := allocateUsage("box", b.UsageBucket, b.Sessions, lookup)
	if len(got) != 1 || got[0].UsageOwner != owner || got[0].UsageTokens != directionCounts(3) {
		t.Fatalf("same owner or missing identity: %+v", got)
	}
	for _, change := range []func(*proto.UsageCounts){
		func(c *proto.UsageCounts) { c.Input++ },
		func(c *proto.UsageCounts) { c.Output-- },
		func(c *proto.UsageCounts) { c.Requests-- },
		func(c *proto.UsageCounts) { c.CacheRead = -1 },
		func(c *proto.UsageCounts) { c.CacheWrite = 1<<63 - 1 },
	} {
		bad := proto.UsageCounts(directionCounts(1))
		change(&bad)
		b.Sessions["worker1"] = bad
		if parts := allocateUsage("box", b.UsageBucket, b.Sessions, lookup); parts != nil {
			t.Fatalf("accepted malformed counts: %+v", parts)
		}
	}
	w := usageWrite{machine: "box", buckets: []proto.UsageBucket{b.UsageBucket}, sessions: []map[string]proto.UsageCounts{b.Sessions}}
	d := New(Options{UsageOwners: func(context.Context) (UsageOwnerLookup, error) { return nil, errors.New("offline") }})
	if w.allocations(d.usageOwners(t.Context(), []usageWrite{w})) != nil {
		t.Fatal("invented ownership on lookup failure")
	}
}

func TestUsageDirectionShares(t *testing.T) {
	sum := &directionSum{models: partSums{}}
	regular := devicewire.UsageTokens{Input: 1, Output: 2, Requests: 30}
	cached := devicewire.UsageTokens{CacheRead: 3, CacheWrite: 4, Requests: 1}
	sum.models.add("provider/model", regular)
	sum.models.add("provider/model-20261001", cached)
	addTokens(&sum.total, regular)
	addTokens(&sum.total, cached)
	rows := sum.direction("a").Models
	if len(rows) != 2 || rows[0].Key != "provider/model-20261001" || rows[0].Share != 0.7 || rows[1].Share != 0.3 {
		t.Fatalf("share must include cache tokens and exclude requests: %+v", rows)
	}
}

func TestUsageDirectionRoutes(t *testing.T) {
	now := time.Now()
	d := New(Options{UsageOwners: func(context.Context) (UsageOwnerLookup, error) {
		t.Fatal("memory-only manager requested membership")
		return nil, nil
	}})
	features, err := (&Machine{d: d}).onRequest(t.Context(), "usage.features", json.RawMessage("{}"))
	if err != nil || features.(map[string]any)["sessions"] != nil {
		t.Fatalf("memory-only negotiation: %+v, %v", features, err)
	}
	raw, _ := json.Marshal(map[string]any{"buckets": []proto.UsageReportBucket{directionBucket(now.Truncate(time.Minute), proto.UsageDirAssistant, map[string]int64{"private-session": 7})}})
	d.onUsage("box", raw, now)
	mux := d.Handler(http.NotFoundHandler())
	for name, length := range map[string]time.Duration{"": 24 * time.Hour, "8h": 8 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "1h": 0} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/usage/directions?range="+name, nil))
		if length == 0 {
			if w.Code != 400 {
				t.Fatalf("bad range: %d", w.Code)
			}
			continue
		}
		var reply devicewire.UsageDirectionsReply
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || strings.Contains(w.Body.String(), "private-session") {
			t.Fatalf("range %s: %d %s", name, w.Code, w.Body)
		}
		u := reply.Usage
		if u.Stored || time.Duration(u.To-u.From)*time.Second != length || u.NotSplit != directionCounts(7) || u.Total != u.NotSplit || len(u.Directions) != 1 || u.Directions[0].DirectionID != devicewire.UsageUnassigned {
			t.Fatalf("memory: %+v", u)
		}
	}
}

// Run real notifications through the queued writer, the persisted split, the
// two rollups and the same window reader the owner route uses.
func TestUsageDirectionsPostgres(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	owners := map[string]devicewire.UsageOwner{
		"leader-a":  {DirectionID: "a", Role: devicewire.UsageLeader},
		"leader-b":  {DirectionID: "b", Role: devicewire.UsageLeader},
		"main-chat": {DirectionID: devicewire.UsageMain, Role: devicewire.UsageLeader},
		"worker-a":  {DirectionID: "a", Role: devicewire.UsageWorker},
		"worker-b":  {DirectionID: "b", Role: devicewire.UsageWorker},
	}
	d := New(Options{Store: store, UsageOwners: func(context.Context) (UsageOwnerLookup, error) {
		return func(machine, id string, minute int64) devicewire.UsageOwner {
			if machine != "box" {
				t.Fatalf("machine %q", machine)
			}
			return owners[id]
		}, nil
	}})
	features, err := (&Machine{d: d}).onRequest(ctx, "usage.features", json.RawMessage("{}"))
	if err != nil || features.(map[string]any)["sessions"] != true {
		t.Fatalf("features: %+v %v", features, err)
	}
	now := time.Now().UTC().Truncate(time.Hour).Add(-35 * time.Minute)
	save := func(full, add bool, bs ...proto.UsageReportBucket) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"buckets": bs, "add": add, "full": full})
		if err != nil {
			t.Fatal(err)
		}
		d.onUsage("box", raw, now)
		select {
		case w := <-d.usageWrites:
			d.saveUsage(ctx, store, []usageWrite{w})
		default:
			t.Fatal("report was not queued")
		}
	}
	chats := directionBucket(now, proto.UsageDirAssistant, map[string]int64{"leader-a": 1, "leader-b": 2, "main-chat": 3})
	shared := directionBucket(now, "~/repo", map[string]int64{"worker-a": 4, "worker-b": 5})
	scratch := directionBucket(now, "/tmp/scratch", map[string]int64{"worker-a": 6})
	older := directionBucket(now.Add(-9*time.Hour), proto.UsageDirAssistant, map[string]int64{"legacy": 7})
	older.Sessions = nil
	other := directionBucket(now, "~/repo-other", map[string]int64{"unlinked": 8})
	for _, n := range []int64{9, 10} {
		runtime := directionBucket(now, "/tmp/scratch", map[string]int64{"worker-a": n})
		runtime.Agent, runtime.Launcher, runtime.Model = "external", "other", "gateway/model-20261002"
		save(false, true, runtime)
	}
	save(true, false, directionBucket(now.Add(-time.Minute), "~/gone", map[string]int64{"leader-b": 99}))
	save(true, false, chats, shared, scratch, older, other)
	// A downgrade provides no session evidence. It cannot erase credited leaders.
	legacy := chats
	legacy.Sessions = nil
	save(false, false, legacy)
	history := directionBucket(now.Add(-48*time.Hour), "", map[string]int64{"legacy": 11})
	for i, want := range []int{1, 0} {
		if got, err := store.PutUsageBackfill(ctx, "box", []string{"claude"}, []proto.UsageBucket{history.UsageBucket}, time.Time{}, true); err != nil || got != want {
			t.Fatalf("backfill %d: %d %v", i, got, err)
		}
	}
	check := func(name string, notSplit int64) devicewire.UsageDirections {
		t.Helper()
		from, to, _ := directionWindow(now, name)
		u, err := d.usageDirections(ctx, name, from, to)
		if err != nil {
			t.Fatal(err)
		}
		if !u.Stored || u.Total != directionCounts(48+notSplit) || u.NotSplit != directionCounts(notSplit) || len(u.Directions) != 4 {
			t.Fatalf("%s: %+v", name, u)
		}
		byID := map[wireids.ConversationID]devicewire.UsageDirection{}
		for _, row := range u.Directions {
			byID[row.DirectionID] = row
			for _, axis := range [][]devicewire.UsageDirectionPart{row.Models, row.Launchers, row.Agents} {
				var sum devicewire.UsageTokens
				for _, p := range axis {
					addTokens(&sum, p.Tokens)
				}
				if sum != row.Total {
					t.Fatalf("lost counts: %+v", row)
				}
			}
		}
		a := byID["a"]
		if a.Total != directionCounts(30) || byID["b"].Total != directionCounts(7) || byID[devicewire.UsageMain].Total != directionCounts(3) || byID[devicewire.UsageUnassigned].Total != directionCounts(8+notSplit) {
			t.Fatalf("directions: %+v", u)
		}
		if len(a.Roles) != 2 || a.Roles[0].Role != devicewire.UsageWorker || a.Roles[0].Tokens != directionCounts(29) || a.Roles[1].Role != devicewire.UsageLeader || a.Roles[1].Tokens != directionCounts(1) {
			t.Fatalf("roles: %+v", a)
		}
		if len(a.Models) != 2 || a.Models[0].Key != "gateway/model-20261002" || a.Models[0].Share != 19.0/30 || a.Models[1].Key != chats.Model || a.Models[1].Share != 11.0/30 ||
			len(a.Launchers) != 2 || a.Launchers[0].Key != "other" || a.Launchers[0].Tokens != directionCounts(19) {
			t.Fatalf("breakdowns: %+v", a)
		}
		spans, err := store.UsageSpans(ctx, []time.Time{from, to}, db.UsageSum)
		if err != nil || len(spans) != 1 || spanUsageTokens(spans[0]) != u.Total {
			t.Fatalf("calendar mismatch: %+v %v", spans, err)
		}
		return u
	}
	check("8h", 0)
	// A later filing change must not move a credited worker to another
	// direction, even on a shared key or on a whole-window reconnect.
	original := owners["worker-a"]
	owners["worker-a"] = owners["worker-b"]
	save(false, false, shared)
	check("8h", 0)
	save(true, false, chats, shared, scratch, older, other)
	check("8h", 0)
	owners["worker-a"] = original
	check("24h", 7)
	week := check("7d", 18)
	w := httptest.NewRecorder()
	d.Handler(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/usage/directions?range=7d", nil))
	var reply devicewire.UsageDirectionsReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || !reply.Usage.Stored ||
		!reflect.DeepEqual(reply.Usage.Directions, week.Directions) || reply.Usage.NotSplit != week.NotSplit ||
		strings.Contains(w.Body.String(), "worker-a") || strings.Contains(w.Body.String(), "~/repo") {
		t.Fatalf("stored route: %d %s", w.Code, w.Body)
	}
	end := now.Add(time.Hour)
	if _, err := store.RollupUsage(ctx, end); err != nil {
		t.Fatal(err)
	}
	if got := check("7d", 18); !reflect.DeepEqual(got, week) {
		t.Fatalf("ten-minute rollup changed usage: %+v", got)
	}
	if _, err := store.RollupUsageHours(ctx, end); err != nil {
		t.Fatal(err)
	}
	if got := check("7d", 18); !reflect.DeepEqual(got, week) {
		t.Fatalf("hour rollup changed usage: %+v", got)
	}
	// A legacy temporary-directory re-split must preserve the known worker
	// already stored for one of its destinations, even on a rollup conflict.
	legacy = directionBucket(now, proto.UsageDirTemp, map[string]int64{"old": 2})
	legacy.Sessions = nil
	more := directionBucket(now.Add(time.Minute), scratch.Dir, map[string]int64{"worker-a": 6})
	save(false, false, legacy, more)
	if _, err := store.RollupUsage(ctx, end); err != nil {
		t.Fatal(err)
	}
	part := scratch.UsageBucket
	part.Minute = now.Truncate(10 * time.Minute).Unix()
	if moved, err := store.ResplitUsage(ctx, "box", proto.UsageDirTemp, []proto.UsageBucket{part}, end, true); err != nil || moved != 1 {
		t.Fatalf("re-split: %d, %v", moved, err)
	}
	from, to, _ := directionWindow(now, "7d")
	after, err := d.usageDirections(ctx, "7d", from, to)
	if err != nil || after.NotSplit != directionCounts(20) || after.Total != directionCounts(74) {
		t.Fatalf("re-split total=%+v not_split=%+v: %v", after.Total, after.NotSplit, err)
	}
	if _, err := store.PruneUsage(ctx, end); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.UsageDirectionSpans(ctx, now.Add(-7*24*time.Hour), end); err != nil || len(rows) > 0 {
		t.Fatalf("after pruning: %+v %v", rows, err)
	}
}
