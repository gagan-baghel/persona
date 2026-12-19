package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/relaypriority"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

type channelAdmissionStore interface {
	Store
	HasChannelAdmission(context.Context, string, string) (bool, error)
	InsertChannelAdmission(context.Context, db.ChannelAdmission, map[string]any) (int64, error)
	PendingChannelAdmissions(context.Context) ([]db.ChannelAdmissionRef, error)
	ChannelAdmission(context.Context, int64) (db.ChannelAdmission, error)
	UpdateChannelAdmission(context.Context, db.ChannelAdmission, map[string]any, map[string]int64) (bool, error)
	CancelChannelAdmissions(context.Context, string, map[string]any) error
	ChannelAdmissionNotices(context.Context) ([]db.ChannelAdmissionNotice, error)
	ClearChannelAdmissionNotice(context.Context, int64) error
}

var errChannelAdmissionChanged = errors.New("the channel admission changed")

type channelAdmissionPayload struct {
	Message channel.Message
	Action  string
}

type channelAdmission struct {
	store       channelAdmissionStore
	seq         int64
	reservation threadBindingReservation
}

// admitChannelMessage commits the receipt, queue payload and any changed aliases together.
// Only the route reservation is held in memory while a predecessor is delivering.
func (s *Service) admitChannelMessage(ctx context.Context, id string, m channel.Message, action string) (*channelAdmission, error) {
	st, ok := s.store().(channelAdmissionStore)
	if !ok {
		return nil, errChannelsUnread
	}
	if err := s.ensureSettingsReadable(ctx); err != nil {
		return nil, err
	}
	v, _, err := s.pluginChannelNow(ctx, id)
	if err != nil {
		return nil, err
	}
	c := &s.chans
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := s.loadChannelAdmissionsLocked(ctx, st); err != nil {
		return nil, err
	}
	s.loadChannelStateLocked(ctx)
	if !c.stLoaded {
		return nil, errChannelsUnread
	}
	seen := c.st.Seen[id]
	if m.ID == "" || slices.Contains(seen, m.ID) {
		return nil, nil
	}
	if exists, err := st.HasChannelAdmission(ctx, id, m.ID); err != nil || exists {
		return nil, err
	}
	var prefs map[string]*channelPrefs
	binding, err := s.resolveThreadBindingLocked(ctx, id, m, v, func(id string, next channelPrefs) error {
		prefs = c.prefsWith(id, next)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if binding.isThread() && prefs == nil {
		if p := c.prefsForUpdate(id); p.legacyTopics {
			// The generated identity must survive even when no new alias was added.
			prefs = c.prefsWith(id, p)
		}
	}
	payload, err := json.Marshal(channelAdmissionPayload{Message: m, Action: action})
	if err != nil {
		return nil, err
	}
	next := append(slices.Clone(seen), m.ID)
	if len(next) > channelSeenKeep {
		next = next[len(next)-channelSeenKeep:]
	}
	state := c.st
	state.Seen = maps.Clone(state.Seen)
	state.Seen[id] = next
	settings := map[string]any{channelsStateKey: state}
	if prefs != nil {
		settings[channelsKey] = prefs
	}
	reservation := c.bindings.reserve(binding)
	seq, err := st.InsertChannelAdmission(ctx, db.ChannelAdmission{
		ChannelAdmissionRef: db.ChannelAdmissionRef{Channel: id, Topic: string(binding.topic)},
		MessageID:           m.ID, Generation: binding.generation, IdleTTL: binding.idleTTL, Payload: payload,
	}, settings)
	if err != nil && seq != 0 {
		// A disconnected writer may have committed before losing the response.
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		row, readErr := st.ChannelAdmission(check, seq)
		cancel()
		if readErr == nil && row.Channel == id && row.MessageID == m.ID {
			err = nil
		}
	}
	if err != nil || seq == 0 {
		c.bindings.rollback(reservation)
		// The connection can drop after COMMIT. Re-read the queue and preferences
		// before another admission can overtake a receipt whose reply was lost.
		c.admissionsLoaded = false
		c.loaded = false
		return nil, err
	}
	if prefs != nil {
		c.prefs = prefs
	}
	c.st = state
	c.admissions[seq] = struct{}{}
	return &channelAdmission{store: st, seq: seq, reservation: reservation}, nil
}

func (s *Service) loadChannelAdmissionsLocked(ctx context.Context, st channelAdmissionStore) error {
	c := &s.chans
	if c.admissionsLoaded {
		return nil
	}
	pending, err := st.PendingChannelAdmissions(ctx)
	if err != nil {
		return err
	}
	if c.admissions == nil {
		c.admissions = make(map[int64]struct{})
	}
	for _, row := range pending {
		if _, active := c.admissions[row.Seq]; active {
			continue
		}
		ref := threadBindingRef{channel: row.Channel, topic: channelTopicID(row.Topic), channelGeneration: c.bindings.generation(row.Channel)}
		a := channelAdmission{store: st, seq: row.Seq, reservation: c.bindings.reserve(ref)}
		c.admissions[row.Seq] = struct{}{}
		go a.run(s)
	}
	c.admissionsLoaded = true
	return nil
}

func (s *Service) recoverChannelAdmissions(ctx context.Context) {
	st, ok := s.store().(channelAdmissionStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s.chans.mu.Lock()
	err := s.loadChannelAdmissionsLocked(ctx, st)
	s.chans.mu.Unlock()
	if err != nil {
		s.logf("channels: restore admissions: %v", err)
	}
	s.sweepChannelAdmissionNotices(ctx, st)
}

func (a channelAdmission) run(s *Service) {
	ctx := s.runCtx()
	c := &s.chans
	defer func() {
		c.mu.Lock()
		delete(c.admissions, a.seq)
		c.bindings.release(a.reservation)
		c.mu.Unlock()
	}()
	if prev := a.reservation.prev; prev != nil {
		select {
		case <-ctx.Done():
			return
		case <-prev:
		}
	}
	delivery := channelDelivery{store: a.store, sequence: a.seq, key: a.reservation.key}
	backoff := relaypriority.NewIdleBackoff(5*time.Second, 30*time.Second)
	for ctx.Err() == nil {
		if err := s.deliverChannelAdmission(ctx, &delivery); err == nil {
			return
		} else if errors.Is(err, errChannelAdmissionChanged) {
			backoff.Reset()
			continue // check the row immediately after a concurrent unbind or checkpoint
		} else {
			s.logf("channels: deliver admission %d: %v", a.seq, err)
		}
		if !backoff.Wait(ctx, nil) {
			return
		}
		backoff.Next(false)
	}
}

func (s *Service) sweepChannelAdmissionNotices(ctx context.Context, st channelAdmissionStore) {
	if !s.chans.noticeSweep.TryLock() {
		return
	}
	defer s.chans.noticeSweep.Unlock()
	notices, err := st.ChannelAdmissionNotices(ctx)
	if err != nil {
		s.logf("channels: load admission notices: %v", err)
		return
	}
	for _, notice := range notices {
		if err := s.sendChannelAdmissionNotice(ctx, st, notice); err != nil {
			s.logf("channels: send admission notice %d: %v", notice.Seq, err)
		}
	}
}

func (s *Service) sendChannelAdmissionNotice(ctx context.Context, st channelAdmissionStore, notice db.ChannelAdmissionNotice) error {
	if err := s.channelSend(ctx, notice.Channel, fmt.Sprintf("admission:%d", notice.Seq), notice.Text, channel.OutNote, notice.ReplyTo); err != nil {
		return err
	}
	return st.ClearChannelAdmissionNotice(ctx, notice.Seq)
}

func channelFailureNotice(lang i18n.Lang, err error) string {
	return i18n.T(lang, "assistant-channels_plugin.not_sent", i18n.Args{"error": clip(oneLine(err.Error()), 200)})
}

// threadBindingIndex owns in-memory queue tails and account generations. The channels book lock protects both.
type threadBindingIndex struct {
	generations map[string]uint64
	pending     map[threadBindingQueueKey]chan struct{}
}

func (i *threadBindingIndex) generation(id string) uint64 { return i.generations[id] }

func (i *threadBindingIndex) invalidate(id string) {
	if i.generations == nil {
		i.generations = make(map[string]uint64)
	}
	i.generations[id]++
}

type threadBindingQueueKey struct {
	channel           string
	topic             channelTopicID
	channelGeneration uint64
}

func (c *channelsBook) topicQueued(channel string, topic channelTopicID) bool {
	key := threadBindingQueueKey{channel: channel, topic: topic, channelGeneration: c.bindings.generation(channel)}
	return c.bindings.pending[key] != nil
}

type threadBindingReservation struct {
	key        threadBindingQueueKey
	prev, done chan struct{}
}

func (i *threadBindingIndex) reserve(r threadBindingRef) threadBindingReservation {
	if i.pending == nil {
		i.pending = make(map[threadBindingQueueKey]chan struct{})
	}
	key := threadBindingQueueKey{channel: r.channel, topic: r.topic, channelGeneration: r.channelGeneration}
	q := threadBindingReservation{key: key, prev: i.pending[key], done: make(chan struct{})}
	i.pending[key] = q.done
	return q
}

// rollback runs under the book lock before a later reservation can join this one.
func (i *threadBindingIndex) rollback(q threadBindingReservation) {
	if q.prev == nil {
		delete(i.pending, q.key)
	} else {
		i.pending[q.key] = q.prev
	}
}

func (i *threadBindingIndex) release(q threadBindingReservation) {
	if i.pending[q.key] == q.done {
		delete(i.pending, q.key)
	}
	close(q.done)
}
