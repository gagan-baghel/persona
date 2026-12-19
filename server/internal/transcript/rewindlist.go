package transcript

import (
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// The app names a message to rewind to by its words, which of the messages with those words it is counting from the
// end, and how many of the user's messages came after it (node/rewind.go). It counts every message of the user's it
// shows; Claude Code's /rewind list leaves some of them out (#5397), and the node walks that list.
//
// What Claude Code 2.1.309 lists (its message selector): the user's lines that are not meta, a tool result, a compact
// summary, a command's output, a background task's notice or another agent's message. A local slash command such as
// /rename, which newer versions write as system lines (subtype local_command), is not a user line at all, so it is not
// listed either; the app shows it as the user's message (userText). Older versions wrote the command as a user line,
// which Claude lists, as the app counts it.

// rewindPrompt is one message of the user's as the app counts it: the lines of one transcript entry are one message.
type rewindPrompt struct {
	uuid   string
	raw    string // raw joined text
	words  string // squashed text
	listed bool   // Claude Code's /rewind lists it
}

// rewindPrompts lists the user's messages the way the apps do (web/src/lib/rewind.ts promptsOf): text and pasted
// images of the user's, not queued, one per entry. f.mu is held.
func (f *File) rewindPrompts() []rewindPrompt {
	system := map[string]bool{}
	if f.tree != nil {
		for _, r := range f.tree.recs {
			if r.system {
				system[r.uuid] = true
			}
		}
	}
	var out []rewindPrompt
	var raw []string
	for _, it := range f.items {
		if it.Role != "user" || it.Queued || !(it.Kind == proto.KindText || (it.Kind == proto.KindImage && it.ToolUseID == "")) {
			continue
		}
		uuid := uuidOf(it.ID)
		if n := len(out); n > 0 && out[n-1].uuid == uuid {
			if it.Kind == proto.KindText && it.Text != "" {
				if raw[n-1] != "" {
					raw[n-1] += "\n"
				}
				raw[n-1] += it.Text
			}
			continue
		}
		text := ""
		if it.Kind == proto.KindText {
			text = it.Text
		}
		// A message Claude took back (withdrawn.go) is not in its conversation, nor in its /rewind list (2.1.337).
		out = append(out, rewindPrompt{uuid: uuid, listed: !system[uuid] && it.From == "" && !it.Wake && !it.Withdrawn})
		raw = append(raw, text)
	}
	for i := range out {
		out[i].raw = raw[i]
		out[i].words = squash(raw[i])
	}
	return out
}

// ResolveRewindItem resolves a transcript item ID into the raw prompt text, app-style reverse occurrence,
// prompts_after count, and canonical line UUID for terminal Claude /rewind.
// When found is true and listed is false, the item exists in the active transcript but is not selectable
// in Claude Code's /rewind list (assistant reply, local slash command, withdrawn/peer/wake, or image-only).
func (f *File) ResolveRewindItem(targetItemID string) (prompt string, occurrence, promptsAfter int, targetUUID string, listed, found bool) {
	wantUUID := uuidOf(strings.TrimSpace(targetItemID))
	if wantUUID == "" {
		return "", 0, 0, "", false, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.base > 0 {
		if f.loadOlder() == 0 {
			break
		}
	}
	all := f.rewindPrompts()
	at := -1
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].uuid == wantUUID {
			at = i
			break
		}
	}
	if at < 0 {
		for _, it := range f.items {
			if uuidOf(it.ID) == wantUUID {
				return "", 0, 0, "", false, true
			}
		}
		return "", 0, 0, "", false, false
	}
	if !all[at].listed || all[at].words == "" {
		return "", 0, 0, all[at].uuid, false, true
	}
	occurrence = 1
	for _, p := range all[at+1:] {
		if p.words == all[at].words {
			occurrence++
		}
	}
	return all[at].raw, occurrence, len(all) - 1 - at, all[at].uuid, true, true
}

// AsListed turns where the app says a message sits (the occurrence-th with these words counting from the end, after
// messages after it) into where it sits in Claude Code's /rewind list. ok is false when the transcript does not have
// the message there, or the message is not one Claude lists: the node then goes by the app's numbers and its check of
// the screen decides.
func (f *File) AsListed(prompt string, occurrence, after int) (listedOccurrence, listedAfter int, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := squash(prompt)
	if want == "" || occurrence < 1 || after < 0 {
		return 0, 0, false
	}
	for f.base > 0 {
		if f.loadOlder() == 0 {
			break
		}
	}
	all := f.rewindPrompts()
	at, seen := -1, 0
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].words != want {
			continue
		}
		if seen++; seen == occurrence {
			at = i
			break
		}
	}
	if at < 0 || len(all)-1-at != after || !all[at].listed {
		return 0, 0, false
	}
	listedOccurrence = 1
	for _, p := range all[at+1:] {
		if !p.listed {
			continue
		}
		listedAfter++
		if p.words == want {
			listedOccurrence++
		}
	}
	return listedOccurrence, listedAfter, true
}
