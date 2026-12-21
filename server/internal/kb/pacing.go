package kb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Rewrite pacing (docs/assistant/knowledge.md, "Rewrite pacing"): how often the background steps may rewrite what the
// knowledge base keeps. Each step had only a trigger: a chat was compressed after ten quiet minutes, a project rewritten
// at the next scan after any news, a project distilled after eight lines or half an hour, a topic merged as soon as it
// had one candidate. One busy chat ran the chain end to end several times an hour (an owner's hub rewrote 81 chat, 85
// project and 57 topic summaries in a day). Each step now also waits its own time since it last wrote, so news that
// arrives meanwhile is folded into one later rewrite instead of one rewrite each. Nothing is dropped: the marks that
// say what is out of date (a chat's pending count, a project's dirty flag, a topic's candidates) stay set and persisted
// until the step runs, and the wait always ends.

// PacingSettingKey is the settings document that sets the pacing (the assistant's persona_settings, Postgres).
const PacingSettingKey = "assistant.kb_rewrite_pacing"

// The defaults, and why:
//   - a chat at most every 3 hours while fewer than 50 messages wait: a chat's summary is read as context, not as a live
//     feed (its messages are), and 50 lines is where the old rule already compressed at once;
//   - a project at most every 4 hours: its timeline gets every line at once; the summary is the slow view;
//   - a project's knowledge points distilled at most every 6 hours: the points are durable knowledge, not news;
//   - a topic merged once 20 candidates wait (half of one merge call's 40) or the oldest has waited 12 hours.
const (
	defaultChatEvery    = 3 * time.Hour
	defaultChatLines    = compressBatch
	defaultProjectEvery = 4 * time.Hour
	defaultDistillEvery = 6 * time.Hour
	defaultMergeBatch   = 20
	defaultMergeWait    = 12 * time.Hour

	// pacingMaxWait bounds every wait, so a setting cannot hold work back for longer than a week.
	pacingMaxWait  = 7 * 24 * time.Hour
	pacingMaxLines = 1000
)

// Pacing is the rewrite pacing in force. The zero Pacing waits for nothing (every wait 0, a chat due at 50 messages, a
// topic at one candidate): the steps run as they did before pacing. DefaultPacing is the shipped one. Built by
// DefaultPacing and ParsePacing only.
type Pacing struct {
	chatEvery    time.Duration // least time between two compressions of a chat while fewer than chatLines wait
	chatLines    int           // messages that make a chat due at once, however recently it was compressed
	projectEvery time.Duration // least time between two rewrites of a project's summary
	distillEvery time.Duration // least time between two distill passes over a project's timeline
	mergeBatch   int           // candidates a topic waits for before its merge
	mergeWait    time.Duration // longest the oldest of fewer candidates waits
}

// DefaultPacing is the pacing when the settings document sets nothing.
func DefaultPacing() Pacing {
	return Pacing{chatEvery: defaultChatEvery, chatLines: defaultChatLines, projectEvery: defaultProjectEvery,
		distillEvery: defaultDistillEvery, mergeBatch: defaultMergeBatch, mergeWait: defaultMergeWait}
}

// pacingDoc is the settings document: durations as Go durations ("3h", "90m", "0s" for no wait), counts as numbers.
// A field left out keeps its default.
type pacingDoc struct {
	ChatMinInterval *string `json:"chat_min_interval,omitempty"`
	ChatMinLines    *int    `json:"chat_min_lines,omitempty"`
	ProjectCooldown *string `json:"project_cooldown,omitempty"`
	DistillCooldown *string `json:"distill_cooldown,omitempty"`
	MergeBatch      *int    `json:"merge_batch,omitempty"`
	MergeWait       *string `json:"merge_wait,omitempty"`
}

// ParsePacing reads the settings document over the defaults. An empty document, or null, is DefaultPacing; an unknown
// field, text after the object, a duration that does not parse or is out of 0..168h, or a count out of range is an error.
func ParsePacing(raw []byte) (Pacing, error) {
	p := DefaultPacing()
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return p, nil
	}
	var doc pacingDoc
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&doc)
	if err == nil && dec.Decode(new(json.RawMessage)) != io.EOF {
		err = errors.New("text after the object")
	}
	if err != nil {
		return Pacing{}, fmt.Errorf("%s must be one JSON object of chat_min_interval, chat_min_lines, project_cooldown, distill_cooldown, merge_batch and merge_wait: %v", PacingSettingKey, err)
	}
	for _, d := range []struct {
		name string
		in   *string
		out  *time.Duration
	}{
		{"chat_min_interval", doc.ChatMinInterval, &p.chatEvery},
		{"project_cooldown", doc.ProjectCooldown, &p.projectEvery},
		{"distill_cooldown", doc.DistillCooldown, &p.distillEvery},
		{"merge_wait", doc.MergeWait, &p.mergeWait},
	} {
		if d.in == nil {
			continue
		}
		v, err := time.ParseDuration(*d.in)
		if err != nil || v < 0 || v > pacingMaxWait {
			return Pacing{}, fmt.Errorf("%s.%s must be a duration from 0s to 168h, such as 3h or 90m (got %q)", PacingSettingKey, d.name, *d.in)
		}
		*d.out = v
	}
	if n := doc.ChatMinLines; n != nil {
		if *n < 1 || *n > pacingMaxLines {
			return Pacing{}, fmt.Errorf("%s.chat_min_lines must be 1 to %d (got %d)", PacingSettingKey, pacingMaxLines, *n)
		}
		p.chatLines = *n
	}
	if n := doc.MergeBatch; n != nil {
		if *n < 1 || *n > mergeBatch {
			return Pacing{}, fmt.Errorf("%s.merge_batch must be 1 to %d (got %d)", PacingSettingKey, mergeBatch, *n)
		}
		p.mergeBatch = *n
	}
	return p, nil
}

