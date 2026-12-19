package pushgrade

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
)

// Where notify_user's copies to the chat channels went, for its answer (#8268). The two senders, the Feishu bot's
// and the extension channels', each say once which channels they send to, then how
// each send went; the tool waits up to NotifyCopyWait for that. Without it, a notice no device took was answered
// "the user was not alerted" although its Feishu copy had landed, and the conversation sent it again.

// NotifyCopyWait is how long notify_user waits for its copies before it answers. The first Feishu card or a channel's
// text normally lands well within it; a copy that has not by then is answered as not confirmed and goes on in the
// background (each sender has its own 30 seconds).
const NotifyCopyWait = 5 * time.Second

// CopyReport collects one notify_user call's copies. Its methods do nothing on a nil report.
type CopyReport struct {
	mu      sync.Mutex
	senders int // the senders that have not said yet where they send
	copies  []Copy
	changed chan struct{} // closed on every change, then replaced
}

func NewCopyReport(senders int) *CopyReport {
	return &CopyReport{senders: senders, copies: []Copy{}, changed: make(chan struct{})}
}

// Going records the channels a sender will send to, once per sender.
func (r *CopyReport) Going(to ...Copy) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, copy := range to {
		copy.State = CopyPending
		r.copies = append(r.copies, copy)
	}
	r.senders--
	r.changedLocked()
}

// Skipped records that the sender's module is absent, once per sender.
func (r *CopyReport) Skipped(id string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.copies = append(r.copies, Copy{Channel: id, State: CopySkipped})
	r.senders--
	r.changedLocked()
}

// Went records the first delivery result for the copy to channel id.
func (r *CopyReport) Went(id string, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.copies {
		if r.copies[i].Channel != id || r.copies[i].State != CopyPending {
			continue
		}
		r.copies[i].State = CopySent
		if err != nil {
			r.copies[i].State = CopyFailed
		}
	}
	r.changedLocked()
}

func (r *CopyReport) changedLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// Answer returns the known outcomes once all copies settle or NotifyCopyWait expires.
// It sorts the Feishu bot first, followed by the extension channels by name.
func (r *CopyReport) Answer() []Copy {
	if r == nil {
		return []Copy{}
	}
	timer := time.NewTimer(NotifyCopyWait)
	defer timer.Stop()
	for {
		r.mu.Lock()
		done := r.senders <= 0 && !slices.ContainsFunc(r.copies, func(copy Copy) bool { return copy.State == CopyPending })
		out, changed := slices.Clone(r.copies), r.changed
		r.mu.Unlock()
		if !done {
			select {
			case <-changed:
				continue
			case <-timer.C:
				r.mu.Lock()
				out = slices.Clone(r.copies)
				r.mu.Unlock()
			}
		}
		slices.SortStableFunc(out, func(first, second Copy) int {
			if (first.Channel == channel.Feishu) != (second.Channel == channel.Feishu) {
				if first.Channel == channel.Feishu {
					return -1
				}
				return 1
			}
			return cmp.Compare(first.Name, second.Name)
		})
		return out
	}
}
