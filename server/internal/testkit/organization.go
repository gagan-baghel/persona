package testkit

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

type OrgItemFixture struct {
	ID    string    `json:"id"`
	Seq   int       `json:"seq"`
	TS    time.Time `json:"ts"`
	Model string    `json:"model"`
}

type OrgAgentFixture struct {
	Machine        string           `json:"machine"`
	Session        string           `json:"session"`
	Title          string           `json:"title"`
	Launcher       string           `json:"launcher"`
	RequestedModel string           `json:"requested_model"`
	Effort         string           `json:"effort"`
	Goal           string           `json:"goal"`
	Observations   []OrgItemFixture `json:"observations"`
	Subagents      []struct {
		ID           string           `json:"id"`
		Description  string           `json:"description"`
		Model        string           `json:"model"`
		Observations []OrgItemFixture `json:"observations"`
	} `json:"subagents"`
}

type OrgTaskFixture struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Supervisor  string            `json:"supervisor"`
	DirectionID string            `json:"direction_id"`
	ReviewState string            `json:"review_state"`
	DoneWhen    []string          `json:"done_when"`
	Agents      []OrgAgentFixture `json:"agents"`
}

type OrgTreeFixture struct {
	Version int `json:"version"`
	Cases   []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Input       struct {
			GeneratedAt  time.Time        `json:"generated_at"`
			TimeZone     string           `json:"time_zone"`
			Main         string           `json:"main"`
			Directions   []string         `json:"directions"`
			Tasks        []OrgTaskFixture `json:"tasks"`
			Interactions []struct {
				ID      string `json:"id"`
				Machine string `json:"machine"`
				Session string `json:"session"`
			} `json:"interactions"`
			MachineClaims   map[string]int `json:"machine_claims"`
			DirectionClaims map[string]int `json:"direction_claims"`
			MachineLimit    int            `json:"machine_limit"`
			DirectionLimit  int            `json:"direction_limit"`
		} `json:"input"`
		Expected struct {
			GeneratedAt time.Time `json:"generated_at"`
			Day         string    `json:"day"`
			TimeZone    string    `json:"time_zone"`
			Nodes       []struct {
				ID                          string   `json:"id"`
				ParentID                    *string  `json:"parent_id"`
				Kind                        string   `json:"kind"`
				DisplayName                 string   `json:"display_name"`
				State                       string   `json:"state"`
				Goal                        string   `json:"goal"`
				GoalSource                  string   `json:"goal_source"`
				GoalStatus                  string   `json:"goal_status"`
				DriftStatus                 string   `json:"drift_status"`
				ReviewPending               int      `json:"review_pending"`
				ReviewTaskIDs               []string `json:"review_task_ids"`
				Model                       string   `json:"model"`
				RequestedModel              *string  `json:"requested_model"`
				Effort                      string   `json:"effort"`
				PresetStatus                string   `json:"preset_status"`
				OrganizationDirectionStatus string   `json:"organization_direction_status"`
			} `json:"nodes"`
			OpenTodoIDs           []string       `json:"open_todo_ids"`
			OpenTodoUnknownIDs    []string       `json:"open_todo_unknown_ids"`
			ModelObservationNodes []string       `json:"model_observation_nodes"`
			MachineRunning        map[string]int `json:"machine_running"`
			MachineClaims         map[string]int `json:"machine_claims"`
			MachineLimits         map[string]int `json:"machine_limits"`
			UnknownMachineIDs     []string       `json:"unknown_machine_ids"`
			DirectionRunning      map[string]int `json:"direction_running"`
			DirectionClaims       map[string]int `json:"direction_claims"`
			DirectionLimits       map[string]int `json:"direction_limits"`
			CompleteP0Path        []string       `json:"complete_p0_path"`
			IncompleteP0ID        string         `json:"incomplete_p0_id"`
		} `json:"expected"`
	} `json:"cases"`
}

type OrgStateFixture struct {
	Version int `json:"version"`
	Cases   []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Input       struct {
			SessionState      string `json:"session_state"`
			SessionStatus     string `json:"session_status"`
			BackgroundWaiting bool   `json:"background_waiting"`
			AwaitsReply       bool   `json:"awaits_reply"`
			Planned           bool   `json:"planned"`
			OwnerDecision     bool   `json:"owner_decision"`
			SupervisorWait    bool   `json:"supervisor_wait"`
			MachineStatus     string `json:"machine_status"`
			AcceptLoaded      bool   `json:"accept_loaded"`
		} `json:"input"`
		Expected struct {
			State        *string `json:"state"`
			Activity     string  `json:"activity"`
			Availability string  `json:"availability"`
		} `json:"expected"`
	} `json:"cases"`
}

func ReadOrgTreeFixture(t *testing.T) OrgTreeFixture {
	t.Helper()
	raw, err := os.ReadFile("../../../spec/fixtures/organization-snapshot/tree.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture OrgTreeFixture
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Version != 1 || len(fixture.Cases) == 0 {
		t.Fatalf("invalid organization tree fixture: %v", err)
	}
	return fixture
}

func ReadOrgStateFixture(t *testing.T) OrgStateFixture {
	t.Helper()
	raw, err := os.ReadFile("../../../spec/fixtures/organization-snapshot/state-mapping.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture OrgStateFixture
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Version != 1 || len(fixture.Cases) == 0 {
		t.Fatalf("invalid state fixture: %v", err)
	}
	return fixture
}
