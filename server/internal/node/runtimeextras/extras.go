// Package runtimewire decodes the fields a runtime adds to runtime.sessions rows for the node itself, rather than for
// the apps' session projections.
//
//persona:layer library
package runtimeextras

import (
	"encoding/json"
	"slices"
	"strings"
)

// ModeBaseline keeps the last observed mode per session for one runtime connection. It is confined to that
// connection's event loop and needs no lock.
type ModeBaseline struct {
	last map[string]string
}

// Observe records the latest observed mode and returns the previous value plus whether this is a real change into an
// unflagged mismatch. Recovery (observed equal to requested) and a known Auto-to-Full-access fallback advance the
// baseline without reporting, so a later degradation is a new transition with the right previous value.
func (b *ModeBaseline) Observe(id, requested, observed string, knownFallback bool) (previous string, report bool) {
	if b.last == nil {
		b.last = map[string]string{}
	}
	previous, seen := b.last[id]
	b.last[id] = observed
	if (seen && previous == observed) || requested == observed || knownFallback {
		return previous, false
	}
	return previous, true
}

// ObservedModes reads observed_mode from each row: the runtime's own effective mode, kept apart from the
// requested mode the node overlays on the session list. A push without the field returns nil.
func ObservedModes(params json.RawMessage) map[string]string {
	var p struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Mode      string `json:"observed_mode"`
		} `json:"sessions"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	var out map[string]string
	for _, s := range p.Sessions {
		if mode := strings.TrimSpace(s.Mode); mode != "" && s.SessionID != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[s.SessionID] = mode
		}
	}
	return out
}

// ResumeArgvs reads resume_argv from each runtime.sessions row. validID applies the node's runtime-session ID rule.
func ResumeArgvs(params json.RawMessage, validID func(string) bool) map[string][]string {
	var p struct {
		Sessions []struct {
			SessionID  string   `json:"session_id"`
			ResumeArgv []string `json:"resume_argv"`
		} `json:"sessions"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	out := map[string][]string{}
	for _, s := range p.Sessions {
		if Resumable(s.SessionID, s.ResumeArgv, validID) {
			out[s.SessionID] = s.ResumeArgv
		}
	}
	return out
}

// Resumable reports whether argv is a resume_argv the node takes for session id: a command, then its arguments;
// bounded, with no empty words.
func Resumable(id string, argv []string, validID func(string) bool) bool {
	if len(argv) == 0 || len(argv) > 16 || validID != nil && !validID(id) {
		return false
	}
	size := 0
	for _, w := range argv {
		size += len(w)
		if w == "" || strings.ContainsAny(w, "\x00\n\r") {
			return false
		}
	}
	return size <= 4096
}

// Transcripts reads transcript from each runtime.sessions row: the Claude session holding the row's conversation, for
// a row names takes (the node's rules for a runtime session id and a Claude session id).
func Transcripts(params json.RawMessage, names func(id, t string) bool) map[string]string {
	var p struct {
		Sessions []struct {
			SessionID  string `json:"session_id"`
			Transcript string `json:"transcript"`
		} `json:"sessions"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	out := map[string]string{}
	for _, s := range p.Sessions {
		if names(s.SessionID, s.Transcript) {
			out[s.SessionID] = s.Transcript
		}
	}
	return out
}

// A row's conversation may have run in other Claude sessions before its transcript: a T3 Code thread whose provider
// thread T3 Code replaced (its first message edited and sent again, its provider session started anew) goes on in a
// new Claude session, and the earlier one's transcript stays on this machine (node/t3codebridge_transcripts.go). The
// row names them (earlier_transcripts, newest first, beside its transcript), and the node names them on the row's
// aliases (node/runtimealiases.go): it lists none of them beside it, and the manager shows no archive record under
// them. A row that names no transcript names none.

// EarlierMost bounds the earlier sessions one row names: a thread's provider threads, far more than a thread is
// replaced.
const EarlierMost = 32

// EarlierTranscripts reads earlier_transcripts from each row that names a transcript (names), by id (CleanEarlier);
// nil when none does.
func EarlierTranscripts(params json.RawMessage, names func(id, t string) bool, validID func(string) bool) map[string][]string {
	var p struct {
		Sessions []struct {
			SessionID  string          `json:"session_id"`
			Transcript string          `json:"transcript"`
			Earlier    json.RawMessage `json:"earlier_transcripts"`
		} `json:"sessions"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	var out map[string][]string
	for _, s := range p.Sessions {
		var ids []string
		if !names(s.SessionID, s.Transcript) || json.Unmarshal(s.Earlier, &ids) != nil {
			continue
		}
		if e := CleanEarlier(s.Transcript, ids, validID); e != nil {
			if out == nil {
				out = map[string][]string{}
			}
			out[s.SessionID] = e
		}
	}
	return out
}

// CleanEarlier is the earlier sessions a row with transcript t names: ids validID takes (Claude's own), each once,
// never t, in the order named, at most EarlierMost; nil when none is left.
func CleanEarlier(t string, ids []string, validID func(string) bool) []string {
	var out []string
	for _, id := range ids {
		if len(out) == EarlierMost {
			break
		}
		if id != t && validID(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