// MarshalJSON writes the pacing as the settings document with every field filled in.
func (p Pacing) MarshalJSON() ([]byte, error) {
	str := func(d time.Duration) *string { s := d.String(); return &s }
	n := func(v int) *int { return &v }
	return json.Marshal(pacingDoc{ChatMinInterval: str(p.chatEvery), ChatMinLines: n(p.lines()),
		ProjectCooldown: str(p.projectEvery), DistillCooldown: str(p.distillEvery), MergeBatch: n(max(p.mergeBatch, 1)),
		MergeWait: str(p.mergeWait)})
}

// pacing is the pacing in force: Pacing's, else the zero Pacing (no waits). The knowledge base the hub runs always sets
// Pacing (assistant/knowledge/kb_pacing.go); an engine without it (a tool, a test that runs a step once) runs the steps
// as they ran before pacing.
func (e *Engine) pacing() Pacing {
	if e.Pacing != nil {
		return e.Pacing()
	}
	return Pacing{}
}

// waited reports whether every has passed since last at now. A zero last (never) has waited, and so has one after now
// (the clock went back): a wait never holds work for longer than every.
func waited(last, now time.Time, every time.Duration) bool {
	return last.IsZero() || every <= 0 || last.After(now) || now.Sub(last) >= every
}

// lines is how many new messages make a chat due at once (chat_min_lines; compressBatch when unset).
func (p Pacing) lines() int { return or(p.chatLines, compressBatch) }

// chatDue reports whether a chat with pending messages that is otherwise due (quiet, or never compressed) may be
// compressed at now: enough messages wait, or its last compression is chatEvery ago.
func (p Pacing) chatDue(c *Chat, now time.Time) bool {
	return c.Pending >= p.lines() || waited(c.CompressedAt, now, p.chatEvery)
}

// projectDue reports whether a dirty project may be rewritten at now: asked for by hand, or its last rewrite is
// projectEvery ago. The marks a project gets while it waits are one rewrite at the end of the wait.
func (p Pacing) projectDue(pr *Project, now time.Time) bool {
	return pr.RefreshAsked || waited(pr.RewrittenAt, now, p.projectEvery)
}

// distillDue reports whether a project whose timeline has new lines may be distilled at now. A pass that stopped short
// of the timeline's end (mark.Size unset: the call's input was full) goes on at once: that is one pass over lines that
// were already waiting, not a new one.
func (p Pacing) distillDue(mark topicMark, now time.Time) bool {
	return mark.Size == 0 || waited(mark.At, now, p.distillEvery)
}

// mergeDue reports whether a topic with candidates may be merged at now: mergeBatch of them wait, the oldest has waited
// mergeWait, or the topic does not say when its candidates came (written before pacing: merged as before).
func (p Pacing) mergeDue(t *Topic, now time.Time) bool {
	return t.Waiting >= max(p.mergeBatch, 1) || t.WaitingSince.IsZero() || waited(t.WaitingSince, now, p.mergeWait)
}

// dropPending takes n removed messages off c's pending count, and the pacing's state with it: the count a lost race
// left (CompressRaced) stays within what is pending, and a chat with nothing pending left has no backlog to go on with.
// A stale count would make the chat's next message due once it is quiet, ahead of chat_min_interval.
func (c *Chat) dropPending(n int) {
	c.Pending = max(0, c.Pending-n)
	c.CompressRaced = min(c.CompressRaced, c.Pending)
	if c.Pending == 0 {
		c.CompressMore, c.CompressUntil = false, time.Time{}
	}
}

// ErrNotOwner refuses a rewrite now (UserUpdate.Refresh) asked for by someone other than the owner or the assistant
// (UserUpdate.NotOwner): it would skip the cooldown.
var ErrNotOwner = errors.New("only the owner can ask for a summary to be rewritten now")

// askRewrite marks p for a rewrite at the next round, past the cooldown: the owner (or the assistant on their behalf)
// asked for it, or changed the project in a way its summary must follow at once (forgetting a source, merging and
// unmerging by hand). A reference-only project has no summary to rewrite, so it is only marked dirty as before.
func (p *Project) askRewrite() {
	p.markDirty()
	if !p.referenceOnly() {
		p.RefreshAsked, p.raised.refresh = true, true
	}
}

// changed marks p after a change by hand (a merge, an unmerge): asked for by the owner, its rewrite comes at the next
// round (askRewrite); made by someone else (an extension), once its cooldown is over (markDirty).
func (p *Project) changed(ask bool) {
	if ask {
		p.askRewrite()
	} else {
		p.markDirty()
	}
}

// markDirty marks p for a rewrite once its cooldown is over: it has news its summary does not reflect yet. A writer
// marks it this way rather than setting Dirty, so the mark it raises is told from the one its copy was read with
// (putEntity): a copy read before a rewrite keeps its own news, not the news that rewrite already took in.
func (p *Project) markDirty() {
	p.Dirty, p.raised.dirty = true, true
}
