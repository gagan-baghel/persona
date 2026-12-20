// The opt-in local usage-file format (usage/sources/*.json): strict validation and the bounded
// source retention. The POSIX directory scan and file reads stay in the node root.

package usagequota

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// LocalFileMaxBytes is the largest accepted local usage file.
	LocalFileMaxBytes = 64 << 10
	// LocalFileMaxSources bounds retained local-file sources.
	LocalFileMaxSources = 32
	// LocalFileMaxEntries is the directory scan cap.
	LocalFileMaxEntries = 128
	// LocalFileMaxWindows bounds windows in one file.
	LocalFileMaxWindows = 32
	// LocalFileMaxMinutes bounds a window length (~10 years).
	LocalFileMaxMinutes = 10 * 365 * 24 * 60
)

var (
	localUsageSlug     = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	localUsageAmount   = lazyre.New(`^-?[0-9]+(\.[0-9]+)?$`)
	localUsageCurrency = lazyre.New(`^[A-Z]{3}$`)
)

// LocalFileKey is the source key for a registered local file name.
func LocalFileKey(name string) string {
	return fmt.Sprintf("%s%x", proto.LocalFileUsageSourcePrefix, sha256.Sum256([]byte(name)))
}

// ValidLocalUsageText bounds a free-text field and forbids control characters.
func ValidLocalUsageText(s string) bool {
	return len(s) <= 128 && !strings.ContainsFunc(s, unicode.IsControl)
}

// ParseLocalUsageFile validates and decodes one local usage file. Only the usage values in this
// format can reach the node account; source identity, labels and freshness metadata are owned by
// Persona.
func ParseLocalUsageFile(data []byte, now time.Time) (proto.UsageAccount, bool) {
	var file struct {
		Provider  string    `json:"provider"`
		Name      string    `json:"name"`
		Plan      string    `json:"plan"`
		SampledAt time.Time `json:"sampled_at"`
		Windows   []struct {
			WindowMinutes int        `json:"window_minutes"`
			UsedPercent   *float64   `json:"used_percent"`
			ResetsAt      *time.Time `json:"resets_at"`
			Model         string     `json:"model"`
		} `json:"windows"`
		Balance *proto.UsageBalance `json:"balance"`
	}
	if len(data) > LocalFileMaxBytes || !utf8.Valid(data) {
		return proto.UsageAccount{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&file) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return proto.UsageAccount{}, false
	}
	name, plan := strings.TrimSpace(file.Name), strings.TrimSpace(file.Plan)
	if !localUsageSlug.MatchString(file.Provider) || name == "" || !ValidLocalUsageText(name) ||
		!ValidLocalUsageText(plan) || !ValidSampleTime(file.SampledAt, now) ||
		len(file.Windows) > LocalFileMaxWindows || (file.Windows == nil && file.Balance == nil) {
		return proto.UsageAccount{}, false
	}
	if b := file.Balance; b != nil &&
		(len(b.Amount) > 48 || !localUsageAmount.MatchString(b.Amount) || !localUsageCurrency.MatchString(b.Currency)) {
		return proto.UsageAccount{}, false
	}
	windows := make([]proto.UsageWindow, 0, len(file.Windows))
	for _, w := range file.Windows {
		model := strings.TrimSpace(w.Model)
		if w.WindowMinutes < 1 || w.WindowMinutes > LocalFileMaxMinutes || w.UsedPercent == nil ||
			*w.UsedPercent < 0 || *w.UsedPercent > 100 || !ValidLocalUsageText(model) {
			return proto.UsageAccount{}, false
		}
		if w.ResetsAt != nil {
			reset := w.ResetsAt.UTC()
			if !reset.After(now) {
				continue
			}
			w.ResetsAt = &reset
		}
		windows = append(windows, proto.UsageWindow{
			Label: proto.WindowLabel(w.WindowMinutes), WindowMinutes: w.WindowMinutes, UsedPercent: *w.UsedPercent,
			ResetsAt: w.ResetsAt, Model: model,
		})
	}
	slices.SortStableFunc(windows, func(a, b proto.UsageWindow) int { return a.WindowMinutes - b.WindowMinutes })
	return proto.UsageAccount{
		Provider: file.Provider, Name: name, Plan: plan, SampledAt: file.SampledAt.UTC(), Windows: windows,
		Balance: file.Balance, ReadingSource: proto.UsageReadingLocalFile,
	}, true
}

// BoundLocalUsageFiles keeps only the newest LocalFileMaxSources local-file sources if files are
// rotated faster than old samples expire.
func BoundLocalUsageFiles(accounts map[string]proto.UsageNodeAccount) {
	if len(accounts) <= LocalFileMaxSources {
		return
	}
	var keys []string
	for key, a := range accounts {
		if a.ReadingSource == proto.UsageReadingLocalFile {
			keys = append(keys, key)
		}
	}
	if len(keys) <= LocalFileMaxSources {
		return
	}
	slices.SortFunc(keys, func(a, b string) int {
		if order := accounts[b].SampledAt.Compare(accounts[a].SampledAt); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	for _, key := range keys[LocalFileMaxSources:] {
		delete(accounts, key)
	}
}
