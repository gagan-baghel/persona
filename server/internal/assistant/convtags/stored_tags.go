package convtags

import "encoding/json"

// RenameStoredTags applies a rename to the list at path without dropping the other fields of a
// saved message. A nil result means to keep the original bytes, including an absent checkpoint.
func RenameStoredTags(raw []byte, path []string, from, to string) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(path) == 0 {
		var tags []string
		if err := json.Unmarshal(raw, &tags); err != nil {
			return nil, err
		}
		next, changed := Renamed(tags, from, to)
		if !changed {
			return nil, nil
		}
		return json.Marshal(next)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	next, err := RenameStoredTags(object[path[0]], path[1:], from, to)
	if next == nil || err != nil {
		return nil, err
	}
	object[path[0]] = next
	return json.Marshal(object)
}
