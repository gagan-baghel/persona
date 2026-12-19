package nodeproto

// SessionListPatch: both the node (Announced) and the devices manager (ManagerFeatures) know sessions.patch (#18637).
// With it on both sides, a node whose manager holds its last list writes only the rows that changed, and the ids'
// order when it changed, instead of the whole list: a busy machine listing a few hundred sessions sent its whole
// list, hundreds of KB, about once a second while an Agent worked. The manager rebuilds the whole list and takes it as
// the node's sessions.changed, so nothing past the manager changes. Without it on either side the node writes whole
// lists, as before.
const SessionListPatch = "session_list_patch_v1"

// EventSessionsPatch is the node's sessions.patch: {base, rows, order?}. rows maps each changed or new session id to
// its row as sessions.changed would carry it; order, the ids in order, is there when the order or the set of ids
// changed (an id not in it is gone); base counts the patches written since the last whole sessions.changed, so the
// manager can tell a patch it cannot apply.
const EventSessionsPatch = "sessions.patch"

// EventSessionsResync is the manager's one-way sessions.resync ({}): a sessions.patch did not apply to its copy, so
// the node writes its whole list next.
const EventSessionsResync = "sessions.resync"

func init() { Announced = append(Announced, SessionListPatch) }
