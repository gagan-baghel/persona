package overviewdigest

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Stable reason codes. Clients map these to localized labels; unknown codes are ignored by older clients.
const (
	CodeOwnerDecisionWaitingAge = "owner_decision_waiting_age"
	CodeAcceptanceWaitingAge    = "acceptance_waiting_age"
	CodeIrreversible            = "irreversible"
	CodeOverdue                 = "overdue"
	CodeLifecycleExpired        = "lifecycle_expired"
	CodeLifecycleNeedsRecheck   = "lifecycle_needs_recheck"
	CodeRecipientInvalid        = "recipient_invalid"
	CodeBlocksChildren          = "blocks_children"
	CodeP0Card                  = "p0_card"
	CodeP1Card                  = "p1_card"
	CodePriorityHigh            = "priority_high"
	CodeDeterministicBackoff    = "deterministic_backoff"
)

// Item kinds used in PriorityItem.Kind.
const (
	KindTodo       = "todo"
	KindAsk        = "ask"
	KindAcceptance = "acceptance"
	KindDecision   = "decision"
	KindTask       = "task"
)

// Grouping axes.
const (
	AxisCategory  = "category"
	AxisDirection = "direction"
	AxisProject   = "project"
)

// ClusterUngrouped is the stable key for items with no value on the requested axis. It never collides with a
// category id (cat_…), a direction conversation id or a project slug.
const ClusterUngrouped = "ungrouped"

// LifecycleUnset is the cluster map key for rows whose lifecycle_state is still empty.
const LifecycleUnset = "unset"

// Stable age-bucket keys for cluster age distributions.
const (
	AgeBucketLT1D  = "lt_1d"
	AgeBucketD1_7  = "d1_7"
	AgeBucketD7_30 = "d7_30"
	AgeBucketGT30D = "gt_30d"
)

const (
	// DefaultTopN is the ranked list length when the request names no limit.
	DefaultTopN = 10
	// MaxTopN bounds the query limit so one read cannot dominate the page.
	MaxTopN = 50

	// Additive score weights. Every weight is a hard-signal contribution; the total is deterministic and the
	// reasons explain every point. The ordering tests pin these values.
	weightP0Card                = 300
	weightP1Card                = 150
	weightOwnerWaitingBase      = 100
	weightWaitingHour           = 1 // one point per waiting hour
	weightWaitingHourCap        = 168
	weightRecipientInvalid      = 120
	weightLifecycleExpired      = 90
	weightOverdueDue            = 70
	weightOverdueRemind         = 30
	weightLifecycleNeedsRecheck = 45
	weightIrreversible          = 55
	weightBlocksChild           = 12
	weightBlocksChildCap        = 10
	weightPriorityHigh          = 40
	weightBackoffBase           = 110
	weightBackoffFail           = 10
	weightBackoffFailCap        = 5
	weightBackoffActive         = 40
)

// NormalizeAxis maps a request axis to one of category/direction/project; empty or unknown values default to
// category, the catalog axis the web switch opens on.
func NormalizeAxis(axis string) string {
	switch strings.TrimSpace(axis) {
	case AxisDirection:
		return AxisDirection
	case AxisProject:
		return AxisProject
	case AxisCategory, "":
		return AxisCategory
	default:
		return AxisCategory
	}
}

