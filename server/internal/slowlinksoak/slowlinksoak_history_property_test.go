//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/netshape"
	"github.com/nwverse/persona/server/internal/osproc"
)

// Historical bug seeds from phase1/reports/historical_bugs.json.
func soakClean(rep *report, want int) bool {
	return want > 0 && rep.CatchUpItems >= want && !strings.HasPrefix(rep.CatchUp, "incomplete") &&
		rep.OfflineTransitions == 0 && rep.StreamDrops == 0 && rep.PongTimeouts == 0 && rep.WatchTimeouts == 0 &&
		rep.ReadsOK > 0 && rep.ReadsFailed == 0
}

const (
	seedSlowlinksoakCoverage   uint64 = 0x2b2b51b922dbd4c2 // SLOWLINKSOAK-COVERAGE (#13731)
	seedSlowlinksoakTimestamps uint64 = 0xa895c174de31054e // SLOWLINKSOAK-TIMESTAMPS (#13781)
)

// -----------------------------------------------------------------------------
// 1. SLOWLINKSOAK-COVERAGE (#13731, 61754f63a8de3c7c1a0e087ae6bd7bf4049ac791)
//    docs/lessons/server.md ("A large session over a slow link")
// -----------------------------------------------------------------------------

type covActionKind uint8

const (
	actSubscribe covActionKind = iota
	actAppendItem
	actDeliverLiveGate
	actUnsubscribe
	actForegroundPull
	actPhysicalDrop
	actPongTimeout
	actWatchTimeout
)

type covStep struct {
	kind          covActionKind
	count         int
	resumePresrvd bool
	pullErr       bool
	pullCanceled  bool
}

type covTrace struct {
	bucket    int // 0=witness(55%), 1=adjacent-swap/gate(30%), 2=general(15%)
	upRate    float64
	downRate  float64
	steps     []covStep
	expectSeq []int
}

type covOutcome struct {
	rep                 report
	wantCatchUp         int
	hubCursorAtReopen   int
	deliveredBeforeOpen []int
	deliveredCatchUp    []int
}

// evalCoverageModel executes a schedule against an explicit reference model of the hub cursor
// (since_seq learned only when a live push arrives while subscribed) and transport telemetry,
// feeding hub log lines through production (*report).scanHubLog, verdictOf, and soakClean.
func evalCoverageModel(tr covTrace) covOutcome {
	var (
		subscribed      bool
		reopened        bool
		everSubscribed  bool
		leftOnce        bool
		totalSeq        = 2 // initial user0 + assistant0
		pendingLiveFrom int
		hubKnownSeq     int
		cursorAtReopen  int
		wantCatchUp     int
		beforeOpen      []int
		catchUp         []int
		readsOK         int
		readsFailed     int
		offlineTrans    int
		wasOnline       = true
		logBuf          bytes.Buffer
	)
	for _, st := range tr.steps {
		switch st.kind {
		case actSubscribe:
			if !subscribed {
				subscribed = true
				if everSubscribed && leftOnce && !reopened {
					reopened = true
					cursorAtReopen = hubKnownSeq
					if wantCatchUp == 0 {
						wantCatchUp = max(0, totalSeq-max(cursorAtReopen, 2))
					}
					// Hub requests catch-up ONLY when it previously learned since_seq > 0 (#13677 / server.md).
					if hubKnownSeq > 0 && totalSeq > hubKnownSeq {
						for seq := hubKnownSeq + 1; seq <= totalSeq; seq++ {
							catchUp = append(catchUp, seq)
						}
						hubKnownSeq = totalSeq
					}
				}
				everSubscribed = true
			}
		case actAppendItem:
			n := max(1, st.count)
			prev := totalSeq
			totalSeq += n
			if subscribed && pendingLiveFrom == 0 {
				pendingLiveFrom = prev + 1
			}
		case actDeliverLiveGate:
			if subscribed && pendingLiveFrom > 0 && pendingLiveFrom <= totalSeq {
				for seq := pendingLiveFrom; seq <= totalSeq; seq++ {
					if reopened {
						catchUp = append(catchUp, seq)
					} else {
						beforeOpen = append(beforeOpen, seq)
					}
				}
				hubKnownSeq = totalSeq
				pendingLiveFrom = 0
			} else {
				pendingLiveFrom = 0
			}
		case actUnsubscribe:
			if subscribed {
				subscribed = false
				pendingLiveFrom = 0
				if everSubscribed && !reopened {
					leftOnce = true
				}
			}
		case actForegroundPull:
			if st.pullCanceled {
				continue
			}
			if st.pullErr {
				readsFailed++
			} else {
				readsOK++
			}
		case actPhysicalDrop:
			logBuf.WriteString("2026-11-23T09:10:00Z connection over link lost: EOF\n")
			logBuf.WriteString("2026-11-23T09:10:00Z connection ended\n")
			if !st.resumePresrvd {
				if wasOnline {
					offlineTrans++
				}
				wasOnline = false
			} else {
				wasOnline = true // resume (#10663) preserves logical availability
			}
		case actPongTimeout:
			logBuf.WriteString("2026-11-23T09:10:05Z link: no pong within 5s\n")
		case actWatchTimeout:
			logBuf.WriteString("2026-11-23T09:10:10Z session.watch slowbox: context deadline exceeded\n")
		}
	}
	var rep report
	rep.OfflineTransitions = offlineTrans
	rep.ReadsOK = readsOK
	rep.ReadsFailed = readsFailed
	rep.CatchUpItems = len(catchUp)
	if wantCatchUp > 0 && len(catchUp) >= wantCatchUp {
		rep.CatchUp = "100ms"
	} else {
		rep.CatchUp = fmt.Sprintf("incomplete (%d of %d items)", len(catchUp), wantCatchUp)
	}
	rep.scanHubLog(&logBuf)
	return covOutcome{
		rep:                 rep,
		wantCatchUp:         wantCatchUp,
		hubCursorAtReopen:   cursorAtReopen,
		deliveredBeforeOpen: beforeOpen,
		deliveredCatchUp:    catchUp,
	}
}

