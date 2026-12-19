// Window time math and shared quota primitives. These are the pure decisions every provider's
// parser and the aggregation state machine rely on.

package usagequota

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

// MaxAge is how long a quiet source keeps its last sample before it expires (#2432).
const MaxAge = 3 * 24 * time.Hour

// SampleFutureSlack is how far a sample may sit ahead of the clock before it is rejected.
const SampleFutureSlack = 5 * time.Minute

// ValidSampleTime reports whether a sample timestamp is usable: non-zero, not older than MaxAge and
// not more than SampleFutureSlack in the future.
func ValidSampleTime(sample, now time.Time) bool {
	return !sample.IsZero() && now.Sub(sample) <= MaxAge && !sample.After(now.Add(SampleFutureSlack))
}

// ClampPercent maps a parsed percentage onto [0,100]; NaN and negative values become zero.
func ClampPercent(p float64) float64 {
	if math.IsNaN(p) || p < 0 {
		return 0
	}
	return math.Min(p, 100)
}

// LiveWindows drops the windows that have already reset (their number says nothing about the new
// one) and orders the rest shortest first.
func LiveWindows(in []proto.UsageWindow, now time.Time) []proto.UsageWindow {
	var out []proto.UsageWindow
	for _, w := range in {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].WindowMinutes < out[j].WindowMinutes })
	return out
}

// EarliestReset returns the earliest non-zero reset among the windows (zero time when none carry
// a reset). It drives the Claude probe's reset-based re-read.
func EarliestReset(wins []proto.UsageWindow) time.Time {
	var earliest time.Time
	for _, w := range wins {
		if w.ResetsAt == nil {
			continue
		}
		if earliest.IsZero() || w.ResetsAt.Before(earliest) {
			earliest = *w.ResetsAt
		}
	}
	return earliest
}

// HashKey is the opaque SHA-256 hex digest the node uses for account/source identities (the raw
// account id or path never leaves the machine).
func HashKey(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// ContainsString reports whether list contains s.
func ContainsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// CleanText collapses control/whitespace runs into single spaces and truncates on a UTF-8 boundary
// to maxBytes (0 means no byte cap). It is shared by every provider label.
func CleanText(s string, maxBytes int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r <= 0x1f || r == 0x7f || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if maxBytes <= 0 || len(cleaned) <= maxBytes {
		return cleaned
	}
	n := 0
	for i := range cleaned {
		_, w := utf8.DecodeRuneInString(cleaned[i:])
		if i+w > maxBytes {
			break
		}
		n = i + w
	}
	return strings.TrimSpace(cleaned[:n])
}
