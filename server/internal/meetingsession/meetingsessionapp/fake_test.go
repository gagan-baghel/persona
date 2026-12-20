package meetingsessionapp_test

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// fakeStore is an in-memory SettingsStore whose bytes go through JSON exactly like the hub settings store, so the
// tests exercise the real wire shape on every load and save.
type fakeStore struct {
	mu         sync.Mutex
	data       map[string][]byte
	settingErr map[string]error
	putErr     error
	puts       int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		data:       map[string][]byte{},
		settingErr: map[string]error{},
	}
}

func (f *fakeStore) Setting(_ context.Context, key string, out any) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.settingErr[key]; err != nil {
		return false, err
	}
	b, ok := f.data[key]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return true, err
	}
	return true, nil
}

func (f *fakeStore) PutSetting(_ context.Context, key string, value any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putErr != nil {
		return f.putErr
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f.data[key] = b
	f.puts++
	return nil
}

// seed installs raw JSON for a key, as a pre-existing hub row would be.
func (f *fakeStore) seed(key, raw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[key] = []byte(raw)
}

// raw returns the stored bytes for a key.
func (f *fakeStore) raw(key string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.data[key]...)
}

// failReads makes every Setting call for key fail.
func (f *fakeStore) failReads(key string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settingErr[key] = err
}

// fakeClock is a mutable clock for deterministic boundaries.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
