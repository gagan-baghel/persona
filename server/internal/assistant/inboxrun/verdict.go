package inboxrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ParseVerdict decodes and validates a script's verdict. Any problem fails
// closed to escalation by the caller; ParseVerdict itself returns the error.
func ParseVerdict(stdout string) (Verdict, error) {
	var v Verdict
	raw := strings.TrimSpace(stdout)
	if raw == "" {
		return Verdict{}, errors.New("script printed no verdict")
	}
	// Fast path: the whole output is one verdict object.
	strictErr := json.Unmarshal([]byte(raw), &v)
	if strictErr == nil {
		return finalizeVerdict(v)
	}
	// Scripts may emit JSON log objects before the verdict (e.g.
	// {"level":"info"} then {"action":"done"}). Scan every line and keep the
	// last object that actually carries a valid action; a log object without
	// action must not terminate the scan and discard the real verdict.
	var last Verdict
	found := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
			continue
		}
		var candidate Verdict
		if err := json.Unmarshal([]byte(line), &candidate); err != nil {
			continue
		}
		if verdictActionValid(candidate.Action) {
			last = candidate
			found = true
		}
	}
	if !found {
		return Verdict{}, fmt.Errorf("invalid verdict JSON: %w", strictErr)
	}
	return finalizeVerdict(last)
}

func verdictActionValid(action string) bool {
	switch action {
	case VerdictDone, VerdictFYI, VerdictEscalate:
		return true
	default:
		return false
	}
}

func finalizeVerdict(v Verdict) (Verdict, error) {
	if !verdictActionValid(v.Action) {
		return Verdict{}, fmt.Errorf("unknown verdict action %q", v.Action)
	}
	if len(v.Note) > MaxRecordBytes {
		v.Note = v.Note[:MaxRecordBytes]
	}
	return v, nil
}
