package nodekit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// JobTimeout bounds one background install/grant/open job. The durations are the node's historical ones and stay
// shared by the Cua Driver and ego slots.
var JobTimeout = map[string]time.Duration{"install": 15 * time.Minute, "grant": 10 * time.Minute, "open": time.Minute}

// JobVerbs say a job's kind in Chinese, for the "…in progress, wait for it to finish" refusal. They are the node's
// existing user-facing words; moving the slot keeps them byte-for-byte.
var JobVerbs = map[string]string{"install": "安装", "grant": "请求授权", "open": "打开"}

// JobSlot is one background job at a time (an install, a grant…): the running one, or the last. Cua Driver and ego
// lite each have their own slot (node root's cuaJob and the computer-use module's egoJob).
type JobSlot struct {
	mu     sync.Mutex
	job    *proto.ComputerJob
	cancel context.CancelFunc
}

// Current returns a copy of the slot's running or last job, nil when none ran.
func (s *JobSlot) Current() *proto.ComputerJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	j := *s.job
	return &j
}

// Start runs run in the background as the slot's job of kind; one at a time. then, when set, runs after a success.
func (s *JobSlot) Start(kind string, run func(ctx context.Context, step func(string)) error, then func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.job; j != nil && j.State == "running" {
		return fmt.Errorf("正在%s，等它做完", JobVerbs[j.Kind])
	}
	ctx, cancel := context.WithTimeout(context.Background(), JobTimeout[kind])
	job := &proto.ComputerJob{Kind: kind, State: "running", Started: time.Now().UTC()}
	s.job, s.cancel = job, cancel
	go func() {
		defer cancel()
		err := run(ctx, func(step string) {
			s.mu.Lock()
			job.Step = step
			s.mu.Unlock()
		})
		s.mu.Lock()
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			job.State, job.Step = "cancelled", ""
		case err != nil:
			job.State, job.Error = "failed", err.Error()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				job.Error = "超时（" + JobTimeout[kind].String() + "）"
			}
		default:
			job.State, job.Step = "done", ""
		}
		s.mu.Unlock()
		if job.State == "done" && then != nil {
			then()
		}
	}()
	return nil
}

// CancelInstall stops a running install (a grant or an open waits on the Mac's own windows: closing those is the
// user's).
func (s *JobSlot) CancelInstall() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.job; j == nil || j.State != "running" || j.Kind != "install" {
		return false
	}
	s.cancel()
	return true
}

// Reset cancels any running job and clears the slot, so a later job starts fresh. It is for test teardown (the slots
// are process singletons); production code cancels a job through CancelInstall.
func (s *JobSlot) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.State == "running" && s.cancel != nil {
		s.cancel()
	}
	s.job = nil
	s.cancel = nil
}
