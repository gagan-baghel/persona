package local

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

const (
	partialCloneConfigRegexp = `^(remote\..+\.(promisor|partialclonefilter)|extensions\.partialclone|core\.partialclonefilter)$`
	// maxLocalObjectsMissingReasonRunes keeps the full error (including the
	// "task_workspace_local_objects_missing: " prefix) under the assistant's
	// 2048-rune cap so copyable hydration commands are never clipped mid-command.
	maxLocalObjectsMissingReasonRunes = 2000
)

type localPartialCloneInfo struct {
	PartialClone bool
	Remote       string
	Promisor     bool
	Filter       string
	FilterKey    string
}

type localRemotePartialConfig struct {
	promisor  bool
	filter    string
	filterKey string
}

type localConfigEntry struct {
	key    string
	val    string
	hasVal bool
}

// localObjectsMissingReason builds an actionable, offline-inspected diagnostic for
// local_objects_missing without leaking raw object IDs or remote credentials.
func (e *Executor) localObjectsMissingReason(ctx context.Context, r *taskworkspace.Instance) string {
	lang := i18n.From(ctx)
	if r == nil || r.CommonDir == "" {
		return i18n.T(lang, "task-workspaces.local_objects_missing")
	}
	repoPath, ref := resolveLocalMissingTarget(ctx, r)
	if repoPath == "" {
		return i18n.T(lang, "task-workspaces.local_objects_missing")
	}
	info := inspectLocalPartialClone(ctx, r.CommonDir)
	return formatLocalObjectsMissingReason(lang, repoPath, ref, info)
}

// resolveLocalMissingTarget picks a command directory and ref that are offline-verified
// to resolve to the frozen commit in r. For detached linked worktrees it selects the
// worktree whose HEAD matches the frozen commit instead of the main checkout. When no
// safe ref or worktree HEAD matches the frozen commit, it omits the ref (returning "")
// rather than pointing the user at a mismatched branch or main checkout HEAD.
func resolveLocalMissingTarget(ctx context.Context, r *taskworkspace.Instance) (string, string) {
	baseRepoPath := offlineLocalRepoPath(ctx, r.CommonDir)
	if baseRepoPath == "" {
		return "", ""
	}
	targetCommit := r.ResolvedCommit
	if targetCommit == "" && r.Input.Local != nil {
		targetCommit = r.Input.Local.Commit
	}
	if targetCommit == "" {
		return baseRepoPath, ""
	}
	if fullRef, shortRef := candidateLocalTargetRef(r); fullRef != "" {
		if tip, err := managedworkspace.RefTip(ctx, baseRepoPath, fullRef+"^{commit}"); err == nil && tip == targetCommit {
			if shortRef != "" && !localRefAmbiguous(ctx, baseRepoPath, fullRef, shortRef) {
				if shortTip, err := managedworkspace.RefTip(ctx, baseRepoPath, shortRef+"^{commit}"); err == nil && shortTip == targetCommit {
					return baseRepoPath, shortRef
				}
			}
			return baseRepoPath, fullRef
		}
	}
	if head, err := managedworkspace.RefTip(ctx, baseRepoPath, "HEAD^{commit}"); err == nil && head == targetCommit {
		return baseRepoPath, "HEAD"
	}
	if wt := findWorktreeAtCommit(ctx, r.CommonDir, r.Path, targetCommit); wt != "" {
		return wt, "HEAD"
	}
	return baseRepoPath, ""
}

func candidateLocalTargetRef(r *taskworkspace.Instance) (fullRef, shortRef string) {
	if r == nil {
		return "", ""
	}
	if name, ok := strings.CutPrefix(r.ResolvedRef, "refs/heads/"); ok && isSafeGitRefLabel(name) {
		return "refs/heads/" + name, name
	}
	if name, ok := strings.CutPrefix(r.ResolvedRef, "refs/tags/"); ok && isSafeGitRefLabel(name) {
		return "refs/tags/" + name, name
	}
	switch r.Input.RequestedRef.Kind {
	case "branch":
		name := strings.TrimPrefix(r.Input.RequestedRef.Value, "refs/heads/")
		if isSafeGitRefLabel(name) {
			return "refs/heads/" + name, name
		}
	case "tag":
		name := strings.TrimPrefix(r.Input.RequestedRef.Value, "refs/tags/")
		if isSafeGitRefLabel(name) {
			return "refs/tags/" + name, name
		}
	}
	return "", ""
}

