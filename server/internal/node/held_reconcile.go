package node

import (
	"time"
)

// reconcileHeldSends prunes stale read-only held records for one Claude session before the session.screen fallback
// projects them and before the session list grants the card-settling capability (#26490, ARK P2 on #26464;
// the #26506 ARK P2 follow-up fixes the expiry race and the per-second transcript scan I/O).
//
// Two independent lifetime signals:
//   - transcript take: a record whose first words now appear in a queue-operation / peer-origin line past the send
//     offset means Claude delivered the message (the same evidence the send confirmation uses). This is evaluated
//     even while the current status is "waiting" on an unrelated dialog, which is exactly the ARK stale-card
//     scenario (the old hold was answered, the session later blocks again). Verdicts are memoized on the
//     transcript file identity (mtime+size) so the once-per-second list rebuild only stats unchanged files;
//   - the Held-message dialog episode: the session file status "waiting" means a dialog has the keyboard and arms
//     the newest projected record; a later busy/idle/shell status after that arm means the owner answered the hold
//     on the computer (Deliver starts the turn; Deny/expire closes the modal without a transcript take line).
//
// proc is the live outside-Claude process row the list/screen path already resolved; an empty status gives no
// episode evidence. The transcript path is resolved once per call.
func (n *Node) reconcileHeldSends(id string, proc claudeProc) {
	now := time.Now()
	path := n.transcriptPath(id)
	episode := heldEpisodeFromStatus(proc.Status)
	take := func(h heldSend) bool {
		return n.heldRecordTaken(path, id, h)
	}
	n.heldSends.reconcile(id, now, take, episode)
	// Drop scan-cache entries for records the reconcile just removed (taken, episode-ended or expired).
	n.heldScans.prune(id, n.heldSends.recordKeys(id))
}
