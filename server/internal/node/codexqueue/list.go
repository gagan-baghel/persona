package codexqueue

import (
	"context"
	"errors"
)

// MaxQueuePages bounds how many cursor pages ListAll follows for one thread.
const MaxQueuePages = 32

// ErrQueueTooManyPages reports that a thread's queue listing exceeded MaxQueuePages.
var ErrQueueTooManyPages = errors.New("codex queue listing has too many pages")

// QueueCall is the app-server request seam (thread/queue/list and its cursor).
type QueueCall func(ctx context.Context, method string, params any, result any) error

type queueListParams struct {
	ThreadID string `json:"threadId"`
	Cursor   string `json:"cursor,omitempty"`
}

type queueListPage struct {
	Data       []Entry `json:"data"`
	NextCursor string  `json:"nextCursor"`
}

// ListAll pages every queue entry for one thread, following nextCursor until
// the app-server reports the end.
func ListAll(ctx context.Context, call QueueCall, threadID string) ([]Entry, error) {
	var all []Entry
	cursor := ""
	for range MaxQueuePages {
		var page queueListPage
		params := queueListParams{ThreadID: threadID, Cursor: cursor}
		if err := call(ctx, "thread/queue/list", params, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
	return nil, ErrQueueTooManyPages
}