func genCoverageTrace(rng *rand.Rand) covTrace {
	p := rng.IntN(100)
	upRate := float64(50_000 + rng.IntN(250_000))
	downRate := float64(50_000 + rng.IntN(500_000))
	switch {
	case p < 55:
		// 55%: Witness family — Subscribe, observe one live item, leave, append k items, return.
		grown := 1 + rng.IntN(4)
		steps := []covStep{
			{kind: actSubscribe},
			{kind: actAppendItem, count: 1},
			{kind: actDeliverLiveGate},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: grown},
			{kind: actSubscribe},
			{kind: actForegroundPull},
		}
		if rng.IntN(3) == 0 {
			steps = append(steps, covStep{kind: actPhysicalDrop, resumePresrvd: rng.IntN(2) == 0})
		}
		return covTrace{bucket: 0, upRate: upRate, downRate: downRate, steps: steps}
	case p < 85:
		// 30%: Swap one neighboring independent step or release the opposite gate first.
		grown := 1 + rng.IntN(3)
		variant := rng.IntN(3)
		var steps []covStep
		switch variant {
		case 0:
			// Unsubscribe before the live push gate opens -> hub learns no cursor!
			steps = []covStep{
				{kind: actSubscribe},
				{kind: actAppendItem, count: 1},
				{kind: actUnsubscribe},
				{kind: actDeliverLiveGate},
				{kind: actAppendItem, count: grown},
				{kind: actSubscribe},
				{kind: actForegroundPull},
			}
		case 1:
			// Append before initial subscribe -> no live item pushed while watching!
			steps = []covStep{
				{kind: actAppendItem, count: 1},
				{kind: actSubscribe},
				{kind: actUnsubscribe},
				{kind: actAppendItem, count: grown},
				{kind: actSubscribe},
				{kind: actForegroundPull},
			}
		default:
			// Foreground pull released before reopen subscribe, followed by reopen + second pull + pong/watch telemetry.
			steps = []covStep{
				{kind: actSubscribe},
				{kind: actAppendItem, count: 1},
				{kind: actDeliverLiveGate},
				{kind: actUnsubscribe},
				{kind: actAppendItem, count: grown},
				{kind: actForegroundPull},
				{kind: actSubscribe},
			}
			if rng.IntN(2) == 0 {
				steps = append(steps, covStep{kind: actWatchTimeout})
			}
		}
		return covTrace{bucket: 1, upRate: upRate, downRate: downRate, steps: steps}
	default:
		// 15%: Other dependency-preserving schedules, including multi-item live progress & ordinary success.
		liveCount := 1 + rng.IntN(3)
		grown := 1 + rng.IntN(6)
		pulls := 1 + rng.IntN(4)
		steps := []covStep{
			{kind: actSubscribe},
			{kind: actAppendItem, count: liveCount},
			{kind: actDeliverLiveGate},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: grown},
			{kind: actSubscribe},
		}
		for i := range pulls {
			steps = append(steps, covStep{
				kind:         actForegroundPull,
				pullCanceled: i == pulls-1 && rng.IntN(3) == 0,
				pullErr:      rng.IntN(6) == 0,
			})
		}
		if rng.IntN(4) == 0 {
			steps = append(steps, covStep{kind: actPongTimeout})
		}
		return covTrace{bucket: 2, upRate: upRate, downRate: downRate, steps: steps}
	}
}

func assertCoverageOracle(t *testing.T, tr covTrace, out covOutcome) {
	t.Helper()
	// 1. Sequence-set oracle: catch-up occurs iff hub learned a cursor > 0 before reopen.
	if out.hubCursorAtReopen == 0 {
		if len(out.deliveredCatchUp) != 0 {
			t.Fatalf("no-cursor run delivered unexpected catch-up %v", out.deliveredCatchUp)
		}
		if soakClean(&out.rep, out.wantCatchUp) {
			t.Fatalf("vacuous no-cursor soak falsely passed soakClean: %+v (want=%d)", out.rep, out.wantCatchUp)
		}
	} else if out.wantCatchUp > 0 {
		wantSeq := make([]int, out.wantCatchUp)
		for i := range wantSeq {
			wantSeq[i] = out.hubCursorAtReopen + 1 + i
		}
		if !slices.Equal(out.deliveredCatchUp, wantSeq) {
			t.Fatalf("catch-up sequence mismatch: got %v, want %v", out.deliveredCatchUp, wantSeq)
		}
	}

	// 2. Physical transport-loss oracle: StreamDrops must fail soakClean and flip verdictOf even when OfflineTransitions == 0.
	verdict := verdictOf(&out.rep)
	if out.rep.OfflineTransitions > 0 || out.rep.StreamDrops > 0 {
		if verdict == "stayed online" {
			t.Fatalf("verdict hid transport loss: OfflineTransitions=%d StreamDrops=%d verdict=%q",
				out.rep.OfflineTransitions, out.rep.StreamDrops, verdict)
		}
		if soakClean(&out.rep, out.wantCatchUp) {
			t.Fatalf("soakClean ignored transport loss: %+v", out.rep)
		}
	} else if verdict != "stayed online" {
		t.Fatalf("unexpected non-online verdict %q for %+v", verdict, out.rep)
	}

	// 3. Pong/watch timeouts and failed/missing foreground pulls must prevent soakClean.
	if out.rep.PongTimeouts > 0 || out.rep.WatchTimeouts > 0 || out.rep.ReadsOK == 0 || out.rep.ReadsFailed > 0 || out.wantCatchUp == 0 {
		if soakClean(&out.rep, out.wantCatchUp) {
			t.Fatalf("soakClean passed despite degraded/vacuous counters: %+v (want=%d)", out.rep, out.wantCatchUp)
		}
	} else if out.hubCursorAtReopen > 0 && out.rep.OfflineTransitions == 0 && out.rep.StreamDrops == 0 {
		if !soakClean(&out.rep, out.wantCatchUp) {
			t.Fatalf("clean non-empty catch-up soak rejected: %+v (want=%d)", out.rep, out.wantCatchUp)
		}
	}
}

