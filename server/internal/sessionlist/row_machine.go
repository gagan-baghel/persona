package sessionlist

import "encoding/json"

// RowMachineID extracts machine_id from a Page.Sessions element without an
// unnecessary json.Marshal round-trip when the element is already raw JSON or a map.
func RowMachineID(v any) (string, bool) {
	switch row := v.(type) {
	case map[string]any:
		mid, _ := row["machine_id"].(string)
		return mid, true
	case json.RawMessage:
		return rawMachineID(row)
	case []byte:
		return rawMachineID(row)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return "", false
		}
		return rawMachineID(raw)
	}
}

func rawMachineID(raw []byte) (string, bool) {
	var s struct {
		MachineID string `json:"machine_id"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s.MachineID, true
}

// DeltaMessage builds the sessions_delta JSON frame from already-encoded session rows
// without re-encoding each row through json.Marshal.
func DeltaMessage(machine string, upsert []json.RawMessage, remove []string) []byte {
	id, _ := json.Marshal(machine)
	size := len(`{"machine_id":,"remove":[],"type":"sessions_delta","upsert":[]}`) + len(id) + len(upsert)
	for _, raw := range upsert {
		size += len(raw)
	}
	for _, r := range remove {
		size += len(r) + 3 // quotes and comma; escapes grow the slice
	}
	b := make([]byte, 0, size)
	b = append(b, `{"machine_id":`...)
	b = append(b, id...)
	b = append(b, `,"remove":[`...)
	for i, r := range remove {
		if i > 0 {
			b = append(b, ',')
		}
		q, _ := json.Marshal(r)
		b = append(b, q...)
	}
	b = append(b, `],"type":"sessions_delta","upsert":[`...)
	for i, raw := range upsert {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, raw...)
	}
	return append(b, `]}`...)
}

// SessionsMessage builds the whole-list sessions JSON frame from already-encoded
// session rows without re-encoding each row through json.Marshal.
func SessionsMessage(machine string, count int, row func(int) []byte) []byte {
	id, _ := json.Marshal(machine)
	size := len(`{"machine_id":,"sessions":[],"type":"sessions"}`) + len(id) + count
	for i := range count {
		size += len(row(i))
	}
	b := make([]byte, 0, size)
	b = append(b, `{"machine_id":`...)
	b = append(b, id...)
	b = append(b, `,"sessions":[`...)
	for i := range count {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, row(i)...)
	}
	return append(b, `],"type":"sessions"}`...)
}
