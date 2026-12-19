package scheduledrun

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

type casDoc struct {
	Revision int64  `json:"revision"`
	Claim    string `json:"claim"`
}

func (d *casDoc) RevisionNumber() int64     { return d.Revision }
func (d *casDoc) SetRevisionNumber(n int64) { d.Revision = n }

type memCAS struct {
	mu       sync.Mutex
	revision int64
	data     []byte
	lostAck  bool
}

func (s *memCAS) Setting(_ context.Context, _ string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return false, nil
	}
	return true, json.Unmarshal(s.data, out)
}

func (s *memCAS) PutSetting(_ context.Context, _ string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(value)
}

func (s *memCAS) CompareSetting(_ context.Context, _ string, revision int64, value any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.revision {
		return false, nil
	}
	if err := s.saveLocked(value); err != nil {
		return false, err
	}
	if s.lostAck {
		s.lostAck = false
		return false, errors.New("save acknowledgment lost")
	}
	return true, nil
}

func (s *memCAS) saveLocked(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.data = data
	s.revision = value.(*casDoc).Revision
	return nil
}

func TestCASClaimIsAtomicAcrossManagers(t *testing.T) {
	store := &memCAS{}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, token := range []string{"first", "second"} {
		go func() {
			<-start
			var local sync.Mutex
			results <- UpdateCAS(context.Background(), store, &local, "waits", func() *casDoc { return &casDoc{} },
				func(doc *casDoc) (bool, error) {
					if doc.Claim != "" {
						return false, nil
					}
					doc.Claim = token
					return true, nil
				})
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var doc casDoc
	if _, err := store.Setting(context.Background(), "waits", &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Claim == "" {
		t.Fatal("neither manager persisted its claim")
	}
}

func TestCASDoesNotDispatchAfterLostAcknowledgment(t *testing.T) {
	store := &memCAS{lostAck: true}
	var local sync.Mutex
	err := UpdateCAS(context.Background(), store, &local, "waits", func() *casDoc { return &casDoc{} },
		func(doc *casDoc) (bool, error) {
			doc.Claim = "first"
			return true, nil
		})
	if err == nil {
		t.Fatal("lost acknowledgment was reported as success")
	}
	var doc casDoc
	if _, err := store.Setting(context.Background(), "waits", &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Claim != "first" {
		t.Fatalf("saved claim = %q, want first", doc.Claim)
	}
}
