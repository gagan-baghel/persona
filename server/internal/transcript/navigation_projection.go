package transcript

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Navigation metadata is computed once when an item is stored, then replayed over the
// compact projection rows. The JSON shapes below are private to this package: the DB
// only stores them as opaque bytes and returns them unchanged.

type navigationBlockPayload struct {
	Present     bool   `json:"p,omitempty"`
	Excluded    bool   `json:"x,omitempty"`
	Other       bool   `json:"o,omitempty"`
	HasBody     bool   `json:"b,omitempty"`
	Attachments int    `json:"a,omitempty"`
	Preview     string `json:"v,omitempty"`
}

type navigationMetaPayload struct {
	ToolUseID       string                 `json:"t,omitempty"`
	Wake            bool                   `json:"w,omitempty"`
	Full            navigationBlockPayload `json:"f"`
	Compact         navigationBlockPayload `json:"c"`
	NonUserPreview  string                 `json:"n,omitempty"`
	AnswerEligible  bool                   `json:"e,omitempty"`
	AnswerNarration bool                   `json:"r,omitempty"`
	AnswerTruncated bool                   `json:"d,omitempty"`
	AnswerProse     string                 `json:"a,omitempty"`
}

type navigationHighlightPayload struct {
	ToolUseID              string `json:"t,omitempty"`
	IsError                bool   `json:"e,omitempty"`
	Queued                 bool   `json:"q,omitempty"`
	Wake                   bool   `json:"w,omitempty"`
	IsUserBlock            bool   `json:"u,omitempty"`
	UserPresent            bool   `json:"p,omitempty"`
	Ignore                 bool   `json:"i,omitempty"`
	OtherExchange          bool   `json:"o,omitempty"`
	Origin                 string `json:"g,omitempty"`
	SupervisionUser        bool   `json:"s,omitempty"`
	IsSupervisionSource    bool   `json:"S,omitempty"`
	IsSupervisionUserLevel bool   `json:"L,omitempty"`
	DecisionTool           string `json:"D,omitempty"`
	IsDecisionUnanswered   bool   `json:"U,omitempty"`
	IsDecisionJSON         bool   `json:"J,omitempty"`
	IsAskUserOwnerAnswered bool   `json:"A,omitempty"`
	SupervisionTool        string `json:"T,omitempty"`
	TaskReviewVerdict      string `json:"V,omitempty"`
	TaskReviewUserCheck    bool   `json:"C,omitempty"`
	TaskReviewBackground   bool   `json:"B,omitempty"`
	SupervisionFinishVis   string `json:"F,omitempty"`
}

// NavigationRowSafe reports whether a stored row retains the fields needed for navigation
// positions. Plain metadata can omit answer text, while highlights and previews also inspect
// legacy supervision text.
func NavigationRowSafe(row logwire.Item, plainMetadata bool) bool {
	if row.Item.Fold != nil {
		return false
	}
	if row.Complete {
		return true
	}
	it := row.Item
	lazyImageOnly := it.Kind == proto.KindImage && it.FullSize == 0 && row.SourceBytes <= logwire.MaxItemBytes
	if it.Role == "user" && (it.Kind == proto.KindText || it.Kind == proto.KindImage) && it.ToolUseID == "" {
		return lazyImageOnly
	}
	if plainMetadata {
		return true
	}
	if it.Role == "assistant" && it.Kind == proto.KindText && it.ToolUseID == "" {
		return false
	}
	return true
}

