package supervisequeue

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

type reportStore interface {
	Setting(context.Context, string, any) (bool, error)
	PutSetting(context.Context, string, any) error
}

// ErrReportPending leaves the original report in the transport queue.
var ErrReportPending = errors.New("report confirmation is pending, retry with the same report ID")

// Report receipts are immutable once committed. A small lock set serializes the initial read/write race without
// retaining one mutex for every report UUID over the manager's lifetime.
var reportReceiptLocks [64]sync.Mutex

func lockReportReceipt(key string) func() {
	var hash uint64 = 1469598103934665603
	for i := 0; i < len(key); i++ {
		hash ^= uint64(key[i])
		hash *= 1099511628211
	}
	lock := &reportReceiptLocks[hash%uint64(len(reportReceiptLocks))]
	lock.Lock()
	return lock.Unlock
}

// BeginReport serializes the receipt lookup and the application of one
// report. A nil finish means the caller must return the old answer or error.
// Otherwise defer finish with the named return values before applying any
// effects. Only a successful report may create the receipt.
func BeginReport(ctx context.Context, store reportStore, todo, machine, session, id, originalTodo string, at, linked time.Time) (
	key, previous string, finish func(*string, *error), err error,
) {
	if len(id) != 36 || strings.ContainsAny(id, "/\\") || at.IsZero() {
		return "", "", nil, errors.New("invalid report receipt identity")
	}
	if originalTodo != "" && originalTodo != todo {
		return "", "", nil, errors.New("the worker report belongs to a different task")
	}
	key = "assistant.worker_report." + todo + "." + machine + "." + session + "." + id
	unlock := lockReportReceipt(key)
	if store != nil {
		found, err := store.Setting(ctx, key, &previous)
		if err != nil {
			unlock()
			return "", "", nil, errors.Join(ErrReportPending, err)
		}
		if found {
			unlock()
			return key, previous, nil, nil
		}
	}
	if !linked.IsZero() && at.Before(linked) {
		unlock()
		return "", "", nil, errors.New("the report predates the current task assignment")
	}
	finish = func(answer *string, reportErr *error) {
		defer unlock()
		if *reportErr == nil && store != nil {
			if err := store.PutSetting(ctx, key, *answer); err != nil {
				*reportErr = errors.Join(ErrReportPending, err)
			}
		}
	}
	return key, "", finish, nil
}