func localRefAmbiguous(ctx context.Context, repoPath, fullRef, shortRef string) bool {
	if strings.HasPrefix(fullRef, "refs/heads/") {
		tip, err := managedworkspace.RefTip(ctx, repoPath, "refs/tags/"+shortRef)
		return err != nil || tip != ""
	}
	if strings.HasPrefix(fullRef, "refs/tags/") {
		tip, err := managedworkspace.RefTip(ctx, repoPath, "refs/heads/"+shortRef)
		return err != nil || tip != ""
	}
	return true
}

func findWorktreeAtCommit(ctx context.Context, commonDir, excludePath, targetCommit string) string {
	fields, err := managedworkspace.WorktreeList(ctx, commonDir)
	if err != nil {
		return ""
	}
	var wtPath, wtHead string
	check := func() string {
		if wtPath == "" || wtHead != targetCommit {
			return ""
		}
		p := realPath(managedworkspace.GitPath(wtPath))
		if p == "" || (excludePath != "" && managedworkspace.SamePath(p, excludePath)) {
			return ""
		}
		if managedworkspace.NoLinks(p) != nil {
			return ""
		}
		if head, err := managedworkspace.RefTip(ctx, p, "HEAD^{commit}"); err == nil && head == targetCommit {
			return p
		}
		return ""
	}
	for _, field := range fields {
		line := strings.TrimRight(field, "\r")
		if line == "" {
			if match := check(); match != "" {
				return match
			}
			wtPath, wtHead = "", ""
			continue
		}
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			if match := check(); match != "" {
				return match
			}
			wtPath, wtHead = p, ""
		} else if h, ok := strings.CutPrefix(line, "HEAD "); ok {
			wtHead = strings.TrimSpace(h)
		}
	}
	return check()
}

// offlineLocalRepoPath returns the local checkout root (or bare CommonDir) using only
// offline Git reads (GIT_NO_LAZY_FETCH=1, GIT_ALLOW_PROTOCOL=).
func offlineLocalRepoPath(ctx context.Context, commonDir string) string {
	if commonDir == "" {
		return ""
	}
	if filepath.Base(commonDir) == ".git" {
		main := filepath.Dir(commonDir)
		if top, err := managedworkspace.ReadGit(ctx, main, "rev-parse", "--show-toplevel"); err == nil && top != "" {
			return realPath(main)
		}
	}
	return commonDir
}

// inspectLocalPartialClone reads only promisor and partialclonefilter keys from the
// repository's local Git config offline; remote URLs and credentials are never read.
func inspectLocalPartialClone(ctx context.Context, commonDir string) localPartialCloneInfo {
	out, err := managedworkspace.ReadGit(ctx, commonDir, "config", "--local", "--null", "--get-regexp", partialCloneConfigRegexp)
	if err != nil && out == "" {
		return localPartialCloneInfo{}
	}
	return parseLocalPartialCloneConfig(out)
}

func splitLocalConfigEntries(raw string) []localConfigEntry {
	var entries []localConfigEntry
	if strings.ContainsRune(raw, 0) {
		for _, rec := range strings.Split(raw, "\x00") {
			if rec == "" {
				continue
			}
			key, val, hasVal := strings.Cut(rec, "\n")
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			entries = append(entries, localConfigEntry{key: key, val: strings.TrimSpace(val), hasVal: hasVal})
		}
		return entries
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, val, hasVal := strings.Cut(strings.TrimLeft(line, " \t"), " ")
		if key == "" {
			continue
		}
		entries = append(entries, localConfigEntry{key: key, val: strings.TrimSpace(val), hasVal: hasVal})
	}
	return entries
}

// parseGitBool parses Git's boolean config syntax (git-config(1)):
// a valueless key, true/yes/on (case-insensitive), or a non-zero integer is true;
// false/no/off, 0, and empty values are false.
func parseGitBool(val string, hasVal bool) bool {
	if !hasVal {
		return true
	}
	v := strings.TrimSpace(val)
	if v == "" {
		return false
	}
	switch strings.ToLower(v) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	}
	if n, err := strconv.ParseInt(v, 0, 64); err == nil {
		return n != 0
	}
	return false
}

