package sessioncache

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// HeldNeedsIDs are the list ids of the sessions whose pending cards are all held: held, only P1/P2 cards for push
// grading (no supervisor's among them counted either way); supervised, only cards their supervisor holds.
// When crossMachine is false (legacy client without cross_machine_hierarchy=1), cross-machine folded children stay
// listed on their own machine, so their cards are credited to their own row rather than a parent on another machine.
func HeldNeedsIDs(interactions []proto.Interaction, crossMachine bool) (held, supervised []string) {
	if len(interactions) == 0 {
		return nil, nil
	}
	type flags struct {
		hasP0      bool
		hasHeld    bool
		supervisor bool // a card its supervisor holds
		other      bool // any card that is not
	}
	byHome := map[[2]string]flags{}
	for _, ix := range interactions {
		if ix.MirrorOf != "" {
			continue
		}
		home := ix.FoldedUnder
		homeMachine := ix.FoldedUnderMachineID
		if home == "" || (!crossMachine && homeMachine != "" && homeMachine != ix.MachineID) {
			home = ix.SessionID
			homeMachine = ix.MachineID
		} else if homeMachine == "" {
			homeMachine = ix.MachineID
		}
		if home == "" {
			continue
		}
		k := [2]string{homeMachine, home}
		st := byHome[k]
		switch {
		case sessionlist.SupervisorHeldCard(ix):
			st.supervisor = true
		case ix.Delegating:
			st.other = true
		case ix.PushLevel == assistantwire.LevelP1 || ix.PushLevel == assistantwire.LevelP2:
			st.hasHeld, st.other = true, true
		default:
			st.hasP0, st.other = true, true
		}
		byHome[k] = st
	}
	for k, st := range byHome {
		switch {
		case st.supervisor && !st.other:
			supervised = append(supervised, sessionlist.ListID(k[0], k[1]))
		case st.hasHeld && !st.hasP0:
			held = append(held, sessionlist.ListID(k[0], k[1]))
		}
	}
	return held, supervised
}
