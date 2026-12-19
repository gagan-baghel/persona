package source

import (
	"context"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The sender of a line nothing among the sessions read proves (source.go), looked for on the disk of
// the computer it arrived on (proto.MethodSessionsSenders, #22324): an Agent that typed into another Agent's pane
// may be a session its node no longer lists, a lane closed days ago, whose transcript is still on that disk. The node
// matches the line's runs of words against the calls it keeps and answers with the sender's session, tool, target
// pane and delay, never with words. A node from before the method answers it as unknown: that computer's lines with no
// sender are unverified rather than the owner's.

const (
	ownerDiskTimeout = 3 * time.Minute
)

// ownerDiskSender is the sender a computer found for a line.
type ownerDiskSender struct {
	who, tool, pane string
	delay           time.Duration
}

// ownerDiskVerdict is what a line's computer said: its sender, or whether its disk was searched at all (and why not).
type ownerDiskVerdict struct {
	sender   *ownerDiskSender
	searched bool
	reason   string
}

// ownerDisk is what every computer asked said, by line and by computer.
type ownerDisk struct {
	senders  map[string]*ownerDiskSender
	searched map[string]bool   // the computers whose disk was searched through
	reasons  map[string]string // why one was not
}

// of is the verdict for line l.
func (d ownerDisk) of(l ownerLine) ownerDiskVerdict {
	if l.persona {
		return ownerDiskVerdict{searched: true}
	}
	reason := d.reasons[l.machine]
	if reason == "" {
		reason = "its node was not asked"
	}
	return ownerDiskVerdict{sender: d.senders[ownerLineID(l)], searched: d.searched[l.machine], reason: reason}
}

// ownerLineID names a line in a sessions.senders request.
func ownerLineID(l ownerLine) string {
	return ownerLineKey(l.machine, l.session, l.item.ID, l.item.Seq)
}

// ownerLineKey is ownerLineID from the line's parts.
func ownerLineKey(machine, session, item string, seq int) string {
	return machine + "\x00" + session + "\x00" + item + "\x00" + strconv.Itoa(seq)
}

// diskSenders asks each computer about the lines that arrived on it and that nothing read so far gives a sender, the
// computers side by side.
func (r *Reader) diskSenders(ctx context.Context, sc *ownerScan) {
	sc.disk = ownerDisk{senders: map[string]*ownerDiskSender{}, searched: map[string]bool{}, reasons: map[string]string{}}
	byMachine := map[string][]proto.SenderQuery{}
	machines := map[string]bool{}
	for i := range sc.lines {
		l := &sc.lines[i]
		if l.persona {
			continue
		}
		machines[l.machine] = true
		q, ok := l.senderQuery()
		if !ok {
			continue // not a line a sender is looked for, or too short to tell by its words
		}
		if _, ok := sc.evidence.proof(l.verdict.words, l.line()); ok {
			continue
		}
		byMachine[l.machine] = append(byMachine[l.machine], q)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for m := range machines {
		lines := byMachine[m]
		if len(lines) == 0 {
			mu.Lock()
			sc.disk.searched[m] = true // nothing to look for
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			found := map[string]*ownerDiskSender{}
			searched, reason, gaps := r.askDisk(ctx, m, lines, found)
			mu.Lock()
			defer mu.Unlock()
			maps.Copy(sc.disk.senders, found)
			sc.disk.searched[m] = searched
			if !searched {
				sc.disk.reasons[m] = reason
			}
			sc.incomplete = append(sc.incomplete, gaps...)
		})
	}
	wg.Wait()
}

// askDisk asks machine's node about lines, in requests of at most proto.SendersMaxLines, keeping the senders it names
// in found; false and why when its disk could not be searched through, with what a result says of that.
func (r *Reader) askDisk(ctx context.Context, machine string, lines []proto.SenderQuery, found map[string]*ownerDiskSender) (bool, string, []ownerGap) {
	ctx, cancel := context.WithTimeout(ctx, ownerDiskTimeout)
	defer cancel()
	for start := 0; start < len(lines); start += proto.SendersMaxLines {
		batch := lines[start:min(start+proto.SendersMaxLines, len(lines))]
		var res proto.SendersResult
		if err := r.host.Call(ctx, machine, proto.MethodSessionsSenders, proto.SendersRequest{Lines: batch}, &res); err != nil {
			if strings.Contains(err.Error(), "unknown method") {
				return false, "its node is older than the transcript search", nil
			}
			return false, "the search failed", []ownerGap{{machine: machine, text: r.machineName(ctx, machine) + ": transcript search failed: " + err.Error()}}
		}
		for _, m := range res.Senders {
			who := "a session no longer listed (" + shortID(m.Session) + ")"
			if c, ok := r.host.Session(ctx, machine, m.Session); ok {
				who = r.machineName(ctx, machine) + " / " + c.Cwd
				if t := strings.TrimSpace(c.Title); t != "" && t != "Claude Code" {
					who = r.machineName(ctx, machine) + " / " + t
				}
			}
			found[m.Key] = &ownerDiskSender{who: who, tool: m.Tool, pane: m.Pane, delay: time.Duration(m.DelayMS) * time.Millisecond}
		}
		if !res.Stats.Complete {
			return false, "its search was incomplete", []ownerGap{{machine: machine,
				text: r.machineName(ctx, machine) + ": transcript search incomplete (a transcript was skipped or is still being written); ask again shortly"}}
		}
	}
	return true, "", nil
}

// shortID is the first 8 characters of an id.
func shortID(id string) string {
	return id[:min(len(id), 8)]
}

// machineName is a computer's name as its device has it, its id when it has none.
func (r *Reader) machineName(ctx context.Context, id string) string {
	if d, ok := r.host.Device(ctx, id); ok && d.Name != "" {
		return d.Name
	}
	return id
}
