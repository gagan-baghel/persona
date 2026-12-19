package transcript

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// BackgroundRawScanLimit is the internal cap on raw items a background-folded turn page scans before it safely
// closes with a compressed summary. It is deliberately far above the output budget: dozens of compressed patrol
// rounds can hold thousands of raw tool rows, while the folded page must still return a handful of slots (#35466).
// It matches the Postgres ConversationItems hard limit of 10000.
const BackgroundRawScanLimit = 10000

// BackgroundFoldOptions controls FoldBackground. All inputs are in-memory only: the caller builds the active set
// from its live session tables (O(1) membership inside the fold) and performs no extra database scan. The fields are
// unexported with a constructor so this application options record adds no exported-field shape to the transcript
// root package's frozen record baseline.
type BackgroundFoldOptions struct {
	// activePendingToolUseIDs are tool-use ids whose owner-facing card is still waiting (live approvals, decisions
	// or plan starts). A background round touching any of them is never folded.
	activePendingToolUseIDs []string
	// tailLive marks the page's newest round as an unfinished live turn. It is never folded.
	tailLive bool
}

// NewBackgroundFoldOptions builds the fold options from the caller's live pending-id set and tail liveness.
func NewBackgroundFoldOptions(activePendingToolUseIDs []string, tailLive bool) BackgroundFoldOptions {
	return BackgroundFoldOptions{activePendingToolUseIDs: activePendingToolUseIDs, tailLive: tailLive}
}

// WithTailLive returns a copy with the tail-live flag set.
func (o BackgroundFoldOptions) WithTailLive(tailLive bool) BackgroundFoldOptions {
	o.tailLive = tailLive
	return o
}

func (o BackgroundFoldOptions) pendingSet() map[string]bool {
	if len(o.activePendingToolUseIDs) == 0 {
		return nil
	}
	set := make(map[string]bool, len(o.activePendingToolUseIDs))
	for _, id := range o.activePendingToolUseIDs {
		if id != "" {
			set[id] = true
		}
	}
	return set
}

// PendingToolUseIDsFromInteractions projects the distinct non-empty tool-use ids of live fleet interactions into the
// O(1) active-boundary set FoldBackground needs. It is the pure extraction shared by the manager history components;
// callers supply the interactions from their own live tables, so the fold itself performs no scan.
func PendingToolUseIDsFromInteractions(interactions []proto.Interaction) []string {
	if len(interactions) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(interactions))
	var out []string
	for _, ix := range interactions {
		if ix.ToolUseID == "" || seen[ix.ToolUseID] {
			continue
		}
		seen[ix.ToolUseID] = true
		out = append(out, ix.ToolUseID)
	}
	return out
}

// FoldBackground compresses consecutive heterogeneous background rounds between real user turns into one
// KindFold(scope="background") placeholder. Real user prompts (IsPagePrompt), owner-quoted/owner-subscribed input
// and every fail-visible hard boundary stay in place and split runs. The function is pure: it never mutates its
// input. Existing KindFold items pass through untouched (a fold is already compressed).
func FoldBackground(items []proto.Item, opts BackgroundFoldOptions) []proto.Item {
	if len(items) == 0 {
		return nil
	}
	pending := opts.pendingSet()
	paired := pairedToolUseIDs(items)
	rounds := partitionBackgroundRounds(items)

	out := make([]proto.Item, 0, len(items))
	for i := 0; i < len(rounds); {
		r := rounds[i]
		if !r.foldable || r.kind == "" || (opts.tailLive && r.tail) || roundHasHardBoundary(items[r.start:r.end], pending, paired) {
			out = append(out, items[r.start:r.end]...)
			i++
			continue
		}
		// Extend the run over consecutive foldable rounds.
		j := i + 1
		for j < len(rounds) {
			nr := rounds[j]
			if !nr.foldable || nr.kind == "" || (opts.tailLive && nr.tail) || roundHasHardBoundary(items[nr.start:nr.end], pending, paired) {
				break
			}
			j++
		}
		runStart, runEnd := rounds[i].start, rounds[j-1].end
		out = append(out, backgroundFoldItem(items[runStart:runEnd], rounds[i:j]))
		i = j
	}
	return out
}

