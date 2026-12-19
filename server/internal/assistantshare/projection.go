package assistantshare

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Structural omission categories surfaced to the owner in share catalog and preview.
const (
	OmissionContextSnapshot      = "context_snapshot"
	OmissionForwardedContent     = "forwarded_content"
	OmissionRelayedTurn          = "relayed_turn"
	OmissionToolOutput           = "tool_output"
	OmissionUnattendedTurn       = "unattended_turn"
	OmissionCompactionSummary    = "compaction_summary"
	OmissionCardOrApproval       = "card_or_approval"
	OmissionDelegationBrief      = "delegation_brief"
	OmissionIncompleteOrUnclosed = "incomplete_or_unclosed"
	OmissionUnfinishedTurn       = "unfinished_turn"
)

// Deterministic projection failure / pause reason codes.
const (
	ReasonSourceUnsupported    = "source_unsupported"
	ReasonSourceIncomplete     = "source_incomplete"
	ReasonSourceChanged        = "source_changed"
	ReasonConversationCleared  = "conversation_cleared"
	ReasonConversationArchived = "conversation_archived"
	ReasonEmptyAfterFilter     = "empty_after_filter"
	ReasonSourceLimit          = "source_limit"
	ReasonSwitchInProgress     = "switch_in_progress"
)

// SpaceHealth is the health space identifier refused in phase 1.
const SpaceHealth = "health"

// Origin constants relevant to structural projection rules.
const (
	OriginSpawned      = "spawned"
	OriginTask         = "task"
	OriginWeeklyReview = "weekly_review"
)

// ShareLogicalLimit bounds projected logical messages per assistant share.
const ShareLogicalLimit = transcript.ShareLogicalLimit

// FirstTurnReceiptKey identifies the initial user turn of a newly launched assistant
// conversation when no client_msg_id is assigned at session start.
const FirstTurnReceiptKey = "__first_turn__"

// LedgerItem is one persisted Manager conversation_items row in canonical order.
type LedgerItem struct {
	itemID      string
	seq         int
	position    int
	complete    bool
	sourceBytes int
	rawPayload  []byte
	item        proto.Item
}

// NewLedgerItem constructs an immutable LedgerItem from one persisted row.
func NewLedgerItem(itemID string, seq, position int, complete bool, sourceBytes int, rawPayload []byte, item proto.Item) LedgerItem {
	return LedgerItem{
		itemID:      itemID,
		seq:         seq,
		position:    position,
		complete:    complete,
		sourceBytes: sourceBytes,
		rawPayload:  append([]byte(nil), rawPayload...),
		item:        item,
	}
}

// SegmentInput is one logical segment read from the Manager conversation ledger.
type SegmentInput struct {
	ordinal           int
	segmentID         string
	machineID         string
	physicalSessionID string
	sourceHistory     string
	seqOffset         int
	frozenEnd         *int
	committedSeq      int
	coverageComplete  bool
	items             []LedgerItem
}

// NewSegmentInput constructs one segment snapshot for projection.
func NewSegmentInput(ordinal int, segmentID, machineID, physicalSessionID, sourceHistory string, seqOffset, committedSeq int, frozenEnd *int, coverageComplete bool, items []LedgerItem) SegmentInput {
	var fe *int
	if frozenEnd != nil {
		v := *frozenEnd
		fe = &v
	}
	return SegmentInput{
		ordinal:           ordinal,
		segmentID:         segmentID,
		machineID:         machineID,
		physicalSessionID: physicalSessionID,
		sourceHistory:     sourceHistory,
		seqOffset:         seqOffset,
		frozenEnd:         fe,
		committedSeq:      committedSeq,
		coverageComplete:  coverageComplete,
		items:             append([]LedgerItem(nil), items...),
	}
}

// ConversationInput holds the ledger snapshot for one assistant conversation.
type ConversationInput struct {
	machineID         string
	sessionID         string
	space             string
	origin            string
	logicalEpoch      int64
	clearFloorOrdinal int
	switchInProgress  bool
	archived          bool
	activeTurnClosed  bool
	receipts          map[string]string
	segments          []SegmentInput
}

// NewConversationInput creates a ConversationInput for (machineID, sessionID).
func NewConversationInput(machineID, sessionID string) ConversationInput {
	return ConversationInput{machineID: machineID, sessionID: sessionID}
}

func (c ConversationInput) WithSpace(space string) ConversationInput { c.space = space; return c }
func (c ConversationInput) WithOrigin(origin string) ConversationInput {
	c.origin = origin
	return c
}
func (c ConversationInput) WithLogicalState(epoch int64, clearFloorOrdinal int, switchInProgress, archived, activeTurnClosed bool) ConversationInput {
	c.logicalEpoch = epoch
	c.clearFloorOrdinal = clearFloorOrdinal
	c.switchInProgress = switchInProgress
	c.archived = archived
	c.activeTurnClosed = activeTurnClosed
	return c
}
func (c ConversationInput) WithReceipts(receipts map[string]string) ConversationInput {
	if len(receipts) > 0 {
		c.receipts = maps.Clone(receipts)
	}
	return c
}
func (c ConversationInput) WithSegments(segments ...SegmentInput) ConversationInput {
	c.segments = append([]SegmentInput(nil), segments...)
	return c
}

