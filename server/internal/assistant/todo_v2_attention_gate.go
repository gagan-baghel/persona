package assistant

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type todosV2AttentionState struct {
	mu         sync.Mutex
	lastPushBy map[string]time.Time
	nowFn      func() time.Time
}

// todosV2AttentionRegistry isolates per-Service digest-window state without widening Service fields,
// and cleans up entries automatically when a Service is garbage-collected.
var todosV2AttentionRegistry = struct {
	mu    sync.Mutex
	bySvc map[weak.Pointer[Service]]*todosV2AttentionState
}{
	bySvc: make(map[weak.Pointer[Service]]*todosV2AttentionState),
}

func (s *Service) todosV2AttentionState(create bool) *todosV2AttentionState {
	if s == nil {
		return nil
	}
	wp := weak.Make(s)
	todosV2AttentionRegistry.mu.Lock()
	defer todosV2AttentionRegistry.mu.Unlock()
	if st, ok := todosV2AttentionRegistry.bySvc[wp]; ok {
		return st
	}
	if !create {
		return nil
	}
	st := &todosV2AttentionState{
		lastPushBy: make(map[string]time.Time),
	}
	todosV2AttentionRegistry.bySvc[wp] = st
	runtime.AddCleanup(s, func(key weak.Pointer[Service]) {
		todosV2AttentionRegistry.mu.Lock()
		delete(todosV2AttentionRegistry.bySvc, key)
		todosV2AttentionRegistry.mu.Unlock()
	}, wp)
	return st
}

func (s *Service) setTodosV2AttentionClock(fn func() time.Time) {
	if st := s.todosV2AttentionState(true); st != nil {
		st.mu.Lock()
		st.nowFn = fn
		st.mu.Unlock()
	}
}

func (s *Service) todosV2AttentionNow() time.Time {
	if st := s.todosV2AttentionState(false); st != nil {
		st.mu.Lock()
		fn := st.nowFn
		st.mu.Unlock()
		if fn != nil {
			return fn()
		}
	}
	return time.Now()
}

func (s *Service) todosV2AttentionBucket(n Notification) string {
	if sid := strings.TrimSpace(n.SessionID); sid != "" {
		return "session:" + sid
	}
	if did := strings.TrimSpace(n.DeviceID); did != "" {
		return "device:" + did
	}
	if sub := strings.TrimSpace(n.Subtitle); sub != "" {
		return "subtitle:" + sub
	}
	return "global"
}

// applyTodosV2PushAttention applies user-configured quiet hours and digest windows (#16433).
// Cards, approvals, explicit notify_user pushes (Asked), and LevelP0 pushes are strictly immune and never downgraded.
func (s *Service) applyTodosV2PushAttention(ctx context.Context, n *Notification) {
	if s == nil || n == nil {
		return
	}
	if cardPush(*n) || n.CardID != "" || n.Asked || n.Level == assistantwire.LevelP0 {
		return
	}
	cfg := s.settings(ctx)
	now := s.todosV2AttentionNow()
	if qh := cfg.todosV2QuietHours(); qh != "" {
		if win, ok := settings.ParseQuietHours(qh); ok {
			if win.Contains(now.In(zoneOf(cfg.Timezone))) {
				n.Level = cappedLevel(n.Kind, n.Level, assistantwire.LevelP2)
				return
			}
		}
	}
	if winMin := cfg.todosV2DigestWindowMinutes(); winMin > 0 {
		st := s.todosV2AttentionState(true)
		bucket := s.todosV2AttentionBucket(*n)
		window := time.Duration(winMin) * time.Minute
		st.mu.Lock()
		last, seen := st.lastPushBy[bucket]
		if seen && !now.Before(last) && now.Sub(last) < window {
			st.mu.Unlock()
			n.Level = cappedLevel(n.Kind, n.Level, assistantwire.LevelP2)
			return
		}
		st.lastPushBy[bucket] = now
		if len(st.lastPushBy) > 512 {
			for k, ts := range st.lastPushBy {
				if now.Sub(ts) >= 24*time.Hour {
					delete(st.lastPushBy, k)
				}
			}
		}
		st.mu.Unlock()
	}
}