// backgroundRound is one turn-sized group of items. start/end index the input slice; tail marks the final group.
type backgroundRound struct {
	start, end int
	kind       proto.FoldBackgroundCategory
	foldable   bool
	tail       bool
}

// partitionBackgroundRounds splits items at turn-starting user inputs (the same boundaries SettledTurnMask uses)
// and classifies each group as a foldable background round or an ordinary/protected round. Leading items before the
// first boundary form a non-foldable fragment.
func partitionBackgroundRounds(items []proto.Item) []backgroundRound {
	var bounds []int
	for i := range items {
		if isBackgroundRoundStart(items[i]) {
			bounds = append(bounds, i)
		}
	}
	if len(bounds) == 0 {
		return []backgroundRound{{start: 0, end: len(items), foldable: false, tail: true}}
	}
	rounds := make([]backgroundRound, 0, len(bounds)+1)
	if bounds[0] > 0 {
		rounds = append(rounds, backgroundRound{start: 0, end: bounds[0], foldable: false})
	}
	for bi, start := range bounds {
		end := len(items)
		if bi+1 < len(bounds) {
			end = bounds[bi+1]
		}
		group := items[start:end]
		kind, foldable := classifyBackgroundRound(group)
		rounds = append(rounds, backgroundRound{
			start: start, end: end, kind: kind, foldable: foldable, tail: end == len(items),
		})
	}
	return rounds
}

// isBackgroundRoundStart reports whether it opens a new turn group: a real/automated user text or image input, or a
// wake notice. Tool results (role user but ToolUseID set) stay inside their turn.
func isBackgroundRoundStart(it proto.Item) bool {
	if it.Queued {
		return false
	}
	if it.Wake {
		return true
	}
	if it.Role != "user" || it.ToolUseID != "" || it.Task != nil {
		return false
	}
	return it.Kind == proto.KindText || it.Kind == proto.KindImage
}

// classifyBackgroundRound returns the category and whether the round is eligible for background folding. Unknown
// provenance and owner-protected input fail closed (not foldable). A round built around settled approval/review
// calls is classified settled_approval regardless of its opening source.
func classifyBackgroundRound(group []proto.Item) (proto.FoldBackgroundCategory, bool) {
	category, foldable := classifyBackgroundSource(group)
	if !foldable {
		// A wake-only group without a text opening may still be a settled approval/review run.
		if cat, ok := settledApprovalCategory(group); ok {
			return cat, true
		}
		return "", false
	}
	if cat, ok := settledApprovalCategory(group); ok {
		return cat, true
	}
	return category, true
}

// classifyBackgroundSource classifies the round from its opening input's provenance.
func classifyBackgroundSource(group []proto.Item) (proto.FoldBackgroundCategory, bool) {
	opening := backgroundOpeningInput(group)
	if opening == nil {
		return "", false
	}
	if opening.Source != nil {
		src := opening.Source
		if src.OwnerQuoted || src.OwnerSubscribed {
			return "", false
		}
		switch src.Kind {
		case proto.SourceSupervision:
			return proto.FoldCategorySupervision, true
		case proto.SourceConversation:
			return proto.FoldCategoryConversation, true
		case proto.SourcePatrol:
			return proto.FoldCategoryPatrol, true
		case proto.SourceFollowup:
			in := opening.Injected
			if in == nil {
				in = prompts.ParseInjected(opening.Text)
			}
			// A follow-up that continues the owner's own work (usage-limit reset, wake for what it waits on) is not
			// a background round. An untitled, unmarked follow-up may be the owner's reminder: fail closed.
			if prompts.ContinuesOwnWork(in) {
				return "", false
			}
			if strings.TrimSpace(src.Title) == "" && in == nil {
				return "", false
			}
			return proto.FoldCategoryPatrol, true
		case proto.SourceScheduledTask:
			return proto.FoldCategoryScheduledTask, true
		case proto.SourceNotice:
			return proto.FoldCategoryNotice, true
		}
	}
	// Provenance may be embedded in the text instead of the structured Source field.
	in := opening.Injected
	if in == nil {
		in = prompts.ParseInjected(opening.Text)
	}
	if in != nil {
		if in.Level == "user" {
			return "", false // an explicit user-visible supervision action
		}
		switch in.Kind {
		case proto.InjectedSystem:
			if in.State == "supervise" {
				return proto.FoldCategorySupervision, true
			}
		case proto.InjectedFollowup:
			if prompts.ContinuesOwnWork(in) {
				return "", false
			}
			return proto.FoldCategoryPatrol, true
		case proto.InjectedTaskNotice:
			if in.State == "done" {
				return proto.FoldCategoryNotice, true
			}
		case proto.InjectedExtensionEvent:
			if in.State == "info" {
				return proto.FoldCategoryExtension, true
			}
		}
	}
	// A round built around settled internal reviews/approvals is still background work.
	if category, ok := settledApprovalCategory(group); ok {
		return category, true
	}
	return "", false
}

