package schedule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
)

func taskDefinitionDigest(t Task) string {
	sum := sha256.Sum256(canonicalTaskDefinition(t))
	return hex.EncodeToString(sum[:])
}

// SnapshotTask returns the serialized Task snapshot and its canonical definition digest for id.
func (c *Component) SnapshotTask(ctx context.Context, id string) (json.RawMessage, string, error) {
	sc, err := c.LockedSchedule(ctx)
	if err != nil {
		return nil, "", err
	}
	i := sc.IndexLocked(id)
	if i < 0 {
		sc.Mu.Unlock()
		return nil, "", nil
	}
	task := sc.Tasks[i]
	sc.Mu.Unlock()
	raw, err := json.Marshal(task)
	if err != nil {
		return nil, "", err
	}
	return raw, taskDefinitionDigest(task), nil
}

// ResolveTaskDigest locates the task modified or newly created by an autonomous schedule tool call
// and returns its task ID plus canonical definition digest for dirty-write-checked rollback.
func (c *Component) ResolveTaskDigest(ctx context.Context, preferredID, title string) (string, string, error) {
	sc, err := c.LockedSchedule(ctx)
	if err != nil {
		return "", "", err
	}
	defer sc.Mu.Unlock()
	if preferredID != "" {
		if i := sc.IndexLocked(preferredID); i >= 0 {
			return sc.Tasks[i].ID, taskDefinitionDigest(sc.Tasks[i]), nil
		}
		return "", "", nil
	}
	wantTitle := strings.TrimSpace(title)
	for i := len(sc.Tasks) - 1; i >= 0; i-- {
		t := sc.Tasks[i]
		if wantTitle == "" || strings.TrimSpace(t.Title) == wantTitle || strings.TrimSpace(t.Label()) == wantTitle {
			return t.ID, taskDefinitionDigest(t), nil
		}
	}
	return "", "", nil
}

// RollbackTask reverts an autonomously created or edited scheduled task after verifying that its
// current canonical definition still matches expectedAfterDigest (dirty-write guard).
func (c *Component) RollbackTask(ctx context.Context, action, taskID string, beforeRaw json.RawMessage, expectedAfterDigest string) error {
	sc, err := c.LockedSchedule(ctx)
	if err != nil {
		return err
	}
	i := sc.IndexLocked(taskID)
	if i < 0 {
		sc.Mu.Unlock()
		return fmt.Errorf("%w: scheduled task %s no longer exists", autonomy.ErrRollbackConflict, taskID)
	}
	cur := sc.Tasks[i]
	if taskDefinitionDigest(cur) != expectedAfterDigest {
		sc.Mu.Unlock()
		return fmt.Errorf("%w: scheduled task %s changed since audited action", autonomy.ErrRollbackConflict, taskID)
	}
	tasks := slices.Clone(sc.Tasks)
	switch action {
	case recurringConsentCreate:
		tasks = slices.Delete(tasks, i, i+1)
	case recurringConsentEdit, recurringConsentPromote:
		var prev Task
		if len(beforeRaw) == 0 || json.Unmarshal(beforeRaw, &prev) != nil {
			sc.Mu.Unlock()
			return autonomy.ErrNotReversible
		}
		tasks[i] = prev
	default:
		sc.Mu.Unlock()
		return autonomy.ErrNotReversible
	}
	err = c.SaveLocked(sc, tasks)
	sc.Mu.Unlock()
	if err != nil {
		return err
	}
	c.BroadcastSchedule()
	return nil
}