// SegmentFrontier seals one segment's committed prefix for tamper-evident future sync.
type SegmentFrontier struct {
	ordinal           int
	segmentID         string
	machineID         string
	physicalSessionID string
	sourceHistory     string
	seqOffset         int
	committedSeq      int
	frozenEnd         *int
	prefixSHA256      string
}

type segmentFrontierJSON struct {
	Ordinal           int    `json:"ordinal"`
	SegmentID         string `json:"segment_id"`
	MachineID         string `json:"machine_id"`
	PhysicalSessionID string `json:"physical_session_id"`
	SourceHistory     string `json:"source_history"`
	SeqOffset         int    `json:"seq_offset"`
	CommittedSeq      int    `json:"committed_seq"`
	FrozenEnd         *int   `json:"frozen_end,omitempty"`
	PrefixSHA256      string `json:"prefix_sha256"`
}

func (s SegmentFrontier) MarshalJSON() ([]byte, error) {
	return json.Marshal(segmentFrontierJSON{
		Ordinal:           s.ordinal,
		SegmentID:         s.segmentID,
		MachineID:         s.machineID,
		PhysicalSessionID: s.physicalSessionID,
		SourceHistory:     s.sourceHistory,
		SeqOffset:         s.seqOffset,
		CommittedSeq:      s.committedSeq,
		FrozenEnd:         s.frozenEnd,
		PrefixSHA256:      s.prefixSHA256,
	})
}

func (s *SegmentFrontier) UnmarshalJSON(data []byte) error {
	var raw segmentFrontierJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.ordinal = raw.Ordinal
	s.segmentID = raw.SegmentID
	s.machineID = raw.MachineID
	s.physicalSessionID = raw.PhysicalSessionID
	s.sourceHistory = raw.SourceHistory
	s.seqOffset = raw.SeqOffset
	s.committedSeq = raw.CommittedSeq
	s.frozenEnd = raw.FrozenEnd
	s.prefixSHA256 = raw.PrefixSHA256
	return nil
}

// Frontier seals a logical assistant conversation's per-segment state across
// auto-fresh segments, computer moves, and engine switches.
type Frontier struct {
	logicalEpoch      int64
	clearFloorOrdinal int
	segments          []SegmentFrontier
	firstSeen         map[string]int64
	windowLogicalSeq  int64
}

type frontierJSON struct {
	LogicalEpoch      int64             `json:"logical_epoch"`
	ClearFloorOrdinal int               `json:"clear_floor_ordinal"`
	Segments          []SegmentFrontier `json:"segments"`
	FirstSeen         map[string]int64  `json:"first_seen"`
	WindowLogicalSeq  int64             `json:"window_logical_seq"`
}

func (f Frontier) MarshalJSON() ([]byte, error) {
	return json.Marshal(frontierJSON{
		LogicalEpoch:      f.logicalEpoch,
		ClearFloorOrdinal: f.clearFloorOrdinal,
		Segments:          f.segments,
		FirstSeen:         f.firstSeen,
		WindowLogicalSeq:  f.windowLogicalSeq,
	})
}

func (f *Frontier) UnmarshalJSON(data []byte) error {
	var raw frontierJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.logicalEpoch = raw.LogicalEpoch
	f.clearFloorOrdinal = raw.ClearFloorOrdinal
	f.segments = raw.Segments
	f.firstSeen = raw.FirstSeen
	f.windowLogicalSeq = raw.WindowLogicalSeq
	return nil
}

func (f Frontier) WindowLogicalSeq() int64 { return f.windowLogicalSeq }

// firstSeenOf is where the message with this identity was first seen, if f (which may be nil) saw it.
func (f *Frontier) firstSeenOf(identity string) (int64, bool) {
	if f == nil {
		return 0, false
	}
	seq, ok := f.firstSeen[sha256Hex([]byte(identity))]
	return seq, ok
}
func (f Frontier) FirstSeen() map[string]int64 {
	return maps.Clone(f.firstSeen)
}
func (f Frontier) SegmentCount() int { return len(f.segments) }

// Result is the deterministic output of projecting an assistant conversation.
type Result struct {
	complete                bool
	emptyAfterFilter        bool
	reason                  string
	automatedSummaryWarning bool
	frontier                Frontier
	messages                []devicewire.ShareProjectionMessage
	omitted                 int
	omissions               []string
	omissionCounts          map[string]int
}

func (r Result) Complete() bool                                { return r.complete }
func (r Result) EmptyAfterFilter() bool                        { return r.emptyAfterFilter }
func (r Result) Reason() string                                { return r.reason }
func (r Result) AutomatedSummaryWarning() bool                 { return r.automatedSummaryWarning }
func (r Result) Frontier() Frontier                            { return r.frontier }
func (r Result) Messages() []devicewire.ShareProjectionMessage { return r.messages }
func (r Result) Omitted() int                                  { return r.omitted }
func (r Result) Omissions() []string                           { return append([]string(nil), r.omissions...) }
func (r Result) OmissionCounts() map[string]int                { return maps.Clone(r.omissionCounts) }

