package textfmt

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	DefaultTranscriptBytes = 9000
	MinTranscriptBytes     = 256
	MaxTranscriptBytes     = 40000

	TranscriptModeFull      = "full"
	TranscriptModeSummary   = "summary"
	TranscriptModeFinalOnly = "final_only"
)

// NormalizeTranscriptMode validates and normalizes an optional read mode.
// Empty mode defaults to TranscriptModeFull for backward compatibility.
func NormalizeTranscriptMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", TranscriptModeFull:
		return TranscriptModeFull, nil
	case TranscriptModeSummary:
		return TranscriptModeSummary, nil
	case TranscriptModeFinalOnly:
		return TranscriptModeFinalOnly, nil
	default:
		return "", fmt.Errorf("mode must be one of %s, %s, %s", TranscriptModeFull, TranscriptModeSummary, TranscriptModeFinalOnly)
	}
}

// TranscriptTail is the offset of a read that keeps the newest part of a transcript (FormatTranscriptRead).
const TranscriptTail = -1

// TranscriptOffset is a read tool's optional offset argument as FormatTranscriptRead takes it: TranscriptTail when
// the call has none.
func TranscriptOffset(offset *int) int {
	if offset == nil {
		return TranscriptTail
	}
	return *offset
}

// FormatTranscriptRead renders a transcript under mode and fits it, session metadata included, in maxBytes (clamped to
// [MinTranscriptBytes, MaxTranscriptBytes]). With offset TranscriptTail (any negative offset) it keeps the newest
// bytes; with offset >= 0 it returns the page of the rendered transcript that starts at that byte, so a caller can read
// everything a tail read left out. Whenever the transcript is not returned whole, the result starts with a notice: the
// transcript's size, the byte range returned, what was left out, the budget in effect and the offset to read on with.
// redact, when non-nil, is applied to head and body before byte truncation; offsets count the redacted body.
func FormatTranscriptRead(head string, items []proto.Item, includeTools bool, maxBytes, offset int, mode string, itemLinkFn func(id string) string, redact func(string) string) string {
	limit := maxBytes
	if limit <= 0 {
		limit = DefaultTranscriptBytes
	}
	limit = min(max(limit, MinTranscriptBytes), MaxTranscriptBytes)

	normalizedMode, err := NormalizeTranscriptMode(mode)
	if err != nil {
		normalizedMode = TranscriptModeFull
	}

	var body string
	switch normalizedMode {
	case TranscriptModeFinalOnly:
		body = renderTranscriptFinalOnly(items, itemLinkFn)
	case TranscriptModeSummary:
		body = renderTranscriptSummary(items, itemLinkFn)
	default:
		body = RenderTranscript(items, includeTools, 0, itemLinkFn)
	}

	if redact != nil {
		head, body = redact(head), redact(body)
	}
	if offset <= 0 && len(head)+2+len(body) <= limit {
		return head + "\n\n" + body
	}
	return fitTranscript(head, body, limit, maxBytes, offset)
}

// fitTranscript is head and the part of body a read returns, behind the notice that says which part it is.
func fitTranscript(head, body string, limit, requested, offset int) string {
	total := len(body)
	budget := transcriptBudget(limit, requested)
	tail := offset < 0
	if offset > 0 && offset >= total {
		notice := fmt.Sprintf("[PAGE: offset=%d is past the end; the transcript has %d bytes.]\n", offset, total)
		return notice + strings.TrimSuffix(clipTranscriptHead(head, limit/4), "\n\n")
	}
	// Room for the notice at its widest: no position in it exceeds total.
	room := len(transcriptNotice(tail, total, total, total, budget))
	if !tail {
		room = max(room, len(transcriptNotice(false, total, total-1, total, budget)))
	}
	// Most of the budget goes to the conversation even when the session title is long.
	head = clipTranscriptHead(head, min(limit/4, limit-room-limit/8))
	available := max(limit-room-len(head), 1)

	var start, end int
	if tail {
		start, end = TranscriptTailStart(body, available), total
	} else {
		start = offset
		for start > 0 && !utf8.RuneStart(body[start]) {
			start--
		}
		end = min(start+available, total)
		for end > start && end < total && !utf8.RuneStart(body[end]) {
			end--
		}
		if end == start { // a budget smaller than one character still moves the reader on
			_, size := utf8.DecodeRuneInString(body[start:])
			end = start + size
		}
	}
	if start == 0 && end == total { // only the session line was cut
		return head + body
	}
	return transcriptNotice(tail, start, end, total, budget) + head + body[start:end]
}