// NavigationRow builds the compact navigation projection of one stored item.
func NavigationRow(row logwire.Item, position int) logwire.NavigationRow {
	it := row.Item
	nav := logwire.NavigationRow{
		ID:                logwire.NavigationItemID(it.ID),
		Seq:               it.Seq,
		Position:          position,
		Role:              it.Role,
		Kind:              it.Kind,
		TS:                it.TS,
		SourceFingerprint: it.SourceFingerprint,
		Compact:           it.Compact != nil,
		BeforeCompact:     it.BeforeCompact,
		SafePlain:         NavigationRowSafe(row, true),
		SafeHighlight:     NavigationRowSafe(row, false),
	}
	meta := navigationMetaPayload{ToolUseID: it.ToolUseID, Wake: it.Wake}
	userBlock := it.Role == "user" && (it.Kind == proto.KindText || it.Kind == proto.KindImage) && it.ToolUseID == ""
	nav.UserInput = userBlock
	if userBlock {
		ignore, otherExchange := inputIndexOrigin(it)
		switch {
		case it.Kind == proto.KindImage:
			meta.Full = navigationBlockPayload{Present: true, Excluded: ignore, Other: otherExchange, Attachments: 1}
			meta.Compact = navigationBlockPayload{Present: true, Excluded: ignore, Other: otherExchange}
		case !ignore:
			bodyText, presentText := inputIndexText(it.Text)
			bodyFull, attachmentsFull := inputIndexBody(bodyText)
			if strings.HasPrefix(bodyFull, "/loop") {
				meta.Full = navigationBlockPayload{Excluded: true, Other: otherExchange || !it.Queued}
			} else {
				meta.Full = navigationBlockPayload{
					Present: presentText, Other: otherExchange, HasBody: bodyFull != "",
					Attachments: attachmentsFull, Preview: inputIndexPreview(bodyFull),
				}
			}
			bodyCompact := bodyText
			if strings.Contains(bodyText, "/loop") {
				bodyCompact, _ = inputIndexBody(bodyText)
			}
			if strings.HasPrefix(bodyCompact, "/loop") {
				meta.Compact = navigationBlockPayload{Excluded: true, Other: otherExchange || !it.Queued}
			} else {
				meta.Compact = navigationBlockPayload{Present: presentText, Other: otherExchange}
			}
		default:
			meta.Full = navigationBlockPayload{Excluded: true, Other: otherExchange}
			meta.Compact = navigationBlockPayload{Excluded: true, Other: otherExchange}
		}
		meta.NonUserPreview = nonUserTurnPreview(it)
		nav.Preview = meta.Full.Preview
		switch {
		case meta.Full.Present && !meta.Full.Excluded:
			nav.TurnMarker = "input"
		case meta.Full.Other || meta.Compact.Other:
			nav.TurnMarker = "other"
		case meta.Full.Excluded || meta.Compact.Excluded:
			nav.TurnMarker = "excluded"
		default:
			nav.TurnMarker = "block"
		}
	}
	if it.Role == "assistant" && it.Kind == proto.KindText && it.ToolUseID == "" && it.From == "" &&
		it.Injected == nil && it.Source == nil && !it.SupervisionUser && !it.CodexHeartbeatQuiet && !it.IsError {
		if prose := inputIndexProse(it.Text); prose != "" && !ReplyPlaceholder(prose) {
			excerpt := textfmt.Cut(prose, proto.InputAnswerRunes)
			meta.AnswerEligible = true
			meta.AnswerNarration = it.Narration
			meta.AnswerTruncated = excerpt != prose
			meta.AnswerProse = excerpt
			nav.ReplyExcerpt = excerpt
			if nav.TurnMarker == "" {
				nav.TurnMarker = "reply"
			}
		}
	}
	ev := extractHighlightEvent(it)
	highlight := navigationHighlightPayload{
		ToolUseID:              ev.toolUseID,
		IsError:                ev.isError,
		Queued:                 ev.queued,
		Wake:                   ev.wake,
		IsUserBlock:            ev.isUserBlock,
		UserPresent:            ev.userPresent,
		Ignore:                 ev.ignore,
		OtherExchange:          ev.otherExchange,
		Origin:                 ev.origin,
		SupervisionUser:        ev.supervisionUser,
		IsSupervisionSource:    ev.isSupervisionSource,
		IsSupervisionUserLevel: ev.isSupervisionUserLevel,
		DecisionTool:           ev.decisionTool,
		IsDecisionUnanswered:   ev.isDecisionUnanswered,
		IsDecisionJSON:         ev.isDecisionJSON,
		IsAskUserOwnerAnswered: ev.isAskUserOwnerAnswered,
		SupervisionTool:        ev.supervisionTool,
		TaskReviewVerdict:      ev.taskReviewVerdict,
		TaskReviewUserCheck:    ev.taskReviewUserCheck,
		TaskReviewBackground:   ev.taskReviewBackground,
		SupervisionFinishVis:   ev.supervisionFinishVis,
	}
	nav.Highlight, _ = json.Marshal(highlight)
	nav.Meta, _ = json.Marshal(meta)
	return nav
}

func decodeNavigationMeta(row logwire.NavigationRow) navigationMetaPayload {
	var meta navigationMetaPayload
	if len(row.Meta) > 0 {
		_ = json.Unmarshal(row.Meta, &meta)
	}
	return meta
}

