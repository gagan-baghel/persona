package inboxrun

import "time"

// config is the owner-registered command sources, scripts and
// rules for zero-token Inbox automation (#32702). It is a contract shape so the
// application component stays free of exported records; the manager persists it
// under the assistant.inbox_automation settings key.
type config struct {
	Enabled bool            `json:"enabled"`
	Sources []commandSource `json:"sources,omitempty"`
	Scripts []script        `json:"scripts,omitempty"`
	Rules   []rule          `json:"rules,omitempty"`
}

// commandSource is one scheduled, owner-registered read-only command.
type commandSource struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	Command         string   `json:"command"`
	Args            []string `json:"args,omitempty"`
	IntervalSeconds int      `json:"interval_seconds"`
	TimeoutSeconds  int      `json:"timeout_seconds,omitempty"`
	Format          string   `json:"format"`
	Tier            string   `json:"tier,omitempty"`
	Tags            []tag    `json:"tags,omitempty"`
}

// script is an owner-registered executable a rule may run.
type script struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Enabled        bool     `json:"enabled"`
	Path           string   `json:"path"`
	Args           []string `json:"args,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

// rule matches an item by source and one tag and names a script.
type rule struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Source   string `json:"source"`
	Tag      string `json:"tag"`
	Value    string `json:"value"`
	ScriptID string `json:"script_id"`
}

// tag is one repo/chat/sender tag attached to a record or rule.
type tag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Name  string `json:"name,omitempty"`
}

// record is one parsed command output line.
type record struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Tags  []tag  `json:"tags,omitempty"`
}

// result is a bounded command/script execution outcome.
type result struct {
	Stdout    string        `json:"stdout"`
	Stderr    string        `json:"stderr"`
	ExitCode  int           `json:"exit_code"`
	TimedOut  bool          `json:"timed_out"`
	Truncated bool          `json:"truncated"`
	Duration  time.Duration `json:"duration"`
}

// verdict is the JSON a registered script prints on stdout.
type verdict struct {
	Action string `json:"action"`
	Note   string `json:"note,omitempty"`
}

// itemPayload is the bounded item JSON handed to a script on stdin.
type itemPayload struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Kind    string `json:"kind,omitempty"`
	Title   string `json:"title"`
	Preview string `json:"preview,omitempty"`
	Body    string `json:"body,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Tags    []tag  `json:"tags,omitempty"`
}

// collectedItem is one thing after the root applied it to the inbox.
type collectedItem struct {
	ID         string `json:"id"`
	Thread     string `json:"thread"`
	Last       string `json:"last"`
	SourceName string `json:"source_name"`
	Title      string `json:"title"`
	Preview    string `json:"preview"`
	Body       string `json:"body"`
	Tags       []tag  `json:"tags"`
	New        bool   `json:"new"`
}

// auditEntry is one source-run or script-run audit record.
type auditEntry struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	Kind       string `json:"kind"`
	RefID      string `json:"ref_id"`
	RefName    string `json:"ref_name,omitempty"`
	ItemID     string `json:"item_id,omitempty"`
	RuleID     string `json:"rule_id,omitempty"`
	OK         bool   `json:"ok"`
	ExitCode   int    `json:"exit_code,omitempty"`
	Verdict    string `json:"verdict,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// auditLog is the bounded ring of audit entries.
type auditLog struct {
	Entries []auditEntry `json:"entries"`
}