// transcriptNotice is the first line of a read that does not return the whole transcript: the bytes [start, end) of
// total returned and how to read the rest. A tail read always ends at total.
func transcriptNotice(tail bool, start, end, total int, budget string) string {
	switch {
	case tail:
		return fmt.Sprintf("[TRUNCATED: showing bytes %d-%d of %d, the newest; bytes 0-%d omitted (%s). "+
			"To read them, repeat the call with offset=0, then each page's next offset.]\n", start, end, total, start, budget)
	case end < total:
		return fmt.Sprintf("[PAGE: showing bytes %d-%d of %d (%s). Next page: offset=%d.]\n", start, end, total, budget, end)
	default:
		return fmt.Sprintf("[PAGE: showing bytes %d-%d of %d (%s); this is the end.]\n", start, end, total, budget)
	}
}

// transcriptBudget names the byte budget a read used, and why it differs from the one asked for.
func transcriptBudget(limit, requested int) string {
	switch {
	case requested <= 0:
		return fmt.Sprintf("max_bytes=%d, the default", limit)
	case requested > limit:
		return fmt.Sprintf("max_bytes=%d, lowered from %d: the most allowed", limit, requested)
	case requested < limit:
		return fmt.Sprintf("max_bytes=%d, raised from %d: the least allowed", limit, requested)
	}
	return fmt.Sprintf("max_bytes=%d", limit)
}

// clipTranscriptHead is the session line in at most room bytes (an ellipsis marks a cut) and the blank line after it;
// nothing when room cannot hold a character.
func clipTranscriptHead(head string, room int) string {
	if len(head) > room {
		end := room - len("…")
		if end <= 0 {
			return ""
		}
		for end > 0 && !utf8.RuneStart(head[end]) {
			end--
		}
		head = head[:end] + "…"
	}
	return head + "\n\n"
}

// TranscriptTailStart returns the UTF-8 rune-aligned start index of the last limit bytes of text.
func TranscriptTailStart(text string, limit int) int {
	if limit <= 0 {
		return len(text)
	}
	start := max(0, len(text)-limit)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return start
}

func formatSpeaker(it proto.Item, itemLinkFn func(id string) string) string {
	who := "Agent"
	if it.Role == "user" {
		who = "User"
		if it.From != "" {
			who = "Message from " + it.From
		}
	}
	if itemLinkFn != nil && it.ID != "" {
		if l := itemLinkFn(it.ID); l != "" {
			who += " (" + l + ")"
		}
	}
	return who
}

func renderTranscriptFinalOnly(items []proto.Item, itemLinkFn func(id string) string) string {
	var (
		lastAssistant *proto.Item
		lastText      string
		toolCalls     int
		toolErrors    int
		lastErr       string
		hasUser       bool
	)
	for i := range items {
		it := items[i]
		switch it.Kind {
		case proto.KindText:
			if it.Role == "user" && strings.TrimSpace(it.Text) != "" {
				hasUser = true
			} else if it.Role == "assistant" {
				text := wire.AssistantCardText(it.Text)
				if strings.TrimSpace(text) != "" {
					cp := it
					lastAssistant = &cp
					lastText = text
				}
			}
		case proto.KindToolUse:
			toolCalls++
		case proto.KindToolResult:
			if it.IsError {
				toolErrors++
				if t := strings.TrimSpace(it.Text); t != "" {
					lastErr = t
				}
			}
		}
	}
	if lastAssistant != nil {
		return fmt.Sprintf("%s: %s\n\n", formatSpeaker(*lastAssistant, itemLinkFn), lastText)
	}
	var b strings.Builder
	if toolCalls > 0 {
		if toolCalls == 1 {
			b.WriteString("[1 tool call")
		} else {
			fmt.Fprintf(&b, "[%d tool calls", toolCalls)
		}
		if toolErrors > 0 {
			fmt.Fprintf(&b, ", %d failed", toolErrors)
		}
		b.WriteString("; no assistant reply yet]\n")
	} else if hasUser {
		b.WriteString("(no assistant reply yet)\n")
	} else {
		b.WriteString("(no messages)\n")
	}
	if lastErr != "" {
		fmt.Fprintf(&b, "✗ %s\n", Clip(OneLine(lastErr), 300))
	}
	return b.String()
}

