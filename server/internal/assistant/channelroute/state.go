package channelroute

import "github.com/nwverse/persona/server/internal/channel"

// RestoreRuns keeps runs started while the stored state was unreadable.
func RestoreRuns(stored, live []*channel.Run) ([]*channel.Run, int) {
	return keepLive(stored, live, func(run *channel.Run) string { return run.ID })
}

// RestoreAsks keeps asks started while the stored state was unreadable.
func RestoreAsks(stored, live []*channel.Ask) ([]*channel.Ask, int) {
	return keepLive(stored, live, func(ask *channel.Ask) string { return ask.ID })
}

// keepLive replaces a saved item with the live item of the same ID and appends any other live items.
func keepLive[T any](stored, live []*T, id func(*T) string) ([]*T, int) {
	if len(live) == 0 {
		return stored, 0
	}
	at := make(map[string]int, len(stored))
	for i, item := range stored {
		at[id(item)] = i
	}
	for _, item := range live {
		if i, ok := at[id(item)]; ok {
			stored[i] = item
		} else {
			at[id(item)] = len(stored)
			stored = append(stored, item)
		}
	}
	return stored, len(live)
}