func parseLocalPartialCloneConfig(raw string) localPartialCloneInfo {
	remotes := make(map[string]*localRemotePartialConfig)
	unsafeRemotes := make(map[string]*localRemotePartialConfig)
	ensure := func(m map[string]*localRemotePartialConfig, name string) *localRemotePartialConfig {
		cfg := m[name]
		if cfg == nil {
			cfg = &localRemotePartialConfig{}
			m[name] = cfg
		}
		return cfg
	}

	var extRemote, coreFilter string
	var unsafeExtPartial bool

	for _, entry := range splitLocalConfigEntries(raw) {
		key, val, hasVal := entry.key, entry.val, entry.hasVal
		switch {
		case strings.HasPrefix(strings.ToLower(key), "remote."):
			rest := key[len("remote."):]
			dot := strings.LastIndexByte(rest, '.')
			if dot <= 0 || dot == len(rest)-1 {
				continue
			}
			name := rest[:dot]
			field := strings.ToLower(rest[dot+1:])
			target := remotes
			safe := isSafeGitRemoteName(name)
			if !safe {
				target = unsafeRemotes
			}
			cfg := ensure(target, name)
			switch field {
			case "promisor":
				cfg.promisor = parseGitBool(val, hasVal)
			case "partialclonefilter":
				cfg.filter = safePartialCloneFilter(val)
				if safe && cfg.filter != "" {
					cfg.filterKey = "remote." + name + ".partialclonefilter"
				} else {
					cfg.filterKey = ""
				}
			}
		case strings.EqualFold(key, "extensions.partialclone"):
			if isSafeGitRemoteName(val) {
				extRemote = val
			} else if val != "" {
				unsafeExtPartial = true
			}
		case strings.EqualFold(key, "core.partialclonefilter"):
			coreFilter = safePartialCloneFilter(val)
		}
	}

	if extRemote != "" {
		cfg := ensure(remotes, extRemote)
		cfg.promisor = true
		if cfg.filter == "" && coreFilter != "" {
			cfg.filter = coreFilter
			cfg.filterKey = "core.partialclonefilter"
		}
	} else if coreFilter != "" && !unsafeExtPartial {
		hasRemoteConfig := false
		for _, cfg := range remotes {
			if cfg.filter != "" {
				hasRemoteConfig = true
				break
			}
		}
		for _, cfg := range unsafeRemotes {
			if cfg.promisor || cfg.filter != "" {
				hasRemoteConfig = true
				break
			}
		}
		if !hasRemoteConfig {
			cfg := ensure(remotes, "origin")
			cfg.filter = coreFilter
			cfg.filterKey = "core.partialclonefilter"
		}
	}

	if cfg := remotes["origin"]; cfg != nil && (cfg.promisor || cfg.filter != "") {
		return localPartialCloneInfo{
			PartialClone: true,
			Remote:       "origin",
			Promisor:     cfg.promisor,
			Filter:       cfg.filter,
			FilterKey:    cfg.filterKey,
		}
	}
	var names []string
	for name, cfg := range remotes {
		if cfg.promisor || cfg.filter != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) > 0 {
		name := names[0]
		cfg := remotes[name]
		return localPartialCloneInfo{
			PartialClone: true,
			Remote:       name,
			Promisor:     cfg.promisor,
			Filter:       cfg.filter,
			FilterKey:    cfg.filterKey,
		}
	}
	var unsafeNames []string
	for name, cfg := range unsafeRemotes {
		if cfg.promisor || cfg.filter != "" {
			unsafeNames = append(unsafeNames, name)
		}
	}
	slices.Sort(unsafeNames)
	if len(unsafeNames) > 0 {
		cfg := unsafeRemotes[unsafeNames[0]]
		filter := cfg.filter
		filterKey := ""
		if filter == "" && coreFilter != "" {
			filter = coreFilter
			filterKey = "core.partialclonefilter"
		}
		return localPartialCloneInfo{
			PartialClone: true,
			Remote:       "",
			Promisor:     cfg.promisor,
			Filter:       filter,
			FilterKey:    filterKey,
		}
	}
	if unsafeExtPartial {
		filterKey := ""
		if coreFilter != "" {
			filterKey = "core.partialclonefilter"
		}
		return localPartialCloneInfo{
			PartialClone: true,
			Remote:       "",
			Promisor:     true,
			Filter:       coreFilter,
			FilterKey:    filterKey,
		}
	}
	return localPartialCloneInfo{}
}

