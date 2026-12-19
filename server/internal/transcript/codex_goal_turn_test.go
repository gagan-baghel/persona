package transcript

import "testing"

func TestCodexGoalTurnAttributionSurvivesCompletion(t *testing.T) {
	var m Meta
	ParseLine(1, []byte(`{"timestamp":"2026-12-09T01:33:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1","turn_attribution":{"turn_trigger":"goal"}}}`), &m)
	if !m.GoalTurn || !m.TurnOpen {
		t.Fatalf("goal start not recorded: goal=%v open=%v", m.GoalTurn, m.TurnOpen)
	}
	ParseLine(2, []byte(`{"timestamp":"2026-12-09T01:33:15Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","last_agent_message":"still waiting"}}`), &m)
	if !m.GoalTurn || !m.TurnClosed {
		t.Fatalf("goal completion lost attribution: goal=%v closed=%v", m.GoalTurn, m.TurnClosed)
	}
	ParseLine(3, []byte(`{"timestamp":"2026-12-09T01:34:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2","turn_attribution":{"turn_trigger":"user"}}}`), &m)
	if m.GoalTurn {
		t.Fatal("an ordinary user turn inherited the previous goal attribution")
	}
}
