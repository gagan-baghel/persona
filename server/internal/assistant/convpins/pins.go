//persona:layer application
package convpins

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const Limit = 50

func Normalize(pins []assistantwire.ConversationPin, main, background string, valid func(string) bool) []assistantwire.ConversationPin {
	if len(pins) == 0 {
		return nil
	}
	excluded := map[string]bool{main: true, background: true}
	var result []assistantwire.ConversationPin
	for _, pin := range pins {
		id := strings.TrimSpace(string(pin.ConversationID))
		machine := strings.TrimSpace(string(pin.MachineID))
		if excluded[id] || !valid(id) || machine == "" {
			continue
		}
		excluded[id] = true
		result = append(result, assistantwire.ConversationPin{ConversationID: wireids.ConversationID(id), MachineID: wireids.MachineID(machine)})
	}
	return result
}

func contains(pins []assistantwire.ConversationPin, id string) bool {
	return slices.ContainsFunc(pins, func(pin assistantwire.ConversationPin) bool { return string(pin.ConversationID) == id })
}

func DropPin(pins *[]assistantwire.ConversationPin, id string) bool {
	prev := *pins
	remove := func(pin assistantwire.ConversationPin) bool { return string(pin.ConversationID) == id }
	if !slices.ContainsFunc(prev, remove) {
		return false
	}
	*pins = slices.DeleteFunc(slices.Clone(prev), remove)
	return true
}

func End(leaders *[]string, id string) bool {
	if !slices.Contains(*leaders, id) {
		return false
	}
	*leaders = slices.DeleteFunc(slices.Clone(*leaders), func(leader string) bool { return leader == id })
	return true
}

// Replace atomically swaps oldID with newID in-place in leaders so the direction keeps its exact slot
// without ever leaving the active leaders list empty or briefly dropping oldID before newID is added.
func Replace(leaders *[]string, oldID, newID string) error {
	if oldID == "" || newID == "" || oldID == newID {
		return ErrRole
	}
	idx := slices.Index(*leaders, oldID)
	if idx < 0 {
		return ErrStale
	}
	if slices.Contains(*leaders, newID) {
		return ErrRole
	}
	next := slices.Clone(*leaders)
	next[idx] = newID
	*leaders = next
	return nil
}
