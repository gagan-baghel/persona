package schedule

import "context"

// OwnerSubscribed reports whether t is an owner-subscribed routine, watch, or follow-up reminder rather than a
// dashboard refresh, supervised to-do progress patrol, device workout report, or internal background/inbox task.
func (t Task) OwnerSubscribed() bool {
	if t.PageID != "" || t.TodoID != "" || t.WorkoutID != "" || t.Internal {
		return false
	}
	return t.CreatedBy != "device"
}

// OwnerRunConversation reports whether session is the own run conversation (RunSessionID, on a machine onMachine
// accepts) of saved task id, and that task is an owner-subscribed one standing on its own: no source conversation, no
// wake_on, no inbox source and no space. An error is a schedule that cannot be read now (fail closed).
func (c *Component) OwnerRunConversation(ctx context.Context, id, session string, onMachine func(machine string) bool) (bool, error) {
	if id == "" || session == "" || onMachine == nil {
		return false, nil
	}
	sc, err := c.LockedSchedule(ctx)
	if err != nil {
		return false, err
	}
	defer sc.Mu.Unlock()
	i := sc.IndexLocked(id)
	if i < 0 {
		return false, nil
	}
	t := sc.Tasks[i]
	return t.RunSessionID == session && onMachine(t.RunMachineID) && t.OwnerSubscribed() &&
		t.SessionID == "" && t.WakeOn == nil && t.InboxSource == "" && t.Space == "", nil
}
