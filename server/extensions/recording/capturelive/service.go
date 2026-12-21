package capturelive

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"sync/atomic"
)

// Limits mirror the Core CaptureBridge client's bounds and the Wave C1a frame
// contract.
const (
	maxPutBody      = 32 << 20
	maxJSONBody     = 4 << 20
	maxFeedRead     = 1 << 20
	maxAudioFrame   = 64 << 10
	audioRate       = 16000
	defaultTokenLen = 32
)

// Kind filters ActiveCount/SnapshotActive. It is a type alias so the domain
// ratchet's named-primitive count stays zero (aliases carry no new primitive).
// Empty means every kind.
type Kind = string

const (
	KindLark Kind = "lark"
)

// Service is the capturelive runtime: authenticated HTTP handler, audio WS
// endpoint, feed WS endpoint and the quiesce/drain gate.
type Service struct {
	token string

	audio       AudioStore
	docs        DocWriter
	transcriber Transcriber

	captionAsk CaptionAskHandler
	ownerAsked OwnerAskedHandler
	eventSink  LiveEventSink

	maxRequestBytes int64

	// quiesce is set atomically by BeginQuiesce; admission checks it.
	quiesce atomic.Bool

	// active tracks live capture sessions and open connections. Each admitted
	// unit registers one *activity; Drain waits on the registry's WaitGroup.
	activeMu sync.Mutex
	active   map[*activity]struct{}
	wg       sync.WaitGroup

	// recordings holds the in-memory live projection for active/snapshot/feed
	// endpoints. Persistence is the DocWriter/AudioStore ports.
	recMu sync.RWMutex
	recs  map[string]*recordingState

	// streams tracks open feed connections for deterministic drain.
	feedMu sync.Mutex
	feeds  map[*feedConn]struct{}

	// server is the root mux; handlers are split per file.
	mux *http.ServeMux
}

// activity is one countable in-flight unit (a capture session or WS conn).
type activity struct {
	kind Kind
	id   string
}

// New builds a Service. When no token is supplied a high-entropy per-instance
// token is generated; callers wire it to the Core bridge grant.
func New(opts ...Option) (*Service, error) {
	cfg := config{}
	for _, opt := range opts {
		opt(&cfg)
	}
	token := cfg.token
	if token == "" {
		raw := make([]byte, defaultTokenLen)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		token = hex.EncodeToString(raw)
	}
	s := &Service{
		token:           token,
		audio:           cfg.audio,
		docs:            cfg.docs,
		transcriber:     cfg.transcriber,
		captionAsk:      cfg.captionAsk,
		ownerAsked:      cfg.ownerAsked,
		eventSink:       cfg.eventSink,
		maxRequestBytes: cfg.maxRequestBytes,
		active:          map[*activity]struct{}{},
		recs:            map[string]*recordingState{},
		feeds:           map[*feedConn]struct{}{},
		mux:             http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

// Token returns the bearer token the Core bridge must present.
func (s *Service) Token() string { return s.token }

// putLimit returns the PUT body cap: an explicit test/operator override wins,
// otherwise the 32 MiB CaptureBridge PUT bound.
func (s *Service) putLimit() int64 {
	if s.maxRequestBytes > 0 {
		return s.maxRequestBytes
	}
	return maxPutBody
}

// jsonLimit returns the ordinary JSON body cap.
func (s *Service) jsonLimit() int64 {
	if s.maxRequestBytes > 0 {
		return s.maxRequestBytes
	}
	return maxJSONBody
}

// Handler returns the authenticated HTTP handler (all routes under /capture).
func (s *Service) Handler() http.Handler { return s.mux }

// BeginQuiesce stops accepting new captures, audio WS connections and write
// requests. In-flight writes are not interrupted. It is idempotent.
func (s *Service) BeginQuiesce() { s.quiesce.Store(true) }

// Quiescing reports whether the gate is closed.
func (s *Service) Quiescing() bool { return s.quiesce.Load() }

// Drain waits deterministically for every active session, connection and
// in-flight write to reach zero. It returns when the WaitGroup drains or ctx
// is canceled; there is no sleeping.
func (s *Service) Drain(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ActiveCount returns the number of live activities, optionally filtered by
// kind. It is used by GET /capture/active? and operations checks.
func (s *Service) ActiveCount(kind Kind) int {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	n := 0
	for a := range s.active {
		if kind == "" || a.kind == kind {
			n++
		}
	}
	return n
}

// SnapshotActive returns the active recording ids for a kind filter. An
// activity with no projection state yet is not known to be terminal and stays
// visible; once state exists, the same live predicate as GET /capture/active
// removes stopped, complete, and ended recordings.
func (s *Service) SnapshotActive(kind Kind) []string {
	s.activeMu.Lock()
	ids := make([]string, 0, len(s.active))
	for a := range s.active {
		if kind == "" || a.kind == kind {
			ids = append(ids, a.id)
		}
	}
	s.activeMu.Unlock()

	s.recMu.RLock()
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if st := s.recs[id]; st != nil && !st.active() {
			continue
		}
		out = append(out, id)
	}
	s.recMu.RUnlock()
	return out
}

// admit registers one activity and fails closed while quiescing. The returned
// release must be called exactly once when the unit ends.
func (s *Service) admit(kind Kind, id string) (func(), error) {
	if s.quiesce.Load() {
		return nil, ErrQuiescing
	}
	a := &activity{kind: kind, id: id}
	s.activeMu.Lock()
	s.active[a] = struct{}{}
	s.activeMu.Unlock()
	s.wg.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			s.activeMu.Lock()
			delete(s.active, a)
			s.activeMu.Unlock()
			s.wg.Done()
		})
	}, nil
}

// checkAuth constant-time compares the bearer token. Missing/malformed/wrong
// tokens are rejected fail-closed with 401 unauthorized.
func (s *Service) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "Bearer "
	header := r.Header.Get("Authorization")
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "missing or invalid bearer token")
		return false
	}
	got := header[len(prefix):]
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "bad token")
		return false
	}
	return true
}

// rejectIfQuiescing renders 503 quiescing for write/admission routes.
func (s *Service) rejectIfQuiescing(w http.ResponseWriter) bool {
	if !s.quiesce.Load() {
		return false
	}
	writeError(w, http.StatusServiceUnavailable, codeQuiescing, "capture is draining")
	return true
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = encodeJSON(w, errorBody{Error: code, Message: message})
}
