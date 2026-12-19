package screen

import (
	"strings"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// Claude Code's dialog for a message another session sent that it holds for approval at the computer (#25941; its
// strings read from the 2.1.337 bundle): a box titled heldTitle that says who sent it and why it was held, then the
// message under heldBody, then a list without numbers, Deny first, Deliver second, and on some sessions choices to
// always deliver after them, with "ctrl+x a to always deliver ›" under the list. The cursor moves with the arrows.
const (
	heldTitle   = "Held message from another session"
	heldBody    = "Message body (this is what will be delivered):"
	heldDeny    = "Deny — drop it and tell the sender it was declined"
	heldDeliver = "Deliver this message to Claude"
)

// heldCauses are the dialog's reasons, as it words them, by what they say.
var heldCauses = []struct {
	words string
	cause dialogwire.HeldCause
}{
	{"did not attest its permission mode", dialogwire.HeldNoMode},
	{"permission mode class doesn't match", dialogwire.HeldMismatch},
	{`"crossSessionInbound"`, dialogwire.HeldSetting},
}

// HeldDialog reports whether the bottom of plain shows Claude Code's held-message dialog.
func HeldDialog(plain string) bool {
	return heldMessage(dialogLines(plain)) != nil
}

// heldMessage reads the held-message dialog at the bottom of lines, nil when there is none. Its options are only Deny
// and Deliver, keyed "1" and "2" as Claude Code lists them; the choices to always deliver are never offered. Their keys
// are worked out only when the cursor is on one of the two and they are on adjacent rows: anything else (a cursor on an
// always-deliver row, a label wrapped onto two rows) leaves them without keys and Held without option keys, so nothing
// can be pressed from a card. Question is who sent it, Detail the message as the screen shows it, both in Rev: another
// message held next is another card.
func heldMessage(lines []string) *Dialog {
	clean := make([]string, len(lines))
	for i, l := range lines {
		clean[i] = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│┃"))
	}
	title := -1
	for i := len(clean) - 1; i >= max(0, len(clean)-DialogPaneLines); i-- {
		if strings.Contains(clean[i], heldTitle) {
			title = i
			break
		}
	}
	if title < 0 {
		return nil
	}
	deny, deliver, cursor := -1, -1, -1
	for i := title + 1; i < len(clean); i++ {
		row, picked := strings.CutPrefix(clean[i], "❯")
		row = strings.TrimSpace(row)
		switch {
		case deny < 0 && strings.HasPrefix(heldDeny, row) && strings.HasPrefix(row, "Deny"):
			deny = i
		case deny >= 0 && deliver < 0 && strings.HasPrefix(heldDeliver, row) && strings.HasPrefix(row, "Deliver"):
			deliver = i
		default:
			if picked && deny >= 0 && cursor < 0 {
				cursor = i // on another choice: an always-deliver row
			}
			continue
		}
		if picked {
			cursor = i
		}
	}
	if deny < 0 || deliver < 0 {
		return nil
	}
	d := &Dialog{Held: &dialogwire.Held{}}
	var who, why, body []string
	part := &who
	for i := title + 1; i < deny; i++ {
		switch r := clean[i]; {
		case r == heldBody:
			part = &body
		case part == &who && r == "" && strings.Join(who, "") != "":
			part = &why
		case part != &body && heldCause(r) != "":
			d.Held.Cause = heldCause(r)
			why = append(why, r)
			part = &why
		default:
			*part = append(*part, r)
		}
	}
	d.Question = strings.Join(strings.Fields(strings.Join(who, " ")), " ")
	d.Detail = strings.TrimSpace(strings.Join(body, "\n"))
	d.Options = []Option{{Key: "1", Label: heldDeny}, {Key: "2", Label: heldDeliver}}
	if adjacent := deliver == deny+1; adjacent && (cursor == deny || cursor == deliver) {
		down := map[bool][]string{true: {"enter"}, false: {"down", "enter"}}
		up := map[bool][]string{true: {"enter"}, false: {"up", "enter"}}
		d.Options[0].Keys = up[cursor == deny]
		d.Options[1].Keys = down[cursor == deliver]
		d.Held.Deny, d.Held.Deliver = "1", "2"
		d.Cursor = map[bool]string{true: "1", false: "2"}[cursor == deny]
	}
	hash(d, d.Question+"\n"+strings.Join(why, " ")+"\n"+d.Detail, "")
	return d
}

// heldCause is the cause row r names, "" when it names none.
func heldCause(r string) dialogwire.HeldCause {
	for _, c := range heldCauses {
		if strings.Contains(r, c.words) {
			return c.cause
		}
	}
	return ""
}
