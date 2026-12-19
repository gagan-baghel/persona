package toolcli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRoutineTagArgs(t *testing.T) {
	for _, name := range []string{"schedule_routine", "schedule_followup"} {
		args, tags, err := routineTagArgs([]string{name, "--tag", "work", `{"id":"task"}`, "--tag=巡检", "--tag="})
		if err != nil || !reflect.DeepEqual(tags, []string{"work", "巡检", ""}) || !reflect.DeepEqual(args, []string{name, `{"id":"task"}`}) {
			t.Fatalf("%v %v %v", args, tags, err)
		}
	}
	if _, _, err := routineTagArgs([]string{"schedule_routine", "--tag"}); err == nil {
		t.Fatal("missing tag accepted")
	}
	args := []string{"other_tool", "--tag", "unchanged"}
	got, tags, err := routineTagArgs(args)
	if err != nil || tags != nil || !reflect.DeepEqual(got, args) {
		t.Fatal("changed unrelated tool")
	}
}

func TestRoutineTagsReachTool(t *testing.T) {
	f := &fakeNode{}
	code, _, errOut := run(t, f, "", "schedule_routine", `{"id":"task","tags":["old"]}`, "--tag", "work", "--tag=daily")
	if code != exitOK || errOut != "" || len(f.calls) != 1 {
		t.Fatalf("code=%d err=%q calls=%v", code, errOut, f.calls)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(f.calls[0], "schedule_routine ")), &args); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args["tags"], []any{"work", "daily"}) || args["id"] != "task" {
		t.Fatalf("args %v", args)
	}
}
