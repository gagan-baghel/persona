package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/inboxage"
	"github.com/nwverse/persona/server/internal/assistant/inboxfollow/inboxfollowadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Following a matter up (docs/assistant/inbox.md "Following up"): an item stays one matter for as long as it goes on.
// It says where it happens (InboxItem.Where), who wrote its title (TitleBy), what it waits on and when to look at it
// again (Follow), and, as listed, its state as a key (Now) that every app puts in words from the same table
// (spec/fixtures/inbox/now.json).

// Who wrote an item's title and summary (InboxItem.TitleBy).
const (
	TitleByModel     = "model"     // the grouping model
	TitleByRules     = "rules"     // the connector's fallback grouping
	TitleByAssistant = "assistant" // the processing conversation
	TitleByUser      = "user"      // the user
	TitleByMerged    = "merged"    // the model, for rows the user merged (inbox_merge_title.go): grouping leaves it alone
)

// InboxFollow is the wire shape kept in assistantwire.
type InboxFollow = assistantwire.InboxFollow

// State keys (InboxItem.Now). The apps put each in words; "" (an older hub) leaves them on their own state words.
const (
	NowConfirmReply   = "confirm_reply"   // a reply suggestion waits for the user
	NowConfirmAgent   = "confirm_agent"   // an Agent suggestion waits for the user to start it
	NowConfirmHandoff = "confirm_handoff" // a handoff suggestion waits for the user to hand off to an existing conversation (#13562)
	NowConfirmTodo    = "confirm_todo"    // a to-do suggestion waits for the user to add it (#6480)
	NowDecide         = "decide"          // a suggestion handed back: the user decides
	NowQueued         = "queued"          // queued for the AI
	NowLooking        = "looking"         // the AI is looking
	NowAgentWorking   = "agent_working"   // an Agent it started is working
	NowWaiting        = "waiting"         // waiting on the other side (Follow says on whom, when to look again, the next step)
	NowFollowUpAsk    = "follow_up_ask"   // looked at again three times with nothing new: back to the user
	NowCheckDue       = "check_due"       // the time to look again came while the AI twin was off: back to the user
	NowFailed         = "failed"          // the AI could not finish (Handling.Error says why)
	NowNeedsYou       = "needs_you"       // needs the user, nothing prepared
	NowFYI            = "fyi"             // worth knowing
	NowFolded         = "folded"          // folded
	NowDoneReplied    = "done_replied"    // done: the user replied
	NowDoneManager    = "done_manager"    // done: the AI looked, nothing to do
	NowDoneUser       = "done_user"       // done: the user marked it done
	NowDoneRead       = "done_read"       // done: read elsewhere
	NowDoneDismissed  = "done_dismissed"  // done: the user dismissed it
	NowDoneMuted      = "done_muted"      // done: muted (done_by read; the newest done entry has By "muted")
	NowDoneSuperseded = "done_superseded" // done: a newer item took its place
	NowDoneAgedOut    = "done_aged_out"   // done: folded noise aged out
)

// inboxFollowUpAskChecks is how many consecutive looks with nothing new send the matter back to the user.
const inboxFollowUpAskChecks = 3

// nowKey is the item's state key, from the item alone (no clock, no settings: the list memo holds,
// inbox_list_memo.go). An unknown done_by has no mapped key: leave Now empty so the apps keep their own done words.
func (it *InboxItem) nowKey() string {
	var st inboxfollowadapt.NowState
	if !it.open() {
		latestDoneBy := ""
		if it.DoneBy == "read" {
			for i := len(it.Chain) - 1; i >= 0; i-- {
				if it.Chain[i].Kind == ChainDone {
					latestDoneBy = it.Chain[i].By
					break
				}
			}
		}
		st.Done(it.DoneBy, latestDoneBy, inboxage.Reason)
		return st.Record().NowKey
	}
	st.Open(it.Tier)
	if g := currentSuggestion(it); g != nil {
		st.Suggestion(g.Kind, g.Handback)
	}
	if h := it.Handling; h != nil {
		agentState, sid := "", ""
		if it.Agent != nil {
			agentState, sid = it.Agent.State, it.Agent.SessionID
		}
		st.Handling(h.State, agentState, sid)
	}
	if f := it.Follow; f != nil {
		st.Follow(f.Checks, f.Due)
	}
	return st.Record().NowKey
}