func decodeNavigationHighlight(row logwire.NavigationRow) highlightEvent {
	ev := highlightEvent{id: string(row.ID), seq: row.Seq, role: row.Role, kind: row.Kind}
	if len(row.Highlight) == 0 {
		return ev
	}
	var p navigationHighlightPayload
	if json.Unmarshal(row.Highlight, &p) != nil {
		return ev
	}
	ev.toolUseID = p.ToolUseID
	ev.isError = p.IsError
	ev.queued = p.Queued
	ev.wake = p.Wake
	ev.isUserBlock = p.IsUserBlock
	ev.userPresent = p.UserPresent
	ev.ignore = p.Ignore
	ev.otherExchange = p.OtherExchange
	ev.origin = p.Origin
	ev.supervisionUser = p.SupervisionUser
	ev.isSupervisionSource = p.IsSupervisionSource
	ev.isSupervisionUserLevel = p.IsSupervisionUserLevel
	ev.decisionTool = p.DecisionTool
	ev.isDecisionUnanswered = p.IsDecisionUnanswered
	ev.isDecisionJSON = p.IsDecisionJSON
	ev.isAskUserOwnerAnswered = p.IsAskUserOwnerAnswered
	ev.supervisionTool = p.SupervisionTool
	ev.taskReviewVerdict = p.TaskReviewVerdict
	ev.taskReviewUserCheck = p.TaskReviewUserCheck
	ev.taskReviewBackground = p.TaskReviewBackground
	ev.supervisionFinishVis = p.SupervisionFinishVis
	return ev
}

// inputGroupsFromNavigation mirrors inputGroups over compact projection rows. extract is the
// excerpt selection callback: nil or false uses the compact (metadata-only) block variant,
// matching inputGroups' extract=false path, while true uses the full excerpt variant.
func inputGroupsFromNavigation(rows []logwire.NavigationRow, extract func(proto.UserInputRef) bool) []inputGroup {
	groups := map[string]int{}
	var order []inputGroup
	for i, row := range rows {
		meta := decodeNavigationMeta(row)
		if row.Role != "user" || (row.Kind != proto.KindText && row.Kind != proto.KindImage) || meta.ToolUseID != "" {
			continue
		}
		id := inputStem(string(row.ID))
		at, found := groups[id]
		if !found {
			at = len(order)
			groups[id] = at
			order = append(order, inputGroup{start: i, position: proto.UserInputPosition{ID: string(row.ID), Seq: row.Seq}})
		}
		g := &order[at]
		block := meta.Compact
		extracting := extract != nil && extract(g.position.Ref())
		if extracting {
			block = meta.Full
		}
		g.excluded = g.excluded || block.Excluded
		g.otherExchange = g.otherExchange || block.Other
		g.present = g.present || block.Present
		if extracting {
			g.hasBody = g.hasBody || block.HasBody
			if g.position.Preview == "" {
				g.position.Preview = block.Preview
			}
			g.position.Attachments += block.Attachments
		}
	}
	return order
}

func answerFromNavigation(rows []logwire.NavigationRow) string {
	var answer strings.Builder
	left := proto.InputAnswerRunes
	progress := ""
	for _, row := range rows {
		meta := decodeNavigationMeta(row)
		if meta.Wake {
			break
		}
		if !meta.AnswerEligible || meta.AnswerProse == "" {
			continue
		}
		if meta.AnswerNarration && answer.Len() > 0 {
			continue
		}
		prose := meta.AnswerProse
		if meta.AnswerNarration {
			progress = strings.TrimSpace(textfmt.Cut(prose, proto.InputAnswerRunes))
			continue
		}
		if answer.Len() > 0 {
			answer.WriteByte(' ')
			left--
		}
		head := strings.TrimSpace(textfmt.Cut(prose, left))
		answer.WriteString(head)
		left -= utf8.RuneCountInString(head)
		if head != prose || meta.AnswerTruncated || left < 2 {
			break
		}
	}
	if answer.Len() == 0 {
		return progress
	}
	return answer.String()
}

