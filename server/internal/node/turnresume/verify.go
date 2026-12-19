package turnresume

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Deps is the node-root surface the cold resume verification needs. The root
// *Node satisfies it with compact adapters in the root package. ProcState is
// the one locked read of the live process; alive/disabled/busy are the three
// facts the resume and re-ask guards branch on.
type Deps interface {
	StopCause(id string) proto.StopCause
	ProcState(id string) (alive, toolsDisabled, busy bool)
	RunnerSlot(id string) (done <-chan struct{}, finished, present bool)
	Transcript(id string) (*transcript.File, error)
	Refresh(id string, f *transcript.File) error
	EchoTag(id string, items []proto.Item) []proto.Item
	Refusal(code, reason string) error
}

// Current runs under the conversation typing lock. Unlike ordinary answer_again
// it requires the old process to be gone: a live runner may still consume the
// model result or perform another tool step.
func Current(ctx context.Context, d Deps, id string, req *Request) error {
	changed := func(reason string) error { return d.Refusal(assistantwire.CodeAnswerAgainChanged, reason) }
	if !req.Valid() {
		return changed("incomplete automatic resume fence")
	}
	if cause := d.StopCause(id); cause == proto.StopUser || cause == proto.StopExit {
		return changed("the owner stopped the turn")
	}
	if alive, _, _ := d.ProcState(id); alive {
		return changed("the previous assistant process is still alive")
	}
	if done, finished, present := d.RunnerSlot(id); present {
		if finished {
			select {
			case <-done:
			case <-ctx.Done():
				return changed("the previous runner is still retiring")
			case <-time.After(2 * time.Second):
				return changed("the previous runner is still retiring")
			}
		} else {
			return changed("the previous runner is still alive")
		}
	}
	f, err := d.Transcript(id)
	if err != nil {
		return changed("the original transcript is unavailable")
	}
	if err := d.Refresh(id, f); err != nil {
		return err
	}
	items, hasMore := ScopeItems(f)
	items = d.EchoTag(id, items)
	boundary, reason := transcript.AssessTurnResume(items, hasMore, req.OwnerID(), req.OwnerHash())
	if reason != transcript.TurnResumeEligible || boundary.LastItemID() != req.After() {
		return changed(reason)
	}
	if int64(boundary.LastSeq()) != req.Checkpoint() {
		return changed("the transcript moved since the manager checkpoint")
	}
	return nil
}

// ScopeItems pages exchange windows back far enough to find the owner's
// interrupted segment. Persona context snapshots and supervisor rounds inserted
// after the kill each count as a page prompt for PageTurns, so a single turns:1
// page can hide the owner input entirely.
func ScopeItems(f *transcript.File) ([]proto.Item, bool) {
	const maxPages = 6
	var merged []proto.Item
	seen := map[string]bool{}
	beforeSeq := 0
	hasMore := false
	for range maxPages {
		page, more, _ := f.PageTurns(beforeSeq, 3, 2000)
		hasMore = more
		if len(page) == 0 {
			break
		}
		for _, it := range page {
			key := it.ID
			if key == "" {
				key = fmt.Sprintf("%d:%s:%s", it.Seq, it.Kind, it.ToolUseID)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, it)
		}
		if !more {
			break
		}
		oldest := page[0].Seq
		if oldest <= 0 || (beforeSeq > 0 && oldest >= beforeSeq) {
			break
		}
		beforeSeq = oldest
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	return merged, hasMore
}

// ClaudeToolArgs mounts no MCP server and exposes no built-in tool. The
// PreToolUse deny is a second fence if profile settings re-enable one.
func ClaudeToolArgs() []string {
	return []string{"--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config", "--tools", "", "--disallowedTools", "*"}
}
