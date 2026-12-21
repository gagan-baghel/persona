package knowledge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Two bounds on what kb_get hands the model (#7316), both only in this tool's text: kb.Engine.Get, the store and the
// app's and web's detail pages are left as they are. A project linked to a large group chat takes in all its members
// (thousands of ids, over nine tenths of its kb_get), so its people are folded to the first few; and the whole result is
// cut below the size at which Claude Code refuses an MCP tool's output.

const (
	// kbGetPeople is how many of a project's people kb_get shows: 20 ids are about 300 tokens.
	kbGetPeople = 20
	// GetMaxTokens is the ceiling on a kb_get result, in estTokens. Claude Code refuses an MCP tool's output past
	// 25,000 tokens (MAX_MCP_OUTPUT_TOKENS, which Persona does not set); estTokens ran up to 15% under the real count
	// on this kind of text, and the ceiling allows at most 40,000 ASCII characters.
	GetMaxTokens = 20000
	// GetCutReserve is what the cut line takes of the ceiling, its path aside.
	GetCutReserve = 100
	// kbGetCutSlack is how far back, in bytes, a cut moves to end on a whole line: about 1,000 tokens at most.
	kbGetCutSlack = 2000
	// DefaultKBGetMaxBytes bounds default kb_get responses safely below ~10 KB host truncation caps
	// while preserving entity metadata at the head and recent entries/tail at the bottom.
	DefaultKBGetMaxBytes = 9000
	MinKBGetMaxBytes     = 1024
	MaxKBGetMaxBytes     = 40000
)

// EstTokens is a conservative token count for text a tool returns: a rune past ASCII (CJK text, full-width
// punctuation) as 1.25 tokens, an ASCII byte as half of one. Measured with Claude's tokenizer on knowledge-base text,
// it was at most 15% under the real count: CJK alone is 1.08 tokens a character, Chinese mixed with English words,
// digits and markdown costs more, and indented JSON is 1.8 characters a token. One token a CJK character and 3.5 ASCII
// characters a token put the same text at two thirds of its real count.
func EstTokens(s string) int {
	n := 0
	for _, r := range s {
		n += runeQuarters(r)
	}
	return (n + 3) / 4
}

// runeQuarters is what r counts for in estTokens, in quarters of a token.
func runeQuarters(r rune) int {
	if r < utf8.RuneSelf {
		return 2
	}
	return 5
}

// FoldPeople cuts the top-level "people" array of a project's meta.json to kbGetPeople ids: first those the detail's
// links rank (importance, relevance, then last seen: kb.Rank), then the rest in stored order. It returns the line saying
// how many there are and where the whole list is (metaPath), or meta as it is and "" when the project has no more people
// than that, or meta.json is not an object with a list of ids.
func FoldPeople(meta []byte, links []kb.Entry, metaPath string, priority ...[]string) ([]byte, string) {
	var m struct {
		People []string `json:"people"`
		Slug   string   `json:"slug"`
		ID     string   `json:"id"`
	}
	if json.Unmarshal(meta, &m) != nil || len(m.People) <= kbGetPeople {
		return meta, ""
	}
	keyIDs, selfIDs := peoplePriority(priority)
	if len(keyIDs) == 0 {
		selfIDs = nil
	}
	listed := make(map[string]bool, len(m.People))
	for _, id := range m.People {
		listed[id] = true
	}
	shown := make([]string, 0, kbGetPeople)
	taken := map[string]bool{}
	take := func(id string) bool {
		if len(shown) < kbGetPeople && listed[id] && !taken[id] {
			shown = append(shown, id)
			taken[id] = true
			return true
		}
		return false
	}
	keyShown := 0
	for _, id := range keyIDs {
		if keyShown >= 12 {
			break
		}
		if take(id) {
			keyShown++
		}
	}
	for _, id := range selfIDs {
		take(id)
	}
	for _, l := range links {
		if l.Kind == kb.KindPerson {
			take(l.ID)
		}
	}
	for _, id := range m.People {
		take(id)
	}
	short, err := json.Marshal(shown)
	if err != nil {
		return meta, ""
	}
	out, ok := replaceTopKey(meta, "people", short)
	if !ok {
		return meta, ""
	}
	projectID := m.Slug
	if projectID == "" {
		projectID = m.ID
	}
	return out, prompts.RenderKBGetPeople(prompts.KBGetPeople{
		Shown: len(shown), Total: len(m.People), Meta: metaPath, Key: keyShown, ID: projectID,
	}) + "\n"
}

// peoplePriority separates relation-ranked people from self members. RenderKBGetTool passes at most two slices:
// relation keys first and self second.
func peoplePriority(priority [][]string) (key, self []string) {
	if len(priority) > 0 {
		key = priority[0]
	}
	if len(priority) > 1 {
		self = priority[1]
	}
	return key, self
}

// replaceTopKey is obj, a JSON object, with the value of its top-level key replaced by value and every other byte as
// it was (so the indented meta.json keeps its keys' order).
func replaceTopKey(obj []byte, key string, value []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	var out []byte
	last := 0
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		if k != key {
			continue
		}
		end := int(dec.InputOffset())
		start := end - len(v)
		if start < last || !bytes.Equal(obj[start:end], v) {
			return nil, false
		}
		out = append(append(out, obj[last:start]...), value...)
		last = end
	}
	if last == 0 {
		return nil, false
	}
	return append(out, obj[last:]...), true
}

