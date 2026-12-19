package sessioncache

import (
	"encoding/json"
)

// AppendJSONID appends id as json.Marshal writes it, quoting it by hand when nothing in it is escaped.
func AppendJSONID(out []byte, id string) []byte {
	for i := 0; i < len(id); i++ {
		if c := id[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			b, _ := json.Marshal(id)
			return append(out, b...)
		}
	}
	out = append(out, '"')
	out = append(out, id...)
	return append(out, '"')
}

// ListHintMax bounds a hint's `changed`: past it the hint goes without, and an app reads as if it did not know
// which rows changed.
const ListHintMax = 64

// ListHintBytes builds the plain sessions_list hint and, when the index journal could name the changed ids
// (changedOK) and every id is valid JSON, the detailed hint carrying `changed`, `since` and `revision`. The plain
// hint always has the revision; keys are written by hand in json.Marshal's map order so no encoder state is set up
// for each hint.
func ListHintBytes(revision, before string, ids []string, changedOK bool) (plain, detailed []byte) {
	plain = AppendJSONID(append(make([]byte, 0, 64), `{"revision":`...), revision)
	plain = append(plain, `,"type":"sessions_list"}`...)
	if !changedOK {
		return plain, nil
	}
	detailed = []byte(`{"changed":[`)
	for i, id := range ids {
		if !json.Valid([]byte(id)) {
			return plain, nil
		}
		if i > 0 {
			detailed = append(detailed, ',')
		}
		detailed = append(detailed, id...)
	}
	detailed = AppendJSONID(append(detailed, `],"revision":`...), revision)
	detailed = AppendJSONID(append(detailed, `,"since":`...), before)
	detailed = append(detailed, `,"type":"sessions_list"}`...)
	return plain, detailed
}

// SpaceOrderHintBytes builds the space_order-only sessions_list hint at revision: a list-mode app that reads the
// order re-reads it even at a revision it holds.
func SpaceOrderHintBytes(revision string) []byte {
	hint := AppendJSONID(append(make([]byte, 0, 96), `{"revision":`...), revision)
	return append(hint, `,"space_order":true,"type":"sessions_list"}`...)
}
