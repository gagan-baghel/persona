package driver

import (
	"sync"
	"testing"
)

// TestRound2SnapshotScalarsRace is the P2-8 regression: projectSessions must
// copy mode/model/effort under d.mu instead of reading the live scalars after
// releasing it. Run under -race.
func TestRound2SnapshotScalarsRace(t *testing.T) {
	d, _ := newHandlerTestDriver(t)
	sid := "round2-snapshot-race"
	st := d.stateFor(sid)
	st.book = newSeqBook()
	d.mu.Lock()
	st.AppThread = "thread-round2-race"
	st.CWD = "/work"
	st.Mode = "plan"
	st.Model = "m-1"
	st.Effort = "high"
	st.owned = true
	d.mu.Unlock()

	stop := make(chan struct{})
	var writers, readers sync.WaitGroup

	// Writers mirror handleModes/startTurn: they mutate the scalars under
	// d.mu concurrently with projection.
	for w := 0; w < 4; w++ {
		writers.Add(1)
		go func(w int) {
			defer writers.Done()
			i := 0
			for {
				select {
				case <-stop:
					return
				default:
				}
				d.mu.Lock()
				st.Mode = []string{"plan", "auto", "default", "bypassPermissions"}[(i+w)%4]
				st.Model = "model-" + string(rune('a'+(i%5)))
				st.Effort = []string{"low", "medium", "high"}[i%3]
				st.book.adoptCount(int64(i + 1))
				d.mu.Unlock()
				i++
			}
		}(w)
	}

	// Readers exercise both the disk-overlay and live-only projection paths.
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for i := 0; i < 300; i++ {
				rows := d.projectSessions(nil)
				if rows == nil {
					t.Error("projectSessions returned nil rows")
					return
				}
			}
		}()
	}
	readers.Add(1)
	go func() {
		defer readers.Done()
		for i := 0; i < 300; i++ {
			if _, err := d.snapshotRows(); err != nil {
				t.Errorf("snapshotRows: %v", err)
				return
			}
		}
	}()

	readers.Wait()
	close(stop)
	writers.Wait()
}