func renderTranscriptSummary(items []proto.Item, itemLinkFn func(id string) string) string {
	var (
		userTurns      int
		assistantTurns int
		toolCalls      int
		toolErrors     int
		lastUser       *proto.Item
		lastAssistant  *proto.Item
		lastReplyText  string
		lastErr        string
	)
	for i := range items {
		it := items[i]
		switch it.Kind {
		case proto.KindText:
			if it.Role == "user" {
				if strings.TrimSpace(it.Text) != "" {
					userTurns++
					cp := it
					lastUser = &cp
				}
			} else if it.Role == "assistant" {
				text := wire.AssistantCardText(it.Text)
				if strings.TrimSpace(text) != "" {
					assistantTurns++
					cp := it
					lastAssistant = &cp
					lastReplyText = text
				}
			}
		case proto.KindToolUse:
			toolCalls++
		case proto.KindToolResult:
			if it.IsError {
				toolErrors++
				if t := strings.TrimSpace(it.Text); t != "" {
					lastErr = t
				}
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[summary: %d user, %d assistant, %d tool calls", userTurns, assistantTurns, toolCalls)
	if toolErrors > 0 {
		fmt.Fprintf(&b, ", %d failed", toolErrors)
	}
	b.WriteString("]\n")
	if lastUser != nil {
		fmt.Fprintf(&b, "%s: %s\n\n", formatSpeaker(*lastUser, itemLinkFn), Clip(OneLine(lastUser.Text), 300))
	}
	if lastErr != "" {
		fmt.Fprintf(&b, "✗ %s\n", Clip(OneLine(lastErr), 300))
	}
	if lastAssistant != nil {
		fmt.Fprintf(&b, "%s: %s\n\n", formatSpeaker(*lastAssistant, itemLinkFn), lastReplyText)
	} else {
		b.WriteString("(no assistant reply yet)\n")
	}
	return b.String()
}

// RenderTranscript formats transcript items in order. A zero messageRunes leaves message text intact.
// Each message links to its item when itemLinkFn returns a non-empty URL.
func RenderTranscript(items []proto.Item, includeTools bool, messageRunes int, itemLinkFn func(id string) string) string {
	var b strings.Builder
	var toolCalls, toolErrors int
	flushTools := func() {
		if toolCalls == 0 {
			return
		}
		if toolCalls == 1 {
			b.WriteString("[1 tool call")
		} else {
			fmt.Fprintf(&b, "[%d tool calls", toolCalls)
		}
		if toolErrors > 0 {
			fmt.Fprintf(&b, ", %d failed", toolErrors)
		}
		b.WriteString("]\n")
		toolCalls, toolErrors = 0, 0
	}
	for _, it := range items {
		if !includeTools {
			switch it.Kind {
			case proto.KindToolUse:
				toolCalls++
				continue
			case proto.KindToolResult:
				if !it.IsError {
					continue
				}
				if toolCalls > 0 {
					toolErrors++
					continue
				}
			}
			flushTools()
		}
		switch it.Kind {
		case proto.KindText:
			who := formatSpeaker(it, itemLinkFn)
			text := it.Text
			if it.Role == "assistant" {
				text = wire.AssistantCardText(text)
			}
			if messageRunes > 0 {
				text = Clip(text, messageRunes)
			}
			fmt.Fprintf(&b, "%s: %s\n\n", who, text)
		case proto.KindThinking:
			if t := strings.TrimSpace(it.Text); t != "" {
				fmt.Fprintf(&b, "(agent, progress summary) %s\n", Clip(OneLine(t), 400))
			}
		case proto.KindToolUse:
			fmt.Fprintf(&b, "→ %s %s\n", it.ToolName, Clip(OneLine(ToolInputSummary(it.ToolName, it.ToolInput)), 200))
		case proto.KindToolResult:
			if it.IsError {
				fmt.Fprintf(&b, "  ✗ %s\n", Clip(OneLine(it.Text), 300))
			}
		case proto.KindNotice, proto.KindRecap:
			if it.Text != "" {
				fmt.Fprintf(&b, "(%s)\n", Clip(OneLine(it.Text), 300))
			}
		case proto.KindImage:
			b.WriteString("[image]\n")
		}
	}
	flushTools()
	return b.String()
}

// ToolInputSummary is the one-line gist of a tool call (command, file, url…).
func ToolInputSummary(name string, input json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(input, &m)
	for _, k := range []string{"command", "file_path", "url", "query", "pattern", "description", "prompt", "path"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}
