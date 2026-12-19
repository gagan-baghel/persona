//! The session fields used by the Agents list projection.
//!
//! Kept separate from the state-only decoder: adding a list field must not change the other projection's wire type.

use serde::Deserialize;

#[derive(Clone, Debug, Deserialize, Eq, PartialEq)]
pub struct WorkState {
    pub phase: String,
    /// Current work summary searched by iOS's conversation, assistant and errors scopes.
    #[serde(default)]
    pub line: Option<String>,
    #[serde(default)]
    pub on: Option<String>,
    #[serde(default)]
    pub wait: Option<String>,
    #[serde(default)]
    pub wake_at: Option<String>,
    #[serde(default)]
    pub agent: Option<serde_json::Value>,
    #[serde(default)]
    pub just_finished: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct Session {
    #[serde(default)]
    pub machine_id: String,
    pub session_id: String,
    #[serde(default)]
    pub state: Option<String>,
    #[serde(default)]
    pub status: Option<String>,
    #[serde(default)]
    pub state_since: Option<String>,
    #[serde(default)]
    pub updated_at: Option<String>,
    #[serde(default)]
    pub waiting: Option<bool>,
    #[serde(default)]
    pub background: Option<Vec<serde_json::Value>>,
    #[serde(rename = "loop", default)]
    pub loop_info: Option<serde_json::Value>,
    #[serde(default)]
    pub subagents: Option<Vec<crate::state::Subagent>>,
    #[serde(default)]
    pub workflows: Option<Vec<crate::state::WorkflowRun>>,
    #[serde(default)]
    pub work: Option<WorkState>,
    #[serde(default)]
    pub workflow_progress: Option<crate::state::WorkflowRun>,
    #[serde(default)]
    pub app_hub_group: Option<String>,
    /// The machine's manager within the Hub, when a client distinguishes owners sharing an ID.
    #[serde(default)]
    pub manager: Option<String>,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub cwd: String,
    #[serde(default)]
    pub repo_root: Option<String>,
    #[serde(default)]
    pub branch: Option<String>,
    #[serde(default)]
    pub last_text: Option<String>,
    #[serde(default)]
    pub asks: Option<String>,
    #[serde(default)]
    pub goal: Option<GoalInfo>,
    #[serde(default)]
    pub todo: Option<TodoInfo>,
    #[serde(default)]
    pub space_id: Option<String>,
    #[serde(default)]
    pub space_name: Option<String>,
    #[serde(default)]
    pub slot_name: Option<String>,
    #[serde(default)]
    pub slot_id: Option<String>,
    #[serde(default)]
    pub slot_index: Option<i64>,
    #[serde(default)]
    pub agent: Option<String>,
    #[serde(default)]
    pub agent_label: Option<String>,
    #[serde(default)]
    pub source_kind: Option<String>,
    #[serde(default)]
    pub model: Option<String>,
    #[serde(default)]
    pub launcher: Option<String>,
    #[serde(default)]
    pub start_error: Option<String>,
    #[serde(default)]
    pub turn_error: Option<String>,
    #[serde(default)]
    pub failure_reason: Option<String>,
    #[serde(default)]
    pub attention_reason: Option<String>,
    #[serde(default)]
    pub assistant: bool,
    /// A persisted archive snapshot, whose offline state is historical rather than live membership.
    #[serde(default)]
    pub archived: bool,
    #[serde(default)]
    pub awaits_reply: bool,
    #[serde(default)]
    pub background_waiting: bool,
    /// Already folded by the client's SideFold/ChildSessions input preparation, not a child to fold again.
    #[serde(default)]
    pub nested_subtask: bool,
    #[serde(default)]
    pub is_subagent: bool,
    /// Introduced by an Agent rather than opened directly by the user (#19545).
    #[serde(default)]
    pub agent_introduced: bool,
    /// Prepared CodexTasks descendants. They participate in query admission but never become separate rows or counts.
    #[serde(default)]
    pub search_subtasks: Vec<Session>,
    /// The client's prepared input found a nested row that admits the current query.
    #[serde(default)]
    pub nested_match: bool,
    #[serde(default)]
    pub children: Option<Children>,
    #[serde(default)]
    pub pane_id: Option<String>,
    #[serde(default)]
    pub pane_index: Option<i64>,
    #[serde(default)]
    pub space_kind: Option<String>,
    /// The manager's five-phase view (`Session.view`); read only with `Settings::agent_view`.
    #[serde(default)]
    pub view: Option<crate::agent_view_wire::AgentView>,
    /// The fields only the old-hub AgentView fallback reads (`state::LegacySession`).
    #[serde(default)]
    pub pending_interactions: Option<i64>,
    #[serde(default)]
    pub background_working: bool,
    #[serde(default)]
    pub capabilities: Option<crate::state::Capabilities>,
    #[serde(default)]
    pub start_error_code: Option<String>,
    #[serde(default)]
    pub start_error_args: Option<std::collections::BTreeMap<String, String>>,
    #[serde(default)]
    pub turn_error_kind: Option<String>,
    #[serde(default)]
    pub turn_error_code: Option<String>,
    #[serde(default)]
    pub turn_error_resets_at: Option<String>,
    #[serde(default)]
    pub turn_error_resumes: bool,
    #[serde(default)]
    pub hidden_by_directory: bool,
    #[serde(default)]
    pub folded_under: Option<String>,
    #[serde(default)]
    pub folded_under_machine_id: Option<String>,
    #[serde(default)]
    pub quiet: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct GoalInfo {
    #[serde(default)]
    pub objective: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct TodoInfo {
    #[serde(default)]
    pub title: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
pub struct Children {
    #[serde(default)]
    pub working: usize,
    #[serde(default)]
    pub needs_you: usize,
    #[serde(default)]
    pub sides: usize,
    #[serde(default)]
    pub sides_working: usize,
    #[serde(default)]
    pub sides_needs_you: usize,
}

impl Session {
    /// The session as the old-hub AgentView fallback reads it.
    pub fn legacy(&self) -> crate::state::LegacySession {
        crate::state::LegacySession {
            machine_id: self.machine_id.clone(),
            session_id: self.session_id.clone(),
            view: self.view.clone(),
            state: self.state.clone(),
            status: self.status.clone(),
            pending_interactions: self.pending_interactions,
            background_working: self.background_working,
            background_waiting: self.background_waiting,
            capabilities: self.capabilities.clone(),
            start_error: self.start_error.clone(),
            start_error_code: self.start_error_code.clone(),
            start_error_args: self.start_error_args.clone(),
            turn_error: self.turn_error.clone(),
            turn_error_kind: self.turn_error_kind.clone(),
            turn_error_code: self.turn_error_code.clone(),
            turn_error_resets_at: self.turn_error_resets_at.clone(),
            turn_error_resumes: self.turn_error_resumes,
            awaits_reply: self.awaits_reply,
            asks: self.asks.clone(),
            work: self.work.as_ref().map(|work| crate::state::LegacyWork {
                just_finished: work.just_finished,
            }),
            assistant: self.assistant,
            hidden_by_directory: self.hidden_by_directory,
            folded_under: self.folded_under.clone(),
            folded_under_machine_id: self.folded_under_machine_id.clone(),
            space_name: Some(self.space_name.clone().unwrap_or_else(|| super::folder_name(&self.cwd))),
            quiet: self.quiet,
        }
    }

    /// A hub-local `machine/session`, or iOS's `group|machine/session`. An unqualified id belongs only to its own hub.
    pub fn matches_preference(&self, id: &str) -> bool {
        let eq = |s: &str| {
            s.strip_prefix(self.machine_id.as_str())
                .and_then(|r| r.strip_prefix('/'))
                == Some(self.session_id.as_str())
        };
        if let Some((owner, rest)) = id.split_once('|') {
            return owner
                == self
                    .manager
                    .as_deref()
                    .unwrap_or_else(|| self.app_hub_group.as_deref().unwrap_or(""))
                && eq(rest);
        }
        eq(id)
    }

    pub fn is_waiting(&self) -> bool {
        let detailed = self.loop_info.is_some()
            || self.background.as_ref().is_some_and(|tasks| !tasks.is_empty())
            || self
                .subagents
                .as_ref()
                .is_some_and(|agents| agents.iter().any(|agent| agent.running))
            || self.work.as_ref().is_some_and(|work| {
                work.phase == "blocked"
                    && work.on.as_deref() != Some("user")
                    && (work.wake_at.is_some()
                        || (work.on.as_deref() == Some("external")
                            && work.wait.as_deref().unwrap_or("").is_empty()
                            && work.agent.is_none()))
            })
            || if self.waiting.is_some() {
                self.workflow_progress
                    .as_ref()
                    .is_some_and(|run| run.running.unwrap_or(run.status.as_deref() == Some("running")))
            } else {
                self.workflows.as_ref().is_some_and(|runs| {
                    runs.iter()
                        .any(|run| run.running.unwrap_or(run.status.as_deref() == Some("running")))
                })
            };
        self.waiting.unwrap_or(detailed)
    }

    pub fn agent_label(&self) -> String {
        if self.is_codex() {
            "Codex".to_owned()
        } else if matches!(self.agent.as_deref(), Some("traex" | "traecli" | "trae-cli")) {
            "TRAE CLI".to_owned()
        } else if self.is_claude() {
            "Claude".to_owned()
        } else {
            self.agent_label
                .clone()
                .or_else(|| self.agent.clone())
                .unwrap_or_else(|| "Claude".to_owned())
        }
    }

    pub fn harness_id(&self) -> String {
        if self.is_codex() {
            return "codex".to_owned();
        }
        if self.agent.as_deref() == Some("traex") {
            return "traex".to_owned();
        }
        let raw = self
            .agent
            .as_deref()
            .or(self.launcher.as_deref())
            .unwrap_or("")
            .trim()
            .to_lowercase();
        if raw.is_empty() || matches!(raw.as_str(), "claude-code" | "claudecode") {
            return "claude".to_owned();
        }
        ["claude", "codex", "opencode", "pi", "gemini", "cursor", "trae"]
            .into_iter()
            .find(|known| raw.contains(known))
            .unwrap_or(&raw)
            .to_owned()
    }

    fn is_codex(&self) -> bool {
        self.agent.as_deref() == Some("codex")
            || matches!(self.source_kind.as_deref(), Some("codex_app_server" | "codex_history"))
    }

    pub fn is_agent_introduced(&self) -> bool {
        self.agent_introduced || self.is_subagent
    }

    fn is_claude(&self) -> bool {
        !self.is_codex() && matches!(self.agent.as_deref(), None | Some("" | "claude"))
    }
}