// backgroundOpeningInput returns the group's opening user text/image item.
func backgroundOpeningInput(group []proto.Item) *proto.Item {
	for i := range group {
		it := &group[i]
		if isBackgroundRoundStart(*it) && it.Role == "user" && it.ToolUseID == "" &&
			(it.Kind == proto.KindText || it.Kind == proto.KindImage) {
			return it
		}
	}
	return nil
}

// settledApprovalCategory recognizes a round whose actionable tools are internal reviews or owner approval/decision
// cards that have already settled (a paired outcome exists). Live cards are excluded by the caller's pending set;
// unpaired calls are treated as still running and fail closed.
func settledApprovalCategory(group []proto.Item) (proto.FoldBackgroundCategory, bool) {
	uses := map[string]proto.Item{}
	for _, it := range group {
		if it.Kind == proto.KindToolUse && it.ToolUseID != "" {
			uses[it.ToolUseID] = it
		}
	}
	sawApproval := false
	for _, use := range uses {
		name, _ := supervisionToolCall(use)
		switch name {
		case "task_review", "ask_user", "ask_escalate":
			sawApproval = true
		}
		if isApprovalToolName(use.ToolName) {
			sawApproval = true
		}
	}
	if !sawApproval {
		return "", false
	}
	for id := range uses {
		if pairedResult(group, id) == nil {
			return "", false
		}
	}
	return proto.FoldCategorySettledApproval, true
}

// isApprovalToolName recognizes generic permission/decision/plan tools across runtimes (MCP wrappers included).
func isApprovalToolName(name string) bool {
	canonical := compat.CanonicalMCPToolName(name)
	if inner, _, ok := compat.FoldInnerCall(name, nil); ok {
		canonical = inner
	}
	switch canonical {
	case "approval", "approve", "decision", "ask_decision", "ui_confirm", "request_plan", "plan_start":
		return true
	}
	return strings.Contains(canonical, "approval") || strings.Contains(canonical, "decision")
}

// pairedToolUseIDs reports tool-use ids that have a tool_result inside items. A call without its result in the
// scanned window is still running and is a hard fold boundary.
func pairedToolUseIDs(items []proto.Item) map[string]bool {
	paired := map[string]bool{}
	for _, it := range items {
		if it.Kind == proto.KindToolResult && it.ToolUseID != "" {
			paired[it.ToolUseID] = true
		}
	}
	return paired
}

// roundHasHardBoundary implements the fail-visible hard boundaries that never fold: terminal errors/interrupts/
// refusals, urgent calls, owner-quoted pushes, user-visible supervision finishes, active pending cards and an
// unpaired tool call (a live turn).
func roundHasHardBoundary(group []proto.Item, pending, paired map[string]bool) bool {
	seenCall := map[string]bool{}
	for _, it := range group {
		if it.Kind == proto.KindFold {
			// An already-compressed placeholder is an opaque barrier: never nest it or refold it.
			return true
		}
		if it.Kind == proto.KindToolUse && it.ToolUseID != "" {
			seenCall[it.ToolUseID] = true
		}
	}
	for id := range seenCall {
		if !paired[id] {
			return true
		}
	}
	for _, it := range group {
		if it.ModelRefusal != nil {
			return true
		}
		if terminalInterruptOrAPIError(it) {
			return true
		}
		if it.SupervisionUser || it.Fold != nil && it.Fold.SupervisionUser {
			return true
		}
		if pending != nil && it.ToolUseID != "" && pending[it.ToolUseID] {
			return true
		}
		if it.Kind == proto.KindToolUse {
			if isUrgentCallTool(it.ToolName) {
				return true
			}
			if toolInputCarriesOwnerQuote(it.ToolInput) {
				return true
			}
			name, input := supervisionToolCall(it)
			if name == "supervision_finish" {
				// The call's own arguments may already mark visibility=user.
				var args struct {
					Visibility string `json:"visibility"`
				}
				if json.Unmarshal(input, &args) == nil && args.Visibility == "user" {
					return true
				}
				if result := pairedResult(group, it.ToolUseID); result != nil && supervisionFinishVisibility(*result) == "user" {
					return true
				}
			}
		}
	}
	return false
}

