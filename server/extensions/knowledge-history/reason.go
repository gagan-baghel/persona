package kbhistory

import (
	"maps"
	"slices"
	"strings"
)

// Language renders the host catalog in the language of one request.
type Language interface {
	T(key string, args ...Args) string
	Has(key string) bool
}

type Args = map[string]any

// historyReason is why something happened in the history import (a stop, a pause, a slowdown, the end of a run): a
// code and its arguments, kept as they are in STOP, status.json and the log, and put into words only when a person
// reads it (assistant-kb_history.reason_<code>, in their language). Args hold only codes, numbers, method names and
// chat hashes; Text is words that came from a person (kb_history_stop, a STOP written by hand) or from the source
// itself (Pace.Reason), shown as they are and never written to the log.
type historyReason struct {
	Code string            `json:"code,omitempty"`
	Args map[string]string `json:"args,omitempty"`
	Text string            `json:"text,omitempty"`
}

// reason is a historyReason of code with args given as key, value pairs.
func NewReason(code string, kv ...string) historyReason {
	r := historyReason{Code: code}
	for i := 0; i+1 < len(kv); i += 2 {
		if r.Args == nil {
			r.Args = map[string]string{}
		}
		r.Args[kv[i]] = kv[i+1]
	}
	return r
}

// String is the reason for the server's own log: its code and arguments, never Text.
func (r historyReason) String() string {
	var b strings.Builder
	b.WriteString(r.Code)
	for _, k := range slices.Sorted(maps.Keys(r.Args)) {
		b.WriteString(" " + k + "=" + r.Args[k])
	}
	return b.String()
}

// logged is the reason as the import's log keeps it: without Text.
func (r historyReason) logged() historyReason {
	r.Text = ""
	return r
}

// historyReasonText is r in l's words. A code without words of its own (a newer version's, say) reads as itself.
func historyReasonText(l Language, r historyReason) string {
	if r.Code == "" && r.Text != "" {
		return r.Text
	}
	key := "assistant-kb_history.reason_" + r.Code
	if r.Args["minutes"] == "" && r.Args["seconds"] != "" {
		if l.Has(key + "_seconds") {
			key += "_seconds"
		} else if l.Has(key) && strings.Contains(l.T(key), "{minutes}") {
			s := r.String()
			if r.Text != "" {
				s += ": " + r.Text
			}
			return s
		}
	}
	if r.Code == "" || !l.Has(key) {
		s := r.String()
		if r.Text != "" {
			s += ": " + r.Text
		}
		return s
	}
	if r.Text != "" && l.Has(key+"_text") { // the same reason, with a person's or the source's own words
		key += "_text"
	}
	args := Args{}
	for k, v := range r.Args {
		args[k] = v
	}
	if r.Text != "" || args["text"] == nil {
		args["text"] = r.Text
	}
	return l.T(key, args)
}
