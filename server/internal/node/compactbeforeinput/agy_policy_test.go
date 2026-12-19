package compactbeforeinput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAgyIdlePolicyColdStartConcurrentLoad(t *testing.T) {
	dir := t.TempDir()
	want := assistantwire.DefaultAgyIdleCompaction()
	want.Enabled = false
	want.IdleMinutes = 123
	want = want.Normalize()
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agy-idle-compaction.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	readStarted := make(chan struct{})
	releaseRead := make(chan struct{})
	var reads atomic.Int32
	prevRead := readFile
	readFile = func(path string) ([]byte, error) {
		if reads.Add(1) == 1 {
			close(readStarted)
			<-releaseRead
		}
		return os.ReadFile(path)
	}
	t.Cleanup(func() { readFile = prevRead })

	var cache AgyIdlePolicy
	got1 := make(chan assistantwire.AgyIdleCompaction, 1)
	go func() { got1 <- cache.Current(dir) }()
	<-readStarted

	got2 := make(chan assistantwire.AgyIdleCompaction, 1)
	go func() { got2 <- cache.Current(dir) }()

	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	select {
	case p2 := <-got2:
		close(releaseRead)
		<-got1
		t.Fatalf("concurrent cold-start caller returned before persisted policy load finished: got %+v, want Enabled=%v IdleMinutes=%d", p2, want.Enabled, want.IdleMinutes)
	case <-timer.C:
		close(releaseRead)
	}

	p1 := <-got1
	p2 := <-got2
	if p1.Enabled != want.Enabled || p1.IdleMinutes != want.IdleMinutes {
		t.Fatalf("first caller got %+v, want Enabled=%v IdleMinutes=%d", p1, want.Enabled, want.IdleMinutes)
	}
	if p2.Enabled != want.Enabled || p2.IdleMinutes != want.IdleMinutes {
		t.Fatalf("second caller got %+v, want Enabled=%v IdleMinutes=%d", p2, want.Enabled, want.IdleMinutes)
	}
	if gotReads := reads.Load(); gotReads != 1 {
		t.Fatalf("expected exactly 1 disk read on cold start, got %d", gotReads)
	}
}

func TestAgyIdlePolicySetSerializationOrder(t *testing.T) {
	dir := t.TempDir()
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var writes atomic.Int32
	prevWrite := writeFile
	writeFile = func(path string, raw []byte) error {
		if writes.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		return prevWrite(path, raw)
	}
	t.Cleanup(func() { writeFile = prevWrite })

	var cache AgyIdlePolicy
	p1 := assistantwire.DefaultAgyIdleCompaction()
	p1.IdleMinutes = 15
	p2 := assistantwire.DefaultAgyIdleCompaction()
	p2.IdleMinutes = 75

	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		cache.Set(dir, p1)
	}()
	<-firstStarted

	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		cache.Set(dir, p2)
	}()

	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-done2:
		close(releaseFirst)
		<-done1
	case <-timer.C:
		close(releaseFirst)
		<-done1
		<-done2
	}

	inMem := cache.Current(dir)
	reloaded := new(AgyIdlePolicy).Current(dir)
	if reloaded.IdleMinutes != inMem.IdleMinutes {
		t.Fatalf("persisted policy drifted from in-memory policy: disk IdleMinutes=%d, mem IdleMinutes=%d", reloaded.IdleMinutes, inMem.IdleMinutes)
	}
}

func TestAgyIdlePolicyConcurrentPersistenceAtomic(t *testing.T) {
	dir := t.TempDir()
	var cache AgyIdlePolicy
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		mins := 10 + i*5
		go func() {
			defer wg.Done()
			p := assistantwire.DefaultAgyIdleCompaction()
			p.IdleMinutes = mins
			cache.Set(dir, p)
		}()
	}
	wg.Wait()

	inMem := cache.Current(dir)
	reloaded := new(AgyIdlePolicy).Current(dir)
	if reloaded.IdleMinutes != inMem.IdleMinutes {
		t.Fatalf("disk policy (%d) does not match final in-memory policy (%d)", reloaded.IdleMinutes, inMem.IdleMinutes)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("leftover temp file in dir: %s", ent.Name())
		}
	}
}

func TestAgyIdleMaxAgeCalculation(t *testing.T) {
	cases := []struct {
		idleMinutes int
		want        time.Duration
	}{
		{10, 24 * time.Hour},
		{30, 24 * time.Hour},
		{1380, 24 * time.Hour},
		{1410, 24*time.Hour + 30*time.Minute},
		{assistantwire.MaxAgyIdleAutoCompactMinutes, 25 * time.Hour},
	}
	for _, tc := range cases {
		if got := AgyMaxIdleAge(tc.idleMinutes); got != tc.want {
			t.Fatalf("AgyMaxIdleAge(%d) = %s, want %s", tc.idleMinutes, got, tc.want)
		}
	}
}
