package nodekit

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// ChangedFields says whether before and after encode to different JSON and, as ": A,B", the sorted names of the
// top-level object fields that differ, a field present in only one included ("" when either is not an object). Names
// only, never values: it is for diagnostics that must not log what a field holds.
func ChangedFields(before, after any) (names string, changed bool) {
	rb, _ := json.Marshal(before)
	ra, _ := json.Marshal(after)
	if bytes.Equal(rb, ra) {
		return "", false
	}
	var b, a map[string]json.RawMessage
	if json.Unmarshal(rb, &b) != nil || json.Unmarshal(ra, &a) != nil {
		return "", true
	}
	var fields []string
	for k, v := range b {
		if w, ok := a[k]; !ok || !bytes.Equal(v, w) {
			fields = append(fields, k)
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			fields = append(fields, k)
		}
	}
	if len(fields) == 0 {
		return "", true
	}
	slices.Sort(fields)
	return ": " + strings.Join(fields, ","), true
}
