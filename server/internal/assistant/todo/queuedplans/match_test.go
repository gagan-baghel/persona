package queuedplans

import (
	"encoding/json"
	"testing"
)

func TestFirstByTodo(t *testing.T) {
	raw := json.RawMessage(`[
		{"todo_id":"a","queue":{"key":"start"}},
		{"todo_id":"a","queue":{"key":"second-in-same-plan"}},
		{"todo_id":"b","queue":null},
		{"todo_id":"c","queue":["not-an-object"]},
		{"todo_id":"d"},
		{"todo_id":"outside","queue":{"key":"start"}},
		{"todo_id":"b","queue":{"key":"retry"}}
	]`)
	got := FirstByTodo(raw, map[string]bool{"a": true, "b": true, "c": true, "d": true})
	if len(got) != 2 || got["a"] != 0 || got["b"] != 6 {
		t.Fatalf("FirstByTodo = %v, want a:0 b:6", got)
	}
	if _, ok := got["c"]; ok {
		t.Fatal("a non-object queue matched")
	}
	if _, ok := got["d"]; ok {
		t.Fatal("a task without a queue matched")
	}
}

func TestReadKeySeparatesModesAndLists(t *testing.T) {
	boundedAB := ReadKey(true, []string{"a", "b"})
	if boundedAB != ReadKey(true, []string{"a", "b"}) {
		t.Fatal("the same mode and id list produced different keys")
	}
	if boundedAB == ReadKey(false, []string{"a", "b"}) {
		t.Fatal("bounded and full queue reads share a memo key")
	}
	if boundedAB == ReadKey(true, []string{"a"}) {
		t.Fatal("different id subsets share a memo key")
	}
}

func TestUniqueMarksOnlyDistinctPlansAmbiguous(t *testing.T) {
	type row struct {
		raw   string
		tasks []string
	}
	rows := []row{
		{raw: `[{"todo_id":"a","queue":{}},{"todo_id":"a","queue":{}},{"todo_id":"b","queue":{}}]`, tasks: []string{"a-first", "a-second", "b"}},
		{raw: `[{"todo_id":"a","queue":{}}]`, tasks: []string{"a-other-plan"}},
	}
	got := Unique(rows, []string{"a", "b"}, func(r row) json.RawMessage { return json.RawMessage(r.raw) }, func(r row) []string { return r.tasks })
	if got["a"] != nil {
		t.Fatalf("a matched two plans and must be ambiguous: %v", got["a"])
	}
	if got["b"] == nil || *got["b"] != "b" {
		t.Fatalf("b = %v, want its only task", got["b"])
	}
}

func TestFirstByTodoIgnoresMalformedInput(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, {}, []byte(`{"not":"an array"}`), []byte(`[`)} {
		if got := FirstByTodo(raw, map[string]bool{"a": true}); len(got) != 0 {
			t.Fatalf("FirstByTodo(%s) = %v, want no matches", raw, got)
		}
	}
}
