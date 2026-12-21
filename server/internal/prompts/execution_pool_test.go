package prompts

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestExecutionPoolToolSchemas(t *testing.T) {
	type schema struct {
		Required   []string
		Properties map[string]json.RawMessage
	}
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		for _, tc := range []struct {
			tool         MCPTool
			pools, roles bool
		}{
			{Tool("agent_start", lang), true, false},
			{Tool("task_plan", lang), false, false},
			{RoleDispatchTool("task_plan", lang), false, true},
			{TaskPlanWithPools(lang, false), true, false},
			{TaskPlanWithPools(lang, true), true, true},
		} {
			var s schema
			if err := json.Unmarshal(tc.tool.InputSchema, &s); err != nil {
				t.Fatal(err)
			}
			if tc.tool.Name == "task_plan" {
				var tasks struct{ Items schema }
				if err := json.Unmarshal(s.Properties["tasks"], &tasks); err != nil {
					t.Fatal(err)
				}
				s = tasks.Items
				if (s.Properties["launcher"] == nil) != tc.roles || s.Properties["machine"] == nil {
					t.Errorf("%s: roles=%v pools=%v, unexpected task_plan fields", lang, tc.roles, tc.pools)
				}
			}
			if !tc.pools {
				if s.Properties["pool"] != nil {
					t.Errorf("%s: disabled pool advertised (roles=%v)", lang, tc.roles)
				}
				continue
			}
			var pool struct{ Type, Description string }
			if err := json.Unmarshal(s.Properties["pool"], &pool); err != nil || pool.Type != "string" || pool.Description == "" || slices.Contains(s.Required, "machine") {
				t.Errorf("%s/%s: pool=%+v, required=%v, err=%v", tc.tool.Name, lang, pool, s.Required, err)
			}
		}
	}
}
