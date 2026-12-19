package exttranscribe

import (
	"maps"
	"slices"
	"time"
)

// The transcription's test hooks: what only the root's tests take of the component, because those tests still run it
// through a whole Service (the meeting fixture's settings and the fake contribution of recording_fixture_hub_test.go).
// Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant
// root package"). The component's own code keeps its unexported names; a hook production code could name by accident
// can never be deleted.

// JobWaits are a job's times, which the root's tests shorten: how long it may take to be ready, how long the
// contribution may go without a frame, how much audio may go ahead of its last ack, and how long the job waits for a
// call before it is cancelled.
func JobWaits() (ready, done, ahead, idle *time.Duration) {
	return &jobReadyWait, &jobDoneWait, &replayAhead, &extTranscribeIdle
}

// JobSamplesMost is the most audio a job takes, which the root's tests lower.
func JobSamplesMost() *int64 { return &extTranscribeSamplesMost }

// JobIDs are the jobs that hold a place now, those still starting among them, in order.
func (t *Jobs) JobIDs() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Sorted(maps.Keys(t.jobs))
}

// EndEveryJob ends every job that holds a place now, as a cancel does, and logs each as ended how.
func (c *Component) EndEveryJob(how string) {
	t := c.host.Jobs()
	t.mu.Lock()
	jobs := slices.Collect(maps.Values(t.jobs))
	t.mu.Unlock()
	for _, j := range jobs {
		c.endExtJob(j, how)
	}
}
