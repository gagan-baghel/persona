package custodyadapt

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/custody"
)

// Rungs are the levels of c as the ladder of a card the asker raised, nearest first: every agent between the asker
// and its conversation (an agent that started a
// helper, Machine set) is a rung of its own, then the conversations (Machine empty: the one that dispatched the agent,
// its space's supervisor, main). The asker itself is left out, and so is a level named twice.
func Rungs(c custody.Chain, askerMachine, asker string) []Record {
	var out []Record
	for _, l := range Levels(c) {
		if l.Session == "" || l.Session == asker && (l.Machine == "" || l.Machine == askerMachine) ||
			slices.ContainsFunc(out, func(o Record) bool { return o.Machine == l.Machine && o.Session == l.Session }) {
			continue
		}
		out = append(out, l)
	}
	return out
}
