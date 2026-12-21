// Package model decides background job health, incident identity and delivery
// from observations and elapsed seconds supplied by the manager.
//
//persona:layer core
package model

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key identifies a probe or an incident. The zero Key is no registration.
type Key struct{ key string }

func (k Key) Wire() string { return k.key }
func part(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), "%", "%25"), "|", "%7C")
}
func ParseProbe(kind, target string) Key { return Key{part(kind) + "|" + part(target)} }
func ParseSelector(jobKey, source, tool string) Key {
	return Key{part(jobKey) + "|" + part(source) + "|" + part(tool)}
}
func DedupKey(probe, selector Key) Key { return Key{probe.key + "|" + selector.key} }
func ParseIncident(id, alert, reason string, seq int) Key {
	return Key{part(id) + "|" + part(alert) + "|" + part(reason) + "|" + strconv.Itoa(seq)}
}

// Text is a single bounded observation. The zero Text is an empty summary.
type Text struct{ text string }

func (t Text) Wire() string { return t.text }

// Only inspect word starts. In particular, the tail of "disk-full" is
// not a key prefix and "token_expired" does not carry a token value.
func hasCredential(raw string) bool {
	lower := strings.ToLower(raw)
	boundary := true
	for i, r := range lower {
		if boundary && unicode.IsLetter(r) && credentialAt(lower[i:]) {
			return true
		}
		boundary = !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	return false
}

func credentialAt(s string) bool {
	for _, key := range []string{"authorization", "token", "accesstoken", "refreshtoken", "idtoken", "secret", "clientsecret", "password", "passwd", "apikey", "accesskey", "cookie", "credential", "credentials", "signature", "pwd", "key", "auth", "session"} {
		if tail, ok := strings.CutPrefix(s, key); ok {
			tail = strings.TrimLeft(tail, "\"' ")
			if len(tail) > 1 && (tail[0] == '=' || tail[0] == ':') && strings.TrimSpace(tail[1:]) != "" {
				return true
			}
		}
	}
	for _, prefix := range []string{"bearer ", "basic ", "ssh-rsa ", "private key"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	for _, prefix := range []string{"sk-", "ghp_", "ghs_", "gho_", "github_pat_", "glpat-", "xoxb-", "xoxp-", "xoxa-", "xoxr-", "xoxs-", "xoxe-"} {
		if tail, ok := strings.CutPrefix(s, prefix); ok && payloadLength(tail) >= 6 {
			return true
		}
	}
	if strings.HasPrefix(s, "akia") && payloadLength(s[4:]) >= 16 {
		return true
	}
	if strings.HasPrefix(s, "eyj") {
		// All three JWT components must be present.
		n := payloadLength(s)
		if n >= 8 && n < len(s) && s[n] == '.' {
			rest := s[n+1:]
			m := payloadLength(rest)
			return m > 0 && m < len(rest) && rest[m] == '.' && payloadLength(rest[m+1:]) > 0
		}
	}
	return false
}

func payloadLength(s string) int {
	for i, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return i
		}
	}
	return len(s)
}

func ParseText(raw string) Text {
	raw = strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(raw, "\x00", ""), "")), " ")
	if hasCredential(raw) {
		return Text{"[redacted]"}
	}
	if strings.Contains(raw, "://") && strings.Contains(raw, "@") {
		return Text{"[redacted]"}
	}
	if len(raw) > 256 {
		raw = raw[:256]
		for !utf8.ValidString(raw) {
			raw = raw[:len(raw)-1]
		}
	}
	return Text{raw}
}

type seconds struct{ n int64 }
type flag struct{ on bool }
type state struct{ name string }

// Progress compares a real cursor with the source timestamp. The zero Progress is stationary.
type Progress struct{ cursor, stamp, required flag }

func ParseProgress(changed, newer, require bool) Progress {
	return Progress{flag{changed}, flag{newer}, flag{require}}
}
func (p Progress) Advanced() bool { return p.cursor.on || !p.required.on && p.stamp.on }

