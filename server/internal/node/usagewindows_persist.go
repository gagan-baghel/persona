package node

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func (n *Node) usageWindowsPath() string {
	return filepath.Join(n.dir, "usage", "windows.json")
}

func validUsageSampleTime(sample, now time.Time) bool {
	return !sample.IsZero() && now.Sub(sample) <= usageWindowsMaxAge && !sample.After(now.Add(5*time.Minute))
}

// Restore once before a poll, report, or snapshot can use the accounts.
func (n *Node) restoreUsageWindows(now time.Time) {
	st := &n.usageWin
	st.restore.Do(func() {
		if n.dir == "" {
			return
		}
		data, err := os.ReadFile(n.usageWindowsPath())
		if err != nil {
			return
		}
		var accounts map[string]proto.UsageNodeAccount
		if json.Unmarshal(data, &accounts) != nil {
			return
		}
		count := len(accounts)
		sanitized := false
		var at time.Time
		for source, a := range accounts {
			if !validUsageSampleTime(a.SampledAt, now) {
				delete(accounts, source)
				continue
			}
			if sanitizeClaudeDetailsAccount(&a) {
				accounts[source] = a
				sanitized = true
			}
			if a.SampledAt.After(at) {
				at = a.SampledAt
			}
		}
		st.mu.Lock()
		st.dirty = len(accounts) != count || sanitized
		if len(accounts) != 0 {
			st.accounts, st.at, st.scanRestored = accounts, at, true
		}
		st.mu.Unlock()
	})
}

// Replace the map under mu so the writer can use it after releasing mu.
func (st *usageWindowsState) setAccounts(accounts map[string]proto.UsageNodeAccount, at time.Time) {
	for key, account := range accounts {
		normalizeAgyUsageTitle(&account.UsageAccount)
		accounts[key] = account
	}
	st.dirty = st.dirty || !maps.EqualFunc(st.accounts, accounts, func(a, b proto.UsageNodeAccount) bool {
		return reflect.DeepEqual(a, b)
	})
	st.accounts, st.at = accounts, at
	if st.builtinAgyInferred && !hasBuiltinAgyNamedOrKeyedEntry(accounts) {
		st.builtinAgyInferred = false
	}
}

func (st *usageWindowsState) copyAccounts() map[string]proto.UsageNodeAccount {
	accounts := make(map[string]proto.UsageNodeAccount, len(st.accounts)+1)
	maps.Copy(accounts, st.accounts)
	return accounts
}

func (n *Node) persistUsageWindows() {
	if n.dir == "" {
		return
	}
	st := &n.usageWin
	st.disk.Lock()
	defer st.disk.Unlock()
	st.mu.Lock()
	if st.off || !st.dirty {
		st.mu.Unlock()
		return
	}
	accounts := st.accounts
	st.dirty = false
	st.mu.Unlock()
	if err := n.writeUsageWindowsFile(accounts); err != nil {
		st.mu.Lock()
		st.dirty = true
		st.mu.Unlock()
		if n.logger != nil {
			n.logger.Printf("write usage windows: %v", err)
		}
	}
}

func (n *Node) writeUsageWindowsFile(accounts map[string]proto.UsageNodeAccount) error {
	data, err := json.Marshal(accounts)
	if err != nil {
		return err
	}
	path := n.usageWindowsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

func (n *Node) removeUsageWindowsFile() {
	if n.dir == "" {
		return
	}
	if err := os.Remove(n.usageWindowsPath()); err != nil && !errors.Is(err, os.ErrNotExist) && n.logger != nil {
		n.logger.Printf("remove usage windows: %v", err)
	}
}
