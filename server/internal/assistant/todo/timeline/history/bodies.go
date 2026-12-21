package history

import "time"

// The feed items' bodies, by kind, as the manager writes them (only what the timeline reads).
type (
	// routedBody: words that went to a run of the task. from assistant: Persona's; relay answer: the hub's wording of
	// the owner's answer; neither: the owner's own. new_agent: the run the words started when every run had stopped.
	// machine_id and session_id name the run they reached (#10465).
	routedBody struct {
		Text            string `json:"text"`
		From            string `json:"from,omitempty"`
		Relay           string `json:"relay,omitempty"`
		NewAgent        string `json:"new_agent,omitempty"`
		NewAgentMachine string `json:"new_agent_machine,omitempty"`
		MachineID       string `json:"machine_id,omitempty"`
		SessionID       string `json:"session_id,omitempty"`
	}
	// receiptBody: a run's turn ended (done, interrupted) or a start failed (failed, no run). machine is the run's
	// computer by name; machine_id and session_id name the run on receipts written since #10465.
	receiptBody struct {
		State     string `json:"state"`
		Summary   string `json:"summary,omitempty"`
		PR        string `json:"pr,omitempty"`
		Machine   string `json:"machine,omitempty"`
		MachineID string `json:"machine_id,omitempty"`
		SessionID string `json:"session_id,omitempty"`
	}
	// answeredBody: someone dealt with a run's card: the owner, or Persona in their place (by assistant).
	answeredBody struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
		Items    []struct {
			Answer string `json:"answer,omitempty"`
		} `json:"items,omitempty"`
		By     string `json:"by,omitempty"`
		Reason string `json:"reason,omitempty"`
	}
	// taskBody: the task card; wake says how a run the task did not start came to work for it (active, resumed).
	taskBody struct {
		Wake string `json:"wake,omitempty"`
	}
	// reportBody: a supervised task's run reported to its supervisor.
	reportBody struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	// reviewBody: one acceptance review, as the conversation shows it.
	reviewBody struct {
		Verdict string    `json:"verdict"`
		Round   int       `json:"round,omitempty"`
		Note    string    `json:"note,omitempty"`
		Until   time.Time `json:"until,omitzero"`
	}
)
