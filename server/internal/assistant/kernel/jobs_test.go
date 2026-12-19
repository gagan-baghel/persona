package kernel

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestJobsJoinAnOwnerBeforeReopening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var enabled atomic.Bool
		enabled.Store(true)
		started := make(chan struct{}, 2)
		canceled := make(chan bool, 2)
		release := make(chan struct{}, 2)
		otherStarted := make(chan struct{}, 2)
		otherStopped := make(chan struct{}, 2)
		working := modapi.BackgroundJob{Owner: "working", Name: "work", Run: func(ctx context.Context) error {
			started <- struct{}{}
			<-ctx.Done()
			canceled <- enabled.Load()
			<-release
			return ctx.Err()
		}}
		other := modapi.BackgroundJob{Owner: "other", Name: "other-work", Run: func(ctx context.Context) error {
			otherStarted <- struct{}{}
			<-ctx.Done()
			otherStopped <- struct{}{}
			return ctx.Err()
		}}
		var jobs Jobs
		stop := jobs.Start(t.Context(), func() []modapi.BackgroundJob {
			if enabled.Load() {
				return []modapi.BackgroundJob{working, other}
			}
			return []modapi.BackgroundJob{other}
		}, t.Logf)
		<-started
		<-otherStarted

		enabled.Store(false)
		reopening := make(chan struct{})
		go func() {
			jobs.Reconcile()
			enabled.Store(true)
			jobs.Reconcile()
			close(reopening)
		}()
		if <-canceled {
			t.Error("job observed its owner enabled after cancellation")
		}
		synctest.Wait()
		select {
		case <-reopening:
			t.Error("reconcile completed before the old job exited")
		default:
		}
		release <- struct{}{}
		<-reopening
		<-started
		if len(otherStarted) != 0 || len(otherStopped) != 0 {
			t.Error("reconcile interrupted the unchanged owner")
		}

		shutdown := make(chan struct{})
		go func() {
			stop()
			close(shutdown)
		}()
		<-canceled
		<-otherStopped
		synctest.Wait()
		select {
		case <-shutdown:
			t.Error("shutdown completed before all owners exited")
		default:
		}
		release <- struct{}{}
		<-shutdown
	})
}
