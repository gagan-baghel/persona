package views

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/saved"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type HighlightRequestParams struct {
	SessionID  string `json:"session_id"`
	UserInputs bool   `json:"user_inputs"`
	Highlights bool   `json:"highlights"`
}

func ParseHighlightRequest(raw json.RawMessage) (HighlightRequestParams, bool) {
	if !strings.Contains(string(raw), `"highlights"`) {
		return HighlightRequestParams{}, false
	}
	var p HighlightRequestParams
	if json.Unmarshal(raw, &p) != nil || p.SessionID == "" || !p.UserInputs || !p.Highlights {
		return HighlightRequestParams{}, false
	}
	return p, true
}

func (c *Component) PrepareHighlightParams(ctx context.Context, machine string, hp HighlightRequestParams, raw json.RawMessage) json.RawMessage {
	pendingIDs := c.pendingToolUseIDsForSession(machine, hp.SessionID)
	stars := c.loadSessionStars(ctx, machine, hp.SessionID)
	var starredIDs []string
	if len(stars) > 0 {
		starredIDs = make([]string, 0, len(stars))
		for _, star := range stars {
			if proto.PositionalItemID(star.Item) {
				// Positional IDs require SourceFingerprint verification against conversation_items;
				// handle them in OverlayTimelineHighlights rather than forwarding bare IDs to nodes.
				continue
			}
			if !slices.Contains(starredIDs, star.Item) {
				starredIDs = append(starredIDs, star.Item)
			}
		}
	}
	if len(pendingIDs) == 0 && len(starredIDs) == 0 {
		return raw
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return raw
	}
	if len(pendingIDs) > 0 {
		obj["pending_tool_use_ids"] = pendingIDs
	}
	if len(starredIDs) > 0 {
		obj["starred_item_ids"] = starredIDs
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return encoded
}

func (c *Component) pendingToolUseIDsForSession(machine, session string) []string {
	pending := c.host.PendingInteractionsForSession(machine, session)
	if len(pending) == 0 {
		return nil
	}
	var out []string
	for _, ix := range pending {
		if ix.ToolUseID != "" && !slices.Contains(out, ix.ToolUseID) {
			out = append(out, ix.ToolUseID)
		}
	}
	return out
}

func (c *Component) loadSessionStars(ctx context.Context, machine, session string) []saved.Star {
	st := c.host.Store()
	if st == nil {
		return nil
	}
	var doc struct {
		Stars []saved.Star `json:"stars"`
	}
	if _, err := st.Setting(ctx, saved.StarredKey, &doc); err != nil || len(doc.Stars) == 0 {
		return nil
	}
	var out []saved.Star
	for _, star := range doc.Stars {
		if star.Machine != machine || star.Session != session {
			continue
		}
		if proto.PositionalItemID(star.Item) && star.SourceFingerprint == "" {
			continue
		}
		out = append(out, star)
	}
	return out
}

type highlightInteractionsStore interface {
	Interactions(ctx context.Context, machine, session string, limit int) ([]db.InteractionRecord, error)
}

// OverlayTimelineHighlights merges manager-owned signals (live owner-facing pending confirmations,
// open owner-waiting task plans, starred messages, owner-answered historical decision cards, and
// cached background importance judgments) onto a highlights=1 UserInputIndex, enforces the <=10%
// combined decision/conclusion density cap, strips legacy Phase 1 noise marks from older nodes
// during rolling upgrades, and schedules non-blocking on-demand backfill for recent turns.
func (c *Component) OverlayTimelineHighlights(ctx context.Context, machine, session string, raw json.RawMessage) json.RawMessage {
	var index proto.UserInputIndex
	if json.Unmarshal(raw, &index) != nil || len(index.Inputs) == 0 {
		return raw
	}

	// 0. Rolling-upgrade sanitization: strip legacy error/interrupted/delivered marks and changed_files
	// emitted by un-upgraded Phase 1 nodes so upgrading Manager alone eliminates process noise.
	for i := range index.Inputs {
		index.Inputs[i].Marks = proto.SanitizeHighlightMarks(index.Inputs[i].Marks)
		index.Inputs[i].ChangedFiles = 0
	}

	pending := c.host.PendingInteractionsForSession(machine, session)
	openPlans := c.host.OpenTaskPlansForSession(ctx, session)
	stars := c.loadSessionStars(ctx, machine, session)

	meta := c.host.LoadHighlightItemMeta(ctx, machine, session, index.History, index.Inputs, stars)
	turnTS := make([]time.Time, len(index.Inputs))
	hasTurnTS := false
	for i, pos := range index.Inputs {
		if m, ok := meta[pos.ID]; ok && !m.TS.IsZero() {
			turnTS[i] = m.TS
			hasTurnTS = true
		}
	}

	turnIndexForTime := func(at time.Time, fallbackLast bool) int {
		if len(index.Inputs) == 0 {
			return -1
		}
		if !hasTurnTS || at.IsZero() {
			if fallbackLast {
				return len(index.Inputs) - 1
			}
			return -1
		}
		best := -1
		for i, ts := range turnTS {
			if ts.IsZero() {
				continue
			}
			if !ts.After(at) {
				best = i
			} else {
				break
			}
		}
		if best >= 0 {
			return best
		}
		if fallbackLast {
			return 0
		}
		return -1
	}

	turnIndexForSeq := func(seq int) int {
		if seq <= 0 || len(index.Inputs) == 0 {
			return -1
		}
		i := sort.Search(len(index.Inputs), func(k int) bool { return index.Inputs[k].Seq > seq }) - 1
		if i < 0 {
			return -1
		}
		return i
	}

	addMark := func(idx int, mark string) {
		if idx < 0 || idx >= len(index.Inputs) {
			return
		}
		index.Inputs[idx].Marks = proto.MergeHighlightMarks(index.Inputs[idx].Marks, mark)
	}

	// 1. Starred messages (manual zero-noise layer): exact ID match, durable conversation_items
	// seq mapping, or additive star.Seq mapping for cold non-persisted node sessions.
	if len(stars) > 0 {
		byID := make(map[string]int, len(index.Inputs))
		for i, pos := range index.Inputs {
			byID[pos.ID] = i
		}
		for _, star := range stars {
			positional := proto.PositionalItemID(star.Item)
			m, hasMeta := meta[star.Item]
			if positional {
				// Positional IDs require SourceFingerprint proof (non-empty enforced by loadSessionStars).
				// When durable metadata exists for this item, verify its fingerprint and never fall back
				// to star.Seq on mismatch.
				if hasMeta {
					if m.SourceFingerprint == "" || star.SourceFingerprint != m.SourceFingerprint {
						continue
					}
					if idx, ok := byID[star.Item]; ok {
						addMark(idx, proto.MarkStarred)
					} else if m.Seq > 0 {
						addMark(turnIndexForSeq(m.Seq), proto.MarkStarred)
					}
					continue
				}
				// Cold non-persisted node session (no durable row for this turn in conversation_items):
				// map via additive star.Seq only when the target turn is not backed by durable metadata.
				if star.Seq > 0 {
					if turnIdx := turnIndexForSeq(star.Seq); turnIdx >= 0 {
						if _, turnInDB := meta[index.Inputs[turnIdx].ID]; !turnInDB {
							addMark(turnIdx, proto.MarkStarred)
						}
					}
				}
				continue
			}
			if idx, ok := byID[star.Item]; ok {
				addMark(idx, proto.MarkStarred)
				continue
			}
			if hasMeta && m.Seq > 0 {
				addMark(turnIndexForSeq(m.Seq), proto.MarkStarred)
				continue
			}
			if star.Seq > 0 {
				if turnIdx := turnIndexForSeq(star.Seq); turnIdx >= 0 {
					_, turnInDB := meta[index.Inputs[turnIdx].ID]
					nextInDB := false
					if turnIdx+1 < len(index.Inputs) {
						_, nextInDB = meta[index.Inputs[turnIdx+1].ID]
					}
					// Use additive star.Seq for cold non-persisted node turns, page boundaries, and live tails;
					// skip when both boundaries of the turn are durably persisted and star.Item is absent.
					if !turnInDB || !nextInDB {
						addMark(turnIdx, proto.MarkStarred)
					}
				}
			}
		}
	}

	// 2. Active owner-facing pending confirmations and open owner-waiting TaskPlans (P0: needs_you).
	// Supervisor-owned pending_review to-dos, Delegating/internal/claimed cards, and auto-started plans are excluded.
	alreadyHasNeedsYou := false
	for _, pos := range index.Inputs {
		if slices.Contains(pos.Marks, proto.MarkNeedsYou) {
			alreadyHasNeedsYou = true
			break
		}
	}
	for _, ix := range pending {
		if ix.ToolUseID != "" && alreadyHasNeedsYou {
			continue
		}
		addMark(turnIndexForTime(ix.CreatedAt, true), proto.MarkNeedsYou)
	}
	for _, at := range openPlans {
		addMark(turnIndexForTime(at, true), proto.MarkNeedsYou)
	}

	// 3. Historical owner-answered decision cards only (excluding task dispatches / plan feeds,
	// supervisor/assistant-answered cards, deadline defaults, cancellations, dismissals, and permissions).
	ownerDecisionTurns := map[int]bool{}
	nonOwnerDecisionTurns := map[int]bool{}
	if hasTurnTS {
		if ist, ok := c.host.Store().(highlightInteractionsStore); ok {
			if recs, err := ist.Interactions(ctx, machine, session, 200); err == nil {
				for _, rec := range recs {
					if isHighlightHistoricalDecision(rec) {
						idx := turnIndexForTime(rec.Interaction.CreatedAt, false)
						if idx >= 0 {
							addMark(idx, proto.MarkDecision)
							ownerDecisionTurns[idx] = true
						}
					} else if isHighlightDisqualifiedDecision(rec) {
						idx := turnIndexForTime(rec.Interaction.CreatedAt, false)
						if idx >= 0 {
							nonOwnerDecisionTurns[idx] = true
						}
					}
				}
			}
		}
	}
	// Strip transcript/node-emitted decision marks on turns whose recorded interaction was resolved
	// by a supervisor/assistant, deadline default, cancellation, or dismissal.
	for idx := range nonOwnerDecisionTurns {
		if ownerDecisionTurns[idx] || idx < 0 || idx >= len(index.Inputs) {
			continue
		}
		index.Inputs[idx].Marks = stripHighlightMark(index.Inputs[idx].Marks, proto.MarkDecision)
	}
	for i, pos := range index.Inputs {
		if slices.Contains(pos.Marks, proto.MarkDecision) {
			ownerDecisionTurns[i] = true
		}
	}

	// 4. Cached background model importance judgments (decision / conclusion) + non-blocking 40-turn backfill.
	if jst, ok := c.host.Store().(timelineTurnJudgmentStore); ok && index.History != "" {
		mid, sid := wireids.MachineID(machine), wireids.SessionID(session)
		if judged, err := jst.TimelineTurnJudgments(ctx, mid, sid, index.History); err == nil {
			for i, pos := range index.Inputs {
				if row, hit := judged[proto.UserInputItemID(pos.ID)]; hit && row.PromptVersion == TimelineImportancePromptVer {
					for _, mark := range filterModelImportanceMarks(row.Marks) {
						addMark(i, mark)
					}
				}
			}
			if c.host.TimelineHighlightsEnabled(ctx) && c.host.IsTimelineImportanceEligible(ctx, machine, session) {
				var tailIDs []proto.UserInputItemID
				for _, pos := range index.Inputs {
					if pos.Origin == "" && pos.ID != "" {
						tailIDs = append(tailIDs, proto.UserInputItemID(pos.ID))
					}
				}
				if len(tailIDs) > timelineImportanceBackfillMax {
					tailIDs = tailIDs[len(tailIDs)-timelineImportanceBackfillMax:]
				}
				var missing []proto.UserInputItemID
				for _, id := range tailIDs {
					if row, hit := judged[id]; !hit || row.PromptVersion != TimelineImportancePromptVer {
						if !c.timelineImportanceWorkers.isSkipped(mid, sid, index.History, id) {
							missing = append(missing, id)
						}
					}
				}
				if len(missing) > 0 && c.maybeEnqueueTimelineBackfill(ctx, machine, session, index.History, missing) {
					index.HighlightsPending = true
				}
			}
		}
	}

	// 4.5. Cap combined decision/conclusion density to <=10% (at least 1 on short conversations),
	// keeping needs_you and starred completely exempt.
	CapTimelineImportanceDensity(index.Inputs, ownerDecisionTurns)

	// 5. Drop non-user turns whose legacy or pruned marks leave no current importance mark.
	filtered := index.Inputs[:0]
	for _, pos := range index.Inputs {
		if pos.Origin != "" && len(pos.Marks) == 0 {
			continue
		}
		filtered = append(filtered, pos)
	}
	index.Inputs = filtered
	index.Total = len(index.Inputs)

	encoded, err := json.Marshal(index)
	if err != nil {
		return raw
	}
	return encoded
}

func isHighlightHistoricalDecision(rec db.InteractionRecord) bool {
	if rec.Interaction.FoldedUnder != "" || rec.Interaction.FoldedSide != "" {
		return false
	}
	// Only substantive decision cards count; routine tool permissions and terminal dialogs do not.
	switch rec.Interaction.Kind {
	case proto.IxQuestion, proto.IxPlan, proto.IxElicitation:
	default:
		return false
	}
	res := rec.Resolution
	if res == nil {
		return false
	}
	resolved := rec.Status == "resolved" || (rec.Status == "expired" && res.Late)
	if !resolved {
		return false
	}
	// Exclude anything not answered directly by the owner: supervisor/assistant answers, deadline
	// defaults, terminal dismissals, remembered rules, detached pending dismissals, cancellations,
	// and dismissals (withdrawn/cleared/expired/replied_in_chat).
	if res.AnsweredBy != "" || res.Remembered || res.Pending || res.Cancel || res.Dismiss {
		return false
	}
	return len(res.Answers) > 0 ||
		res.Approve != nil ||
		res.Allow != nil ||
		res.Action == "accept" || res.Action == "decline" ||
		len(res.Content) > 0 ||
		len(res.Values) > 0 ||
		res.Option != "" ||
		len(res.Options) > 0 ||
		strings.TrimSpace(res.Feedback) != "" ||
		strings.TrimSpace(res.Text) != ""
}

func isHighlightDisqualifiedDecision(rec db.InteractionRecord) bool {
	if rec.Interaction.FoldedUnder != "" || rec.Interaction.FoldedSide != "" {
		return false
	}
	switch rec.Interaction.Kind {
	case proto.IxQuestion, proto.IxPlan, proto.IxElicitation:
	default:
		return false
	}
	if rec.Status == "pending" || rec.Status == "" {
		return false
	}
	// A phone card dismissed because the user answered in their computer terminal should not
	// overwrite a transcript-verified owner answer; DB still does not add decision for it.
	if rec.Resolution != nil && rec.Resolution.AnsweredBy == proto.AnsweredByTerminal {
		return false
	}
	return !isHighlightHistoricalDecision(rec)
}

func stripHighlightMark(marks []string, drop string) []string {
	if len(marks) == 0 || !slices.Contains(marks, drop) {
		return marks
	}
	var kept []string
	for _, m := range marks {
		if m != drop {
			kept = append(kept, m)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func stripDecisionAndConclusion(marks []string) []string {
	if len(marks) == 0 {
		return nil
	}
	var kept []string
	for _, m := range marks {
		if m == proto.MarkDecision || m == proto.MarkConclusion {
			continue
		}
		kept = append(kept, m)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// CapTimelineImportanceDensity bounds combined decision/conclusion turns to at most 10% of
// the conversation (at least 1 turn on short conversations < 10 turns). needs_you and starred
// are strictly exempt and never removed or counted against the budget.
func CapTimelineImportanceDensity(inputs []proto.UserInputPosition, ownerDecisions map[int]bool) {
	if len(inputs) == 0 {
		return
	}
	type candidate struct {
		idx  int
		tier int // 4=owner-answered decision card, 3=dual decision+conclusion, 2=decision, 1=conclusion
	}
	baseTurns := 0
	var cands []candidate
	for i, pos := range inputs {
		hasNeedsOrStar := slices.Contains(pos.Marks, proto.MarkNeedsYou) || slices.Contains(pos.Marks, proto.MarkStarred)
		if pos.Origin == "" || hasNeedsOrStar {
			baseTurns++
		}
		hasDec := slices.Contains(pos.Marks, proto.MarkDecision)
		hasCon := slices.Contains(pos.Marks, proto.MarkConclusion)
		if !hasDec && !hasCon {
			continue
		}
		tier := 1
		switch {
		case hasDec && ownerDecisions[i]:
			tier = 4
		case hasDec && hasCon:
			tier = 3
		case hasDec:
			tier = 2
		}
		cands = append(cands, candidate{idx: i, tier: tier})
	}
	if baseTurns == 0 {
		baseTurns = len(inputs)
	}
	limit := max(1, baseTurns/10)
	if len(cands) <= limit {
		return
	}
	// Highest priority first; break ties by recency (newest turns first).
	slices.SortFunc(cands, func(a, b candidate) int {
		if a.tier != b.tier {
			return cmp.Compare(b.tier, a.tier)
		}
		return cmp.Compare(b.idx, a.idx)
	})
	for _, c := range cands[limit:] {
		inputs[c.idx].Marks = stripDecisionAndConclusion(inputs[c.idx].Marks)
	}
}
