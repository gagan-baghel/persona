package inboxrun

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// ParseOutput parses a bounded command capture into records. For jsonl every
// non-empty line must be a JSON object; a malformed line is returned as an
// error so the run is audited as failed rather than silently dropped. For lines
// each non-empty line is one record.
func ParseOutput(format, output string) ([]Record, error) {
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}
	switch format {
	case FormatJSONL:
		return parseJSONL(output)
	case FormatLines, "":
		return parseLines(output)
	default:
		return nil, errors.New("unknown format " + format)
	}
}

// lineScanMax covers a single line inside the capped command capture
// (MaxOutputBytes); the retained record is then clipped to MaxRecordBytes. It is
// deliberately far above MaxRecordBytes*2 so an over-long free-text line is
// kept (clipped) instead of ending the scan and silently dropping every later
// record.
const lineScanMax = MaxOutputBytes * 2

func parseLines(output string) ([]Record, error) {
	var out []Record
	sc := bufio.NewScanner(strings.NewReader(output))
	sc.Buffer(make([]byte, 0, 4096), lineScanMax)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		line = clip(line, MaxRecordBytes)
		out = append(out, Record{Key: hashKey(line), Title: clipTitle(firstLine(line)), Body: line})
	}
	if err := sc.Err(); err != nil {
		// Defensive: the command path cannot reach this because its capture is
		// capped at MaxOutputBytes; report the scanner failure instead of
		// returning the records gathered before it (which would silently drop
		// the over-long line and everything after it).
		return nil, err
	}
	return out, nil
}

type jsonRecord struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Text    string `json:"text"`
	Preview string `json:"preview"`
	Tags    []Tag  `json:"tags"`
}

func parseJSONL(output string) ([]Record, error) {
	var out []Record
	sc := bufio.NewScanner(strings.NewReader(output))
	sc.Buffer(make([]byte, 0, 4096), MaxRecordBytes*2)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		if len(raw) > MaxRecordBytes*2 {
			return nil, errLineTooLong(lineNo)
		}
		var jr jsonRecord
		if err := json.Unmarshal(raw, &jr); err != nil {
			return nil, errors.New("jsonl line " + itoa(lineNo) + " is not valid JSON: " + err.Error())
		}
		body := firstNonEmpty(jr.Body, jr.Text, jr.Preview, jr.Title)
		title := firstNonEmpty(jr.Title, jr.Preview, firstLine(body))
		key := firstNonEmpty(jr.Key, jr.ID)
		if key == "" {
			key = hashKey(string(raw))
		}
		rec := Record{
			Key:   strings.TrimSpace(key),
			Title: clipTitle(firstLine(title)),
			Body:  clip(body, MaxRecordBytes),
			Tags:  normalizeRecordTags(jr.Tags),
		}
		if rec.Title == "" {
			rec.Title = clipTitle(rec.Body)
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func normalizeRecordTags(in []Tag) []Tag {
	var out []Tag
	for _, t := range in {
		t.Key = strings.TrimSpace(t.Key)
		t.Value = strings.TrimSpace(t.Value)
		if ValidTagKeys[t.Key] && t.Value != "" {
			out = append(out, t)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func clipTitle(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", " ")
	return clip(s, MaxTitleLength)
}

func errLineTooLong(n int) error {
	return errors.New("jsonl line " + itoa(n) + " exceeds the record limit")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
