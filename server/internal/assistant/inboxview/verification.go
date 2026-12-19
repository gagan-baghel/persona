package inboxview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"sync"
)

// Verification collects stale row diagnostics when the manager's test harness
// checks each cached row against an independent encoding.
type Verification struct {
	mu    sync.Mutex
	notes []string
}

func (v *Verification) Check(id string, kept []byte, item any) {
	fresh, err := json.Marshal(item)
	if err != nil || bytes.Equal(fresh, kept) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.notes) < 20 {
		v.notes = append(v.notes, fmt.Sprintf("inbox item %s listed from stale bytes\nkept:  %s\nfresh: %s\n%s", id, kept, fresh, debug.Stack()))
	}
}

func (v *Verification) Taken() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := v.notes
	v.notes = nil
	return out
}