// Window describes one observation relative to the manager clock. The zero Window is expired.
type Window struct{ age, until, step, maximum seconds }

func ParseWindow(age, until int64, step, maximum int) Window {
	return Window{seconds{age}, seconds{until}, seconds{int64(step)}, seconds{int64(maximum)}}
}

// Observation pairs the new observation with the previous alert. The zero Observation is unknown.
type Observation struct {
	current, previous state
	resume, advanced  flag
}

func ParseObservation(current, previous string, resume, advanced bool) Observation {
	return Observation{state{current}, state{previous}, flag{resume}, flag{advanced}}
}

// Alert is a decision for the current sample. The zero Alert is no decision.
type Alert struct{ alert string }

func (a Alert) Wire() string { return a.alert }

func Decide(o Observation, w Window) Alert {
	switch o.current.name {
	case "waiting_confirmation", "paused", "failed", "probe_error", "completed":
		return Alert{o.current.name}
	case "resting":
		if !o.resume.on || w.until.n > w.maximum.n {
			return Alert{"stalled"}
		}
		if w.until.n < -w.step.n {
			return Alert{"resting_overdue"}
		}
	case "running":
		if o.previous.name == "stalled" && !o.advanced.on {
			return Alert{"stalled"}
		}
		if (o.previous.name == "" || o.previous.name == "healthy") && !o.advanced.on && w.age.n >= w.step.n {
			return Alert{"stalled"}
		}
	}
	return Alert{"healthy"}
}

// Episode compares an incoming health decision to the open incident.
// The zero Episode is closed.
type Episode struct {
	prior, next   state
	reasonChanged flag
}

func ParseEpisode(prior, next, oldReason, reason string) Episode {
	return Episode{state{prior}, state{next}, flag{oldReason != reason}}
}
func (e Episode) Changed() bool { return e.prior != e.next || e.reasonChanged.on }
func (e Episode) Opens() bool {
	return e.Changed() && e.next.name != "healthy" && e.next.name != "completed"
}
func (e Episode) Recovers() bool { return e.prior != e.next && e.next.name == "healthy" }

// Response describes evidence since the incident opened. The zero Response is unhandled.
type Response struct{ ack, approval, left, quiet flag }

func ParseResponse(ack, approval, left, quiet bool) Response {
	return Response{flag{ack}, flag{approval}, flag{left}, flag{quiet}}
}
func (r Response) Handled() bool { return r.ack.on || r.approval.on || r.left.on || r.quiet.on }

// Reminder is the elapsed time since the previous notification. The zero Reminder is the first delivery.
type Reminder struct{ count, elapsed seconds }

func ParseReminder(count int, elapsed int64) Reminder {
	return Reminder{seconds{int64(count)}, seconds{elapsed}}
}
func (r Reminder) Due() bool {
	n := r.count.n
	if n <= 0 {
		return true
	}
	return r.elapsed.n >= [...]int64{1800, 7200, 21600, 43200}[min(n-1, 3)]
}

// Route describes the nearest eligible parent. The zero Route is local only.
type Route struct {
	owner, parent, main state
	private             flag
}

func ParseRoute(owner, parent, main string, private bool) Route {
	if parent == "" {
		parent = main
	}
	return Route{state{owner}, state{parent}, state{main}, flag{private}}
}
func (r Route) Escalates() bool {
	return r.owner.name != "" && r.owner != r.main && r.parent.name != "" && r.parent != r.owner
}
func (r Route) Hidden() bool { return r.private.on && r.parent != r.owner }

// Recipient is a supervisor conversation. The zero Recipient is no escalation.
type Recipient struct{ recipient string }

func (r Recipient) Wire() string { return r.recipient }
func EscalationTarget(r Route) Recipient {
	if !r.Escalates() {
		return Recipient{}
	}
	return Recipient{r.parent.name}
}
