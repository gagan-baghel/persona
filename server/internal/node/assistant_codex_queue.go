package node

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/node/codexqueue"
	"github.com/nwverse/persona/server/internal/proto"
)

// Codex-backed Persona conversations (assistant: true, agent: "codex") run a
// private `codex app-server` whose codexConn is p.cx. Their queued follow-ups
// live in that app-server's persistent thread queue (#40262), the same wire
// queue the shared app-server route path drives (codex_queue_sendnow.go), but
// the owner is the assistant process's own connection rather than a codexRemote
// in n.codices. These helpers drive p.cx directly and project the queue into
// the same short-TTL text cache (n.codexQueues) the session list reads.

type assistantCodexQueuePage struct {
	Data       []assistantCodexQueueEntry `json:"data"`
	NextCursor string                     `json:"nextCursor"`
}

// assistantCodexQueueEntry is one thread/queue/list item with its raw input
// preserved so an edit can re-add the exact submission (images and all).
type assistantCodexQueueEntry struct {
	ID                  string           `json:"id"`
	ClientUserMessageID string           `json:"clientUserMessageId"`
	Input               []map[string]any `json:"input"`
}

func (e assistantCodexQueueEntry) HasID() bool { return e.ID != "" }

// Text concatenates every text input item, matching codexqueue.Entry.Text so
// planning against the wire queue behaves like the shared route path.
func (e assistantCodexQueueEntry) Text() string {
	var out []string
	for _, in := range e.Input {
		if t, _ := in["type"].(string); t != "text" {
			continue
		}
		if txt, _ := in["text"].(string); txt != "" {
			out = append(out, txt)
		}
	}
	return strings.Join(out, "\n")
}

// TextOnly reports whether the submission carries only text inputs. A queued
// entry with an image/skill cannot be steered text-only without dropping it.
func (e assistantCodexQueueEntry) TextOnly() bool {
	if len(e.Input) == 0 {
		return false
	}
	for _, in := range e.Input {
		if t, _ := in["type"].(string); t != "text" {
			return false
		}
	}
	return true
}

// assistantCodexInputText joins the text items of an outgoing input payload the
// same way assistantCodexQueueEntry.Text does, for the optimistic cache warm.
func assistantCodexInputText(input []map[string]any) string {
	var out []string
	for _, in := range input {
		if t, _ := in["type"].(string); t != "text" {
			continue
		}
		if txt, _ := in["text"].(string); txt != "" {
			out = append(out, txt)
		}
	}
	return strings.Join(out, "\n")
}

