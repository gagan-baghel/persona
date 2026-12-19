package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Subscription rate-limit windows of the agents on this machine (#2432, docs/server/usage-windows.md): how much of an
// account's 5-hour and weekly allowance is used. Persona never reads login credentials:
//
//   - Codex app-server can return the limits together with the account ID. The node sends only a digest of that ID.
//     When the app-server cannot supply windows, read the newest rollout's token_count event without an account ID.
//   - Claude Code: in Persona's own Claude assistant conversations, stream-json emits a rate_limit_event after each
//     reply (usagewindows_claudestream.go, #12855) with no extra process; in addition, a bounded background poll
//     (usagewindows_claude.go, #12412) invokes the built-in `claude` launcher through the login shell via stream-json
//     `get_usage` (falling back to `-p /usage` when unsupported or when `get_usage` returns no windows) without
//     touching credentials or making a model request. An opt-in status line drop (<node dir>/usage/claude*.json)
//     keeps working and wins when fresh.
//   - Antigravity: the runtime reports usage, and a bounded poll reads the same native quota service from each
//     discovered wrapper launcher. The signed-in account key distinguishes multiple accounts on one computer.
//
// The node polls every usageWindowsEvery, keeps the last sample of every source (a source that goes quiet keeps its
// number for three days), and answers usage.windows from that. hub.json machines[].usage_windows false turns it off.

const (
	usageWindowsEvery  = 5 * time.Minute
	usageWindowsFirst  = 20 * time.Second // the hub's node.configure (the off switch) comes first
	usageWindowsMaxAge = 3 * 24 * time.Hour
	usageWindowsTail   = 512 << 10 // how much of a rollout's end is searched for the last token_count
	usageWindowsScan   = 12        // rollouts looked into per Codex home
)

type usageWindowsState struct {
	round              sync.Mutex // one refreshUsageWindows at a time: the schedule's and usage.windows.refresh's
	localFileScan      sync.Mutex // a slow filesystem must not leave a new outstanding read on every round
	restore            sync.Once
	disk               sync.Mutex // orders saves and removal without holding mu during disk writes
	mu                 sync.Mutex
	off                bool // the hub said usage_windows false
	cancel             context.CancelFunc
	at                 time.Time
	accounts           map[string]proto.UsageNodeAccount // by reporting source
	dirty              bool                              // accounts need saving
	scanRestored       bool                              // still need to scan local files over the restored samples
	scanGen            uint64                            // bumps on completed local/poll scans so concurrent snapshots keep runtime updates
	builtinAgyInferred bool                              // current built-in runtime:agy entry came from local-status backfill (legacy companion)
	claudeProbes       map[string]claudeUsageProbe       // by realPath(configDir): last probe time and next reset
	agyProbes          map[string]agyUsageProbe          // by launcher name
}

// setUsageWindows is the hub's word (node.configure usage_windows): whether the node reads the windows at all. Off
// forgets what was read.
func (n *Node) setUsageWindows(on bool) {
	st := &n.usageWin
	if !on {
		st.restore.Do(func() {}) // Skip any startup restore that has not started.
	}
	st.disk.Lock()
	defer st.disk.Unlock()
	st.mu.Lock()
	st.off = !on
	if !on {
		if st.cancel != nil {
			st.cancel()
		}
		st.at, st.accounts, st.claudeProbes = time.Time{}, nil, nil
		st.agyProbes = nil
		st.dirty, st.scanRestored, st.builtinAgyInferred = false, false, false
	}
	st.mu.Unlock()
	if !on {
		n.removeUsageWindowsFile()
	}
}

// runUsageWindows polls on a schedule so that an answer is never a cold scan for the hub.
func (n *Node) runUsageWindows(ctx context.Context) {
	n.restoreUsageWindows(time.Now())
	t := time.NewTimer(usageWindowsFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n.refreshUsageWindows(ctx)
		t.Reset(usageWindowsEvery)
	}
}

// refreshUsageWindows keeps CLI / app-server calls outside the lock, so an RPC can still read local files or return the
// last sample while the CLIs check accounts. Disabling polling also cancels and discards an in-flight round.
func (n *Node) refreshUsageWindows(ctx context.Context) {
	n.refreshUsageWindowsMode(ctx, usageRefreshScheduled)
}

type usageRefreshMode struct {
	manual bool
}

var (
	usageRefreshScheduled = usageRefreshMode{}
	usageRefreshManual    = usageRefreshMode{manual: true}
)

func (n *Node) refreshUsageWindowsMode(ctx context.Context, mode usageRefreshMode) {
	n.restoreUsageWindows(time.Now())
	st := &n.usageWin
	st.round.Lock()
	defer st.round.Unlock()
	st.mu.Lock()
	if st.off || st.cancel != nil || ctx.Err() != nil {
		st.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	st.cancel = cancel
	prevClaudeProbes := maps.Clone(st.claudeProbes)
	prevAgyProbes := maps.Clone(st.agyProbes)
	prevAccounts := maps.Clone(st.accounts)
	st.mu.Unlock()
	defer cancel()

	homes := n.usageWindowCodexHomes()
	claudeDirs := n.usageWindowClaudeDirs()
	found := n.collectUsageWindowsWithClaudeDirs(time.Now(), homes, claudeDirs)
	maps.Copy(found, n.collectLocalUsageFiles(ctx, time.Now()))
	collectCodexAppUsage(ctx, homes, found)
	probeUpdates := n.collectClaudeCLIUsage(ctx, claudeDirs, prevClaudeProbes, found)
	agyUpdates := n.collectAgyWrapperUsage(ctx, prevAgyProbes, prevAccounts, found, mode)

	st.mu.Lock()
	st.cancel = nil
	if ctx.Err() == nil {
		now := time.Now()
		if len(probeUpdates) > 0 {
			if st.claudeProbes == nil {
				st.claudeProbes = map[string]claudeUsageProbe{}
			}
			for k, v := range probeUpdates {
				st.claudeProbes[k] = v
			}
		}
		if len(agyUpdates) > 0 {
			if st.agyProbes == nil {
				st.agyProbes = map[string]agyUsageProbe{}
			}
			maps.Copy(st.agyProbes, agyUpdates)
		}
		st.setAccounts(mergeUsage(st.accounts, found, now), now)
		st.scanRestored = false
		st.scanGen++
	}
	st.mu.Unlock()
	n.persistUsageWindows()
}

// usageSnapshot is usage.windows: the last poll, or local files until the first poll finishes.
func (n *Node) usageSnapshot() proto.UsageSnapshot {
	n.restoreUsageWindows(time.Now())
	st := &n.usageWin
	st.mu.Lock()
	if st.off {
		st.mu.Unlock()
		return proto.UsageSnapshot{Accounts: []proto.UsageNodeAccount{}}
	}
	if st.accounts != nil && !st.scanRestored {
		view := maps.Clone(st.accounts)
		at := st.at
		st.mu.Unlock()
		n.backfillAgyWrapperLaunchers(view)
		n.filterAgyProfileUsage(view)
		return formatUsageSnapshot(view, at)
	}
	gen := st.scanGen
	st.mu.Unlock()

	now := time.Now()
	found := n.collectUsageWindows(now, n.usageWindowCodexHomes())

	st.mu.Lock()
	if st.off {
		st.mu.Unlock()
		return proto.UsageSnapshot{Accounts: []proto.UsageNodeAccount{}}
	}
	scanned := false
	if st.scanGen == gen {
		st.setAccounts(mergeUsage(st.accounts, found, now), now)
		st.scanRestored = false
		st.scanGen++
		scanned = true
	}
	view := maps.Clone(st.accounts)
	at := st.at
	st.mu.Unlock()
	if scanned {
		n.persistUsageWindows()
	}
	n.backfillAgyWrapperLaunchers(view)
	n.filterAgyProfileUsage(view)
	return formatUsageSnapshot(view, at)
}

func formatUsageSnapshot(view map[string]proto.UsageNodeAccount, at time.Time) proto.UsageSnapshot {
	dedupeClaudeUsage(view, claudeUsageNow().UTC())
	dedupeAgyUsage(view)
	keys := make([]string, 0, len(view))
	for k := range view {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := proto.UsageSnapshot{Enabled: true, CollectedAt: at, Accounts: []proto.UsageNodeAccount{}}
	for _, k := range keys {
		a := view[k]
		if a.ReadingSource == proto.UsageReadingLocalFile && len(a.Windows) == 0 && a.Balance == nil {
			continue
		}
		sanitizeClaudeDetailsAccount(&a)
		normalizeAgyUsageTitle(&a.UsageAccount)
		out.Accounts = append(out.Accounts, a)
	}
	return out
}

// mergeUsage lays this poll over the kept samples. An old rollout does not displace a newer verified Codex
// snapshot during a failed refresh. A quiet source keeps its last sample for usageWindowsMaxAge.
func mergeUsage(kept, found map[string]proto.UsageNodeAccount, now time.Time) map[string]proto.UsageNodeAccount {
	out := map[string]proto.UsageNodeAccount{}
	for k, a := range kept {
		if now.Sub(a.SampledAt) <= usageWindowsMaxAge {
			out[k] = a
		}
	}
	for k, a := range found {
		previous, hadPrev := out[k]
		if a.ReadingSource == proto.UsageReadingLocalFile && hadPrev && !a.SampledAt.After(previous.SampledAt) {
			continue
		}
		if previous.AccountKey != "" && a.AccountKey == "" && !a.SampledAt.After(previous.SampledAt) {
			continue
		}
		// A wrapper can read fresh quota windows even when its account status is temporarily unavailable.
		if strings.HasPrefix(k, agyUsagePrefix) && isAgyUsageProvider(a.Provider) && isAgyUsageProvider(previous.Provider) &&
			a.Name == "Antigravity" && a.Plan == "" && a.AccountKey == "" {
			if !a.SampledAt.After(previous.SampledAt) {
				continue
			}
			a.Name, a.Plan, a.AccountKey = previous.Name, previous.Plan, previous.AccountKey
			a.AccountLabel = previous.AccountLabel
		}
		// Preserve a carried Claude tier on an unnamed status-line drop across repeated refreshes and CLI sample
		// expiry while its active plan window still identifies the same account. Named drops (Details != nil) own
		// their own persona_account metadata and never inherit heuristic plans from unnamed CLI readings.
		if isClaudeStatusKey(k) && hadPrev && previous.Details == nil && a.Details == nil &&
			a.Plan == "" && previous.Plan != "" && sameClaudeNodeAccount(previous, a) {
			a.Plan = previous.Plan
			if a.Name == "" || a.Name == "Claude" {
				a.Name = claudeAccountName(previous.Plan)
			}
		}
		if len(a.Launchers) == 0 && len(previous.Launchers) > 0 {
			a.Launchers = previous.Launchers
		}
		out[k] = a
	}
	boundLocalUsageFiles(out)
	carryClaudeCLIPlansToStatus(out)
	return out
}

// runtimeUsageWindows stores a local runtime's subscription snapshot by runtime id and, when known, account key.
// This keeps accounts distinct and lets a companion restart update the same account's reading.
func (n *Node) runtimeUsageWindows(h *runtimeConn, params json.RawMessage, now time.Time) {
	if h.isDaemon() {
		return
	}
	var a proto.UsageAccount
	if json.Unmarshal(params, &a) != nil {
		return
	}
	var required struct {
		AccountKey string `json:"account_key"`
		Windows    []struct {
			UsedPercent *float64 `json:"used_percent"`
		} `json:"windows"`
	}
	// A missing or null number becomes a float64 zero, so check its presence at the raw event boundary too.
	if json.Unmarshal(params, &required) != nil || len(required.Windows) != len(a.Windows) {
		return
	}
	accountKey := strings.TrimSpace(required.AccountKey)
	a.Provider = strings.TrimSpace(a.Provider)
	a.Name = strings.TrimSpace(a.Name)
	a.Plan = strings.TrimSpace(a.Plan)
	a.AccountLabel = cleanAgyText(a.AccountLabel, 128)
	if a.Provider == "" || len(a.Provider) > 64 || a.Name == "" || len(a.Name) > 128 || len(a.Plan) > 128 || len(accountKey) > 128 ||
		!validUsageSampleTime(a.SampledAt, now) ||
		a.Windows == nil || len(a.Windows) > 32 {
		return
	}
	windows := make([]proto.UsageWindow, 0, len(a.Windows))
	for i, w := range a.Windows {
		if required.Windows[i].UsedPercent == nil || w.WindowMinutes <= 0 || len(w.Model) > 256 {
			return
		}
		w.Label = proto.WindowLabel(w.WindowMinutes)
		w.UsedPercent = clampPercent(w.UsedPercent)
		if w.ResetsAt != nil {
			t := w.ResetsAt.UTC()
			w.ResetsAt = &t
		}
		windows = append(windows, w)
	}
	a.ReadingSource = "" // A runtime event is independent of this node's rollout reader.
	a.Windows = liveWindows(windows, now)
	a.SampledAt = a.SampledAt.UTC()

	h.mu.Lock()
	base := "runtime:" + h.hello.Runtime
	h.mu.Unlock()
	isBuiltinAgy := base == "runtime:"+agyRuntimeID && isAgyUsageProvider(a.Provider)
	n.restoreUsageWindows(now)
	st := &n.usageWin
	skipLocalStatus := false
	if isBuiltinAgy && accountKey == "" && agyUsageLabel(a) == "" {
		st.mu.Lock()
		if st.off {
			st.mu.Unlock()
			return
		}
		skipLocalStatus = !st.builtinAgyInferred && hasBuiltinAgyNamedOrKeyedEntry(st.accounts)
		st.mu.Unlock()
	}
	var inferredLocally bool
	if !skipLocalStatus {
		inferredLocally = enrichLegacyAgyUsage(&a, &accountKey, now)
	}
	source := base
	if accountKey != "" {
		source += ":" + accountKey
	}
	st.mu.Lock()
	if st.off {
		st.mu.Unlock()
		return
	}
	if previous, ok := st.accounts[source]; ok && a.SampledAt.Before(previous.SampledAt) {
		st.mu.Unlock()
		return
	}
	accounts := st.copyAccounts()
	if isBuiltinAgy {
		switch {
		case inferredLocally:
			// Never let a concurrent local-status probe overwrite a modern verified or named built-in runtime:agy entry.
			if !st.builtinAgyInferred && hasBuiltinAgyNamedOrKeyedEntry(accounts) {
				st.mu.Unlock()
				return
			}
		case accountKey == "" && agyUsageLabel(a) == "":
			// Preserve an existing modern verified/named built-in runtime:agy snapshot across transient GetUserStatus
			// failures (or tier-only placeholder responses) without forging a newer timestamp or duplicate entry.
			if !st.builtinAgyInferred && hasBuiltinAgyNamedOrKeyedEntry(accounts) {
				st.mu.Unlock()
				return
			}
			if st.builtinAgyInferred && !replaceBuiltinAgyRuntimeUsage(accounts, source, a.SampledAt) {
				st.mu.Unlock()
				return
			}
		default:
			if !replaceBuiltinAgyRuntimeUsage(accounts, source, a.SampledAt) {
				st.mu.Unlock()
				return
			}
		}
	}
	if inferredLocally && !replaceSingleAgyRuntimeUsage(accounts, base, a.SampledAt) {
		st.mu.Unlock()
		return
	}
	if accountKey != "" {
		if legacy, ok := accounts[base]; ok && (strings.EqualFold(legacy.Provider, a.Provider) ||
			isAgyUsageProvider(legacy.Provider) && isAgyUsageProvider(a.Provider)) {
			delete(accounts, base)
		}
	}
	if len(a.Windows) == 0 {
		delete(accounts, source)
	} else {
		accounts[source] = proto.UsageNodeAccount{UsageAccount: a, AccountKey: accountKey, SourceKey: source}
	}
	st.setAccounts(accounts, now)
	if isBuiltinAgy {
		st.builtinAgyInferred = inferredLocally && len(a.Windows) > 0
		if !inferredLocally && (accountKey != "" || !strings.EqualFold(a.Name, "Antigravity")) {
			invalidateAgyIdentityCache()
		}
	}
	st.mu.Unlock()
	n.persistUsageWindows()
}

func (n *Node) readableUsageCodexHomes(homes []string) []string {
	if n.codices == nil || len(homes) == 0 {
		return homes
	}
	deadline := time.Now().Add(n.codexHomeListBudget())
	out := make([]string, 0, len(homes))
	for _, home := range homes {
		if n.codexHomeReadable(home, deadline) {
			out = append(out, home)
		}
	}
	return out
}

// collectUsageWindows reads the local files of every source once.
func (n *Node) collectUsageWindows(now time.Time, homes []string) map[string]proto.UsageNodeAccount {
	return n.collectUsageWindowsWithClaudeDirs(now, homes, nil)
}

func (n *Node) collectUsageWindowsWithClaudeDirs(now time.Time, homes, claudeDirs []string) map[string]proto.UsageNodeAccount {
	out := map[string]proto.UsageNodeAccount{}
	pass := newCodexListPass()
	if n.codices != nil {
		pass.index = &n.codices.index
	}
	for _, home := range n.readableUsageCodexHomes(homes) {
		if a, ok := codexUsageAccountIn(home, now, pass); ok {
			source := codexUsageKey(usageRealPath(home))
			out["codex:"+source] = proto.UsageNodeAccount{UsageAccount: a, SourceKey: source}
		}
	}
	files, _ := filepath.Glob(filepath.Join(n.dir, "usage", "claude*.json"))
	var statusKeys []string
	for _, p := range files {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 || now.Sub(st.ModTime()) > usageWindowsMaxAge {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if a, ok := parseClaudeStatusLimits(data, st.ModTime(), now); ok {
			key := "claude:" + filepath.Base(p)
			out[key] = proto.UsageNodeAccount{UsageAccount: a, SourceKey: key, Details: parseClaudeStatusAccount(data)}
			statusKeys = append(statusKeys, key)
		}
	}
	// Enrich a status-line-only Claude account from local .claude.json only when both the drop and the computer's
	// Claude config directory are unambiguous (one unnamed drop and one Claude config directory).
	if len(statusKeys) == 1 {
		key := statusKeys[0]
		entry := out[key]
		if entry.Details == nil {
			dirs := claudeDirs
			if dirs == nil {
				dirs = n.usageWindowClaudeDirs()
			}
			if len(dirs) == 1 {
				local := readClaudeLocalPlan(n.claudeConfigPathForDir(dirs[0]))
				if entry.Plan == "" {
					applyClaudeLocalPlan(&entry.UsageAccount, local)
				}
				if entry.AccountKey == "" {
					entry.AccountKey = local.accountKey
				}
				out[key] = entry
			}
		}
	}
	return out
}

var usageRealPath = realPath

// The registry may list the default home again through an alias. Poll one source for each physical home, using
// the first spelling to start the app-server with the same CODEX_HOME as the existing local install.
// Filter unreachable or blocked homes before resolving symlinks so offline mounts cannot stall the caller.
func (n *Node) usageWindowCodexHomes() []string {
	seen := map[string]bool{}
	return slices.DeleteFunc(n.readableUsageCodexHomes(n.usageCodexHomes()), func(home string) bool {
		path := usageRealPath(home)
		duplicate := seen[path]
		seen[path] = true
		return duplicate
	})
}

// usageCodexHomes are the default and registered Codex homes.
func (n *Node) usageCodexHomes() []string {
	homes := []string{n.codexHome()}
	if r := n.codices; r != nil {
		r.mu.Lock()
		for _, h := range r.config.Homes {
			if h != "" && !containsString(homes, h) {
				homes = append(homes, h)
			}
		}
		r.mu.Unlock()
	}
	return homes
}

func codexUsageKey(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// codexUsageAccount is the account a Codex home is signed in to, as its newest rollout last saw it.
func codexUsageAccount(home string, now time.Time) (proto.UsageAccount, bool) {
	return codexUsageAccountIn(home, now, nil)
}

func codexUsageAccountIn(home string, now time.Time, pass *codexListPass) (proto.UsageAccount, bool) {
	list, ok := rolloutsIn(home, pass)
	if !ok {
		return proto.UsageAccount{}, false
	}
	for i, r := range list {
		if i >= usageWindowsScan || now.Sub(r.mtime) > usageWindowsMaxAge {
			break
		}
		s, ok := lastCodexSample(r.path)
		if !ok || now.Sub(s.at) > usageWindowsMaxAge {
			continue
		}
		wins := liveWindows(s.windows, now)
		if len(wins) == 0 {
			continue
		}
		return proto.UsageAccount{Provider: "codex", Name: codexAccountName(s.plan), Plan: s.plan,
			Windows: wins, SampledAt: s.at, ReadingSource: proto.UsageReadingRollout}, true
	}
	return proto.UsageAccount{}, false
}

func codexAccountName(plan string) string {
	if plan == "" {
		return "Codex"
	}
	return "Codex " + strings.ToUpper(plan[:1]) + plan[1:]
}

// liveWindows drops the windows that have already reset (their number says nothing about the new one) and orders
// the rest shortest first.
func liveWindows(in []proto.UsageWindow, now time.Time) []proto.UsageWindow {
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

// codexLimitSample is one token_count event's rate_limits.
type codexLimitSample struct {
	at      time.Time
	plan    string
	windows []proto.UsageWindow
}

// lastCodexSample is the newest token_count rate_limits in the tail of a rollout.
func lastCodexSample(path string) (codexLimitSample, bool) {
	f, err := os.Open(path)
	if err != nil {
		return codexLimitSample{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return codexLimitSample{}, false
	}
	off := int64(0)
	if st.Size() > usageWindowsTail {
		off = st.Size() - usageWindowsTail
	}
	buf := make([]byte, st.Size()-off)
	got, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return codexLimitSample{}, false
	}
	buf = buf[:got]
	if off > 0 { // the first line of the tail is cut
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return codexLimitSample{}, false
		}
		buf = buf[i+1:]
	}
	for end := len(buf); end > 0; {
		start := bytes.LastIndexByte(buf[:end], '\n') + 1
		if s, ok := parseCodexRateLimits(buf[start:end]); ok {
			return s, true
		}
		end = start - 1
	}
	return codexLimitSample{}, false
}

type codexLimitWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes *int     `json:"window_minutes"`
	ResetsAt      *int64   `json:"resets_at"`
}

// parseCodexRateLimits reads one rollout line; ok only for a token_count event of Codex's own limit that carries at
// least one window with a length.
func parseCodexRateLimits(line []byte) (codexLimitSample, bool) {
	if !bytes.Contains(line, []byte(`"rate_limits"`)) {
		return codexLimitSample{}, false
	}
	var l struct {
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type       string `json:"type"`
			RateLimits *struct {
				LimitID   *string           `json:"limit_id"`
				PlanType  *string           `json:"plan_type"`
				Primary   *codexLimitWindow `json:"primary"`
				Secondary *codexLimitWindow `json:"secondary"`
			} `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil || l.Payload.Type != "token_count" || l.Payload.RateLimits == nil {
		return codexLimitSample{}, false
	}
	rl := l.Payload.RateLimits
	if rl.LimitID != nil && *rl.LimitID != "" && *rl.LimitID != "codex" { // a model's own limit ("premium")
		return codexLimitSample{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return codexLimitSample{}, false
	}
	s := codexLimitSample{at: at}
	if rl.PlanType != nil {
		s.plan = strings.ToLower(strings.TrimSpace(*rl.PlanType))
	}
	for _, w := range []*codexLimitWindow{rl.Primary, rl.Secondary} {
		if w != nil {
			s.windows = appendCodexWindow(s.windows, w.UsedPercent, w.WindowMinutes, w.ResetsAt)
		}
	}
	return s, len(s.windows) > 0
}

func appendCodexWindow(windows []proto.UsageWindow, usedPercent *float64, minutes *int, resetsAt *int64) []proto.UsageWindow {
	if usedPercent == nil || minutes == nil || *minutes <= 0 {
		return windows
	}
	win := proto.UsageWindow{Label: proto.WindowLabel(*minutes), WindowMinutes: *minutes, UsedPercent: clampPercent(*usedPercent)}
	if resetsAt != nil && *resetsAt > 0 {
		t := time.Unix(*resetsAt, 0).UTC()
		win.ResetsAt = &t
	}
	return append(windows, win)
}

func clampPercent(p float64) float64 {
	if math.IsNaN(p) || p < 0 {
		return 0
	}
	return math.Min(p, 100)
}

// claudeStatusWindows are the rate_limits keys of Claude Code's status line input and the length of each window.
var claudeStatusWindows = []struct {
	key     string
	minutes int
}{{"five_hour", 5 * 60}, {"seven_day", 7 * 24 * 60}}

// parseClaudeStatusLimits reads what a status line wrapper dropped: Claude Code's status line JSON (or just its
// rate_limits field) with five_hour / seven_day {used_percentage, resets_at}. mod is when it was written. The field
// is described in Claude Code's changelog ("rate_limits … 5-hour and 7-day windows with used_percentage and
// resets_at"); resets_at is read as epoch seconds (milliseconds and RFC 3339 are accepted too).
func parseClaudeStatusLimits(data []byte, mod, now time.Time) (proto.UsageAccount, bool) {
	var in struct {
		RateLimits map[string]json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(data, &in) != nil {
		return proto.UsageAccount{}, false
	}
	var wins []proto.UsageWindow
	for _, def := range claudeStatusWindows {
		raw, ok := in.RateLimits[def.key]
		if !ok {
			continue
		}
		var w struct {
			UsedPercentage *float64        `json:"used_percentage"`
			ResetsAt       json.RawMessage `json:"resets_at"`
		}
		if json.Unmarshal(raw, &w) != nil || w.UsedPercentage == nil {
			continue
		}
		win := proto.UsageWindow{Label: proto.WindowLabel(def.minutes), WindowMinutes: def.minutes, UsedPercent: clampPercent(*w.UsedPercentage)}
		if t, ok := transcript.ParseResetsAt(w.ResetsAt); ok {
			win.ResetsAt = &t
		}
		wins = append(wins, win)
	}
	wins = liveWindows(wins, now)
	if len(wins) == 0 {
		return proto.UsageAccount{}, false
	}
	return proto.UsageAccount{Provider: "claude", Name: "Claude", Windows: wins, SampledAt: mod.UTC()}, true
}

// parseClaudeStatusAccount reads the persona_account object a local collector may write beside rate_limits
// (docs/server/usage-windows.md "Account details"): the email and plan of the account the windows are for. nil when the
// drop has none, or only empty or oversized values.
func parseClaudeStatusAccount(data []byte) *proto.UsageAccountDetails {
	var in struct {
		Account *proto.UsageAccountDetails `json:"persona_account"`
	}
	if json.Unmarshal(data, &in) != nil || in.Account == nil {
		return nil
	}
	email, plan := strings.TrimSpace(in.Account.Email), strings.TrimSpace(in.Account.Plan)
	if len(email) > 254 {
		email = ""
	}
	if len(plan) > 64 {
		plan = ""
	}
	if email == "" && plan == "" {
		return nil
	}
	return &proto.UsageAccountDetails{Email: email, Plan: plan}
}