func formatLocalObjectsMissingReason(lang i18n.Lang, repoPath, ref string, info localPartialCloneInfo) string {
	if repoPath == "" || strings.ContainsAny(repoPath, "\r\n") {
		return i18n.T(lang, "task-workspaces.local_objects_missing")
	}
	hasSafeRef := isSafeGitRefLabel(ref)
	displayRef := ref
	if !hasSafeRef {
		displayRef = i18n.T(lang, "task-workspaces.local_objects_missing_target_commit")
	}
	quotedRepo := shellQuote(repoPath)
	if !info.PartialClone {
		msg := i18n.T(lang, "task-workspaces.local_objects_missing_corrupt", i18n.Args{
			"ref":  displayRef,
			"repo": quotedRepo,
		})
		if utf8.RuneCountInString(msg) <= maxLocalObjectsMissingReasonRunes {
			return msg
		}
		return i18n.T(lang, "task-workspaces.local_objects_missing")
	}
	mode := partialCloneModeSummary(info)
	if hasSafeRef && isSafeGitRemoteName(info.Remote) {
		hydrateCmd := fmt.Sprintf("cd %s && git rev-list --objects --no-walk --missing=print %s -- | sed -n 's/^?//p' | xargs git fetch --no-tags %s",
			quotedRepo, ref, info.Remote)
		if info.FilterKey != "" {
			unsetCmd := "git config --unset " + info.FilterKey
			msg := i18n.T(lang, "task-workspaces.local_objects_missing_partial_filter", i18n.Args{
				"mode":        mode,
				"ref":         displayRef,
				"hydrate_cmd": hydrateCmd,
				"unset_cmd":   unsetCmd,
			})
			if utf8.RuneCountInString(msg) <= maxLocalObjectsMissingReasonRunes {
				return msg
			}
		}
		msg := i18n.T(lang, "task-workspaces.local_objects_missing_partial", i18n.Args{
			"mode":        mode,
			"ref":         displayRef,
			"hydrate_cmd": hydrateCmd,
		})
		if utf8.RuneCountInString(msg) <= maxLocalObjectsMissingReasonRunes {
			return msg
		}
	} else if info.FilterKey != "" {
		unsetCmd := fmt.Sprintf("git -C %s config --unset %s", quotedRepo, info.FilterKey)
		msg := i18n.T(lang, "task-workspaces.local_objects_missing_partial_manual_filter", i18n.Args{
			"mode":      mode,
			"repo":      quotedRepo,
			"ref":       displayRef,
			"unset_cmd": unsetCmd,
		})
		if utf8.RuneCountInString(msg) <= maxLocalObjectsMissingReasonRunes {
			return msg
		}
	}
	msg := i18n.T(lang, "task-workspaces.local_objects_missing_partial_manual", i18n.Args{
		"mode": mode,
		"repo": quotedRepo,
		"ref":  displayRef,
	})
	if utf8.RuneCountInString(msg) <= maxLocalObjectsMissingReasonRunes {
		return msg
	}
	return i18n.T(lang, "task-workspaces.local_objects_missing")
}

func partialCloneModeSummary(info localPartialCloneInfo) string {
	var parts []string
	if isSafeGitRemoteName(info.Remote) && info.Remote != "origin" {
		parts = append(parts, "remote="+info.Remote)
	}
	if info.Promisor {
		parts = append(parts, "promisor=true")
	}
	if info.Filter != "" {
		parts = append(parts, "partialclonefilter="+info.Filter)
	}
	if len(parts) == 0 {
		return "promisor=true"
	}
	return strings.Join(parts, ", ")
}

func isSafeGitRefLabel(name string) bool {
	if name == "" || len(name) > 128 || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return false
	}
	if containsRawHexOID(name) {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '-' || c == '/'
		if !ok {
			return false
		}
	}
	return true
}

func isSafeGitRemoteName(name string) bool {
	if name == "" || len(name) > 64 || strings.HasPrefix(name, "-") || strings.Contains(name, "..") {
		return false
	}
	if containsRawHexOID(name) {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// containsRawHexOID reports whether s contains any contiguous 40+ hex-character
// sequence (catching both standalone and embedded SHA-1/SHA-256 object IDs).
func containsRawHexOID(s string) bool {
	run := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
			run++
			if run >= 40 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

// safePartialCloneFilter echoes only bounded, OID-free partial clone filter specs
// (blob:none, tree:<n>, blob:limit=<size>) and collapses arbitrary or OID-bearing specs.
func safePartialCloneFilter(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	low := strings.ToLower(v)
	if low == "blob:none" {
		return low
	}
	if rest, ok := strings.CutPrefix(low, "tree:"); ok && isASCIIUnsignedInt(rest) && len(rest) <= 6 {
		return low
	}
	if rest, ok := strings.CutPrefix(low, "blob:limit="); ok && len(rest) > 0 && len(rest) <= 12 {
		num := rest
		if last := rest[len(rest)-1]; last == 'k' || last == 'm' || last == 'g' {
			num = rest[:len(rest)-1]
		}
		if isASCIIUnsignedInt(num) {
			return low
		}
	}
	return "configured"
}

func isASCIIUnsignedInt(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '.' || c == '/' || c == ':' || c == '@' || c == '%' || c == '+' || c == '=' || c == ',' || c == '-'
		if !ok {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