func pairedResult(group []proto.Item, toolUseID string) *proto.Item {
	if toolUseID == "" {
		return nil
	}
	for i := range group {
		if group[i].Kind == proto.KindToolResult && group[i].ToolUseID == toolUseID {
			return &group[i]
		}
	}
	return nil
}

// terminalInterruptOrAPIError mirrors the web main-chat-fold terminalNotice rule: an interrupt marker, a terminal
// (non-retrying) API error notice, or a failed/cut-off assistant answer. Ordinary recoverable tool errors are not
// terminal.
func terminalInterruptOrAPIError(it proto.Item) bool {
	if it.Kind == proto.KindNotice && it.Text != "" && it.Task == nil && !it.Wake {
		text := strings.TrimRight(it.Text, " \t\r\n")
		if text == InterruptedNotice {
			return true
		}
		if strings.HasPrefix(text, APIErrorPrefix) && !strings.HasSuffix(text, "（正在重试）") { // i18n-ignore: transcript marker
			return true
		}
		if assistantwire.CutOff(text) {
			return true
		}
	}
	if it.Role == "assistant" && it.Kind == proto.KindText && !it.Narration {
		if it.IsError || assistantwire.CutOff(it.Text) {
			return true
		}
	}
	return false
}

func isUrgentCallTool(name string) bool {
	canonical := compat.CanonicalMCPToolName(name)
	if inner, _, ok := compat.FoldInnerCall(name, nil); ok {
		canonical = inner
	}
	return canonical == "urgent_call"
}

// toolInputCarriesOwnerQuote reports an explicit non-empty owner_quote in a call's arguments.
func toolInputCarriesOwnerQuote(raw []byte) bool {
	if len(raw) == 0 || !strings.Contains(string(raw), "owner_quote") {
		return false
	}
	var in struct {
		OwnerQuote string `json:"owner_quote"`
	}
	return json.Unmarshal(raw, &in) == nil && strings.TrimSpace(in.OwnerQuote) != ""
}

// backgroundFoldItem builds the single placeholder for a run of merged rounds.
func backgroundFoldItem(run []proto.Item, rounds []backgroundRound) proto.Item {
	first, last := run[0], run[len(run)-1]
	fo := &proto.Fold{
		Items:      len(run),
		Scope:      proto.FoldScopeBackground,
		Rounds:     len(rounds),
		Until:      last.TS,
		ThroughSeq: last.Seq,
		ThroughID:  last.ID,
		Categories: backgroundCategories(rounds),
	}
	for _, it := range run {
		if it.TS.After(fo.Until) {
			fo.Until = it.TS
		}
	}
	return proto.Item{
		ID:   "fold:" + first.ID,
		Seq:  first.Seq,
		TS:   first.TS,
		Role: "assistant",
		Kind: proto.KindFold,
		Fold: fo,
	}
}

// backgroundCategories counts rounds by category in first-seen order.
func backgroundCategories(rounds []backgroundRound) []proto.FoldCategoryCount {
	var order []proto.FoldBackgroundCategory
	counts := map[proto.FoldBackgroundCategory]int{}
	for _, r := range rounds {
		if r.kind == "" {
			continue
		}
		if _, seen := counts[r.kind]; !seen {
			order = append(order, r.kind)
		}
		counts[r.kind]++
	}
	out := make([]proto.FoldCategoryCount, 0, len(order))
	for _, kind := range order {
		out = append(out, proto.FoldCategoryCount{Kind: kind, Count: counts[kind]})
	}
	return out
}

