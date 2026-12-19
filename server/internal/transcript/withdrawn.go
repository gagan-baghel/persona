package transcript

import (
	"fmt"
	"hash/crc32"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A message Claude Code took back (#24231, docs/protocol/protocol.md "Withdrawn messages"). Esc on a turn Claude has not
// answered yet makes it take the turn back: the message's user line stays in the file with nothing under it but its own
// attachments (no reply, no "[Request interrupted by user]", no turn_duration), and its words go back into Claude's input
// box. The model never has it: the next message is written beside it (the same parent), not under it.
//
// The file alone says so once that next message is there: a message of the user's with nothing under it and a later one
// beside it was taken back (branchTree.add). Before that, only the terminal says it (the words back in the input box),
// so the node, which reads both, tells the file (File.Withdraw). Either way the message's items stay (history, search)
// and carry proto.Item.Withdrawn, and the history token counts the withdrawn messages (".w<n>"): a client that already
// has the items reads them again. A message Claude goes on from after all (a reply, a notice or a message under it) is
// not withdrawn: the mark is taken back by itself, as a manual rewind's is.
//
// This is not #3036's "Esc before any reply, then send again" kept as an interrupted turn: that was the same two
// siblings, kept because hiding the first made the token move and cut it from the chat. It is kept here too, as items;
// it is only marked.

// bare says nothing but non-message lines (attachments) grew from a line: no reply, no user line, no system line, no
// turn end.
func (t *branchTree) bare(uuid string) bool {
	for _, u := range t.subtree(uuid) {
		if u == uuid {
			continue
		}
		if t.replies[u] || t.users[u] || t.systems[u] || t.ends[u] || t.compact[u] || t.prompts[u] {
			return false
		}
	}
	return true
}

// takenBack says the message prev was taken back, as r is written: nothing but its attachments grew from it, and
// every line written between the two grew from it (r is the line just added). A file whose lines do not say where
// they hang (no parentUuid at all) has lines between them that did not grow from it: no verdict.
func (t *branchTree) takenBack(prev string) bool {
	if !t.prompts[prev] || !t.bare(prev) {
		return false
	}
	for i := len(t.recs) - 2; i >= 0; i-- {
		u := t.recs[i].uuid
		if u == prev {
			return true
		}
		if !t.under(u, prev) {
			return false
		}
	}
	return false
}

// withdraw marks a message withdrawn; flips gets it when that is news.
func (t *branchTree) withdraw(uuid string) {
	if t.withdrawn == nil {
		t.withdrawn = map[string]bool{}
	}
	if !t.withdrawn[uuid] {
		t.withdrawn[uuid] = true
		t.flips = append(t.flips, uuid)
	}
}

// unwithdraw takes a mark back: Claude went on from the message after all.
func (t *branchTree) unwithdraw(uuid string) {
	if t.withdrawn[uuid] {
		delete(t.withdrawn, uuid)
		delete(t.told, uuid)
		t.flips = append(t.flips, uuid)
	}
}

// goesOnFrom takes back the mark of a withdrawn message r grew from, when r is something Claude wrote for it (a reply, a
// user line such as the interrupt notice, a system line, a turn end).
//
// The withdrawn messages r grew from are those on the way up from its parent: one walk up takes back each of them, where
// asking under(r.parent, w) for every w walked the line's whole ancestry once per withdrawn message, and allocated for
// it. On a transcript of a few GB with a dozen withdrawn messages that was most of the time it took to read the file's
// branches (#28382). The walk stops round a cycle (a corrupt file) without a seen set: Brent's cycle check has gone
// round the whole cycle by the time it notices it.
func (t *branchTree) goesOnFrom(r treeRec) {
	if len(t.withdrawn) == 0 || r.parent == "" || !(r.reply || r.user || r.system || r.turnEnd || r.compact) {
		return
	}
	left := len(t.withdrawn)
	take := func(u string) bool {
		if t.withdrawn[u] {
			t.unwithdraw(u)
			left--
		}
		return left == 0
	}
	if take(r.parent) {
		return
	}
	tortoise, power, lam := r.parent, 1, 1
	for u := t.up[r.parent]; u != "" && u != tortoise; u = t.up[u] {
		if take(u) {
			return
		}
		if lam == power {
			tortoise, power, lam = u, power*2, 0
		}
		lam++
	}
}

// withdrawnToken is the part of the history token for the withdrawn messages: the latest of them in the file, as a
// short hash of its line. It moves whenever a message is marked or a mark is taken back, which is when items a client
// already holds change. It names the latest one rather than counting them all, so a read that starts from the file's
// end (window.go), which does not know the older ones yet, gives the same token as a whole read.
func (t *branchTree) withdrawnToken() string {
	if t == nil || len(t.withdrawn) == 0 {
		return ""
	}
	latest, at := "", -1
	for u := range t.withdrawn {
		if i, ok := t.index[u]; ok && i > at {
			latest, at = u, i
		}
	}
	if latest == "" {
		return ""
	}
	return fmt.Sprintf(".w%08x", crc32.ChecksumIEEE([]byte(latest)))
}

// flagWithdrawn sets Withdrawn on the items of the lines whose mark changed (uuids), as the tree has them now.
func (t *branchTree) flagWithdrawn(items []proto.Item, uuids []string) {
	if len(uuids) == 0 || len(items) == 0 {
		return
	}
	changed := setOf(uuids)
	for i := range items {
		if u := uuidOf(items[i].ID); changed[u] {
			items[i].Withdrawn = t.withdrawn[u]
		}
	}
}

// drainFlips sets Withdrawn on the item slices for every line whose mark changed since the last drain.
func (t *branchTree) drainFlips(slices ...[]proto.Item) {
	if len(t.flips) == 0 {
		return
	}
	for _, s := range slices {
		t.flagWithdrawn(s, t.flips)
	}
	t.flips = nil
}

// syncWithdrawn sets Withdrawn on every item in items to match the tree's current withdrawn set.
func (t *branchTree) syncWithdrawn(items []proto.Item) {
	if t == nil || len(items) == 0 {
		return
	}
	if len(t.withdrawn) == 0 {
		for i := range items {
			items[i].Withdrawn = false
		}
		return
	}
	for i := range items {
		items[i].Withdrawn = t.withdrawn[uuidOf(items[i].ID)]
	}
}

// Unanswered is the newest message of the user's when nothing but its own attachments was written since: its line
// (uuid), its words as an item shows them, and the line's time. That is what a turn Claude Code took back leaves, and
// also what a turn just started looks like: only the terminal tells the two apart (node/withdrawn.go). False when the
// newest message was answered, withdrawn already, on an abandoned branch, or something was written since that did not
// grow from it.
func (f *File) Unanswered() (uuid, text string, at time.Time, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tree
	if t == nil || len(t.recs) == 0 {
		return "", "", time.Time{}, false
	}
	last := t.recs[len(t.recs)-1].uuid
	for i := len(t.recs) - 1; i >= 0; i-- {
		r := t.recs[i]
		if !r.prompt {
			continue
		}
		if t.hidden[r.uuid] || t.withdrawn[r.uuid] || !t.under(last, r.uuid) || !t.bare(r.uuid) {
			return "", "", time.Time{}, false
		}
		for _, it := range f.items {
			if userMessage(it) && uuidOf(it.ID) == r.uuid {
				text = it.Text
				break
			}
		}
		return r.uuid, text, r.ts, true
	}
	return "", "", time.Time{}, false
}

// Withdraw is told by the node that Claude Code took back the message on the line uuid: the terminal shows its words
// back in the input box with Claude at rest (node/withdrawn.go). It holds only while the file says the same: the
// message is the newest, nothing but its attachments grew from it, nothing was written elsewhere since. It says
// whether it marked it, and where the transcript stands (the token has changed: clients read the items again). The
// mark survives a rebuild of the tree, and is taken back by itself when Claude goes on from the message after all.
func (f *File) Withdraw(uuid string) (Span, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tree
	if t == nil || uuid == "" || len(t.recs) == 0 || !t.prompts[uuid] || t.hidden[uuid] || t.withdrawn[uuid] {
		return Span{}, false
	}
	if !t.under(t.recs[len(t.recs)-1].uuid, uuid) || !t.bare(uuid) {
		return Span{}, false
	}
	if t.told == nil {
		t.told = map[string]bool{}
	}
	t.told[uuid] = true
	t.withdraw(uuid)
	t.drainFlips(f.items)
	return Span{History: f.history(), From: f.lines, To: f.lines}, true
}

// IsWithdrawn says the message on the line uuid is marked withdrawn.
func (f *File) IsWithdrawn(uuid string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tree != nil && f.tree.withdrawn[uuid]
}
