use persona_core::sort::{Input, project};
use serde_json::json;

#[test]
fn unread_filter_respects_opt_in_hide_agent_introduced() {
    let make = |quick: &str, hide: bool| -> Input {
        serde_json::from_value(json!({
            "machines": [{"id": "m1", "name": "Studio", "online": true}],
            "interactions": [], "pins": {}, "mutes": {"spaces": [], "sessions": ["m1/a-muted"], "allowed": []},
            "sessions": [
                {"machine_id": "m1", "session_id": "u1", "state": "unread", "updated_at": "2026-12-01T12:00:00Z", "title": "User"},
                {"machine_id": "m1", "session_id": "a1", "state": "unread", "agent_introduced": true, "updated_at": "2026-12-01T11:59:00Z", "title": "Child"},
                {"machine_id": "m1", "session_id": "a-muted", "state": "unread", "agent_introduced": true, "updated_at": "2026-12-01T11:58:30Z", "title": "Muted"},
                {"machine_id": "m1", "session_id": "a2", "state": "needs_you", "agent_introduced": true, "updated_at": "2026-12-01T11:58:00Z", "title": "Needs"}
            ],
            "settings": {"grouping": "state", "quick": quick, "include_filter_counts": true, "hide_agent_introduced_unread": hide}
        })).expect("input")
    };
    let (off, on, needs) = (
        project(&make("unread", false)),
        project(&make("unread", true)),
        project(&make("needsYou", true)),
    );
    let (fc_off, fc_on) = (off.filter_counts.unwrap(), on.filter_counts.unwrap());
    assert_eq!(
        (
            fc_off.unread,
            fc_off.agent_introduced_unread,
            off.counts.unread - off.counts.agent_introduced_unread
        ),
        (2, 1, on.counts.unread)
    );
    assert_eq!(off.unread_shown, ["m1/u1", "m1/a1"]);
    assert_eq!(
        (fc_on.unread, fc_on.agent_introduced_unread, fc_on.needs_you),
        (1, 1, 1)
    );
    assert_eq!(on.unread_shown, ["m1/u1"]);
    assert_eq!(
        needs.groups.iter().flat_map(|g| g.rows.iter()).collect::<Vec<_>>(),
        vec!["m1/a2"]
    );
}