// TailRoundLive reports whether the page's final turn group lacks an explicit close marker and therefore may still
// be running. A completed turn carries turn_duration, a compaction or an interrupt close; absence is fail-visible.
func TailRoundLive(items []proto.Item) bool {
	if len(items) == 0 {
		return false
	}
	rounds := partitionBackgroundRounds(items)
	if len(rounds) == 0 {
		return false
	}
	last := rounds[len(rounds)-1]
	for _, it := range items[last.start:last.end] {
		switch {
		case it.Kind == "turn_duration":
			return false
		case it.Compact != nil:
			return false
		case it.Kind == proto.KindNotice && it.Text == InterruptedNotice:
			return false
		}
	}
	return true
}

// BackgroundRawMaxItems resolves the internal raw scan budget for a turns page. A manager forwarding a
// fold_background read supplies turnRawLimit (already capped by the caller); a direct fold_background caller gets
// BackgroundRawScanLimit; ordinary pages keep the legacy 2000-item bound.
func BackgroundRawMaxItems(turnRawLimit int, foldBackground bool) int {
	switch {
	case turnRawLimit > 0 && turnRawLimit <= BackgroundRawScanLimit:
		return turnRawLimit
	case foldBackground:
		return BackgroundRawScanLimit
	default:
		return 2000
	}
}

// requestFoldOptions is the small JSON shape FoldPageForRequest reads from the raw session.items params. It is the
// only wire-facing surface the node root needs for the two additive options, keeping the node root's call site to
// one line.
type requestFoldOptions struct {
	FoldBackground bool `json:"fold_background"`
	TurnRawLimit   int  `json:"turn_raw_limit"`
	Turns          int  `json:"turns"`
}

// FoldNodePage applies the optional background fold followed by the legacy in-turn work fold for one enriched node
// page. It is the single node call-site entry point for the composition order: background rounds merge first, then
// FoldWork runs on the surviving real turns. Background folding is only honored for turn-windowed requests
// (turns > 0); limit/after/range/strict reads bypass it by construction. pending is invoked only when the fold is
// requested, so ordinary pages pay no live-card ledger scan.
func FoldNodePage(f *File, page []proto.Item, rawParams json.RawMessage, foldWork bool, beforeSeq int, pending func() []string) []proto.Item {
	var q requestFoldOptions
	_ = json.Unmarshal(rawParams, &q)
	if q.FoldBackground && q.Turns > 0 {
		var ids []string
		if pending != nil {
			ids = pending()
		}
		page = FoldBackground(page, NewBackgroundFoldOptions(ids, TailRoundLive(page)))
	}
	if foldWork {
		return f.FoldPage(page, beforeSeq == 0)
	}
	return page
}

// TurnPageRawLimit resolves the bounded raw scan budget from the raw session.items params without adding fields to
// the node root's giant callParams record.
func TurnPageRawLimit(rawParams json.RawMessage) int {
	var q requestFoldOptions
	_ = json.Unmarshal(rawParams, &q)
	return BackgroundRawMaxItems(q.TurnRawLimit, q.FoldBackground)
}

// ScanBackgroundTurnWindow walks an ascending raw item slice backwards to find `turns` real page prompts, stopping
// after rawLimit raw items when the boundary is not reached. It returns the index of the first item to keep, the
// number of prompts found, and capped=true when the raw limit stopped the scan before collecting the turns. A zero
// rawLimit uses BackgroundRawScanLimit.
func ScanBackgroundTurnWindow(items []proto.Item, turns, rawLimit int) (start, seen int, capped bool) {
	if rawLimit <= 0 {
		rawLimit = BackgroundRawScanLimit
	}
	end := len(items)
	start = end
	for start > 0 && seen < turns && end-start < rawLimit {
		start--
		if IsPagePrompt(items[start]) {
			seen++
		}
	}
	for start > 0 && items[start].Seq == items[start-1].Seq { // never split a transcript line
		start--
	}
	capped = seen < turns && end-start >= rawLimit
	return start, seen, capped
}

// BackgroundTurnPage selects the bounded turn window and compresses its background rounds in one step. It is the
// shared entry point for durable/logical readers that already hold a raw ascending item slice.
func BackgroundTurnPage(items []proto.Item, turns, rawLimit int, opts BackgroundFoldOptions) (out []proto.Item, seenPrompts int, capped bool) {
	if turns <= 0 {
		return FoldBackground(items, opts), 0, false
	}
	start, seen, capped := ScanBackgroundTurnWindow(items, turns, rawLimit)
	return FoldBackground(items[start:], opts), seen, capped
}