// shrinkCoverageTrace deterministically shrinks a failing schedule by deleting independent steps
// and shrinking item counts down to 1 while preserving failure of pred.
func shrinkCoverageTrace(tr covTrace, pred func(covTrace) bool) covTrace {
	cur := covTrace{bucket: tr.bucket, upRate: tr.upRate, downRate: tr.downRate, steps: slices.Clone(tr.steps)}
	changed := true
	for changed {
		changed = false
		for i := 0; i < len(cur.steps); i++ {
			cand := covTrace{bucket: cur.bucket, upRate: cur.upRate, downRate: cur.downRate,
				steps: slices.Delete(slices.Clone(cur.steps), i, i+1)}
			if len(cand.steps) > 0 && pred(cand) {
				cur = cand
				changed = true
				break
			}
		}
		for i := range cur.steps {
			if cur.steps[i].count > 1 {
				cand := covTrace{bucket: cur.bucket, upRate: cur.upRate, downRate: cur.downRate, steps: slices.Clone(cur.steps)}
				cand.steps[i].count = 1
				if pred(cand) {
					cur = cand
					changed = true
				}
			}
		}
	}
	return cur
}

func TestSlowlinksoakCoverageHistoryProperty(t *testing.T) {
	// Mandatory witness (historical_bugs.json): Subscribe, observe one live item, leave, append one item and return.
	witness := covTrace{
		upRate: 80_000, downRate: 160_000,
		steps: []covStep{
			{kind: actSubscribe},
			{kind: actAppendItem, count: 1},
			{kind: actDeliverLiveGate},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: 1},
			{kind: actSubscribe},
			{kind: actForegroundPull},
		},
	}
	wOut := evalCoverageModel(witness)
	assertCoverageOracle(t, witness, wOut)
	if !slices.Equal(wOut.deliveredBeforeOpen, []int{3}) || !slices.Equal(wOut.deliveredCatchUp, []int{4}) {
		t.Fatalf("mandatory witness sequences: live=%v catchUp=%v", wOut.deliveredBeforeOpen, wOut.deliveredCatchUp)
	}
	if !soakClean(&wOut.rep, wOut.wantCatchUp) {
		t.Fatalf("mandatory witness must pass soakClean: %+v", wOut.rep)
	}

	// Paired no-cursor control: without observing the live push before leaving, catch-up is empty and rejected.
	noCursor := covTrace{
		upRate: 80_000, downRate: 160_000,
		steps: []covStep{
			{kind: actSubscribe},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: 1},
			{kind: actSubscribe},
			{kind: actForegroundPull},
		},
	}
	ncOut := evalCoverageModel(noCursor)
	assertCoverageOracle(t, noCursor, ncOut)
	if len(ncOut.deliveredCatchUp) != 0 || soakClean(&ncOut.rep, ncOut.wantCatchUp) {
		t.Fatalf("no-cursor control must produce zero catch-up and fail soakClean: %+v", ncOut.rep)
	}

	// Deterministic seeded property run with 55% / 30% / 15% weighting.
	rng := rand.New(rand.NewPCG(seedSlowlinksoakCoverage, seedSlowlinksoakCoverage^0x9e3779b97f4a7c15))
	var buckets [3]int
	const trials = 240
	for range trials {
		tr := genCoverageTrace(rng)
		buckets[tr.bucket]++
		out := evalCoverageModel(tr)
		assertCoverageOracle(t, tr, out)
	}
	if buckets[0] == 0 || buckets[1] == 0 || buckets[2] == 0 {
		t.Fatalf("degenerate sampling distribution: %v", buckets)
	}

	// HubLog 20-line cap & 4-counter classification property check.
	var logInput bytes.Buffer
	for i := range 30 {
		fmt.Fprintf(&logInput, "line %d: no pong within 5s\n", i)
		fmt.Fprintf(&logInput, "line %d: session.watch slowbox: context deadline exceeded\n", i)
		fmt.Fprintf(&logInput, "line %d: connection ended\n", i)
		fmt.Fprintf(&logInput, "line %d: connection over link lost\n", i)
		fmt.Fprintf(&logInput, "line %d: unrelated info log\n", i)
	}
	var capped report
	capped.scanHubLog(&logInput)
	if capped.PongTimeouts != 30 || capped.WatchTimeouts != 30 || capped.ConnectionsEnded != 30 || capped.StreamDrops != 30 {
		t.Fatalf("unexpected log counter totals: %+v", capped)
	}
	if len(capped.HubLog) != 20 {
		t.Fatalf("HubLog cap = %d, want 20", len(capped.HubLog))
	}
}

