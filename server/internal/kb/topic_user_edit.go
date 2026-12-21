package kb

import "time"

// The user's hand on the topics: when they last changed one. A background pass that rearranges topics waits while the
// user is at it (the organize lane in assistant/knowledge), so what it moves does not land under their cursor. It is
// kept in memory only: after a restart nobody is taken to be in the middle of an edit.

// noteUserTopicEdit records that the user changed a topic at now.
func (s *Store) noteUserTopicEdit(now time.Time) { s.userTopicEdit.Store(now.UnixNano()) }

// TopicEditedByUserAt is when the user last changed a topic by hand since this process started (a PUT or kb_update on
// it); the zero time when they have not. Their answers to an organizing batch (confirm, reject, undo) are not noted:
// they are the organizing interface's own, and a pass that read a topic before a confirmation changed it is refused by
// its fingerprint.
func (e *Engine) TopicEditedByUserAt() time.Time {
	n := e.Store.userTopicEdit.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}
