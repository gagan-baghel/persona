package node

import (
	"bytes"
	"context"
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
	localUsageFileMaxBytes   = 64 << 10
	localUsageFileMaxSources = 32
	localUsageFileMaxEntries = 128
	localUsageFileMaxWindows = 32
	localUsageFileMaxMinutes = 10 * 365 * 24 * 60
	localUsageFileScanBudget = 2 * time.Second
)

var (
	localUsageSlug     = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	localUsageAmount   = lazyre.New(`^-?[0-9]+(\.[0-9]+)?$`)
	localUsageCurrency = lazyre.New(`^[A-Z]{3}$`)
)

func (n *Node) collectLocalUsageFiles(ctx context.Context, now time.Time) map[string]proto.UsageNodeAccount {
	scan := &n.usageWin.localFileScan
	if n.dir == "" || ctx.Err() != nil || !scan.TryLock() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, localUsageFileScanBudget)
	defer cancel()
	found := make(chan map[string]proto.UsageNodeAccount, 1)
	go func() {
		samples := readLocalUsageFiles(ctx, n.dir, now)
		scan.Unlock()
		found <- samples
	}()
	select {
	case samples := <-found:
		if ctx.Err() == nil {
			return samples
		}
	case <-ctx.Done():
	}
	return nil
}

// Keep the newest registrations if files are rotated faster than old samples expire.
func boundLocalUsageFiles(accounts map[string]proto.UsageNodeAccount) {
	if len(accounts) <= localUsageFileMaxSources {
		return
	}
	var keys []string
	for key, a := range accounts {
		if a.ReadingSource == proto.UsageReadingLocalFile {
			keys = append(keys, key)
		}
	}
	if len(keys) <= localUsageFileMaxSources {
		return
	}
	slices.SortFunc(keys, func(a, b string) int {
		if order := accounts[b].SampledAt.Compare(accounts[a].SampledAt); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	for _, key := range keys[localUsageFileMaxSources:] {
		delete(accounts, key)
	}
}

func localUsageFileKey(name string) string {
	return fmt.Sprintf("%s%x", proto.LocalFileUsageSourcePrefix, sha256.Sum256([]byte(name)))
}

// Only the usage values in this file format can reach the node account. Source identity, labels, and freshness
// metadata are owned by Persona.
func parseLocalUsageFile(data []byte, now time.Time) (proto.UsageAccount, bool) {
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
	if len(data) > localUsageFileMaxBytes || !utf8.Valid(data) {
		return proto.UsageAccount{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&file) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return proto.UsageAccount{}, false
	}
	name, plan := strings.TrimSpace(file.Name), strings.TrimSpace(file.Plan)
	if !localUsageSlug.MatchString(file.Provider) || name == "" || !validLocalUsageText(name) ||
		!validLocalUsageText(plan) || !validUsageSampleTime(file.SampledAt, now) ||
		len(file.Windows) > localUsageFileMaxWindows || (file.Windows == nil && file.Balance == nil) {
		return proto.UsageAccount{}, false
	}
	if b := file.Balance; b != nil &&
		(len(b.Amount) > 48 || !localUsageAmount.MatchString(b.Amount) || !localUsageCurrency.MatchString(b.Currency)) {
		return proto.UsageAccount{}, false
	}
	windows := make([]proto.UsageWindow, 0, len(file.Windows))
	for _, w := range file.Windows {
		model := strings.TrimSpace(w.Model)
		if w.WindowMinutes < 1 || w.WindowMinutes > localUsageFileMaxMinutes || w.UsedPercent == nil ||
			*w.UsedPercent < 0 || *w.UsedPercent > 100 || !validLocalUsageText(model) {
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

func validLocalUsageText(s string) bool {
	return len(s) <= 128 && !strings.ContainsFunc(s, unicode.IsControl)
}
