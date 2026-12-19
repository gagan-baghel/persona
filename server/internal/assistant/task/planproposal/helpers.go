package planproposal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// TrustStore is the minimal settings interface needed to read and remember trusted task-plan kinds.
type TrustStore interface {
	Setting(ctx context.Context, key string, dst any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// OverlapErrorBody builds the localized 409 plan_overlap response payload shared by single and multi-conflict start errors.
func OverlapErrorBody(lang i18n.Lang, count int, todoID, todoURL, title, fallbackURL string, conflicts, plan any) map[string]any {
	title = strings.TrimSpace(title)
	var msg error
	switch {
	case count > 1:
		msg = i18n.Err("assistant-tasks.plan_start_overlap_multi", i18n.Args{"count": count})
	case title != "":
		msg = i18n.Err("assistant-tasks.plan_start_overlap_suspected", i18n.Args{"title": title})
	default:
		msg = i18n.Err("assistant-tasks.plan_start_overlap_suspected_untitled")
	}
	body := apierr.LocalizedBody(http.StatusConflict, "plan_overlap", msg, lang)
	body["retryable"] = false
	if todoID != "" {
		body["todo_id"] = todoID
		if todoURL != "" {
			body["todo_url"] = todoURL
		} else if fallbackURL != "" {
			body["todo_url"] = fallbackURL
		} else if path := deeplink.Todo(todoID); path != "" {
			body["todo_url"] = path
		}
	}
	if title != "" {
		body["todo_title"] = title
	}
	if conflicts != nil {
		body["conflicts"] = conflicts
	}
	if plan != nil {
		body["plan"] = plan
	}
	return body
}

// CheckRole validates a planned task's role ("worker" or "leader"; task leaders may only plan workers).
func CheckRole(role string, byLeader bool) error {
	if role == "" {
		if byLeader {
			return errors.New(`role is required: "worker"`)
		}
		return errors.New(`role is required: "worker" or "leader"`)
	}
	if role != "worker" && role != "leader" {
		return fmt.Errorf("role %q is not one: \"worker\" or \"leader\"", role)
	}
	if byLeader && role != "worker" {
		return errors.New(`a task leader plans workers only: role must be "worker"`)
	}
	return nil
}

// AgyRestrictionLabel names why a conversation cannot opt into agy_mode.
func AgyRestrictionLabel(origin string, guest bool) string {
	if guest {
		return "guest"
	}
	if origin == "inbox" {
		return "origin:inbox"
	}
	return "restricted"
}

// StatusNames reports whether a worktree.status answer asked for of applies to want.
func StatusNames(st proto.WorktreeStatus, of, want string) bool {
	if of == want {
		return true
	}
	machine, _, _ := strings.Cut(of, "\x00")
	return st.Path != "" && proto.NodeAbs(st.Path) && machine+"\x00"+proto.NodeClean(st.Path) == want
}

// RepoOfStatus extracts the canonical main-checkout repository path from a worktree.status answer.
func RepoOfStatus(st proto.WorktreeStatus) string {
	dir := st.Path
	if st.Worktree {
		dir = st.Root
	}
	if dir == "" || !proto.NodeAbs(dir) {
		return ""
	}
	return proto.NodeClean(dir)
}

// TrustRead loads trusted task-plan kind keys from st (empty map when st is nil).
func TrustRead(ctx context.Context, st TrustStore, key string) (map[string]bool, error) {
	out := map[string]bool{}
	if st == nil {
		return out, nil
	}
	var keys []string
	ok, err := st.Setting(ctx, key, &keys)
	if err != nil {
		return nil, err
	}
	if ok {
		for _, k := range keys {
			out[k] = true
		}
	}
	return out, nil
}

// TrustRemember merges newKeys into the stored trusted task-plan kinds under mu, aborting if the prior read fails.
func TrustRemember(ctx context.Context, mu *sync.Mutex, st TrustStore, key string, newKeys []string, logf func(string, ...any)) {
	if st == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	have, err := TrustRead(ctx, st, key)
	if err != nil {
		logf("tasks: trust: not remembering %d tasks' kinds: read: %v", len(newKeys), err)
		return
	}
	for _, k := range newKeys {
		have[k] = true
	}
	keys := make([]string, 0, len(have))
	for k := range have {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if err := st.PutSetting(ctx, key, keys); err != nil {
		logf("tasks: trust: %v", err)
	}
}

// WithoutEmbeddedPlan strips an embedded "plan" key from a feed item body when the projected plan is returned separately.
func WithoutEmbeddedPlan(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil || body["plan"] == nil {
		return raw
	}
	delete(body, "plan")
	if len(body) == 0 {
		return nil
	}
	if out, err := json.Marshal(body); err == nil {
		return out
	}
	return raw
}

// TrustMode returns "read" for read-only tasks and "edit" otherwise.
func TrustMode(readonly bool) string {
	if readonly {
		return "read"
	}
	return "edit"
}

// TrustKey builds the repository-or-folder trust key for a task.
func TrustKey(machine, repo, runDir string, readonly bool) string {
	dir := repo
	if dir == "" {
		dir = runDir
	}
	return machine + "|" + dir + "|" + TrustMode(readonly)
}

// TrustFolderKey builds the exact-folder trust key for a task.
func TrustFolderKey(machine, runDir string, readonly bool) string {
	return machine + "|" + runDir + "|" + TrustMode(readonly)
}

// TaskDirCacheKey normalizes a machine + directory cache key.
func TaskDirCacheKey(machine, dir string) string {
	if dir == "" {
		return machine + "\x00"
	}
	return machine + "\x00" + proto.NodeClean(dir)
}

// CacheableWorktreeStatus reports whether st holds valid absolute paths for structural repository caching.
func CacheableWorktreeStatus(st proto.WorktreeStatus) bool {
	if st.Path == "" {
		return true
	}
	if !proto.NodeAbs(st.Path) {
		return false
	}
	return !st.Worktree || st.Root == "" || proto.NodeAbs(st.Root)
}

// StoredLaunch computes the launch choices retained on a task plan after a start attempt.
func StoredLaunch(ran models.StartPick, callerPick *models.StartPick, filledPreset, filledEffort, filledUltracode, filledAgyMode bool, named models.StartNamed, callerPerm *string) models.StartPick {
	if callerPick == nil {
		return ran
	}
	own := *callerPick
	kept := ran
	kept.Launcher, kept.Model, kept.Effort, kept.Speed, kept.Tier = own.Launcher, own.Model, own.Effort, own.Speed, own.Tier
	if filledPreset {
		kept.Permission = own.Permission
		if callerPerm != nil && *callerPerm == "" {
			kept.Permission = ran.Permission
		}
	}
	if !filledPreset {
		if named.Launcher {
			kept.Launcher, kept.Tier = ran.Launcher, ""
		}
		if named.NoModel {
			kept.Model = ""
		}
		if named.Effort && !filledEffort {
			kept.Effort = ran.Effort
		}
	}
	if filledUltracode {
		kept.Ultracode = models.CopyBool(own.Ultracode)
	}
	if filledAgyMode {
		kept.AgyMode = models.CopyString(own.AgyMode)
	}
	return kept
}