func projectInputPreviewsFromNavigation(rows []logwire.NavigationRow, selected map[proto.UserInputRef]bool) []proto.UserInputPosition {
	excerpt := func(pos proto.UserInputRef) bool { return selected == nil || selected[pos] }
	order := inputGroupsFromNavigation(rows, excerpt)
	out := make([]proto.UserInputPosition, 0, len(order))
	end := len(rows)
	for i := len(order) - 1; i >= 0; i-- {
		g := &order[i]
		if g.present && !g.excluded {
			if excerpt(g.position.Ref()) {
				g.position.Answer = answerFromNavigation(rows[g.start+1 : end])
				if g.hasBody {
					g.position.Attachments = 0
				}
				out = append(out, g.position)
			}
			end = g.start
		} else if g.otherExchange {
			end = g.start
		}
	}
	slices.Reverse(out)
	return out
}

func previewsWithHighlightsFromNavigation(rows []logwire.NavigationRow, positions []proto.UserInputRef) []proto.UserInputPosition {
	if len(positions) == 0 {
		return []proto.UserInputPosition{}
	}
	selected := make(map[proto.UserInputRef]bool, len(positions))
	for _, pos := range positions {
		selected[pos] = true
	}
	order := inputGroupsFromNavigation(rows, func(pos proto.UserInputRef) bool { return selected[pos] })
	out := make([]proto.UserInputPosition, 0, len(positions))
	end := len(rows)
	for i := len(order) - 1; i >= 0; i-- {
		g := &order[i]
		ref := g.position.Ref()
		switch {
		case g.present && !g.excluded:
			if selected[ref] {
				g.position.Answer = answerFromNavigation(rows[g.start+1 : end])
				if g.hasBody {
					g.position.Attachments = 0
				}
				out = append(out, g.position)
			}
			end = g.start
		case g.otherExchange:
			if selected[ref] {
				g.position.Preview = decodeNavigationMeta(rows[g.start]).NonUserPreview
				g.position.Answer = answerFromNavigation(rows[g.start+1 : end])
				out = append(out, g.position)
			}
			end = g.start
		}
	}
	slices.Reverse(out)
	return out
}

// NavigationUserInputs builds the user-input index from compact projection rows with the same
// grouping, excerpts and highlight classification as UserInputPositions/CompactInputIndex/
// UserInputPositionsWithHighlights, without touching full message bodies.
func NavigationUserInputs(rows []logwire.NavigationRow, history string, metaOnly, highlights bool, pending, starred []string) proto.UserInputIndex {
	switch {
	case highlights:
		events := make([]highlightEvent, len(rows))
		for i, row := range rows {
			events[i] = decodeNavigationHighlight(row)
		}
		positions := classifyHighlightEvents(events, pending, starred)
		if !metaOnly {
			refs := make([]proto.UserInputRef, len(positions))
			for i, pos := range positions {
				refs[i] = pos.Ref()
			}
			previews := previewsWithHighlightsFromNavigation(rows, refs)
			byRef := make(map[proto.UserInputRef]proto.UserInputPosition, len(previews))
			for _, p := range previews {
				byRef[p.Ref()] = p
			}
			for i := range positions {
				if p, ok := byRef[positions[i].Ref()]; ok {
					positions[i].Preview = p.Preview
					positions[i].Answer = p.Answer
					positions[i].Attachments = p.Attachments
				}
			}
		}
		if positions == nil {
			positions = []proto.UserInputPosition{}
		}
		return proto.UserInputIndex{Total: len(positions), Inputs: positions, History: history}
	case metaOnly:
		var index CompactInputIndex
		for _, group := range inputGroupsFromNavigation(rows, nil) {
			index.add(group)
		}
		return index.Index(history)
	default:
		positions := projectInputPreviewsFromNavigation(rows, nil)
		if positions == nil {
			positions = []proto.UserInputPosition{}
		}
		return proto.UserInputIndex{Total: len(positions), Inputs: positions, History: history}
	}
}

// NavigationInputPreviews projects excerpts for explicitly requested positions from one bounded
// window of projection rows, matching UserInputPreviewsFor / UserInputPreviewsForWithHighlights.
func NavigationInputPreviews(rows []logwire.NavigationRow, positions []proto.UserInputRef, highlights bool) []proto.UserInputPosition {
	if len(positions) == 0 {
		return []proto.UserInputPosition{}
	}
	if highlights {
		return previewsWithHighlightsFromNavigation(rows, positions)
	}
	selected := make(map[proto.UserInputRef]bool, len(positions))
	for _, pos := range positions {
		selected[pos] = true
	}
	return projectInputPreviewsFromNavigation(rows, selected)
}
