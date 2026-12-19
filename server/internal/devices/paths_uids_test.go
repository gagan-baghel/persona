package devices

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// gatedStore holds every write of "mesh.path_uids" until the test lets it through.
type gatedStore struct {
	*memStore
	arrived chan gatedWrite
}

type gatedWrite struct {
	uids    map[string]string
	release chan struct{} // closed by the test: write now
	done    chan struct{} // closed once written
}

func (s *gatedStore) PutSetting(ctx context.Context, key string, v any) error {
	if key != "mesh.path_uids" {
		return s.memStore.PutSetting(ctx, key, v)
	}
	w := gatedWrite{uids: maps.Clone(v.(map[string]string)), release: make(chan struct{}), done: make(chan struct{})}
	s.arrived <- w
	<-w.release
	defer close(w.done)
	return s.memStore.PutSetting(ctx, key, v)
}

// Two paths learnt close together: whatever order their writes are let through in, the map kept is the newest one,
// so a restart groups both paths by computer. The writes waiting together are released newest first, the order
// that lost a path when each write was an unordered goroutine.
func TestPathUIDsSavedNewestLast(t *testing.T) {
	st := &gatedStore{memStore: newMemStore(), arrived: make(chan gatedWrite, 8)}
	d := New(Options{Hub: &fakeHost{}, Store: st})
	d.learnUID(&nodePath{key: "cfg:a"}, "uid-a")
	d.learnUID(&nodePath{key: "cfg:b"}, "uid-b")

	// Each learnUID that is news makes exactly one write: wait for both, however slow the machine is. The writes that
	// arrive close together are let through together, newest (largest) first.
	const writes = 2
	deadline := time.After(10 * time.Second)
	for released := 0; released < writes; {
		var pending []gatedWrite
		select {
		case w := <-st.arrived:
			pending = append(pending, w)
		case <-deadline:
			t.Fatalf("%d of %d writes arrived", released, writes)
		}
	gather: // the others waiting with it; how long this waits changes only how they are batched, not the result
		for released+len(pending) < writes {
			select {
			case w := <-st.arrived:
				pending = append(pending, w)
			case <-time.After(200 * time.Millisecond):
				break gather
			}
		}
		for i := range pending {
			if len(pending[i].uids) > len(pending[0].uids) {
				pending[0], pending[i] = pending[i], pending[0]
			}
		}
		for _, w := range pending {
			close(w.release)
			<-w.done
		}
		released += len(pending)
	}

	var saved map[string]string
	if _, err := st.Setting(context.Background(), "mesh.path_uids", &saved); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"cfg:a": "uid-a", "cfg:b": "uid-b"}
	if !maps.Equal(saved, want) {
		t.Fatalf("saved %v, want %v", saved, want)
	}
}

type blockingLoadStore struct {
	*memStore
	loadStarted chan struct{}
	releaseLoad chan struct{}
	once        sync.Once
	loadErr     error
}

func (s *blockingLoadStore) Setting(ctx context.Context, key string, dst any) (bool, error) {
	if key == "mesh.path_uids" {
		if s.loadStarted != nil {
			s.once.Do(func() { close(s.loadStarted) })
		}
		if s.releaseLoad != nil {
			<-s.releaseLoad
		}
		if s.loadErr != nil {
			return false, s.loadErr
		}
	}
	return s.memStore.Setting(ctx, key, dst)
}

// Configure arriving while Run is still loading mesh.path_uids must not start machines or regroup on an empty map,
// which otherwise spawns a duplicate derived machine and can overwrite mesh.path_uids without cfg:<id>.
func TestRunLoadsPathUIDsBeforeConfigureStartsMachines(t *testing.T) {
	base := newMemStore()
	if err := base.PutSetting(context.Background(), "mesh.path_uids", map[string]string{
		"cfg:devbox":             "uid-devbox",
		"hub:member-1/devbox":    "uid-devbox",
		"cfg:other-offline-node": "uid-other",
	}); err != nil {
		t.Fatal(err)
	}
	st := &blockingLoadStore{
		memStore:    base,
		loadStarted: make(chan struct{}),
		releaseLoad: make(chan struct{}),
	}
	d := New(Options{Hub: &fakeHost{}, Store: st})
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- d.Run(ctx) }()

	select {
	case <-st.loadStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not reach loadPathUIDs")
	}

	cfg := devicewire.Config{
		HubID:    "center-hub",
		HubName:  "Center",
		Machines: []json.RawMessage{json.RawMessage(`{"id":"devbox","name":"devbox","kind":"link"}`)},
		Mesh: &devicewire.Mesh{
			Members: []devicewire.MemberRecord{{
				HubID: "member-1",
				Machines: []devicewire.RecMachine{{
					ID:    "devbox",
					Kind:  "link",
					Avail: true,
					Cfg:   json.RawMessage(`{"id":"devbox","name":"devbox-host","kind":"link"}`),
				}},
			}},
		},
	}
	// Send Configure twice before loadPathUIDs finishes to cover both the first and follow-up paths.
	d.Configure(cfg)
	d.Configure(cfg)

	d.fleet.mu.Lock()
	derivedBeforeLoad := len(d.fleet.derived)
	d.fleet.mu.Unlock()
	if derivedBeforeLoad != 0 {
		t.Fatalf("derived machines started before loadPathUIDs completed: %d", derivedBeforeLoad)
	}

	close(st.releaseLoad)

	select {
	case <-d.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("Devices did not become ready after loadPathUIDs finished")
	}

	ms := d.machinesNow()
	if len(ms) != 1 || ms[0].cfg.ID != "devbox" {
		ids := make([]string, len(ms))
		for i, m := range ms {
			ids[i] = m.cfg.ID
		}
		t.Fatalf("machines = %v, want single merged [devbox]", ids)
	}

	// Learning another path UID must preserve cfg:devbox and other persisted entries.
	d.learnUID(&nodePath{key: "cfg:new-node"}, "uid-new")
	d.saveFleetMap(true)
	var saved map[string]string
	if _, err := base.Setting(context.Background(), "mesh.path_uids", &saved); err != nil {
		t.Fatal(err)
	}
	if saved["cfg:devbox"] != "uid-devbox" || saved["cfg:other-offline-node"] != "uid-other" || saved["cfg:new-node"] != "uid-new" {
		t.Fatalf("persisted mesh.path_uids lost entries: %v", saved)
	}

	cancel()
	<-runDone
}

// A transient store error during loadPathUIDs must not let a subsequent learnUID overwrite persisted mesh.path_uids.
func TestSaveFleetMapSkipsOverwriteWhenLoadFailed(t *testing.T) {
	base := newMemStore()
	want := map[string]string{"cfg:devbox": "uid-devbox"}
	if err := base.PutSetting(context.Background(), "mesh.path_uids", want); err != nil {
		t.Fatal(err)
	}
	st := &blockingLoadStore{
		memStore: base,
		loadErr:  errors.New("postgres unavailable"),
	}
	d := New(Options{Hub: &fakeHost{}, Store: st})
	d.loadPathUIDs(context.Background())
	d.learnUID(&nodePath{key: "hub:member-1/devbox"}, "uid-devbox")
	d.saveFleetMap(true)

	var saved map[string]string
	if _, err := base.Setting(context.Background(), "mesh.path_uids", &saved); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(saved, want) {
		t.Fatalf("saved %v, want preserved %v", saved, want)
	}
}
