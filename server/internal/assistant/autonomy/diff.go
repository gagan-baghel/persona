package autonomy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

type settingsFieldDelta struct {
	Key       string          `json:"key"`
	HadBefore bool            `json:"had_before"`
	Before    json.RawMessage `json:"before,omitempty"`
	HadAfter  bool            `json:"had_after"`
	After     json.RawMessage `json:"after,omitempty"`
}

// canonicalJSON returns a deterministic compact JSON encoding of raw.
func canonicalJSON(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// DigestBytes computes a deterministic SHA-256 hex digest of data.
func DigestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// CanonicalDigest returns the SHA-256 hex digest of the canonical JSON encoding of raw.
func CanonicalDigest(raw json.RawMessage) (string, error) {
	c, err := canonicalJSON(raw)
	if err != nil {
		return "", err
	}
	return DigestBytes([]byte(c)), nil
}

// MarshalCanonicalDigest JSON-marshals v and returns its CanonicalDigest.
func MarshalCanonicalDigest(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return CanonicalDigest(raw)
}

// MutateJSONStruct marshals src, applies mutate, and unmarshals the result into dst.
func MutateJSONStruct(src any, mutate func([]byte) ([]byte, error), dst any) error {
	cur, err := json.Marshal(src)
	if err != nil {
		return err
	}
	nextRaw, err := mutate(cur)
	if err != nil {
		return err
	}
	return json.Unmarshal(nextRaw, dst)
}

// diffSettingsJSON compares two JSON-encoded assistant Settings blobs and returns the exact
// field-level deltas plus escalationBlocked=true when reverting would escalate orchestration_policy
// back to "autonomous".
func diffSettingsJSON(beforeJSON, afterJSON []byte) (deltas []settingsFieldDelta, escalationBlocked bool, err error) {
	beforeMap, err := decodeObjectMap(beforeJSON)
	if err != nil {
		return nil, false, err
	}
	afterMap, err := decodeObjectMap(afterJSON)
	if err != nil {
		return nil, false, err
	}
	keysMap := map[string]struct{}{}
	for k := range beforeMap {
		keysMap[k] = struct{}{}
	}
	for k := range afterMap {
		keysMap[k] = struct{}{}
	}
	keys := slices.Sorted(maps.Keys(keysMap))
	for _, k := range keys {
		bRaw, hasB := beforeMap[k]
		aRaw, hasA := afterMap[k]
		var bCanon, aCanon string
		if hasB {
			bCanon, err = canonicalJSON(bRaw)
			if err != nil {
				return nil, false, err
			}
		}
		if hasA {
			aCanon, err = canonicalJSON(aRaw)
			if err != nil {
				return nil, false, err
			}
		}
		if hasB == hasA && bCanon == aCanon {
			continue
		}
		if k == "orchestration_policy" && hasB {
			var prevTier string
			if json.Unmarshal(bRaw, &prevTier) == nil && settings.IsAutonomousOrchestration(prevTier) {
				escalationBlocked = true
			}
		}
		d := settingsFieldDelta{
			Key:       k,
			HadBefore: hasB,
			HadAfter:  hasA,
		}
		if hasB {
			d.Before = json.RawMessage(bCanon)
		}
		if hasA {
			d.After = json.RawMessage(aCanon)
		}
		deltas = append(deltas, d)
	}
	return deltas, escalationBlocked, nil
}

// applySettingsDeltasRollback verifies every delta against currentJSON (dirty-write check)
// and reverts each field to its exact before state (restoring unset fields by deleting keys).
func applySettingsDeltasRollback(currentJSON []byte, deltas []settingsFieldDelta) ([]byte, error) {
	if len(deltas) == 0 {
		return nil, ErrNotReversible
	}
	for _, d := range deltas {
		if d.Key == "orchestration_policy" && d.HadBefore {
			var prevTier string
			if json.Unmarshal(d.Before, &prevTier) == nil && settings.IsAutonomousOrchestration(prevTier) {
				return nil, ErrRollbackEscalationForbidden
			}
		}
	}
	curMap, err := decodeObjectMap(currentJSON)
	if err != nil {
		return nil, err
	}
	for _, d := range deltas {
		curRaw, hasCur := curMap[d.Key]
		if hasCur != d.HadAfter {
			return nil, fmt.Errorf("%w: setting field %q changed since audited write", ErrRollbackConflict, d.Key)
		}
		if hasCur {
			curCanon, err := canonicalJSON(curRaw)
			if err != nil {
				return nil, err
			}
			afterCanon, err := canonicalJSON(d.After)
			if err != nil {
				return nil, err
			}
			if curCanon != afterCanon {
				return nil, fmt.Errorf("%w: setting field %q changed since audited write", ErrRollbackConflict, d.Key)
			}
		}
	}
	for _, d := range deltas {
		if d.HadBefore {
			curMap[d.Key] = slices.Clone(d.Before)
		} else {
			delete(curMap, d.Key)
		}
	}
	return json.Marshal(curMap)
}

func decodeObjectMap(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]json.RawMessage{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	return m, nil
}

func summarizeSettingsDeltas(deltas []settingsFieldDelta) (beforeSummary, afterSummary string) {
	if len(deltas) == 0 {
		return "", ""
	}
	var beforeParts, afterParts []string
	for _, d := range deltas {
		bVal := "<unset>"
		if d.HadBefore {
			bVal = clipRunes(oneLine(string(d.Before)), 80)
		}
		aVal := "<unset>"
		if d.HadAfter {
			aVal = clipRunes(oneLine(string(d.After)), 80)
		}
		beforeParts = append(beforeParts, d.Key+"="+bVal)
		afterParts = append(afterParts, d.Key+"="+aVal)
	}
	return clipRunes(strings.Join(beforeParts, "; "), 240), clipRunes(strings.Join(afterParts, "; "), 240)
}

func sortedStringSlice(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func stringSlicesEqual(a, b []string) bool {
	return slices.Equal(a, b)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}