func TestSlowlinksoakCoverageMutationAndShrink(t *testing.T) {
	// Mutation A (historical_bugs.json): Permit a soak to pass with zero catch-up range / vacuous no-cursor run.
	mutatedVacuousPass := func(rep *report, _ int) bool {
		return rep.OfflineTransitions == 0 && rep.StreamDrops == 0 && rep.ReadsOK > 0 && rep.ReadsFailed == 0
	}
	noisyNoCursor := covTrace{
		steps: []covStep{
			{kind: actSubscribe},
			{kind: actForegroundPull, pullCanceled: true},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: 5},
			{kind: actSubscribe},
			{kind: actForegroundPull},
			{kind: actForegroundPull},
		},
	}
	disagreesVacuous := func(tr covTrace) bool {
		out := evalCoverageModel(tr)
		return mutatedVacuousPass(&out.rep, out.wantCatchUp) != soakClean(&out.rep, out.wantCatchUp)
	}
	if !disagreesVacuous(noisyNoCursor) {
		t.Fatal("mutation A (allow zero catch-up) was not detected")
	}
	shrunkA := shrinkCoverageTrace(noisyNoCursor, disagreesVacuous)
	if len(shrunkA.steps) > 4 {
		t.Fatalf("shrunk vacuous witness not minimal (%d steps): %+v", len(shrunkA.steps), shrunkA.steps)
	}

	// Mutation B (historical_bugs.json): Count only logical offline transitions (ignoring resume-masked StreamDrops).
	mutatedLogicalVerdict := func(rep *report) string {
		if rep.OfflineTransitions > 0 {
			return fmt.Sprintf("went offline %d time(s)", rep.OfflineTransitions)
		}
		return "stayed online"
	}
	noisyResumedDrop := covTrace{
		steps: []covStep{
			{kind: actSubscribe},
			{kind: actAppendItem, count: 4},
			{kind: actDeliverLiveGate},
			{kind: actUnsubscribe},
			{kind: actAppendItem, count: 6},
			{kind: actSubscribe},
			{kind: actForegroundPull},
			{kind: actForegroundPull},
			{kind: actPhysicalDrop, resumePresrvd: true},
		},
	}
	disagreesDrop := func(tr covTrace) bool {
		out := evalCoverageModel(tr)
		return out.rep.OfflineTransitions == 0 && out.rep.StreamDrops > 0 &&
			mutatedLogicalVerdict(&out.rep) != verdictOf(&out.rep)
	}
	if !disagreesDrop(noisyResumedDrop) {
		t.Fatal("mutation B (logical-only offline verdict) was not detected")
	}
	shrunkB := shrinkCoverageTrace(noisyResumedDrop, disagreesDrop)
	if len(shrunkB.steps) != 1 || shrunkB.steps[0].kind != actPhysicalDrop {
		t.Fatalf("shrunk resume-masked drop witness = %+v, want single physical drop", shrunkB.steps)
	}
}

// syntheticSoakHub plays the hub HTTP + WebSocket endpoints over real sockets so soakSession,
// startProxy (asymmetric shaping), dialApp, online, and appendTranscript run end-to-end in <100ms.
type syntheticSoakHub struct {
	mu            sync.Mutex
	transcript    string
	requireCursor bool
	hubKnownSeq   int
	lastFileLines int
	onlineErr     string
	wsSubs        map[*websocket.Conn]bool
}