// FitKBGet is out, a kb_get result, as it is when it is within kbGetMaxTokens; else cut at the end of the last line
// that fits, or inside that line at a character when it began more than kbGetCutSlack back (one long line, a paragraph
// or a meta.json edited into one line, must not take the budget with it), with the line saying how much was left out
// and that the rest is in the files at path.
func FitKBGet(out, path string) string {
	fitted, _ := fitKBGetInfo(out, path)
	return fitted
}

// fitKBGetInfo also reports whether the token ceiling cut the suffix off out.
func fitKBGetInfo(out, path string) (string, bool) {
	if EstTokens(out) <= GetMaxTokens {
		return out, false
	}
	budget := 4 * (GetMaxTokens - GetCutReserve - EstTokens(path))
	end := 0
	for i, r := range out {
		if budget -= runeQuarters(r); budget < 0 {
			end = i
			break
		}
	}
	if nl := strings.LastIndexByte(out[:end], '\n'); nl >= 0 && end-(nl+1) <= kbGetCutSlack {
		end = nl + 1
	}
	kept, rest := out[:end], out[end:]
	if kept != "" && !strings.HasSuffix(kept, "\n") {
		kept += "\n"
	}
	return kept + prompts.RenderKBGetCut(prompts.KBGetCut{Chars: utf8.RuneCountInString(rest), Tokens: EstTokens(rest), Path: path}) + "\n", true
}

func kbGetCountLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n") + 1
	if strings.HasSuffix(s, "\n") {
		n--
	}
	return max(n, 1)
}

