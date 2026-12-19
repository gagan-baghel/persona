package assistant

import "github.com/nwverse/persona/server/internal/assistant/task/taskapp"

func inboxTaskLinkEligible(it *InboxItem) bool {
	c := it.Connector
	if c == nil {
		return taskapp.InboxTaskLinkEligible(it.Source, it.Kind, "", false, nil)
	}
	return taskapp.InboxTaskLinkEligible(it.Source, it.Kind, c.Thread, c.OwnerPromise != nil, func(fn func(string, string)) {
		for _, tag := range c.Tags {
			fn(tag.Key, tag.Value)
		}
	})
}