func assistantCodexQueueListAll(ctx context.Context, c *codexConn, threadID string) ([]assistantCodexQueueEntry, error) {
	var all []assistantCodexQueueEntry
	cursor := ""
	for range codexQueueMaxPages {
		params := map[string]any{"threadId": threadID}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page assistantCodexQueuePage
		if err := c.call(ctx, "thread/queue/list", params, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
	return nil, refusal("send_now_unrecognized", "Codex's queue has too many pages to check for a unique message.", nil)
}

// assistantCodexTurnState resolves a running turn id and the paused-after-
// interruption flag from the app-server's thread/read, mirroring
// codexRemote.turnState for the assistant's private connection.
func assistantCodexTurnState(ctx context.Context, c *codexConn, threadID string) (turnID string, interrupted bool, ok bool) {
	var reply struct {
		Thread remoteThreadData `json:"thread"`
	}
	if err := c.call(ctx, "thread/read", map[string]any{
		"threadId": threadID, "includeTurns": true,
	}, &reply); err != nil {
		return "", false, false
	}
	for _, t := range reply.Thread.Turns {
		if t.Status == "inProgress" {
			return t.ID, false, true
		}
	}
	if n := len(reply.Thread.Turns); n > 0 {
		return "", reply.Thread.Turns[n-1].Status == "interrupted", true
	}
	return "", false, true
}

// rememberAssistantCodexQueue replaces the cached projection with the wire
// queue's full texts. The cache keeps full wire text (context included) so
// Send-now planning matches exactly; display strips the context blocks.
func (n *Node) rememberAssistantCodexQueue(ctx context.Context, c *codexConn, threadID string) {
	if c == nil || threadID == "" {
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	entries, err := assistantCodexQueueListAll(listCtx, c, threadID)
	if err != nil {
		return
	}
	texts := make([]string, 0, len(entries))
	for _, e := range entries {
		if tx := e.Text(); tx != "" {
			texts = append(texts, tx)
		}
	}
	n.codexQueues.Remember(threadID, texts, time.Now())
}

// refreshAssistantCodexQueue schedules a coalesced, generation-fenced wire
// refresh for a queue/changed notification. The shared WireCache is typed on
// *codexRemote; a carrier carrying only this connection's wire is enough for
// listCodexQueueSnapshot, which uses wire.call and a background context.
func (n *Node) refreshAssistantCodexQueue(c *codexConn, threadID string) {
	if c == nil || threadID == "" {
		return
	}
	carrier := &codexRemote{wire: c}
	n.codexQueues.Refresh(threadID, carrier, listCodexQueueSnapshot,
		func(_ *codexRemote, _ []string) { n.notifySessionsSoon() })
}

// assistantCodexSendNow delivers the first/unique queued message immediately.
// While a turn runs it steers the matching entry and removes it from the queue;
// on a paused/idle thread it starts the stored submission intact (#40262).
func (n *Node) assistantCodexSendNow(ctx context.Context, p *assistantProc) error {
	c := p.cx
	if c == nil {
		return refusal("queue_unsupported", "this conversation's agent takes messages as they come: nothing waits", nil)
	}
	c.mu.Lock()
	thread := c.threadID
	turnID := c.turnID
	endedTurn := c.endedTurnID
	c.mu.Unlock()
	if thread == "" {
		return refusal("nothing_queued", "nothing is queued for the conversation any more", nil)
	}
	entries, err := assistantCodexQueueListAll(ctx, c, thread)
	if err != nil {
		return refusal("codex_read_only", "Persona could not read Codex's queue: "+err.Error(), nil)
	}
	if len(entries) == 0 {
		return refusal("nothing_queued", "nothing is queued for the conversation any more", nil)
	}
	want := ""
	if cached, fresh := n.codexCachedQueue(thread); fresh && len(cached) > 0 {
		want = cached[0]
	}
	activeTurn := turnID != "" && turnID != endedTurn
	interrupted := false
	if !activeTurn {
		if id, paused, ok := assistantCodexTurnState(ctx, c, thread); ok {
			interrupted = paused
			if id != "" {
				activeTurn, turnID = true, id
			}
		}
	}
	if want == "" && len(entries) > 0 {
		want = entries[0].Text()
	}
	if activeTurn {
		entry, perr := codexqueue.PlanCodexQueuedNow(want, entries)
		if perr != nil {
			return perr
		}
		if err := c.call(ctx, "turn/steer", map[string]any{
			"threadId":       thread,
			"expectedTurnId": turnID,
			"input":          []map[string]any{{"type": "text", "text": entry.Text(), "text_elements": []any{}}},
		}, nil); err != nil {
			return err
		}
		if err := c.call(ctx, "thread/queue/delete", map[string]any{
			"threadId":           thread,
			"queuedSubmissionId": entry.ID,
		}, nil); err != nil {
			return refusal("send_now_in_doubt",
				"the Codex message was sent into the running turn but could not be removed from its queue: "+err.Error(),
				map[string]any{"delivered": "unknown"})
		}
		// The delete receipt alone is not enough: verify the submission is actually gone, as the
		// shared driver does, so a stale entry cannot be delivered again at turn end.
		after, lerr := assistantCodexQueueListAll(ctx, c, thread)
		if lerr != nil {
			return refusal("send_now_in_doubt",
				"the Codex message was steered in but Persona could not verify its queue removal: "+lerr.Error(),
				map[string]any{"delivered": "unknown"})
		}
		for _, e := range after {
			if e.ID == entry.ID {
				return refusal("send_now_in_doubt",
					"the Codex message was steered in but the queue still lists it",
					map[string]any{"delivered": "unknown"})
			}
		}
		texts := make([]string, 0, len(after))
		for _, e := range after {
			if tx := e.Text(); tx != "" {
				texts = append(texts, tx)
			}
		}
		n.codexQueues.Remember(thread, texts, time.Now())
		n.notifySessions()
		return nil
	}

	// No running turn. Codex pauses auto-drain only after an interrupted turn; a normally
	// completed turn already drained its queue, so there is nothing safe to start here.
	if !interrupted {
		return refusal("send_now_unsupported",
			"the Codex turn just ended, so Send now cannot steer into it without starting a new turn", nil)
	}
	entry, perr := codexqueue.PlanCodexQueuedStart(want, entries)
	if perr != nil {
		return perr
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := c.call(ctx, "thread/queue/start", map[string]any{
		"threadId":           thread,
		"queuedSubmissionId": entry.ID,
	}, &started); err != nil {
		var rejected *codexError
		if errors.As(err, &rejected) {
			return refusal("send_now_unsupported", rejected.Error(), nil)
		}
		return err
	}
	c.mu.Lock()
	if started.Turn.ID != "" {
		c.turnID = started.Turn.ID
		c.endedTurnID = ""
	}
	c.mu.Unlock()
	p.mu.Lock()
	p.busy = true
	p.turnInterrupted = false
	p.lastActive = time.Now()
	p.mu.Unlock()
	n.rememberAssistantCodexQueue(ctx, c, thread)
	n.notifySessions()
	return nil
}

// assistantCodexQueueImages loads the local images referenced by queued entries
// for the edit answer's composer restore. Missing/unreadable files are skipped.
func assistantCodexQueueImages(entries []assistantCodexQueueEntry) [][]proto.Image {
	var out [][]proto.Image
	found := false
	for _, e := range entries {
		var imgs []proto.Image
		for _, in := range e.Input {
			if t, _ := in["type"].(string); t != "localImage" {
				continue
			}
			path, _ := in["path"].(string)
			if path == "" {
				continue
			}
			if img := loadAssistantCodexQueueImage(path); img != nil {
				imgs = append(imgs, *img)
				found = true
			}
		}
		out = append(out, imgs)
	}
	if !found {
		return nil
	}
	return out
}

const assistantCodexQueueImageMax = 32 << 20

func loadAssistantCodexQueueImage(path string) *proto.Image {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > assistantCodexQueueImageMax {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, assistantCodexQueueImageMax+1))
	if err != nil || len(data) > assistantCodexQueueImageMax {
		return nil
	}
	mime := http.DetectContentType(data)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		mime = "image/png"
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	case ".gif":
		mime = "image/gif"
	case ".webp":
		mime = "image/webp"
	case ".heic":
		mime = "image/heic"
	}
	return &proto.Image{Mime: mime, Data: base64.StdEncoding.EncodeToString(data)}
}

// assistantCodexEditQueue applies the same keep-index contract as
// assistantEditQueue against the Codex persistent queue: omitted entries are
// deleted, and a reorder deletes the moved suffix and re-adds the kept entries
// in the new order with their original inputs (#40262).
func (n *Node) assistantCodexEditQueue(ctx context.Context, p *assistantProc, keep []int) (assistantQueueEdit, error) {
	c := p.cx
	if c == nil {
		return assistantQueueEdit{}, refusal("queue_unsupported", "this conversation's agent takes messages as they come: nothing waits", nil)
	}
	c.mu.Lock()
	thread := c.threadID
	c.mu.Unlock()
	if thread == "" {
		return assistantQueueEdit{}, refusal("nothing_queued", "nothing is queued for the conversation any more", nil)
	}
	entries, err := assistantCodexQueueListAll(ctx, c, thread)
	if err != nil {
		return assistantQueueEdit{}, refusal("codex_read_only", "Persona could not read Codex's queue: "+err.Error(), nil)
	}
	if len(entries) == 0 {
		return assistantQueueEdit{}, refusal("nothing_queued", "nothing is queued for the conversation any more", nil)
	}
	answer := assistantQueueEdit{
		Queue:  make([]string, len(entries)),
		Images: assistantCodexQueueImages(entries),
	}
	for i, e := range entries {
		answer.Queue[i] = codexqueue.DisplayText(e.Text())
	}
	seen := map[int]bool{}
	for _, k := range keep {
		if k < 0 || k >= len(entries) || seen[k] {
			return answer, refusal("queue_changed", "the queue changed meanwhile: look again", nil)
		}
		seen[k] = true
	}
	same := 0
	for same < len(keep) && keep[same] == same {
		same++
	}
	var drop, again []int
	if slices.IsSorted(keep[same:]) {
		for i := same; i < len(entries); i++ {
			if !seen[i] {
				drop = append(drop, i)
			}
		}
	} else {
		for i := same; i < len(entries); i++ {
			drop = append(drop, i)
		}
		again = keep[same:]
	}
	deleted := map[int]bool{}
	for _, i := range drop {
		var result struct {
			Deleted bool `json:"deleted"`
		}
		if err := c.call(ctx, "thread/queue/delete", map[string]any{
			"threadId":           thread,
			"queuedSubmissionId": entries[i].ID,
		}, &result); err != nil {
			return answer, err
		}
		if !result.Deleted {
			// Codex already took the entry: the queue moved under us.
			n.refreshAssistantCodexQueue(c, thread)
			return answer, refusal("queue_changed", "the Codex queue changed meanwhile: look again", nil)
		}
		deleted[i] = true
	}
	for _, i := range again {
		if !deleted[i] {
			continue // it went in already: never re-add twice
		}
		if err := c.call(ctx, "thread/queue/add", map[string]any{
			"threadId":            thread,
			"clientUserMessageId": newUUID(),
			"input":               entries[i].Input,
		}, nil); err != nil {
			return answer, err
		}
	}
	n.rememberAssistantCodexQueue(ctx, c, thread)
	n.notifySessions()
	return answer, nil
}
