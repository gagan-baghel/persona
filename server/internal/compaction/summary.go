package compaction

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// Summary is the summary a transcript line carries: Claude Code's user line with isCompactSummary, or a
// Codex rollout's compacted line.
func Summary(line []byte) (string, bool) {
	var e struct {
		Type             string `json:"type"`
		IsCompactSummary bool   `json:"isCompactSummary"`
		Message          *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Message string `json:"message"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil {
		return "", false
	}
	switch {
	case e.Type == "user" && e.IsCompactSummary && e.Message != nil:
		var s string
		if json.Unmarshal(e.Message.Content, &s) == nil {
			return strings.TrimSpace(s), true
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(e.Message.Content, &blocks)
		var b strings.Builder
		for _, bl := range blocks {
			if bl.Type == "text" {
				b.WriteString(bl.Text)
			}
		}
		return strings.TrimSpace(b.String()), true
	case e.Type == "compacted" && strings.TrimSpace(e.Payload.Message) != "":
		return strings.TrimSpace(e.Payload.Message), true
	}
	return "", false
}

// LastSummary is the summary of a transcript's last compaction (Claude Code's JSONL or a Codex rollout) and
// its line (1-based; 0 when it was never compacted).
func LastSummary(r io.Reader) (summary string, at int) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for seq := 1; sc.Scan(); seq++ {
		if s, ok := Summary(sc.Bytes()); ok {
			summary, at = s, seq
		}
	}
	return summary, at
}
