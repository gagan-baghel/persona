package kernel

import (
	"context"
	"errors"
	"sync"

	"github.com/nwverse/persona/server/internal/modapi"
)

// Jobs owns the running background jobs of one manager. Each registered owner has one child context and one
// completion signal for all its jobs. The zero value accepts publications before the manager starts.
type Jobs struct {
	mu      sync.Mutex
	ctx     context.Context
	current func() []modapi.BackgroundJob
	logf    func(string, ...any)
	running map[string]jobGroup
}

type jobGroup struct {
	cancel context.CancelFunc
	done   <-chan struct{}
}

// Start binds the jobs to the manager's Run context and returns a shutdown function that joins them.
// current reads the published job list and must not perform I/O. It is sampled under mu so a publication
// concurrent with startup is observed either here or by Reconcile.
func (j *Jobs) Start(ctx context.Context, current func() []modapi.BackgroundJob, logf func(string, ...any)) func() {
	j.mu.Lock()
	j.ctx, j.current, j.logf = ctx, current, logf
	j.running = make(map[string]jobGroup)
	j.start(groupJobs(current()))
	j.mu.Unlock()
	return j.stop
}

// Reconcile runs after publication, on the serialized settings writer. Keep stopping owners visible to shutdown
// until their work has exited. Jobs may read the newly published state or use their ports as they unwind.
func (j *Jobs) Reconcile() {
	j.mu.Lock()
	if j.ctx == nil || j.ctx.Err() != nil {
		j.mu.Unlock()
		return
	}
	wanted := groupJobs(j.current())
	removed := make(map[string]jobGroup)
	for owner, group := range j.running {
		if len(wanted[owner]) == 0 {
			removed[owner] = group
		}
	}
	j.mu.Unlock()

	stopJobs(removed)

	j.mu.Lock()
	defer j.mu.Unlock()
	for owner := range removed {
		delete(j.running, owner)
	}
	j.start(wanted)
}

func groupJobs(jobs []modapi.BackgroundJob) map[string][]modapi.BackgroundJob {
	byOwner := make(map[string][]modapi.BackgroundJob)
	for _, job := range jobs {
		byOwner[job.Owner] = append(byOwner[job.Owner], job)
	}
	return byOwner
}

func (j *Jobs) start(wanted map[string][]modapi.BackgroundJob) {
	if j.ctx == nil || j.ctx.Err() != nil {
		return
	}
	for owner, jobs := range wanted {
		if _, running := j.running[owner]; running {
			continue
		}
		ctx, cancel := context.WithCancel(j.ctx)
		done := make(chan struct{})
		j.running[owner] = jobGroup{cancel: cancel, done: done}
		go runJobs(ctx, jobs, j.logf, done)
	}
}

func runJobs(ctx context.Context, jobs []modapi.BackgroundJob, logf func(string, ...any), done chan<- struct{}) {
	defer close(done)
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Go(func() {
			if err := job.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				logf("module %s background job %s: %v", job.Owner, job.Name, err)
			}
		})
	}
	wg.Wait()
}

func (j *Jobs) stop() {
	j.mu.Lock()
	running := j.running
	j.ctx, j.running = nil, nil
	j.mu.Unlock()
	stopJobs(running)
}

func stopJobs(groups map[string]jobGroup) {
	for _, group := range groups {
		group.cancel()
	}
	for _, group := range groups {
		<-group.done
	}
}
