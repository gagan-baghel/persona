package platformtest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// ChannelStore keeps channel admissions and their settings in memory for tests. Its zero value is ready to use.
type ChannelStore struct {
	MemStore
	mu         sync.Mutex
	admissions map[int64]db.ChannelAdmission
}

func (store *ChannelStore) HasChannelAdmission(_ context.Context, id, messageID string) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return hasChannelAdmissionLocked(store, id, messageID), nil
}

func hasChannelAdmissionLocked(store *ChannelStore, id, messageID string) bool {
	for _, row := range store.admissions {
		if row.Channel == id && row.MessageID == messageID {
			return true
		}
	}
	return false
}

func (store *ChannelStore) InsertChannelAdmission(ctx context.Context, row db.ChannelAdmission, settings map[string]any) (int64, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if hasChannelAdmissionLocked(store, row.Channel, row.MessageID) {
		return 0, nil
	}
	if err := store.PutSettings(ctx, settings); err != nil {
		return 0, err
	}
	if store.admissions == nil {
		store.admissions = make(map[int64]db.ChannelAdmission)
	}
	row.Seq, row.State = int64(len(store.admissions)+1), assistantwire.ChannelAccepted
	store.admissions[row.Seq] = row
	return row.Seq, nil
}

func (store *ChannelStore) PendingChannelAdmissions(_ context.Context) ([]db.ChannelAdmissionRef, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	var pending []db.ChannelAdmissionRef
	for _, seq := range slices.Sorted(maps.Keys(store.admissions)) {
		if row := store.admissions[seq]; row.State == assistantwire.ChannelAccepted {
			pending = append(pending, row.ChannelAdmissionRef)
		}
	}
	return pending, nil
}

func (store *ChannelStore) ChannelAdmission(_ context.Context, seq int64) (db.ChannelAdmission, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	row, ok := store.admissions[seq]
	if !ok {
		return db.ChannelAdmission{}, errors.New("no channel receipt")
	}
	return row, nil
}

func (store *ChannelStore) UpdateChannelAdmission(ctx context.Context, row db.ChannelAdmission, settings map[string]any, expected map[string]int64) (bool, error) {
	if len(expected) != 0 {
		return false, errors.New("legacy store cannot compare settings revisions")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	old := store.admissions[row.Seq]
	if old.State != assistantwire.ChannelAccepted || old.Revision != row.Revision {
		return false, nil
	}
	if err := store.PutSettings(ctx, settings); err != nil {
		return false, err
	}
	if row.State != assistantwire.ChannelAccepted {
		row.Payload = nil
	}
	row.Revision++
	store.admissions[row.Seq] = row
	return true, nil
}

func (store *ChannelStore) CancelChannelAdmissions(ctx context.Context, id string, settings map[string]any) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if err := store.PutSettings(ctx, settings); err != nil {
		return err
	}
	for seq, row := range store.admissions {
		if row.Channel != id {
			continue
		}
		if row.State == assistantwire.ChannelAccepted {
			row.State, row.Payload, row.Checkpoint = assistantwire.ChannelFailed, nil, nil
		}
		row.Notice = ""
		row.Revision++
		store.admissions[seq] = row
	}
	return nil
}

func (store *ChannelStore) ChannelAdmissionNotices(context.Context) ([]db.ChannelAdmissionNotice, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	var notices []db.ChannelAdmissionNotice
	for _, seq := range slices.Sorted(maps.Keys(store.admissions)) {
		if row := store.admissions[seq]; row.Notice != "" {
			notices = append(notices, db.ChannelAdmissionNotice{Seq: seq, Channel: row.Channel, ReplyTo: row.MessageID, Text: row.Notice})
		}
	}
	return notices, nil
}

func (store *ChannelStore) ClearChannelAdmissionNotice(_ context.Context, seq int64) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	row := store.admissions[seq]
	row.Notice = ""
	store.admissions[seq] = row
	return nil
}
