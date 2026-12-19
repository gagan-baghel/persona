package nodekit

import (
	"net/url"
	"sync"
	"time"
)

// FillScrubKeep is how long a conversation's later results stay scrubbed of the values filled in it.
const FillScrubKeep = 30 * time.Minute

// FillMemory is each conversation's secret fills on a node (by session): the values handed to its calls, hidden in
// its results for FillScrubKeep after the last, and whether fields filled by a call may still hold them. The Cua
// driver fill path and the computer-use browser fill path each keep their own instance of this same memory.
type FillMemory struct {
	mu sync.Mutex
	m  map[string]*sessionFills
}

// NewFillMemory returns an empty fill memory.
func NewFillMemory() *FillMemory { return &FillMemory{m: map[string]*sessionFills{}} }

// sessionFills is one session's fill record; it stays private to this kit (the memory's methods are the only access).
type sessionFills struct {
	scrub   *SecretScrubber
	until   time.Time
	unclear bool
	// frames: a call filled inside a frame of another origin; clearings reach into frames too until one finishes.
	frames bool
}

// sessionLocked is session's record, nil when it has none or it lapsed (its values dropped). f.mu held.
func (f *FillMemory) sessionLocked(session string, now time.Time) *sessionFills {
	for k, s := range f.m {
		if now.After(s.until) && !s.unclear {
			s.scrub.Wipe()
			delete(f.m, k)
		}
	}
	return f.m[session]
}

// Remember hides values in session's results from now on, for FillScrubKeep.
func (f *FillMemory) Remember(session string, values ...[]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	s := f.sessionLocked(session, now)
	if s == nil {
		s = &sessionFills{scrub: NewSecretScrubber()}
		f.m[session] = s
	}
	s.until = now.Add(FillScrubKeep)
	for _, v := range values {
		if len(v) == 0 {
			continue
		}
		s.scrub.Add(v)
		for _, enc := range []string{url.QueryEscape(string(v)), url.PathEscape(string(v))} {
			if enc != string(v) {
				s.scrub.Add([]byte(enc))
			}
		}
	}
}

// Scrubber hides what session's fills handed over; nil when there is nothing to hide.
func (f *FillMemory) Scrubber(session string) *SecretScrubber {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.sessionLocked(session, time.Now()); s != nil && s.scrub.Active() {
		return s.scrub
	}
	return nil
}

// SetUnclear marks whether a call's clearing left fields that may still hold values.
func (f *FillMemory) SetUnclear(session string, unclear bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.sessionLocked(session, time.Now()); s != nil {
		s.unclear = unclear
	} else if unclear {
		f.m[session] = &sessionFills{scrub: NewSecretScrubber(), until: time.Now().Add(FillScrubKeep), unclear: true}
	}
}

// SetFrames marks whether a call filled inside a cross-origin frame.
func (f *FillMemory) SetFrames(session string, frames bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.sessionLocked(session, time.Now()); s != nil {
		s.frames = frames
	}
}

// HasFrames reports whether a session's fills reached cross-origin frames.
func (f *FillMemory) HasFrames(session string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessionLocked(session, time.Now())
	return s != nil && s.frames
}

// IsUnclear reports whether a session's last clearing did not finish.
func (f *FillMemory) IsUnclear(session string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessionLocked(session, time.Now())
	return s != nil && s.unclear
}
