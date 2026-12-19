package devices

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestPrepareShareCallStripsMixedCaseAndUnicodeReservedFields(t *testing.T) {
	d := &Devices{}
	inputs := []string{
		`{"session_id":"s1","text":"hi","Creation_ID":"spoof","INCARNATION":"spoof","Caller":{"kind":"device"},"Submission":{"id":"sub"},"Owner_Subject":"owner-spoof","Share_Authority":{"generation":9},"Skill_Owner":"spoof"}`,
		"{\"session_id\":\"s1\",\"text\":\"hi\",\"owner_\u017fubject\":\"unicode-spoof\",\"\u017fkill_owner\":\"unicode-spoof\"}",
	}
	for _, input := range inputs {
		for _, method := range []string{"session.send", "session.start"} {
			prepared := json.RawMessage(input)
			if method == "session.send" {
				var err error
				prepared, err = d.prepareSessionSkills(prepared)
				if err != nil {
					t.Fatalf("prepareSessionSkills(%s): %v", input, err)
				}
			}
			out, _, _, err := d.prepareShareCall(context.Background(), devicewire.NodeCall{Method: method, MachineID: "m1"}, prepared)
			if err != nil {
				t.Fatalf("prepareShareCall(%s): %v", method, err)
			}
			var got map[string]any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("unmarshal prepared %s: %v", method, err)
			}
			for k := range got {
				for _, forbidden := range []string{"creation_id", "incarnation", "caller", "submission", "owner_subject", "share_authority", "skill_owner"} {
					if strings.EqualFold(k, forbidden) {
						t.Fatalf("prepareShareCall(%s) leaked reserved key %q in %s", method, k, string(out))
					}
				}
			}
			if got["text"] != "hi" || got["session_id"] != "s1" {
				t.Fatalf("prepareShareCall(%s) dropped legitimate fields: %s", method, string(out))
			}
		}
	}

	// Explicit skill selection: prepareSessionSkills sets canonical skill_owner, and prepareShareCall must preserve it on session.send.
	skillInput := json.RawMessage(`{"session_id":"s1","text":"<persona-context kind=\"skill\" ref=\"demo\">run</persona-context>"}`)
	withOwner, err := d.prepareSessionSkills(skillInput)
	if err != nil {
		t.Fatalf("prepareSessionSkills(explicit skill): %v", err)
	}
	afterShare, _, _, err := d.prepareShareCall(context.Background(), devicewire.NodeCall{Method: "session.send", MachineID: "m1"}, withOwner)
	if err != nil {
		t.Fatalf("prepareShareCall(explicit skill): %v", err)
	}
	var skillOut map[string]any
	if err := json.Unmarshal(afterShare, &skillOut); err != nil {
		t.Fatal(err)
	}
	if skillOut["skill_owner"] != d.sessionSkillOwner() {
		t.Fatalf("prepareShareCall dropped skill_owner on session.send: got %v, want %q", skillOut["skill_owner"], d.sessionSkillOwner())
	}

	// JSON null and duplicate identical/folded keys must be rejected cleanly without panicking.
	for _, bad := range []string{`null`, `{"session_id":"s1","session_id":null}`, `{"session_id":"s1","Session_ID":"s2"}`} {
		if _, _, _, err := d.prepareShareCall(context.Background(), devicewire.NodeCall{Method: "session.start", MachineID: "m1"}, json.RawMessage(bad)); err == nil {
			t.Fatalf("prepareShareCall(%s) succeeded, want error", bad)
		}
	}
}

func TestTaskExecutionParamsHandlesMixedCaseFields(t *testing.T) {
	// Mixed-case "Guest", "Public", "Is_Main", "External", "New_Session_ID", and duplicate identical/folded keys must block fallback/call.
	for _, tc := range []struct {
		body      string
		supported bool
	}{
		{`{"Task_Execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"Guest":["kb_search"]}`, false},
		{`{"task_execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"Public":true}`, false},
		{`{"task_execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"Is_Main":true}`, false},
		{`{"task_execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"External":{"id":"x"}}`, false},
		{`{"task_execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"New_Session_ID":"s2"}`, false},
		{`{"task_execution":true,"task_execution_legacy":true,"origin":"task","origin_known":true,"guest":null,"Guest":["kb_search"]}`, false},
		{`{"task_execution":false,"Task_Execution":true,"is_main":true}`, false},
		{`{"task_execution":false,"ta` + "\u017f" + `k_execution":true,"task_execution_legacy":true,"is_main":true}`, false},
		{`{"task_execution":true,"task_execution":null,"is_main":true}`, false},
		{`{"task_execution_legacy":true,"task_input":true,"Task_Input":false}`, true},
	} {
		var raw json.RawMessage = json.RawMessage(tc.body)
		if _, ok, _ := taskExecutionParams(raw, tc.supported); ok {
			t.Fatalf("taskExecutionParams(%s, supported=%v) allowed unsafe payload", tc.body, tc.supported)
		}
	}

	if !taskExecutionCall("assistant.send", json.RawMessage(`{"Task_Execution": true}`)) {
		t.Fatal("taskExecutionCall missed mixed-case Task_Execution")
	}

	// Mixed-case "Task_Execution" and "Cwd" on an allowed resume fallback must both be stripped.
	raw := json.RawMessage(`{"Session_ID":"s1","Task_Execution":true,"Task_Execution_Legacy":true,"Origin":"","Origin_Known":true,"Resume_Only":true,"Cwd":"/tmp/work"}`)
	out, ok, fallback := taskExecutionParams(raw, false)
	if !ok || !fallback {
		t.Fatalf("taskExecutionParams(resume mixed-case) ok=%v fallback=%v, want true/true", ok, fallback)
	}
	b, _ := json.Marshal(out)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for k := range m {
		if strings.EqualFold(k, "task_execution") || strings.EqualFold(k, "cwd") || strings.EqualFold(k, devicewire.LegacyTaskExecution) {
			t.Fatalf("taskExecutionParams left %q in %s", k, string(b))
		}
	}
}