func kbGetSnapHead(s string, maxBytes int) int {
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

func kbGetSnapTail(s string, maxBytes int) int {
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

// FitKBGetBounded bounds a kb_get result safely below host truncation thresholds (default 9000 bytes,
// clamped to [1024, 40000], and always within GetMaxTokens). When offset == 0 and out exceeds the limit,
// it preserves entity header/metadata at the head AND the most recent entries/tail at the bottom, with
// an explicit pagination offset pointer and filesystem path for middle content. When offset > 0, it
// returns a bounded page starting at offset with next-offset pagination metadata.
func FitKBGetBounded(out, path string, maxBytes, offset int) string {
	fitted, _ := fitKBGetBoundedInfo(out, path, maxBytes, offset)
	return fitted
}

// kbGetFitInfo describes what automatic fitting removed from the original text. omittedStart/omittedEnd are the
// middle byte range taken out by head+tail fitting; prefixCut means a prefix-preserving byte or token cut removed the
// suffix instead.
type kbGetFitInfo struct {
	cut          bool
	prefixCut    bool
	omittedStart int
	omittedEnd   int
}

func fitKBGetBoundedInfo(out, path string, maxBytes, offset int) (string, kbGetFitInfo) {
	return fitKBGetAtLimit(out, path, effectiveKBGetMaxBytes(maxBytes), offset)
}

// fitKBGetAtLimit takes a normalized byte budget. A recording index can reserve
// part of the caller's budget, leaving less than MinKBGetMaxBytes for the body.
func fitKBGetAtLimit(out, path string, limit, offset int) (string, kbGetFitInfo) {
	out = strings.ToValidUTF8(out, "")
	if offset < 0 {
		offset = 0
	}

	if offset > 0 {
		if offset >= len(out) {
			if path == "" {
				return fmt.Sprintf("[kb_get offset=%d is past end of %d total bytes]\n", offset, len(out)), kbGetFitInfo{}
			}
			return fmt.Sprintf("[kb_get offset=%d is past end of %d total bytes; full entry at %s]\n", offset, len(out), path), kbGetFitInfo{}
		}
		start := offset
		for start < len(out) && !utf8.RuneStart(out[start]) {
			start++
		}
		header := fmt.Sprintf("[kb_get page offset=%d/%d bytes (%s)]\n", start, len(out), path)
		if path == "" {
			header = fmt.Sprintf("[kb_get page offset=%d/%d bytes]\n", start, len(out))
		}
		const footerReserve = 120
		bodyBudget := max(limit-len(header)-footerReserve, 128)
		end := start + kbGetSnapHead(out[start:], bodyBudget)
		chunk := out[start:end]
		if chunk != "" && !strings.HasSuffix(chunk, "\n") {
			chunk += "\n"
		}
		var b strings.Builder
		b.WriteString(header)
		b.WriteString(chunk)
		if end < len(out) {
			if path == "" {
				fmt.Fprintf(&b, "[kb_get more: %d bytes remain; pass offset=%d]\n", len(out)-end, end)
			} else {
				fmt.Fprintf(&b, "[kb_get more: %d bytes remain; pass offset=%d or read %s]\n", len(out)-end, end, path)
			}
		}
		res := b.String()
		if len(res) > limit {
			res = textfmt.ClipBytes(res, limit)
		}
		return FitKBGet(res, path), kbGetFitInfo{}
	}

	if len(out) <= limit && EstTokens(out) <= GetMaxTokens {
		return out, kbGetFitInfo{}
	}

	totalBytes := len(out)
	totalLines := kbGetCountLines(out)
	readSuffix := ""
	if path != "" {
		readSuffix = " or read " + path
	}
	probeMarker := fmt.Sprintf("\n[kb_get omitted %d bytes (%d lines) of %d total bytes; pass offset=%d%s]\n",
		totalBytes, totalLines, totalBytes, totalBytes, readSuffix)
	if limit <= len(probeMarker)+64 {
		fitted, _ := fitKBGetInfo(textfmt.ClipBytes(out, limit), path)
		return fitted, kbGetFitInfo{cut: true, prefixCut: true}
	}
	avail := limit - len(probeMarker)
	headBudget := avail * 55 / 100
	tailBudget := avail - headBudget

	headEnd := kbGetSnapHead(out, headBudget)
	tailStart := kbGetSnapTail(out, tailBudget)
	if tailStart <= headEnd {
		fitted, tokenCut := fitKBGetInfo(out, path)
		if !tokenCut {
			return fitted, kbGetFitInfo{}
		}
		return fitted, kbGetFitInfo{cut: true, prefixCut: true}
	}
	head := out[:headEnd]
	middle := out[headEnd:tailStart]
	tail := out[tailStart:]
	info := kbGetFitInfo{cut: true, omittedStart: headEnd, omittedEnd: tailStart}

	marker := fmt.Sprintf("[kb_get omitted %d bytes (%d lines) of %d total bytes; pass offset=%d%s]\n",
		len(middle), kbGetCountLines(middle), totalBytes, headEnd, readSuffix)
	if head != "" && !strings.HasSuffix(head, "\n") {
		marker = "\n" + marker
	}
	res := head + marker + tail
	if len(res) > limit {
		excess := len(res) - limit
		if excess < len(tail) {
			cut := excess
			for cut < len(tail) && !utf8.RuneStart(tail[cut]) {
				cut++
			}
			res = head + marker + tail[cut:]
			info.omittedEnd = tailStart + cut
		}
		if len(res) > limit {
			res = textfmt.ClipBytes(res, limit)
			info.prefixCut = true
		}
	}
	fitted, tokenCut := fitKBGetInfo(res, path)
	if tokenCut {
		info.prefixCut = true
	}
	return fitted, info
}