func startSyntheticSoakHub(t *testing.T, transcript, token string, requireCursor bool) (string, *syntheticSoakHub) {
	t.Helper()
	sh := &syntheticSoakHub{
		transcript:    transcript,
		requireCursor: requireCursor,
		wsSubs:        map[*websocket.Conn]bool{},
	}
	ln, err := osproc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	checkAuth := func(r *http.Request) bool {
		return r.Header.Get("Authorization") == "Bearer "+token
	}
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r) {
			http.Error(w, `{"code":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("GET /api/v1/machines", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r) {
			http.Error(w, `{"code":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		sh.mu.Lock()
		reason := sh.onlineErr
		sh.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"machines": []map[string]any{{"id": machine, "online": reason == "", "error": reason}},
		})
	})
	mux.HandleFunc("GET /api/v1/sessions/"+machine+"/"+session+"/items", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r) {
			http.Error(w, `{"code":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("after_seq") != "2" || r.URL.Query().Get("lazy_images") != "1" {
			http.Error(w, `{"code":"bad_query"}`, http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"from_seq":2,"to_seq":8,"more_after":false,"items":[]}`)
	})
	mux.HandleFunc("/api/v1/ws", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			sh.mu.Lock()
			delete(sh.wsSubs, c)
			sh.mu.Unlock()
			_ = c.CloseNow()
		}()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"hello"}`))
		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var cmd struct{ Type string }
			if json.Unmarshal(data, &cmd) != nil {
				continue
			}
			switch cmd.Type {
			case "subscribe":
				sh.onSubscribe(r.Context(), c)
			case "unsubscribe":
				sh.mu.Lock()
				delete(sh.wsSubs, c)
				sh.mu.Unlock()
			}
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	ctx, cancel := context.WithCancel(context.Background())
	go sh.pollTranscript(ctx)
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
	})
	return "http://" + ln.Addr().String(), sh
}

func (sh *syntheticSoakHub) readTranscriptIDs() []string {
	b, err := os.ReadFile(sh.transcript)
	if err != nil {
		return nil
	}
	var ids []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		var row struct {
			UUID string `json:"uuid"`
		}
		if json.Unmarshal(sc.Bytes(), &row) == nil && row.UUID != "" {
			ids = append(ids, row.UUID)
		}
	}
	return ids
}

func (sh *syntheticSoakHub) pushRange(ctx context.Context, c *websocket.Conn, ids []string) {
	items := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		it := map[string]any{"id": id}
		if strings.HasPrefix(id, "s") {
			// Catch-up strips inline image data for lazy_images subscribers (#13731 -> 0 inline bytes).
			it["image"] = map[string]any{"data": ""}
		}
		items = append(items, it)
	}
	payload, _ := json.Marshal(items)
	// Escaped member names and values are legal JSON on the WebSocket.
	frame := fmt.Sprintf(`{"type":"i\u0074ems","session_id":%q,"i\u0074ems":%s}`, session, payload)
	_ = c.Write(ctx, websocket.MessageText, []byte(frame))
}

func (sh *syntheticSoakHub) onSubscribe(ctx context.Context, c *websocket.Conn) {
	sh.mu.Lock()
	ids := sh.readTranscriptIDs()
	sh.lastFileLines = len(ids)
	sh.wsSubs[c] = true
	var catchUp []string
	if sh.requireCursor {
		if sh.hubKnownSeq > 0 && len(ids) > sh.hubKnownSeq {
			catchUp = slices.Clone(ids[sh.hubKnownSeq:])
			sh.hubKnownSeq = len(ids)
		}
	}
	sh.mu.Unlock()
	if len(catchUp) > 0 {
		sh.pushRange(ctx, c, catchUp)
	}
}

func (sh *syntheticSoakHub) pollTranscript(ctx context.Context) {
	tk := time.NewTicker(2 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			sh.mu.Lock()
			ids := sh.readTranscriptIDs()
			if len(ids) > sh.lastFileLines {
				added := slices.Clone(ids[sh.lastFileLines:])
				sh.lastFileLines = len(ids)
				var subs []*websocket.Conn
				for c := range sh.wsSubs {
					subs = append(subs, c)
				}
				if len(subs) > 0 {
					sh.hubKnownSeq = len(ids)
				}
				sh.mu.Unlock()
				for _, c := range subs {
					sh.pushRange(ctx, c, added)
				}
				continue
			}
			sh.mu.Unlock()
		}
	}
}

func TestSlowlinksoakCoverageRealSoakSessionHarness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	transcript := filepath.Join(dir, "session.jsonl")
	const token = "test-soak-token"
	user0 := fmt.Sprintf(`{"type":"user","uuid":"u0","timestamp":"2026-11-23T09:00:00Z","cwd":"/work","sessionId":%q,"message":{"role":"user","content":"start"}}`, session)
	_, aerr := appendTranscript(transcript, 0, 0, user0, assistantLine(0, "Starting."))
	if aerr != nil {
		t.Fatal(aerr)
	}

	hubAddr, _ := startSyntheticSoakHub(t, transcript, token, true)
	targetHost := strings.TrimPrefix(hubAddr, "http://")

	// Asymmetric shaping proxy in front of the hub (uplink slower than downlink).
	px, err := startProxy(ctx, "127.0.0.1:0", targetHost,
		netshape.Config{Rate: 2 << 20, Delay: time.Millisecond, Queue: 128 << 10},
		netshape.Config{Rate: 4 << 20, Delay: time.Millisecond, Queue: 128 << 10},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer px.ln.Close()

	proxiedHub := "http://" + px.ln.Addr().String()
	api := soakAPI{hub: proxiedHub, token: token}
	rep, err := soakSession(ctx, api, transcript, "", 2, 0.02, 40*time.Millisecond, 4*time.Millisecond, px, &report{})
	if err != nil {
		t.Fatalf("soakSession failed: %v", err)
	}
	const want = 4 // 2 shots * (screenshot + assistant)
	if !soakClean(rep, want) {
		t.Fatalf("expected clean catch-up soak report, got %+v", rep)
	}
	if rep.ImageBytesPushed != 0 {
		t.Fatalf("lazy_images catch-up pushed %d inline image bytes, want 0", rep.ImageBytesPushed)
	}
	if rep.ProxyConnections < 1 || rep.UploadBytes <= 0 {
		t.Fatalf("expected proxy traffic recorded, got conns=%d up=%d", rep.ProxyConnections, rep.UploadBytes)
	}

	// Inject a resume-masked physical drop in hub log: verdictOf and soakClean must flag it!
	rep.scanHubLog(strings.NewReader("2026-11-23T09:05:00Z connection over link lost: reset\n"))
	if rep.OfflineTransitions != 0 || rep.StreamDrops != 1 {
		t.Fatalf("expected OfflineTransitions=0 StreamDrops=1, got %+v", rep)
	}
	if soakClean(rep, want) || verdictOf(rep) == "stayed online" {
		t.Fatalf("resume-masked physical drop was hidden: verdict=%q rep=%+v", verdictOf(rep), rep)
	}
}

// -----------------------------------------------------------------------------
// 2. SLOWLINKSOAK-TIMESTAMPS (#13781, cb74bd1b8b86a2293c3073cb9ee95ce781730594)
// -----------------------------------------------------------------------------

// TestSlowlinksoakTimestampSubprocessHelper is re-executed in isolated child processes under
// distinct TZ environment variables so Go's runtime initializes time.Local from the host TZ.
func TestSlowlinksoakTimestampSubprocessHelper(t *testing.T) {
	if os.Getenv("SLOWLINKSOAK_TZ_HELPER") != "1" {
		return
	}
	mutateLocal := os.Getenv("SLOWLINKSOAK_MUTATE_LOCAL") == "1"
	for i, part := range strings.Split(os.Getenv("SLOWLINKSOAK_TS_BATCH"), ",") {
		if part == "" {
			continue
		}
		ns, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Unix(0, ns)
		if mutateLocal {
			// Historical defect before #13781: formatted in host's time.Local without UTC Z.
			fmt.Printf("SUBPROC_LINE %d %s slowlinksoak: step-%d\n", i, at.In(time.Local).Format("15:04:05"), i) //nolint:gosimple
		} else {
			fmt.Printf("SUBPROC_LINE %d %s", i, sayAt(at, "step-%d", i))
		}
	}
	if os.Getenv("SLOWLINKSOAK_HOLD_STDIN") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

type tzSpec struct {
	name string
	loc  *time.Location
}

func loadTestZones(t *testing.T) []tzSpec {
	t.Helper()
	names := []string{
		"UTC",
		"America/Los_Angeles",
		"America/New_York",
		"Asia/Kolkata",
		"Asia/Shanghai",
		"Asia/Tokyo",
		"Pacific/Auckland",
	}
	out := make([]tzSpec, 0, len(names))
	for _, name := range names {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatalf("LoadLocation(%q): %v", name, err)
		}
		out = append(out, tzSpec{name: name, loc: loc})
	}
	return out
}

func runSubprocessFormatter(homeDir, tz string, instants []time.Time, mutateLocal bool) ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	parts := make([]string, len(instants))
	for i, ts := range instants {
		parts[i] = strconv.FormatInt(ts.UnixNano(), 10)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSlowlinksoakTimestampSubprocessHelper$")
	mut := "0"
	if mutateLocal {
		mut = "1"
	}
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + homeDir,
		"TZ=" + tz,
		"SLOWLINKSOAK_TZ_HELPER=1",
		"SLOWLINKSOAK_MUTATE_LOCAL=" + mut,
		"SLOWLINKSOAK_TS_BATCH=" + strings.Join(parts, ","),
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("subprocess TZ=%s failed: %v\n%s", tz, err, out)
	}
	got := make([]string, 0, len(instants))
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, "SUBPROC_LINE "); ok {
			_, formatted, _ := strings.Cut(rest, " ")
			got = append(got, formatted)
		}
	}
	if len(got) != len(instants) {
		return nil, fmt.Errorf("TZ=%s returned %d lines, want %d:\n%s", tz, len(got), len(instants), out)
	}
	return got, nil
}

func differentCalendarDays(ts time.Time, a, b *time.Location) bool {
	y1, m1, d1 := ts.In(a).Date()
	y2, m2, d2 := ts.In(b).Date()
	return y1 != y2 || m1 != m2 || d1 != d2
}

func genTimestampInstants(rng *rand.Rand, n int, west, east *time.Location) ([]time.Time, [3]int) {
	baseMidnight := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	out := make([]time.Time, 0, n)
	var buckets [3]int
	for len(out) < n {
		p := rng.IntN(100)
		switch {
		case p < 55:
			// 55%: Witness variants — UTC instants near midnight that fall on different calendar days across zones.
			buckets[0]++
			sec := rng.IntN(16*3600) - 8*3600 // [-8h, +8h) around UTC midnight splits Los_Angeles vs Tokyo
			ts := baseMidnight.Add(time.Duration(sec) * time.Second)
			if !differentCalendarDays(ts, west, east) {
				ts = baseMidnight.Add(-15 * time.Minute)
			}
			out = append(out, ts)
		case p < 85:
			// 30%: Boundary minus 1s, exact, plus 1s, half-hour boundary, or adjacent timer order.
			buckets[1]++
			deltas := []time.Duration{
				-time.Second, 0, time.Second,
				-30*time.Minute - time.Second, -30 * time.Minute, -30*time.Minute + time.Second,
				8*time.Hour - time.Second, 8 * time.Hour, 8*time.Hour + time.Second,
			}
			d := deltas[rng.IntN(len(deltas))]
			out = append(out, baseMidnight.Add(d))
			if len(out) < n && rng.IntN(2) == 0 {
				out = append(out, baseMidnight.Add(d+time.Second))
			}
		default:
			// 15%: Interior of supported range with ordinary forward progress.
			buckets[2]++
			dayOffset := rng.IntN(365) * 24 * 3600
			sec := 3600 + rng.IntN(22*3600)
			out = append(out, baseMidnight.Add(time.Duration(dayOffset+sec)*time.Second))
		}
	}
	return out, buckets
}

func TestSlowlinksoakTimestampsHistoryProperty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	zones := loadTestZones(t)
	west, east := zones[1].loc, zones[5].loc // America/Los_Angeles vs Asia/Tokyo

	// Owned listener & process non-inheritance harness (#7765 / #13781):
	// Start synthetic upstream peer + startProxy (both via osproc.Listen), open a live proxied connection,
	// spawn a held child subprocess, close the parent sockets while the child lives, and verify immediate EOF.
	peerLn, err := osproc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peerLn.Close()
	peerEOF := make(chan string, 1)
	go func() {
		c, err := peerLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf, _ := io.ReadAll(c)
		peerEOF <- string(buf)
	}()

	px, err := startProxy(ctx, "127.0.0.1:0", peerLn.Addr().String(), netshape.Config{}, netshape.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", px.ln.Addr().String())
	if err != nil {
		px.ln.Close()
		t.Fatal(err)
	}
	// Mandatory witness instant: 2026-11-23T23:45:07Z falls on 2026-11-23 in America/Los_Angeles and 2026-11-24 in Asia/Tokyo.
	witnessInstant := time.Date(2026, 11, 23, 23, 45, 7, 0, time.UTC)
	if !differentCalendarDays(witnessInstant, west, east) {
		t.Fatal("mandatory witness must fall on different calendar days in America/Los_Angeles and Asia/Tokyo")
	}
	peerTrace := fmt.Sprintf("%sZ peer: event-0", witnessInstant.UTC().Format("15:04:05"))
	if _, err := io.WriteString(conn, peerTrace); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childInR, childInW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, exe, "-test.run=^TestSlowlinksoakTimestampSubprocessHelper$")
	child.Stdin = childInR
	child.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + t.TempDir(),
		"TZ=Asia/Tokyo",
		"SLOWLINKSOAK_TZ_HELPER=1",
		"SLOWLINKSOAK_HOLD_STDIN=1",
		"SLOWLINKSOAK_TS_BATCH=" + strconv.FormatInt(witnessInstant.UnixNano(), 10),
	}
	var childOut bytes.Buffer
	child.Stdout = &childOut
	child.Stderr = &childOut
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	_ = childInR.Close()

	// Close client + proxy while child is still alive holding stdin: peer must observe EOF without hanging (#13781).
	_ = conn.Close()
	_ = px.ln.Close()
	select {
	case gotPeer := <-peerEOF:
		if gotPeer != peerTrace {
			t.Fatalf("peer trace = %q, want %q", gotPeer, peerTrace)
		}
	case <-time.After(3 * time.Second):
		_ = childInW.Close()
		_ = child.Process.Kill()
		t.Fatal("upstream peer did not observe EOF while child lived: listener/socket leaked across exec")
	}
	_ = childInW.Close()
	if err := child.Wait(); err != nil {
		t.Fatalf("held child failed: %v\n%s", err, childOut.String())
	}

	// Deterministic seeded property suite across isolated subprocesses run concurrently across all host zones.
	rng := rand.New(rand.NewPCG(seedSlowlinksoakTimestamps, seedSlowlinksoakTimestamps^0x9e3779b97f4a7c15))
	instants, buckets := genTimestampInstants(rng, 160, west, east)
	instants = append([]time.Time{witnessInstant}, instants...)
	if buckets[0] == 0 || buckets[1] == 0 || buckets[2] == 0 {
		t.Fatalf("degenerate timestamp bucket distribution: %v", buckets)
	}

	wantLines := make([]string, len(instants))
	for i, ts := range instants {
		wantLines[i] = fmt.Sprintf("%sZ slowlinksoak: step-%d", ts.UTC().Format("15:04:05"), i)
	}
	if !strings.HasPrefix(wantLines[0], strings.Fields(peerTrace)[0]+" ") {
		t.Fatalf("UTC correlation mismatch between sayAt %q and peer %q", wantLines[0], peerTrace)
	}

	subHome := t.TempDir()
	results := make([][]string, len(zones))
	errs := make([]error, len(zones))
	var wg sync.WaitGroup
	for idx, z := range zones {
		wg.Add(1)
		go func(i int, zoneName string) {
			defer wg.Done()
			results[i], errs[i] = runSubprocessFormatter(subHome, zoneName, instants, false)
		}(idx, z.name)
	}
	wg.Wait()
	for idx, z := range zones {
		if errs[idx] != nil {
			t.Fatal(errs[idx])
		}
		got := results[idx]
		if !slices.Equal(got, wantLines) {
			for i := range wantLines {
				if got[i] != wantLines[i] {
					t.Fatalf("TZ=%s mismatch at step %d (%s): got %q, want %q",
						z.name, i, instants[i].UTC().Format(time.RFC3339), got[i], wantLines[i])
				}
			}
		}
	}
}

// shrinkTimestampTimeline deletes unrelated events and bisects the remaining instant toward
// UTC midnight (2026-11-24T00:00:00Z) while preserving cross-zone disagreement + calendar-day split.
func shrinkTimestampTimeline(timeline []time.Time, pred func([]time.Time) bool) []time.Time {
	cur := slices.Clone(timeline)
	for len(cur) > 1 {
		shrunk := false
		for i := range cur {
			cand := slices.Delete(slices.Clone(cur), i, i+1)
			if pred(cand) {
				cur = cand
				shrunk = true
				break
			}
		}
		if !shrunk {
			break
		}
	}
	if len(cur) == 1 {
		target := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
		lo, hi := int64(0), cur[0].Sub(target).Nanoseconds()
		for abs64(hi-lo) > int64(time.Second) {
			mid := lo + (hi-lo)/2
			cand := []time.Time{target.Add(time.Duration(mid))}
			if pred(cand) {
				hi = mid
			} else {
				lo = mid
			}
		}
		for _, sec := range []time.Duration{0, -time.Second, time.Second} {
			cand := []time.Time{target.Add(sec)}
			if pred(cand) {
				return cand
			}
		}
		cur[0] = target.Add(time.Duration(hi))
	}
	return cur
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func TestSlowlinksoakTimestampsMutationAndShrink(t *testing.T) {
	zones := loadTestZones(t)
	west, east := zones[1].loc, zones[5].loc // America/Los_Angeles vs Asia/Tokyo
	witness := time.Date(2026, 11, 23, 23, 45, 7, 0, time.UTC)

	subHome := t.TempDir()
	var pstOut, jstOut []string
	var pstErr, jstErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		pstOut, pstErr = runSubprocessFormatter(subHome, "America/Los_Angeles", []time.Time{witness}, true)
	}()
	go func() {
		defer wg.Done()
		jstOut, jstErr = runSubprocessFormatter(subHome, "Asia/Tokyo", []time.Time{witness}, true)
	}()
	wg.Wait()
	if pstErr != nil || jstErr != nil {
		t.Fatalf("subprocess err: pst=%v jst=%v", pstErr, jstErr)
	}
	if pstOut[0] == jstOut[0] {
		t.Fatalf("local-zone mutation unexpectedly agreed across America/Los_Angeles and Asia/Tokyo: %q", pstOut[0])
	}

	// Multi-step timeline shrink under local-zone mutation oracle -> single date-splitting UTC instant.
	multi := []time.Time{
		time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 11, 23, 18, 30, 45, 0, time.UTC),
		time.Date(2026, 11, 24, 6, 15, 22, 0, time.UTC),
	}
	pred := func(ts []time.Time) bool {
		for _, at := range ts {
			a := at.In(west).Format("15:04:05")
			b := at.In(east).Format("15:04:05")
			if a != b && differentCalendarDays(at, west, east) {
				return true
			}
		}
		return false
	}
	if !pred(multi) {
		t.Fatal("initial multi-event timeline must fail local-zone mutation oracle")
	}
	shrunk := shrinkTimestampTimeline(multi, pred)
	if len(shrunk) != 1 || !differentCalendarDays(shrunk[0], west, east) {
		t.Fatalf("shrunk timeline = %v, want 1 instant splitting calendar days", shrunk)
	}
	boundaryDist := abs64(int64(shrunk[0].Sub(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC))))
	if boundaryDist > int64(time.Second) {
		t.Fatalf("shrunk instant %s is %s from UTC midnight, want <= 1s", shrunk[0].UTC().Format(time.RFC3339), time.Duration(boundaryDist))
	}
}

func TestSlowlinksoakCLIAndReportSchema(t *testing.T) {
	// Verify report JSON schema retains all 19 documented keys when populated.
	sample := &report{
		Label: "after", Link: "100000 B/s each way, RTT 300ms, 256 KiB buffered",
		Computer: "/bin", SessionBytes: 1024, OfflineTransitions: 1, OfflineReasons: []string{"+2s offline"},
		PongTimeouts: 1, WatchTimeouts: 1, ConnectionsEnded: 1, StreamDrops: 1,
		CatchUp: "1.2s", CatchUpItems: 40, ImageBytesPushed: 0,
		ReadsOK: 10, ReadsFailed: 0, SlowestRead: "200ms",
		ProxyConnections: 2, UploadBytes: 4096, HubLog: []string{"connection ended"},
	}
	path := filepath.Join(t.TempDir(), "report.json")
	if err := writeJSON(path, sample); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"label", "link", "computer_binaries", "session_bytes",
		"offline_transitions", "offline_reasons", "pong_timeouts", "watch_timeouts",
		"connections_ended", "stream_drops", "catch_up", "catch_up_items",
		"image_bytes_pushed", "reads_ok", "reads_failed", "slowest_read",
		"proxy_connections", "upload_bytes", "hub_log_lines",
	} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("report.json missing documented key %q", key)
		}
	}
}

func BenchmarkScanHubLog(b *testing.B) {
	var buf bytes.Buffer
	for i := range 2000 {
		if i%200 == 0 {
			buf.WriteString("2026-11-23T09:00:00Z connection over link lost: EOF\n")
		} else {
			buf.WriteString("2026-11-23T09:00:00Z hub: ordinary debug telemetry line with session progress\n")
		}
	}
	data := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var rep report
		rep.scanHubLog(bytes.NewReader(data))
	}
}

func BenchmarkAppendTranscript(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		p := filepath.Join(dir, strconv.Itoa(i)+".jsonl")
		_, err := appendTranscript(p, 20, 64<<10)
		if err != nil {
			b.Fatal(err)
		}
		_ = os.Remove(p)
	}
}

func BenchmarkShapedProxyRelay(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	echoLn, err := osproc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				bp := copyBufs.Get().(*[]byte)
				_, _ = io.CopyBuffer(c, c, *bp)
				copyBufs.Put(bp)
			}()
		}
	}()
	px, err := startProxy(ctx, "127.0.0.1:0", echoLn.Addr().String(), netshape.Config{}, netshape.Config{})
	if err != nil {
		b.Fatal(err)
	}
	defer px.ln.Close()
	payload := bytes.Repeat([]byte("x"), 64<<10)
	recv := make([]byte, len(payload))
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for range b.N {
		c, err := net.Dial("tcp", px.ln.Addr().String())
		if err != nil {
			b.Fatal(err)
		}
		go func() {
			_, _ = c.Write(payload)
		}()
		if _, err := io.ReadFull(c, recv); err != nil {
			_ = c.Close()
			b.Fatal(err)
		}
		_ = c.Close()
	}
}

// TestSlowlinksoakWSMsgLazyImagePlaceholder verifies that wsMsg decodes real
// lazy_images placeholder objects containing non-string fields (bool lazy,
// int size/width/height) and session_id regardless of JSON key ordering.
func TestSlowlinksoakWSMsgLazyImagePlaceholder(t *testing.T) {
	raw := []byte(`{"items":[{"id":"img-1","image":{"mime":"image/png","data":"","lazy":true,"size":196608,"width":1024,"height":768}},{"id":"txt-1","image":{"mime":"image/png","data":"YWJj"}}],"type":"items","session_id":"` + session + `"}`)
	var m wsMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal lazy image placeholder: %v", err)
	}
	if m.Type != "items" || m.SessionID != session || len(m.Items) != 2 {
		t.Fatalf("unexpected decoded envelope: %+v", m)
	}
	if m.Items[0].ID != "img-1" || m.Items[0].Image == nil || m.Items[0].Image.Data != "" {
		t.Fatalf("unexpected lazy image item: %+v", m.Items[0])
	}
	if m.Items[1].ID != "txt-1" || m.Items[1].Image == nil || m.Items[1].Image.Data != "YWJj" {
		t.Fatalf("unexpected inline image item: %+v", m.Items[1])
	}
}