// ParseLimit parses the Top-N query limit; an empty/invalid/negative/overflow value yields 0 (Build applies the
// default). strconv.Atoi rejects oversized numbers instead of wrapping a manual digit loop.
func ParseLimit(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Build derives the digest from the wired input. It is pure apart from using in.Now (the caller supplies the
// clock; a zero Now falls back to time.Now so the HTTP handler stays convenient). Output ordering never depends
// on map iteration or input order beyond the documented tie-breakers.
func Build(in assistantwire.OverviewDigestInput) assistantwire.OverviewDigest {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	axis := NormalizeAxis(in.Axis)
	limit := in.TopNLimit
	if limit <= 0 {
		limit = DefaultTopN
	}
	if limit > MaxTopN {
		limit = MaxTopN
	}

	d := assistantwire.OverviewDigest{Axis: axis, GeneratedAt: now}

	// Blocked-child counts from part_of edges among open rows (the same edge the board folding uses).
	childCounts := make(map[string]int, len(in.Items))
	openCount, waitingOwner, acceptancePending := 0, 0, 0
	for i := range in.Items {
		it := &in.Items[i]
		if !it.Open {
			continue
		}
		openCount++
		switch digestWaitKind(*it) {
		case assistantwire.OverviewDigestWaitDecision:
			waitingOwner++
		case assistantwire.OverviewDigestWaitAcceptance:
			acceptancePending++
		}
		if parent := strings.TrimSpace(it.PartOf); parent != "" {
			childCounts[parent]++
		}
	}

	superseded := supersededObservationSources(in.Items)
	candidates := make([]assistantwire.OverviewPriorityItem, 0, len(in.Items)+len(in.Tasks))
	clusterScore := make(map[string]int)
	for i := range in.Items {
		it := in.Items[i]
		if !it.Open || superseded[it.ID] {
			continue
		}
		key, _ := clusterKey(it, axis)
		pri, score := scoreItem(it, now, childCounts[string(it.ID)])
		if score <= 0 {
			continue
		}
		pri.ClusterKey = key
		pri.ClusterLabel = clusterLabel(key, axis, in.CategoryNames, in.DirectionNames)
		pri.DeepLink = &assistantwire.OverviewDeepLink{
			TodoID:         it.ID,
			ConversationID: it.ConversationID,
			SessionID:      it.SessionID,
		}
		candidates = append(candidates, pri)
		clusterScore[key] += score
	}
	for i := range in.Tasks {
		t := in.Tasks[i]
		pri, score := scoreTask(t, now)
		if score <= 0 {
			continue
		}
		pri.DeepLink = &assistantwire.OverviewDeepLink{TaskID: t.ID}
		candidates = append(candidates, pri)
	}

	slices.SortFunc(candidates, comparePriority)
	// Keep the full sorted list for cluster TopItemIDs: truncating before clustering would leave clusters whose
	// items rank past the Top-N limit without their top ids. Only the wire TopN slice is truncated.
	allCandidates := candidates
	topN := allCandidates
	if len(topN) > limit {
		topN = topN[:limit]
	}
	d.TopN = topN

	d.Clusters = buildClusters(in.Items, axis, now, in.CategoryNames, in.DirectionNames, clusterScore, allCandidates)

	d.Totals = &assistantwire.OverviewDigestTotals{
		Items:             len(in.Items),
		Open:              openCount,
		WaitingOnOwner:    waitingOwner,
		AcceptancePending: acceptancePending,
		TopN:              len(d.TopN),
		Clusters:          len(d.Clusters),
	}
	return d
}

// digestWaitKind keeps legacy in-process callers decision-compatible while requiring new hydration to be explicit.
func digestWaitKind(it assistantwire.OverviewDigestItem) assistantwire.OverviewDigestWaitKind {
	switch it.WaitingKind {
	case assistantwire.OverviewDigestWaitDecision, assistantwire.OverviewDigestWaitAcceptance:
		return it.WaitingKind
	case assistantwire.OverviewDigestWaitNone:
		if it.AskWaiting {
			return assistantwire.OverviewDigestWaitDecision
		}
		return assistantwire.OverviewDigestWaitNone
	default:
		return assistantwire.OverviewDigestWaitNone
	}
}

// supersededObservationSources honors only an existing, unambiguous two-node merge edge between open owner
// observations. A normal topology merge already closes its source; this read-only guard also covers a restored or
// legacy open source without changing lifecycle state. Missing targets, chains, cycles, fan-ins, duplicate ids,
// cross-kind edges and explicit reopens fail open as separate matters. Titles and observation values never participate.
func supersededObservationSources(items []assistantwire.OverviewDigestItem) map[assistantwire.OverviewDigestID]bool {
	out := map[assistantwire.OverviewDigestID]bool{}
	open := map[assistantwire.OverviewDigestID]assistantwire.OverviewDigestItem{}
	duplicate := map[assistantwire.OverviewDigestID]bool{}
	for _, it := range items {
		if !it.Open || it.Kind != assistantwire.OverviewDigestKindAsk && it.Kind != assistantwire.OverviewDigestKindDecision {
			continue
		}
		if _, exists := open[it.ID]; exists {
			duplicate[it.ID] = true
			continue
		}
		open[it.ID] = it
	}

	// Degree pins the whole open merge component to exactly two nodes. In particular, a two-node chain suffix must
	// not disappear while its predecessor remains separately ranked.
	degree := map[assistantwire.OverviewDigestID]int{}
	for id, it := range open {
		targetID := assistantwire.OverviewDigestID(strings.TrimSpace(string(it.MergedInto)))
		if targetID == "" || targetID == id || duplicate[id] || duplicate[targetID] {
			continue
		}
		if _, exists := open[targetID]; !exists {
			continue
		}
		degree[id]++
		degree[targetID]++
	}
	for id, it := range open {
		targetID := assistantwire.OverviewDigestID(strings.TrimSpace(string(it.MergedInto)))
		target, exists := open[targetID]
		if !exists || !it.ReopenedAt.IsZero() || strings.TrimSpace(string(target.MergedInto)) != "" ||
			target.Kind != it.Kind || degree[id] != 1 || degree[targetID] != 1 {
			continue
		}
		out[id] = true
	}
	return out
}

// comparePriority is the deterministic Top-N order: score desc, waiting age desc, item age desc, id asc.
func comparePriority(a, b assistantwire.OverviewPriorityItem) int {
	return cmp.Or(
		cmp.Compare(b.Score, a.Score),
		cmp.Compare(b.WaitingSeconds, a.WaitingSeconds),
		cmp.Compare(b.AgeSeconds, a.AgeSeconds),
		strings.Compare(string(a.ID), string(b.ID)),
	)
}

// scoreItem scores one open to-do/ask/decision and returns the ranked item (without cluster/deep-link fields)
// and its score. The reasons are appended in canonical precedence order.
func scoreItem(it assistantwire.OverviewDigestItem, now time.Time, blockedChildren int) (assistantwire.OverviewPriorityItem, int) {
	var reasons []assistantwire.OverviewReason
	score := 0

	ageSec := int64(0)
	if !it.CreatedAt.IsZero() {
		ageSec = max(int64(now.Sub(it.CreatedAt).Seconds()), 0)
	}
	waitingSec := int64(0)
	observedAt := time.Time{}
	waitKind := digestWaitKind(it)
	if waitKind != assistantwire.OverviewDigestWaitNone {
		observedAt = it.WaitingSince
		if observedAt.IsZero() {
			observedAt = it.CreatedAt
		}
		if !observedAt.IsZero() {
			waitingSec = max(int64(now.Sub(observedAt).Seconds()), 0)
		}
	}

	// 1. Push grading P0/P1 when the root has a readily available level.
	switch strings.ToLower(strings.TrimSpace(it.PushLevel)) {
	case "p0":
		reasons = append(reasons, reason(CodeP0Card, &assistantwire.OverviewReasonParams{Level: "P0"}))
		score += weightP0Card
	case "p1":
		reasons = append(reasons, reason(CodeP1Card, &assistantwire.OverviewReasonParams{Level: "P1"}))
		score += weightP1Card
	}

	// 2. Lifecycle observation states (PR #22879 columns). recipient_invalid is sticky and the strongest
	// lifecycle signal: the card cannot reach its recipient and needs an owner fix.
	switch it.LifecycleState {
	case assistantwire.OverviewLifecycleRecipientInvalid:
		reasons = append(reasons, reason(CodeRecipientInvalid, &assistantwire.OverviewReasonParams{State: it.LifecycleState}))
		score += weightRecipientInvalid
	case assistantwire.OverviewLifecycleExpired:
		reasons = append(reasons, reason(CodeLifecycleExpired, &assistantwire.OverviewReasonParams{State: it.LifecycleState, Source: "state"}))
		score += weightLifecycleExpired
	case assistantwire.OverviewLifecycleNeedsRecheck:
		params := &assistantwire.OverviewReasonParams{State: it.LifecycleState}
		if !it.ReviewAt.IsZero() {
			params.ReviewAt = it.ReviewAt.UTC().Format(time.RFC3339)
		}
		reasons = append(reasons, reason(CodeLifecycleNeedsRecheck, params))
		score += weightLifecycleNeedsRecheck
	}
	// A past expires_at not yet swept into the state is the same hard signal read from the clock column.
	if it.LifecycleState != assistantwire.OverviewLifecycleRecipientInvalid &&
		it.LifecycleState != assistantwire.OverviewLifecycleExpired &&
		!it.ExpiresAt.IsZero() && !it.ExpiresAt.After(now) {
		reasons = append(reasons, reason(CodeLifecycleExpired, &assistantwire.OverviewReasonParams{
			Source:         "expires_at",
			ExpiresAt:      it.ExpiresAt.UTC().Format(time.RFC3339),
			OverdueSeconds: max(int64(now.Sub(it.ExpiresAt).Seconds()), 0),
		}))
		score += weightLifecycleExpired
	}

	// 3. An open owner decision or accepted-work verification card, with identical deterministic waiting-age scoring.
	if waitKind != assistantwire.OverviewDigestWaitNone {
		ageDays := waitingSec / 86400
		ageHours := waitingSec / 3600
		code := CodeOwnerDecisionWaitingAge
		if waitKind == assistantwire.OverviewDigestWaitAcceptance {
			code = CodeAcceptanceWaitingAge
		}
		reasons = append(reasons, reason(code, &assistantwire.OverviewReasonParams{
			AgeSeconds: waitingSec,
			AgeHours:   ageHours,
			AgeDays:    ageDays,
			Kind:       it.Kind,
		}))
		score += weightOwnerWaitingBase + int(min(ageHours, weightWaitingHourCap))*weightWaitingHour
	}

	// 4. Business due/remind clocks overdue.
	if !it.DueAt.IsZero() && it.DueAt.Before(now) {
		reasons = append(reasons, reason(CodeOverdue, &assistantwire.OverviewReasonParams{
			Field:          "due_at",
			OverdueSeconds: max(int64(now.Sub(it.DueAt).Seconds()), 0),
		}))
		score += weightOverdueDue
	} else if !it.RemindAt.IsZero() && it.RemindAt.Before(now) {
		reasons = append(reasons, reason(CodeOverdue, &assistantwire.OverviewReasonParams{
			Field:          "remind_at",
			OverdueSeconds: max(int64(now.Sub(it.RemindAt).Seconds()), 0),
		}))
		score += weightOverdueRemind
	}

	// 5. Persisted irreversible/outward hints (why_owner class on the hydrated decision).
	if it.Irreversible || it.Outward {
		reasons = append(reasons, reason(CodeIrreversible, &assistantwire.OverviewReasonParams{
			Irreversible: it.Irreversible,
			Outward:      it.Outward,
		}))
		score += weightIrreversible
	}

	// 6. Blocking edges: open part_of children this item carries.
	if blockedChildren > 0 {
		reasons = append(reasons, reason(CodeBlocksChildren, &assistantwire.OverviewReasonParams{Children: blockedChildren}))
		score += min(blockedChildren, weightBlocksChildCap) * weightBlocksChild
	}

	// 7. Owner-set high priority (when no push level already scored the card).
	if strings.EqualFold(strings.TrimSpace(it.Priority), db.PriorityHigh) &&
		strings.ToLower(strings.TrimSpace(it.PushLevel)) != "p0" && strings.ToLower(strings.TrimSpace(it.PushLevel)) != "p1" {
		reasons = append(reasons, reason(CodePriorityHigh, nil))
		score += weightPriorityHigh
	}

	kind := assistantwire.OverviewDigestKind(strings.TrimSpace(string(it.Kind)))
	if kind == "" {
		kind = assistantwire.OverviewDigestKindTodo
	}
	pri := assistantwire.OverviewPriorityItem{
		ID:              it.ID,
		Kind:            kind,
		Title:           it.Title,
		Score:           score,
		Reasons:         reasons,
		AgeSeconds:      ageSec,
		WaitingSeconds:  waitingSec,
		WaitKind:        waitKind,
		ObservedAt:      observedAt,
		BoardBucket:     it.BoardBucket,
		LifecycleState:  it.LifecycleState,
		Priority:        it.Priority,
		BlockedChildren: blockedChildren,
		DueAt:           it.DueAt,
	}
	return pri, score
}

// scoreTask scores a scheduled routine carrying deterministic backoff state (PR #22859). A healthy task with no
// consecutive deterministic failure and no armed deadline scores zero and is omitted from the Top-N.
func scoreTask(t assistantwire.OverviewDigestTask, now time.Time) (assistantwire.OverviewPriorityItem, int) {
	fails := max(t.DeterministicFails, 0)
	active := !t.FailureBackoffUntil.IsZero() && t.FailureBackoffUntil.After(now)
	if fails == 0 && t.FailureBackoffUntil.IsZero() {
		return assistantwire.OverviewPriorityItem{}, 0
	}
	params := &assistantwire.OverviewReasonParams{
		Fails:   fails,
		Active:  active,
		Enabled: t.Enabled,
	}
	if !t.FailureBackoffUntil.IsZero() {
		params.BackoffUntil = t.FailureBackoffUntil.UTC().Format(time.RFC3339)
		params.RemainingSeconds = max(int64(t.FailureBackoffUntil.Sub(now).Seconds()), 0)
	}
	r := reason(CodeDeterministicBackoff, params)
	score := weightBackoffBase + min(fails, weightBackoffFailCap)*weightBackoffFail
	if active {
		score += weightBackoffActive
	}
	return assistantwire.OverviewPriorityItem{
		ID:      t.ID,
		Kind:    assistantwire.OverviewDigestKindTask,
		Title:   t.Title,
		Score:   score,
		Reasons: []assistantwire.OverviewReason{r},
	}, score
}

// reason builds one stable reason with its typed params (nil for a code with no detail).
func reason(code string, params *assistantwire.OverviewReasonParams) assistantwire.OverviewReason {
	return assistantwire.OverviewReason{Code: code, Params: params}
}

// clusterKey resolves an item's group key on the axis. The label is resolved separately with the name maps.
func clusterKey(it assistantwire.OverviewDigestItem, axis string) (string, string) {
	switch axis {
	case AxisDirection:
		if d := strings.TrimSpace(string(it.DirectionID)); d != "" {
			return d, ""
		}
	case AxisProject:
		if p := strings.TrimSpace(it.Project); p != "" {
			return p, p
		}
	default:
		if c := strings.TrimSpace(string(it.CategoryID)); c != "" {
			return c, ""
		}
	}
	return ClusterUngrouped, ""
}

func clusterLabel(key, axis string, categoryNames, directionNames map[string]string) string {
	if key == ClusterUngrouped {
		return "" // the client localizes the ungrouped fallback
	}
	switch axis {
	case AxisDirection:
		return strings.TrimSpace(directionNames[key])
	case AxisProject:
		return key
	default:
		return strings.TrimSpace(categoryNames[key])
	}
}

// clusterAccumulator is the mutable per-group aggregation.
type clusterAccumulator struct {
	cluster assistantwire.OverviewCluster
	buckets map[string]int
	life    map[string]int
	ages    map[string]int
}

func buildClusters(items []assistantwire.OverviewDigestItem, axis string, now time.Time,
	categoryNames, directionNames map[string]string, clusterScore map[string]int,
	topCandidates []assistantwire.OverviewPriorityItem,
) []assistantwire.OverviewCluster {
	groups := make(map[string]*clusterAccumulator)
	order := make([]string, 0)
	ensure := func(key string) *clusterAccumulator {
		g, ok := groups[key]
		if !ok {
			g = &clusterAccumulator{
				cluster: assistantwire.OverviewCluster{
					Key:   key,
					Label: clusterLabel(key, axis, categoryNames, directionNames),
					Axis:  axis,
				},
				buckets: map[string]int{},
				life:    map[string]int{},
				ages:    map[string]int{},
			}
			groups[key] = g
			order = append(order, key)
		}
		return g
	}
	for i := range items {
		it := items[i]
		key, _ := clusterKey(it, axis)
		g := ensure(key)
		g.cluster.Total++
		if it.BoardBucket == string(assistantwire.TodoBoardSectionKeyNeedsYou) {
			g.cluster.NeedsYou++
		}
		// Board buckets keep the full population (done/cancelled are useful state distribution); the age and
		// lifecycle charts describe the active workload, so closed historical rows are excluded (B3c).
		bucket := strings.TrimSpace(it.BoardBucket)
		if bucket == "" {
			bucket = LifecycleUnset
		}
		g.buckets[bucket]++
		if !it.Open {
			continue
		}
		g.cluster.Open++
		state := strings.TrimSpace(string(it.LifecycleState))
		if state == "" {
			state = LifecycleUnset
		}
		g.life[state]++
		age := time.Duration(0)
		if !it.CreatedAt.IsZero() {
			age = now.Sub(it.CreatedAt)
		}
		g.ages[ageBucket(age)]++
	}

	// Top item ids per cluster from the ranked candidates (candidates are already globally sorted).
	topByCluster := make(map[string][]assistantwire.OverviewDigestID)
	for _, p := range topCandidates {
		if p.ClusterKey == "" {
			continue // task candidates have no cluster
		}
		if len(topByCluster[p.ClusterKey]) < 3 {
			topByCluster[p.ClusterKey] = append(topByCluster[p.ClusterKey], p.ID)
		}
	}

	out := make([]assistantwire.OverviewCluster, 0, len(order))
	for _, key := range order {
		g := groups[key]
		g.cluster.Buckets = g.buckets
		g.cluster.Lifecycle = g.life
		g.cluster.AgeBuckets = g.ages
		g.cluster.Score = clusterScore[key]
		g.cluster.TopItemIDs = topByCluster[key]
		out = append(out, g.cluster)
	}
	slices.SortFunc(out, func(a, b assistantwire.OverviewCluster) int {
		return cmp.Or(
			cmp.Compare(b.Score, a.Score),
			cmp.Compare(b.NeedsYou, a.NeedsYou),
			cmp.Compare(b.Total, a.Total),
			strings.Compare(a.Key, b.Key),
		)
	})
	return out
}

func ageBucket(age time.Duration) string {
	switch {
	case age < 24*time.Hour:
		return AgeBucketLT1D
	case age < 7*24*time.Hour:
		return AgeBucketD1_7
	case age < 30*24*time.Hour:
		return AgeBucketD7_30
	default:
		return AgeBucketGT30D
	}
}

// MarshalDigest is a small helper for the handler and tests: deterministic JSON with the same encoder settings.
func MarshalDigest(d assistantwire.OverviewDigest) ([]byte, error) {
	return json.Marshal(d)
}
