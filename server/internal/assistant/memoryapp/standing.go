package memoryapp

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// StandingOnly never edits the shared pool, which also serves dynamic recall.
func StandingOnly(entries []Entry) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.IsStanding() {
			out = append(out, e)
		}
	}
	return out
}

func standingLine(e proto.AssistantEntry) string {
	return "[" + strings.TrimPrefix(string(e.ID), ExtensionEntryIDPrefix) + "] " + textfmt.OneLine(prompts.ContextBody(e.Text))
}

// Standing charges the localized heading and stable row IDs before delivery
// accounting. Skipped rows remain available to dynamic recall.
func Standing(entries []proto.AssistantEntry, lang string, limit int) (string, []proto.AssistantEntry) {
	d := prompts.StandingMemory{Language: lang, Entries: []prompts.MemoryEntry{{Text: "x"}}}
	left := limit - len(prompts.RenderStandingMemory(d)) + len("x") + len("\n  - ")
	var kept []proto.AssistantEntry
	for i := len(entries) - 1; i >= 0; i-- {
		cost := len(standingLine(entries[i])) + len("\n  - ")
		if cost <= left {
			kept = append(kept, entries[i])
			left -= cost
		}
	}
	slices.Reverse(kept)
	d.Entries = nil
	for _, e := range kept {
		d.Entries = append(d.Entries, prompts.MemoryEntry{Text: standingLine(e)})
	}
	return prompts.RenderStandingMemory(d), kept
}

// Pins remembers the selected text and order, never authorization. Each turn
// must still find an active entry from the same source under current policy.
type Pins struct {
	mu       sync.Mutex
	sessions map[[2]string]*Version
	order    [][2]string
}
type pinned struct {
	id, source, text, domain string
	unverified               bool
}

func (p *Pins) Reset(machine, session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := [2]string{machine, session}
	delete(p.sessions, key)
	if i := slices.Index(p.order, key); i >= 0 {
		p.order = slices.Delete(p.order, i, i+1)
	}
}

// Version is an immutable checkpoint identity. Concurrent opening turns
// publish one selection. A late result can only publish to its original version.
type Version struct {
	checkpoint string
	rows       atomic.Pointer[[]pinned]
}

// Open reuses the current version on ordinary turns and recovery retries.
func (p *Pins) Open(machine, session, checkpoint string) *Version {
	if session == "" {
		return &Version{}
	}
	key := [2]string{machine, session}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions == nil {
		p.sessions = map[[2]string]*Version{}
	}
	if v := p.sessions[key]; v != nil {
		// A busy conversation can outlive many short-lived sessions.
		i := slices.Index(p.order, key)
		copy(p.order[i:], p.order[i+1:])
		p.order[len(p.order)-1] = key
		if checkpoint == "" || v.checkpoint == checkpoint {
			return v
		}
	} else {
		if len(p.order) >= 1024 {
			delete(p.sessions, p.order[0])
			p.order = p.order[1:]
		}
		p.order = append(p.order, key)
	}
	v := &Version{checkpoint: checkpoint}
	p.sessions[key] = v
	return v
}

// Select applies a previously pinned version to current records. Scope,
// attribution and expiry are deliberately taken from the current record.
func (v *Version) Select(entries []Entry) []Entry {
	rows := v.rows.Load()
	if rows == nil {
		return entries
	}
	version := *rows
	wanted := make(map[string]int, len(version))
	for i, v := range version {
		wanted[v.id] = i
	}
	current := make([]Entry, len(version))
	for _, e := range entries {
		if i, ok := wanted[e.record.ID]; ok {
			current[i] = e
		}
	}
	var out []Entry
	for i, v := range version {
		if e := current[i]; e.record.ID != "" && e.source == v.source && e.domain() == v.domain {
			if v.unverified {
				no := false
				e.record.SpeakerVerified = &no
			}
			e.record.Text, e.record.Standing = v.text, true
			out = append(out, e)
		}
	}
	return out
}

func (version *Version) Remember(entries []Entry, selected []proto.AssistantEntry) {
	if len(entries) == 0 || version.rows.Load() != nil {
		return
	}
	chosen := map[string]bool{}
	for _, e := range selected {
		chosen[strings.TrimPrefix(string(e.ID), ExtensionEntryIDPrefix)] = true
	}
	var v []pinned
	for _, e := range entries {
		if chosen[e.record.ID] {
			v = append(v, pinned{id: e.record.ID, source: e.source, text: e.record.Text, domain: e.domain(), unverified: e.record.SpeakerVerified != nil && !*e.record.SpeakerVerified})
		}
	}
	version.rows.CompareAndSwap(nil, &v)
}
