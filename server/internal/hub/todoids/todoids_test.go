package todoids

import "testing"

func TestObserve(t *testing.T) {
	const idKey = "id"
	for _, tc := range []struct {
		name  string
		calls []member
		want  string
		kind  string
	}{
		{"string id", []member{{idKey, `"todo_1"`, false}}, "todo_1", "value"},
		{"null id", []member{{idKey, `null`, false}}, "", "none"},
		{"no id", []member{{"title", `"Task"`, false}}, "", "none"},
		{"unrelated escaped key", []member{{"tit\\u006ce", `"Task"`, true}}, "", "unknown"},
		{"escaped id key", []member{{`id`, `"todo_2"`, true}}, "", "unknown"},
		{"case folded id", []member{{"ID", `"todo_3"`, false}}, "", "unknown"},
		{"id then uppercase id", []member{{idKey, `"todo_4"`, false}, {"Id", `"todo_5"`, false}}, "", "unknown"},
		{"id twice", []member{{idKey, `"todo_6"`, false}, {idKey, `"todo_7"`, false}}, "", "unknown"},
		{"escaped id value", []member{{idKey, `"todo\n"`, false}}, "", "unknown"},
		{"non ascii id", []member{{idKey, `"todo_é"`, false}}, "", "unknown"},
		{"numeric id", []member{{idKey, `5`, false}}, "", "undecodable"},
		{"object id", []member{{idKey, `{}`, false}}, "", "undecodable"},
		{"bad id then title", []member{{idKey, `5`, false}, {"title", `"Task"`, false}}, "", "undecodable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var id []byte
			seen := false
			for _, call := range tc.calls {
				id = Observe([]byte(call.key), []byte(call.value), call.encoded, &seen, id)
			}
			var kind string
			switch {
			case IsUnknown(id):
				kind = "unknown"
			case IsNotDecodable(id):
				kind = "undecodable"
			case id != nil:
				kind = "value"
			default:
				kind = "none"
			}
			if kind != tc.kind || (kind == "value" && string(id) != tc.want) {
				t.Fatalf("id=%q kind=%s, want %q %s", id, kind, tc.want, tc.kind)
			}
		})
	}
}

type member struct {
	key, value string
	encoded    bool
}

func TestNonObject(t *testing.T) {
	for _, tc := range []struct {
		first byte
		kind  string
	}{{'n', "none"}, {'1', "undecodable"}, {'"', "undecodable"}, {'[', "undecodable"}} {
		id := NonObject(tc.first)
		kind := "none"
		if IsNotDecodable(id) {
			kind = "undecodable"
		}
		if kind != tc.kind {
			t.Errorf("%q: kind=%s, want %s", tc.first, kind, tc.kind)
		}
	}
}
