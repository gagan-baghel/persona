package textfmt

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	DefaultToolResultMaxBytes = 9600
	DefaultAgentsListMaxBytes = 9000
	MinAgentsListMaxBytes     = 512
	MaxAgentsListMaxBytes     = 40000
)

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n") + 1
	if strings.HasSuffix(s, "\n") {
		n--
	}
	return max(n, 1)
}

func snapHeadEnd(s string, maxBytes int) int {
	if maxBytes >= len(s) {
		return len(s)
	}
	if maxBytes <= 0 {
		return 0
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	if nl := strings.LastIndexByte(s[:end], '\n'); nl >= 0 && end-(nl+1) <= min(maxBytes/3, 512) {
		end = nl + 1
	}
	return end
}

func snapTailStart(s string, maxBytes int) int {
	if maxBytes >= len(s) {
		return 0
	}
	if maxBytes <= 0 {
		return len(s)
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	if nl := strings.IndexByte(s[start:], '\n'); nl >= 0 && nl <= min(maxBytes/3, 512) {
		start += nl + 1
	}
	return start
}

func isSignalErrorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if strings.Contains(trimmed, "✗") {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, needle := range []string{
		"error:", "error ", "fatal:", "panic:", "exception:", "traceback",
		"exit code", "exit status", "exited with", "failed:", "fail\t", "--- fail:",
		"permission denied", "refused", "timed out", "timeout",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func extractMiddleErrorLines(middle string, budget int) string {
	if budget < 64 || middle == "" {
		return ""
	}
	seen := map[string]bool{}
	var b strings.Builder
	const header = "[omitted middle errors/exits]\n"
	used := len(header)
	count := 0
	for line := range strings.SplitSeq(middle, "\n") {
		if !isSignalErrorLine(line) {
			continue
		}
		clean := Clip(OneLine(line), 180)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		entry := "  " + clean + "\n"
		if used+len(entry) > budget {
			break
		}
		if count == 0 {
			b.WriteString(header)
		}
		b.WriteString(entry)
		used += len(entry)
		count++
		if count >= 6 {
			break
		}
	}
	return b.String()
}

// ShapeHeadTail bounds oversized tool output to <= maxBytes valid UTF-8 bytes while preserving
// the head (headers/metadata), the tail (conclusions/links/errors), any middle error/exit lines,
// and compact byte/line metadata.
func ShapeHeadTail(text string, maxBytes int, label string) string {
	text = strings.ToValidUTF8(text, "")
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	if label == "" {
		label = "tool output"
	}
	totalBytes := len(text)
	totalLines := countLines(text)

	// Conservative marker reservation so final output never exceeds maxBytes.
	probeMarker := fmt.Sprintf("\n… [%s truncated: kept head+tail of %d bytes (%d lines); omitted %d bytes (%d lines)] …\n",
		label, totalBytes, totalLines, totalBytes, totalLines)
	if maxBytes <= len(probeMarker)+32 {
		return ClipBytes(text, maxBytes)
	}
	avail := maxBytes - len(probeMarker)
	headBudget := avail * 45 / 100
	errBudget := min(avail*15/100, 1024)
	tailBudget := avail - headBudget - errBudget
	if tailBudget < avail*35/100 {
		tailBudget = avail * 35 / 100
		headBudget = avail - tailBudget - errBudget
	}

	headEnd := snapHeadEnd(text, headBudget)
	tailStart := snapTailStart(text, tailBudget)
	if tailStart <= headEnd {
		return text
	}
	middle := text[headEnd:tailStart]
	errBlock := extractMiddleErrorLines(middle, errBudget)
	if errBlock == "" {
		// Reclaim unused error-extraction budget for the tail first, then head.
		extraTail := errBudget * 60 / 100
		extraHead := errBudget - extraTail
		headEnd = snapHeadEnd(text, headBudget+extraHead)
		tailStart = snapTailStart(text, tailBudget+extraTail)
		if tailStart <= headEnd {
			return text
		}
		middle = text[headEnd:tailStart]
	}

	head := text[:headEnd]
	tail := text[tailStart:]
	omittedBytes := len(middle)
	omittedLines := countLines(middle)
	marker := fmt.Sprintf("… [%s truncated: kept head+tail of %d bytes (%d lines); omitted %d bytes (%d lines)] …\n",
		label, totalBytes, totalLines, omittedBytes, omittedLines)
	if head != "" && !strings.HasSuffix(head, "\n") {
		marker = "\n" + marker
	}
	out := head + marker + errBlock + tail
	if len(out) <= maxBytes {
		return out
	}
	// Trim tail slightly if errBlock + marker exceeded by a few bytes.
	excess := len(out) - maxBytes
	if excess < len(tail) {
		cut := excess
		for cut < len(tail) && !utf8.RuneStart(tail[cut]) {
			cut++
		}
		out = head + marker + errBlock + tail[cut:]
	}
	if len(out) > maxBytes {
		return ClipBytes(out, maxBytes)
	}
	return out
}

// FormatAgentsListPage formats pre-rendered agent rows and trailing machine/health footer within maxBytes
// using head+tail preservation and explicit pagination metadata. When offset == 0, len(rows) <= limit,
// and all rows + footer fit within maxBytes, it returns the exact concatenation unchanged.
func FormatAgentsListPage(rows []string, footer string, limit, offset, maxBytes int) string {
	total := len(rows)
	if maxBytes <= 0 {
		maxBytes = DefaultAgentsListMaxBytes
	}
	maxBytes = min(max(maxBytes, MinAgentsListMaxBytes), MaxAgentsListMaxBytes)
	if limit <= 0 || limit > 60 {
		limit = 60
	}
	if offset < 0 {
		offset = 0
	}

	// Fast path: unchanged byte-for-byte when unpaginated and within budget.
	if offset == 0 && total <= limit {
		rawLen := len(footer)
		for _, r := range rows {
			rawLen += len(r)
		}
		if rawLen <= maxBytes {
			var b strings.Builder
			b.Grow(rawLen)
			for _, r := range rows {
				b.WriteString(r)
			}
			b.WriteString(footer)
			return b.String()
		}
	}

	if total == 0 {
		return footer
	}
	if offset >= total {
		msg := fmt.Sprintf("No agents at offset=%d (total matching: %d).\n", offset, total)
		return ClipBytes(msg+footer, maxBytes)
	}

	pageEnd := min(offset+limit, total)
	window := rows[offset:pageEnd]

	// Always preserve trailing machine/health footer lines.
	footerText := footer
	if len(footerText) > maxBytes/3 {
		footerText = ClipBytes(footerText, maxBytes/3)
	}
	budget := maxBytes - len(footerText)

	// Reserve conservative space for the pagination/omission line.
	const markerReserve = 160
	if budget <= markerReserve {
		return ClipBytes(window[0], max(maxBytes-len(footerText), 0)) + footerText
	}

	// Try to keep head rows + at least the final tail row when truncating a window so the newest/last entry
	// and footer are preserved rather than head-truncated by the host runtime.
	headEnd := 0
	used := 0
	for headEnd < len(window) {
		if used+len(window[headEnd]) <= budget-markerReserve {
			used += len(window[headEnd])
			headEnd++
			continue
		}
		break
	}

	// If the entire window fit and there is no pagination needed beyond offset/limit:
	if headEnd == len(window) {
		var b strings.Builder
		for _, r := range window {
			b.WriteString(r)
		}
		if offset > 0 || pageEnd < total {
			fmt.Fprintf(&b, "… (showing %d-%d of %d agents", offset+1, pageEnd, total)
			if pageEnd < total {
				fmt.Fprintf(&b, "; pass offset=%d or filter by state/machine/query", pageEnd)
			}
			b.WriteString(")\n")
		}
		b.WriteString(footerText)
		return b.String()
	}

	// Preserve at least 1 head row (clipped if a single row exceeds budget).
	var headRows []string
	if headEnd == 0 {
		headRows = append(headRows, ClipBytes(window[0], budget-markerReserve)+"\n")
		headEnd = 1
		used = len(headRows[0])
	} else {
		headRows = window[:headEnd]
	}

	// Keep 1 or more tail rows from the end of the window if remaining budget allows.
	var tailRows []string
	tailStart := len(window)
	remainingBudget := (budget - markerReserve) - used
	// If head took almost all budget and there are multiple rows, trade 1 head row for the last tail row.
	if len(headRows) > 2 && remainingBudget < len(window[len(window)-1]) && len(window[len(window)-1]) <= (budget-markerReserve)/3 {
		for len(headRows) > 1 && remainingBudget < len(window[len(window)-1]) {
			dropped := headRows[len(headRows)-1]
			headRows = headRows[:len(headRows)-1]
			headEnd--
			used -= len(dropped)
			remainingBudget = (budget - markerReserve) - used
		}
	}
	for tailStart-1 >= headEnd && len(window[tailStart-1]) <= remainingBudget {
		tailStart--
		remainingBudget -= len(window[tailStart])
	}
	if tailStart < len(window) {
		tailRows = window[tailStart:]
	}

	omittedInWindow := tailStart - headEnd
	omittedAfterWindow := total - pageEnd
	nextOffset := offset + headEnd

	var b strings.Builder
	for _, r := range headRows {
		b.WriteString(r)
	}
	fmt.Fprintf(&b, "… (showing %d-%d", offset+1, offset+headEnd)
	if len(tailRows) > 0 {
		fmt.Fprintf(&b, " and %d-%d", offset+tailStart+1, pageEnd)
	}
	fmt.Fprintf(&b, " of %d agents; %d omitted; pass offset=%d or filter by state/machine/query, or increase max_bytes)\n",
		total, omittedInWindow+omittedAfterWindow, nextOffset)
	for _, r := range tailRows {
		b.WriteString(r)
	}
	b.WriteString(footerText)
	out := b.String()
	if len(out) > maxBytes {
		return ClipBytes(out, maxBytes)
	}
	return out
}