var (
	contextPairTokenRe = lazyre.New(`(?s)<` + compat.ContextPattern() + `(?:\s+[^<>]*)?/?>|</` + compat.ContextPattern() + `\s*>`)
	contextDanglingRe  = lazyre.New(`</?` + compat.ContextPattern() + `(?:\s+[^<>]*)?$`)
	filePairTokenRe    = lazyre.New(`(?s)<` + compat.FilePattern() + `(?:\s+[^<>]*)?/?>|</` + compat.FilePattern() + `\s*>`)
	fileDanglingRe     = lazyre.New(`</?` + compat.FilePattern() + `(?:\s+[^<>]*)?$`)
	fileStripRe        = lazyre.New(`(?s)<` + compat.FilePattern() + `\b[^>]*?/?>(?:\s*</` + compat.FilePattern() + `>)?`)
	pastedTokenRe      = lazyre.New(`(?s)<[\\/]*pasted_content(?:\s+[^<>]*)?>|</[\\/]*pasted_content(?:\s+[^<>]*)?>`)
	pastedDanglingRe   = lazyre.New(`</?[\\/]*pasted_content(?:\s+[^<>]*)?$`)
	pastedStripOpenRe  = lazyre.New(`<[\\/]*pasted_content(?:\s+id="[^"]*")?\s*>`)
	pastedStripCloseRe = lazyre.New(`</[\\/]*pasted_content(?:\s+id="[^"]*")?\s*>`)
	viewErrTokenRe     = lazyre.New(`(?s)<persona-view-errors(?:\s+[^<>]*)?/?>|</persona-view-errors\s*>`)
	viewErrDanglingRe  = lazyre.New(`</?persona-view-errors(?:\s+[^<>]*)?$`)
	actionTokenRe      = lazyre.New(`(?s)<persona-action(?:\s+[^<>]*)?/?>|</persona-action\s*>`)
	actionDanglingRe   = lazyre.New(`</?persona-action(?:\s+[^<>]*)?$`)
	approvalTokenRe    = lazyre.New(`(?s)<persona-approval-result(?:\s+[^<>]*)?/?>|</persona-approval-result\s*>`)
	approvalDanglingRe = lazyre.New(`</?persona-approval-result(?:\s+[^<>]*)?$`)
	imagesTokenRe      = lazyre.New(`(?s)<attached_images(?:\s+[^<>]*)?/?>|</attached_images\s*>`)
	imagesDanglingRe   = lazyre.New(`</?attached_images(?:\s+[^<>]*)?$`)
	imagesStripRe      = lazyre.New(`(?s)<attached_images>.*?</attached_images>`)
	imageNumStripRe    = lazyre.New(`\[Image #\d+\]\s?`)
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ComputeSegmentPrefixHash returns the deterministic chain SHA-256 over every
// ledger item with seq <= committedSeq in canonical order.
func ComputeSegmentPrefixHash(items []LedgerItem, committedSeq int) string {
	h := sha256.New()
	h.Write([]byte("assistantshare-seg-v1\x00"))
	var buf [8]byte
	for _, it := range items {
		if it.seq > committedSeq {
			continue
		}
		binary.BigEndian.PutUint64(buf[:], uint64(len(it.itemID)))
		h.Write(buf[:])
		h.Write([]byte(it.itemID))
		binary.BigEndian.PutUint64(buf[:], uint64(it.seq))
		h.Write(buf[:])
		binary.BigEndian.PutUint64(buf[:], uint64(it.position))
		h.Write(buf[:])
		if it.complete {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		payloadSum := sha256.Sum256(it.rawPayload)
		h.Write(payloadSum[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func activeSegments(input ConversationInput) []SegmentInput {
	segs := make([]SegmentInput, 0, len(input.segments))
	for _, s := range input.segments {
		if input.clearFloorOrdinal > 0 && s.ordinal < input.clearFloorOrdinal {
			continue
		}
		segs = append(segs, s)
	}
	slices.SortFunc(segs, func(a, b SegmentInput) int { return a.ordinal - b.ordinal })
	return segs
}

// VerifyFrontier validates incremental continuity against a previously sealed
// per-segment frontier. It allows seamless continuation across new segments
// (auto-fresh, machine move, engine switch) and fails closed on /clear, archive,
// rewind/edit history replacement, or prefix tampering.
func VerifyFrontier(prev *Frontier, input ConversationInput) (string, bool) {
	if prev == nil {
		return "", true
	}
	if input.archived {
		return ReasonConversationArchived, false
	}
	if input.clearFloorOrdinal > prev.clearFloorOrdinal {
		return ReasonConversationCleared, false
	}
	if input.logicalEpoch < prev.logicalEpoch {
		return ReasonSourceChanged, false
	}
	if input.switchInProgress {
		return ReasonSwitchInProgress, false
	}
	byOrdinal := make(map[int]SegmentInput, len(input.segments))
	for _, s := range input.segments {
		byOrdinal[s.ordinal] = s
	}
	for _, ps := range prev.segments {
		cur, ok := byOrdinal[ps.ordinal]
		if !ok {
			return ReasonSourceChanged, false
		}
		if cur.segmentID != ps.segmentID || cur.machineID != ps.machineID ||
			cur.physicalSessionID != ps.physicalSessionID || cur.sourceHistory != ps.sourceHistory {
			return ReasonSourceChanged, false
		}
		if ps.frozenEnd != nil && (cur.frozenEnd == nil || *cur.frozenEnd != *ps.frozenEnd) {
			return ReasonSourceChanged, false
		}
		if !cur.coverageComplete {
			return ReasonSourceIncomplete, false
		}
		if cur.committedSeq < ps.committedSeq {
			return ReasonSourceChanged, false
		}
		if ComputeSegmentPrefixHash(cur.items, ps.committedSeq) != ps.prefixSHA256 {
			return ReasonSourceChanged, false
		}
	}
	return "", true
}

func balancedTags(s string, tokRe, danglingRe *regexp.Regexp) bool {
	if danglingRe.MatchString(s) {
		return false
	}
	depth := 0
	for _, loc := range tokRe.FindAllStringIndex(s, -1) {
		tok := s[loc[0]:loc[1]]
		if strings.HasPrefix(tok, "</") {
			depth--
			if depth < 0 {
				return false
			}
			continue
		}
		if strings.HasSuffix(tok, "/>") {
			continue
		}
		depth++
	}
	return depth == 0
}

// HasUnclosedStructuralTag reports whether s contains any unclosed or unbalanced
// Persona structural tag (fail-closed guardrail against truncated/malformed input).
func HasUnclosedStructuralTag(s string) bool {
	checks := [][2]*regexp.Regexp{
		{contextPairTokenRe.Regexp(), contextDanglingRe.Regexp()},
		{filePairTokenRe.Regexp(), fileDanglingRe.Regexp()},
		{pastedTokenRe.Regexp(), pastedDanglingRe.Regexp()},
		{viewErrTokenRe.Regexp(), viewErrDanglingRe.Regexp()},
		{actionTokenRe.Regexp(), actionDanglingRe.Regexp()},
		{approvalTokenRe.Regexp(), approvalDanglingRe.Regexp()},
		{imagesTokenRe.Regexp(), imagesDanglingRe.Regexp()},
	}
	for _, pair := range checks {
		if !balancedTags(s, pair[0], pair[1]) {
			return true
		}
	}
	return false
}

// ExtractOwnerTypedText strips Persona structural context/forward/attachment
// blocks from a user message, fails closed on any unclosed structural tag, and
// redacts credentials. Returns (clean, snapshotsStripped, forwardsStripped, ok).
func ExtractOwnerTypedText(raw string) (string, int, int, bool) {
	if HasUnclosedStructuralTag(raw) {
		return "", 0, 0, false
	}
	snapshots := 0
	forwards := 0

	s := raw
	if strings.Contains(s, "<persona-view-errors") {
		replaced := transcript.ViewErrorsRe.Regexp().ReplaceAllString(s, "")
		if replaced != s {
			snapshots++
			s = replaced
		}
	}

	if blocks := compat.FindContextBlocks(s); len(blocks) > 0 {
		var out strings.Builder
		out.Grow(len(s))
		prev := 0
		for _, b := range blocks {
			if b.Start() < prev {
				continue
			}
			out.WriteString(s[prev:b.Start()])
			if strings.TrimSpace(b.Attrs()) == "" {
				snapshots++
			} else {
				forwards++
			}
			end := b.End()
			for end < len(s) && (s[end] == ' ' || s[end] == '\t' || s[end] == '\n' || s[end] == '\r') {
				end++
			}
			prev = end
		}
		out.WriteString(s[prev:])
		s = out.String()
	}

	if replaced := fileStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		forwards++
		s = replaced
	}
	if replaced := imagesStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		forwards++
		s = replaced
	}
	if replaced := imageNumStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		forwards++
		s = replaced
	}
	s = pastedStripOpenRe.Regexp().ReplaceAllString(s, "")
	s = pastedStripCloseRe.Regexp().ReplaceAllString(s, "")
	s = transcript.WithoutInlineReferenceAnchors(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return "", snapshots, forwards, true
	}
	clean, err := transcript.SanitizeShareText(s)
	if err != nil {
		return "", snapshots, forwards, false
	}
	return transcript.ShareDisplayText(strings.TrimSpace(clean)), snapshots, forwards, true
}

// PrepareOwnerTypedReceipt sanitizes raw owner input at message entry before
// workspace/context wrapping. Returns ok=false when the input has unclosed
// structural tags or no remaining owner-typed text (for example a pure forward).
func PrepareOwnerTypedReceipt(raw string) (clean, digest string, ok bool) {
	clean, _, _, valid := ExtractOwnerTypedText(raw)
	if !valid || clean == "" {
		return "", "", false
	}
	return clean, sha256Hex([]byte(clean)), true
}

func isApprovalOrCardUserItem(it proto.Item, parsedInjected *proto.Injected) bool {
	if strings.Contains(it.Text, "<persona-approval-result") || strings.Contains(it.Text, "<persona-action") {
		return true
	}
	in := it.Injected
	if in == nil {
		in = parsedInjected
	}
	if in != nil {
		if prompts.IsRoutedCardInjected(in) {
			return true
		}
		if in.Kind == proto.InjectedSystem {
			switch in.State {
			case "approved", "denied", "expired", "answered", "ask_later", "ask_answer", "answer_again":
				return true
			}
		}
	}
	return false
}

func isRelayedUserItem(it proto.Item, src, dsrc *proto.MessageSource) bool {
	if it.From != "" {
		return true
	}
	if strings.HasPrefix(it.ClientMsgID, proto.A2ADeliveryPrefix) ||
		strings.HasPrefix(it.ClientMsgID, proto.SegmentOnceIDPrefix+"relay-") {
		return true
	}
	if src != nil && (src.Kind == proto.SourceConversation || src.Kind == proto.SourceSideConversation) {
		return true
	}
	if dsrc != nil && (dsrc.Kind == proto.SourceConversation || dsrc.Kind == proto.SourceSideConversation) {
		return true
	}
	if prompts.ParseRelaySource(it.Text) != nil || prompts.ParseRelayQuoteID(it.Text) != "" || prompts.IsSideConversation(it.Text) {
		return true
	}
	return false
}

func isScheduledPromptSource(it proto.Item, src, dsrc *proto.MessageSource, parsedInjected *proto.Injected) bool {
	in := it.Injected
	if in == nil {
		in = parsedInjected
	}
	if in != nil && in.Kind == proto.InjectedFollowup {
		return true
	}
	for _, s := range []*proto.MessageSource{src, dsrc} {
		if s == nil {
			continue
		}
		switch s.Kind {
		case proto.SourceScheduledTask, proto.SourcePatrol, proto.SourceFollowup, proto.SourceWeeklyReview:
			return true
		}
	}
	return false
}

func isUnattendedUserItem(it proto.Item, src, dsrc *proto.MessageSource, parsedInjected *proto.Injected) bool {
	if it.Injected != nil || parsedInjected != nil {
		return true
	}
	if it.Wake || it.Task != nil || it.Botmux != nil {
		return true
	}
	if src != nil || dsrc != nil {
		return true
	}
	return false
}

func itemTimestampUTC(ts time.Time) time.Time {
	if ts.IsZero() {
		return time.Time{}
	}
	return ts.UTC()
}

type assistantCandidate struct {
	itemID     string
	logicalSeq int64
	ts         time.Time
	complete   bool
	fullSize   int
	text       string
}

// replyText is an assistant reply as a share publishes it: cards downgraded to text, sanitized, and clipped for
// display. ok is false when the reply cannot be published whole (cut, an unfinished view block, or text the sanitizer
// refuses); ok with an empty text is a reply that has nothing left to show.
func replyText(c assistantCandidate) (string, bool) {
	if !c.complete || c.fullSize > 0 {
		return "", false
	}
	for _, blk := range wire.AssistantViewBlocks(c.text) {
		if !blk.Complete {
			return "", false
		}
	}
	clean, err := transcript.SanitizeShareText(wire.AssistantCardText(c.text))
	if err != nil {
		return "", false
	}
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "", true
	}
	return transcript.ShareDisplayText(clean), true
}

// toolCall is one tool call of a turn and the results matched to it by tool_use_id, kept raw until the turn
// publishes a final reply. A call that cannot be published whole (a cut row, an over-limit result) is left out.
type toolCall struct {
	useID   string
	name    string
	input   json.RawMessage
	results []string
	leftOut bool
}

// execution is the call as share work details, sanitized like an Agent session's tool calls
// (transcript/share_projection.go); ok is false when any part of it cannot be published.
// Assistant-conversation shares publish only calls that have at least one result, so a call
// with no result is left out.
func (c toolCall) execution() (devicewire.ShareExecution, bool) {
	if c.leftOut || len(c.results) == 0 {
		return devicewire.ShareExecution{}, false
	}
	name, err := transcript.SanitizeShareText(c.name)
	if err != nil {
		return devicewire.ShareExecution{}, false
	}
	input := json.RawMessage(strings.TrimSpace(string(c.input)))
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	args, err := transcript.SanitizeShareArguments(input)
	if err != nil {
		return devicewire.ShareExecution{}, false
	}
	results := make([]devicewire.ShareResult, 0, len(c.results))
	for _, raw := range c.results {
		text, err := transcript.SanitizeShareText(raw)
		if err != nil {
			return devicewire.ShareExecution{}, false
		}
		results = append(results, devicewire.ShareResult{Text: transcript.ShareDisplayText(text)})
	}
	return devicewire.ShareExecution{
		Kind:      devicewire.ShareExecutionKindTool,
		ToolID:    devicewire.ShareToolID(sha256Hex([]byte(c.useID))),
		Name:      transcript.ShareDisplayText(name),
		Arguments: transcript.ShareDisplayText(args),
		Results:   results,
	}, true
}

// workStep is one step of a turn's work in conversation order: a tool call (an index into turnWork.calls) or an
// assistant reply (an index into activeTurn.assistantReplyList); the other index is -1.
type workStep struct {
	call  int
	reply int
}

// turnWork is what a turn did on the way to its final reply: its tool calls and its replies, in order.
type turnWork struct {
	steps []workStep
	calls []toolCall
	byID  map[string]int
}

func (w *turnWork) addCall(it proto.Item, complete bool) {
	if it.ToolUseID == "" {
		return
	}
	if w.byID == nil {
		w.byID = map[string]int{}
	}
	if _, dup := w.byID[it.ToolUseID]; dup {
		return
	}
	w.byID[it.ToolUseID] = len(w.calls)
	w.steps = append(w.steps, workStep{call: len(w.calls), reply: -1})
	w.calls = append(w.calls, toolCall{
		useID:   it.ToolUseID,
		name:    it.ToolName,
		input:   it.ToolInput,
		leftOut: !complete || it.FullSize > 0,
	})
}

func (w *turnWork) addResult(it proto.Item, complete bool) {
	i, ok := w.byID[it.ToolUseID]
	if !ok {
		return
	}
	if !complete || it.FullSize > 0 {
		w.calls[i].leftOut = true
		return
	}
	w.calls[i].results = append(w.calls[i].results, it.Text)
}

func (w *turnWork) addReply(index int) {
	w.steps = append(w.steps, workStep{call: -1, reply: index})
}

// execution is the turn's work details for its final reply (the last of replies): every tool call and every earlier
// reply, in conversation order. A step that cannot be published is skipped, never the reply it belongs to.
func (w turnWork) execution(replies []assistantCandidate) []devicewire.ShareExecution {
	var out []devicewire.ShareExecution
	final := len(replies) - 1
	for _, st := range w.steps {
		if st.call >= 0 {
			if item, ok := w.calls[st.call].execution(); ok {
				out = append(out, item)
			}
			continue
		}
		if st.reply == final {
			continue
		}
		if text, ok := replyText(replies[st.reply]); ok && text != "" {
			out = append(out, devicewire.ShareExecution{Kind: devicewire.ShareExecutionKindText, Text: text})
		}
	}
	return out
}

const (
	turnModeOwner      = 0
	turnModeDropAll    = 1
	turnModeReportOnly = 2
)

type activeTurn struct {
	mode               int
	dropCategory       string
	hasUserMsg         bool
	userIdentity       string
	userLogicalSeq     int64
	userTS             time.Time
	userText           string
	assistantReplyList []assistantCandidate
	work               turnWork
}

// Project converts a Manager assistant conversation ledger into sanitized public
// share messages, omission summaries, and an updated per-segment frontier.
func Project(input ConversationInput, previous *Frontier) Result {
	out := Result{
		messages:       []devicewire.ShareProjectionMessage{},
		omissions:      []string{},
		omissionCounts: map[string]int{},
	}
	deny := func(reason string) Result {
		out.complete = false
		out.reason = reason
		out.messages = []devicewire.ShareProjectionMessage{}
		return out
	}

	if strings.EqualFold(strings.TrimSpace(input.space), SpaceHealth) {
		return deny(ReasonSourceUnsupported)
	}
	if reason, ok := VerifyFrontier(previous, input); !ok {
		return deny(reason)
	}

	segs := activeSegments(input)
	for _, seg := range segs {
		if !seg.coverageComplete {
			return deny(ReasonSourceIncomplete)
		}
	}

	isScheduledOrigin := input.origin == OriginTask || input.origin == OriginWeeklyReview
	isSpawnedOrigin := input.origin == OriginSpawned
	out.automatedSummaryWarning = isScheduledOrigin

	noteOmission := func(category string, count int) {
		if count <= 0 {
			return
		}
		out.omitted += count
		if out.omissionCounts[category] == 0 {
			out.omissions = append(out.omissions, category)
		}
		out.omissionCounts[category] += count
	}

	frontier := Frontier{
		logicalEpoch:      input.logicalEpoch,
		clearFloorOrdinal: input.clearFloorOrdinal,
		segments:          make([]SegmentFrontier, 0, len(segs)),
		firstSeen:         map[string]int64{},
	}
	if previous != nil {
		for k, v := range previous.firstSeen {
			frontier.firstSeen[k] = v
		}
	}
	var maxLogicalSeq int64
	for _, seg := range segs {
		sf := SegmentFrontier{
			ordinal:           seg.ordinal,
			segmentID:         seg.segmentID,
			machineID:         seg.machineID,
			physicalSessionID: seg.physicalSessionID,
			sourceHistory:     seg.sourceHistory,
			seqOffset:         seg.seqOffset,
			committedSeq:      seg.committedSeq,
			prefixSHA256:      ComputeSegmentPrefixHash(seg.items, seg.committedSeq),
		}
		if seg.frozenEnd != nil {
			fe := *seg.frozenEnd
			sf.frozenEnd = &fe
		}
		frontier.segments = append(frontier.segments, sf)
		if end := int64(seg.seqOffset + seg.committedSeq); end > maxLogicalSeq {
			maxLogicalSeq = end
		}
	}
	frontier.windowLogicalSeq = maxLogicalSeq

	addMessage := func(identity string, firstSeen int64, ts time.Time, msg devicewire.PublicShareMessage) bool {
		id := sha256Hex([]byte(identity))
		if prior, ok := frontier.firstSeen[id]; ok {
			firstSeen = prior
		} else {
			frontier.firstSeen[id] = firstSeen
		}
		if len(frontier.firstSeen) > ShareLogicalLimit {
			return false
		}
		out.messages = append(out.messages, devicewire.ShareProjectionMessage{
			Identity:  id,
			FirstSeen: firstSeen,
			Timestamp: ts,
			Message:   msg,
		})
		return len(out.messages) <= ShareLogicalLimit
	}

	var current *activeTurn
	flushTurn := func(isTrailing bool) bool {
		if current == nil {
			return true
		}
		turn := current
		current = nil
		if isTrailing && !input.activeTurnClosed {
			noteOmission(OmissionUnfinishedTurn, 1)
			return true
		}
		if turn.mode == turnModeDropAll {
			return true
		}
		if turn.mode == turnModeOwner && turn.hasUserMsg {
			if !addMessage(turn.userIdentity, turn.userLogicalSeq, turn.userTS, devicewire.PublicShareMessage{
				Role: devicewire.PublicShareRoleUser,
				Text: turn.userText,
			}) {
				return false
			}
		}
		if len(turn.assistantReplyList) == 0 {
			return true
		}
		if len(turn.assistantReplyList) > 1 {
			noteOmission(OmissionToolOutput, len(turn.assistantReplyList)-1)
		}
		final := turn.assistantReplyList[len(turn.assistantReplyList)-1]
		text, ok := replyText(final)
		if !ok {
			noteOmission(OmissionIncompleteOrUnclosed, 1)
			return true
		}
		if text == "" {
			return true
		}
		// Work details ride on the final reply; the share's show_tools decides whether a reader sees them. A reply the
		// previous frontier already saw is sealed or excluded by its share and never read again, so its work is not
		// sanitized again on every live refresh.
		identity := "asst:" + final.itemID
		var work []devicewire.ShareExecution
		if _, seen := previous.firstSeenOf(identity); !seen {
			work = turn.work.execution(turn.assistantReplyList)
		}
		return addMessage(identity, final.logicalSeq, final.ts, devicewire.PublicShareMessage{
			Role:      devicewire.PublicShareRoleAssistant,
			Text:      text,
			Execution: work,
		})
	}

	explicitReceiptOf := func(it proto.Item) (string, bool) {
		if len(input.receipts) == 0 {
			return "", false
		}
		if it.ClientMsgID != "" {
			if text, ok := input.receipts[it.ClientMsgID]; ok {
				return text, true
			}
		}
		if it.ID != "" {
			if text, ok := input.receipts[it.ID]; ok {
				return text, true
			}
		}
		return "", false
	}

	firstTurnReceiptOf := func(it proto.Item, isFirstUserTurn bool) (string, bool) {
		if len(input.receipts) == 0 || !isFirstUserTurn || it.ClientMsgID != "" ||
			input.clearFloorOrdinal > 0 || isSpawnedOrigin || isScheduledOrigin {
			return "", false
		}
		text, ok := input.receipts[FirstTurnReceiptKey]
		return text, ok
	}

	// preamble collects tool calls made before any turn has started; a report-only turn its first reply opens
	// takes them over, any other turn discards them.
	var preamble turnWork
	workOf := func() *turnWork {
		switch {
		case current == nil:
			return &preamble
		case current.mode == turnModeDropAll:
			return nil
		default:
			return &current.work
		}
	}

	seenUserTurn := false
	for _, seg := range segs {
		for _, row := range seg.items {
			if row.seq > seg.committedSeq {
				continue
			}
			it := row.item
			logicalSeq := int64(seg.seqOffset + row.seq)
			itemKey := fmt.Sprintf("seg:%d:%s", seg.ordinal, row.itemID)

			switch it.Kind {
			case proto.KindNotice, proto.KindRecap:
				noteOmission(OmissionCompactionSummary, 1)
				continue
			case proto.KindToolUse, proto.KindToolResult:
				// Still counted as hidden: they never become messages of their own, only work details of the
				// turn's final reply, and only a share with show_tools on reveals those.
				noteOmission(OmissionToolOutput, 1)
				if w := workOf(); w != nil {
					if it.Kind == proto.KindToolUse {
						w.addCall(it, row.complete)
					} else {
						w.addResult(it, row.complete)
					}
				}
				continue
			case proto.KindThinking, proto.KindImage, proto.KindVisualization, proto.KindFold:
				noteOmission(OmissionToolOutput, 1)
				continue
			}
			if it.Compact != nil {
				noteOmission(OmissionCompactionSummary, 1)
				continue
			}
			if it.Kind != proto.KindText {
				noteOmission(OmissionToolOutput, 1)
				continue
			}

			switch it.Role {
			case "user":
				if !flushTurn(false) {
					return deny(ReasonSourceLimit)
				}
				preamble = turnWork{}
				isFirstUserTurn := !seenUserTurn
				seenUserTurn = true

				receiptText, hasReceipt := explicitReceiptOf(it)

				var parsedInjected *proto.Injected
				var src, dsrc *proto.MessageSource
				if !hasReceipt {
					if it.Injected == nil && !prompts.UserAuthoredContext(it.Text) {
						parsedInjected = prompts.ParseInjected(it.Text)
					}
					src = prompts.ItemSource(it)
					if !prompts.UserAuthoredContext(it.Text) {
						dsrc = prompts.DeliveredSource(it.Text)
					}
					if !isApprovalOrCardUserItem(it, parsedInjected) &&
						!isRelayedUserItem(it, src, dsrc) &&
						!isUnattendedUserItem(it, src, dsrc, parsedInjected) {
						receiptText, hasReceipt = firstTurnReceiptOf(it, isFirstUserTurn)
					}
				}

				if (!row.complete || it.FullSize > 0) && !hasReceipt {
					noteOmission(OmissionIncompleteOrUnclosed, 1)
					current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionIncompleteOrUnclosed}
					continue
				}

				if isSpawnedOrigin && isFirstUserTurn && !hasReceipt {
					noteOmission(OmissionDelegationBrief, 1)
					current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionDelegationBrief}
					continue
				}

				if !hasReceipt && isApprovalOrCardUserItem(it, parsedInjected) {
					noteOmission(OmissionCardOrApproval, 1)
					current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionCardOrApproval}
					continue
				}
				if !hasReceipt && isRelayedUserItem(it, src, dsrc) {
					noteOmission(OmissionRelayedTurn, 1)
					current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionRelayedTurn}
					continue
				}
				if !hasReceipt && isUnattendedUserItem(it, src, dsrc, parsedInjected) {
					noteOmission(OmissionUnattendedTurn, 1)
					if isScheduledOrigin && isScheduledPromptSource(it, src, dsrc, parsedInjected) {
						current = &activeTurn{mode: turnModeReportOnly}
					} else {
						current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionUnattendedTurn}
					}
					continue
				}

				sourceText := it.Text
				if hasReceipt {
					sourceText = receiptText
					if row.complete && !HasUnclosedStructuralTag(it.Text) {
						_, rawSnaps, rawFwds, okRaw := ExtractOwnerTypedText(it.Text)
						if okRaw {
							noteOmission(OmissionContextSnapshot, rawSnaps)
							noteOmission(OmissionForwardedContent, rawFwds)
						}
					} else if strings.Contains(it.Text, "<persona-context") {
						noteOmission(OmissionContextSnapshot, 1)
					}
				}
				clean, snapCount, fwdCount, ok := ExtractOwnerTypedText(sourceText)
				if !ok {
					noteOmission(OmissionIncompleteOrUnclosed, 1)
					current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionIncompleteOrUnclosed}
					continue
				}
				noteOmission(OmissionContextSnapshot, snapCount)
				noteOmission(OmissionForwardedContent, fwdCount)

				if isScheduledOrigin && isFirstUserTurn && !hasReceipt && it.ClientMsgID == "" {
					noteOmission(OmissionUnattendedTurn, 1)
					current = &activeTurn{mode: turnModeReportOnly}
					continue
				}

				turn := &activeTurn{mode: turnModeOwner}
				if clean != "" {
					turn.hasUserMsg = true
					turn.userIdentity = "user:" + itemKey
					turn.userLogicalSeq = logicalSeq
					turn.userTS = itemTimestampUTC(it.TS)
					turn.userText = clean
				}
				current = turn

			case "assistant":
				if current == nil {
					if isScheduledOrigin {
						current = &activeTurn{mode: turnModeReportOnly, work: preamble}
					} else {
						noteOmission(OmissionUnattendedTurn, 1)
						current = &activeTurn{mode: turnModeDropAll, dropCategory: OmissionUnattendedTurn}
					}
					preamble = turnWork{}
				}
				if current.mode == turnModeDropAll {
					continue
				}
				current.work.addReply(len(current.assistantReplyList))
				current.assistantReplyList = append(current.assistantReplyList, assistantCandidate{
					itemID:     itemKey,
					logicalSeq: logicalSeq,
					ts:         itemTimestampUTC(it.TS),
					complete:   row.complete,
					fullSize:   it.FullSize,
					text:       it.Text,
				})
			}
		}
	}

	if !flushTurn(true) {
		return deny(ReasonSourceLimit)
	}

	out.complete = true
	out.frontier = frontier
	if len(out.messages) == 0 {
		out.emptyAfterFilter = true
		out.reason = ReasonEmptyAfterFilter
	}
	return out
}
