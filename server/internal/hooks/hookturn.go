package hooks

import (
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/hooks/readonlyguard"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

// Turn state from Persona's own hooks (docs/protocol/agent-states.md "Hook turn signals").
//
// A session that runs Persona's hooks tells the node when a turn starts (UserPromptSubmit) and ends (Stop). Counting them
// is a stronger sign than anything the node can read off the terminal or the transcript: a turn is open while prompts
// outnumber the Stops that answered them. A session without hooks (started outside Persona) never gets here and keeps
// the heuristics of claudeStatus. The counters live in memory: after a node restart a session is hookless until its
// next hook event, which is the safe direction (the heuristics decide meanwhile).

// Tunables of the judgement.
const (
	ClaudeFresh = 45 * time.Second
	// hookStopGrace: how long after a Stop the transcript may still be written by the turn that Stop ended (the closing
	// lines are flushed around the hook); only a write later than this is a new turn the hooks did not announce.
	hookStopGrace = 5 * time.Second
	// hookQuietWaiting: an open turn whose transcript has been quiet this long while Claude's title shows its waiting
	// mark (✳) and the host says it is not working was interrupted: Esc fires no Stop.
	hookQuietWaiting = 8 * time.Second
	// hookQuietUnknown: the same without a title to tell (an older Claude, a title the user set): longer, since a tool
	// call can be silent for a while.
	hookQuietUnknown = 2 * ClaudeFresh
	// idleCompactMaxAge bounds an idle compaction whose SessionStart(source="compact") was lost.
	idleCompactMaxAge = 10 * time.Minute
	// idleCompactDoneGrace holds CompactionDone briefly after SessionStart(source="compact") so a lagging
	// terminal title spinner does not register as a fresh working turn.
	idleCompactDoneGrace = 15 * time.Second
)

// hookTurn is what a session's hooks have told the node since it started.
type hookTurn struct {
	prompts          int       // UserPromptSubmit events
	completed        int       // prompts as of the last Stop: the turns that were answered
	stopped          bool      // a Stop was seen
	promptAt         time.Time // the last UserPromptSubmit
	stopAt           time.Time // the last Stop
	pid              int       // the claude process the hooks run under, 0 when unknown
	start            string    // that process' start ("linux:<starttime>", "windows:<creation time>"), "" when the platform cannot tell
	bypass           bool      // that process can be switched to Allow All while it runs (claudeCanBypass), read once per process
	touched          time.Time
	readonly         readonlyguard.Turn
	idleCompactStart time.Time // non-zero when PreCompact fired while no turn was open
	idleCompactEnd   time.Time // non-zero after SessionStart(source="compact") finished that idle compaction
}

// seen: the hooks have said something about a turn, so they decide (SessionStart and Notification alone say nothing).
func (t hookTurn) seen() bool { return t.prompts > 0 || t.stopped }

// open: a prompt came that no Stop has answered.
func (t hookTurn) Open() bool { return t.prompts > t.completed }

// Turns keeps hookTurn per session. The zero value and a nil pointer are both usable (a node built without it
// has no hook state).
func NewTurns(canBypass func(int, string) bool) *Turns { return &Turns{check: canBypass} }

type Turns struct {
	check func(int, string) bool
	mu    sync.Mutex
	m     map[string]*hookTurn
}

// maxHookTurns: when this many sessions are tracked, the ones quiet for hookTurnStale are dropped on the next insert.
// A record is a few words, so the cap is only a bound on a node that sees sessions for months.
const maxHookTurns = 512

// hookTurnStale: a session quiet this long is not coming back to a turn the node still waits on.
const hookTurnStale = 7 * 24 * time.Hour

// entry returns the session's record; callers hold h.mu.
func (h *Turns) entry(id string, now time.Time) *hookTurn {
	if h.m == nil {
		h.m = map[string]*hookTurn{}
	}
	t := h.m[id]
	if t == nil {
		if len(h.m) >= maxHookTurns {
			for k, v := range h.m {
				if now.Sub(v.touched) > hookTurnStale {
					delete(h.m, k)
				}
			}
		}
		t = &hookTurn{}
		h.m[id] = t
	}
	t.touched = now
	return t
}

// agent records the claude process the hooks run under. A different process than before is a new run of the
// session (a resume): what the old one counted says nothing about it.
func (h *Turns) Agent(id string, pid int, start string, now time.Time) {
	if h == nil || pid <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.entry(id, now)
	if t.pid != 0 && (t.pid != pid || t.start != start) {
		t.readonly.Reset()
		*t = hookTurn{touched: now, readonly: t.readonly}
	}
	if t.pid == 0 {
		t.bypass = start != "" && h.check != nil && h.check(pid, start)
	}
	t.pid, t.start = pid, start
}

// process is the claude process the session's hooks last ran under (pid, its start mark), 0 when they have not said.
func (h *Turns) Process(id string) (pid int, start string) {
	if h == nil {
		return 0, ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if t := h.m[id]; t != nil {
		return t.pid, t.start
	}
	return 0, ""
}

// canBypass: the session's claude was started so that Allow All is in its shift+tab cycle (#1379).
func (h *Turns) CanBypass(id string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.m[id]
	return t != nil && t.bypass
}

// prompt counts a UserPromptSubmit.
func (h *Turns) Prompt(id string, now time.Time) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.entry(id, now)
	t.prompts++
	t.promptAt = now
	t.readonly.Reset()
	t.idleCompactStart, t.idleCompactEnd = time.Time{}, time.Time{}
}

func (h *Turns) readonlyDenied(id, agent, use string, messages readonlyguard.ToolMessages, key readonlyguard.DenialKey, now time.Time) (stop, alert bool) {
	if h == nil {
		return false, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.entry(id, now).readonly.Refuse(agent, use, messages, key)
}

func (h *Turns) readonlyProgress(id, agent string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if t := h.m[id]; t != nil {
		t.readonly.Progress(agent)
	}
}

// stop counts a Stop: every prompt so far is answered. A Stop first seen after a node restart (nothing counted) still
// says the turn is over.
func (h *Turns) Stop(id string, now time.Time) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.entry(id, now)
	t.completed = t.prompts
	t.stopped = true
	t.stopAt = now
	t.idleCompactStart, t.idleCompactEnd = time.Time{}, time.Time{}
}

// BeginIdleCompact records a standalone compaction started while session id has no open turn.
// Compaction during a real open turn is ignored so in-turn behavior stays unchanged.
func (h *Turns) BeginIdleCompact(id string, now time.Time) bool {
	if h == nil || id == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.entry(id, now)
	if t.Open() {
		return false
	}
	t.idleCompactStart = now.UTC()
	t.idleCompactEnd = time.Time{}
	return true
}

// EndIdleCompact marks an in-progress idle compaction finished (SessionStart source=compact).
func (h *Turns) EndIdleCompact(id string, now time.Time) bool {
	if h == nil || id == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.m[id]
	if t == nil || t.idleCompactStart.IsZero() || !t.idleCompactEnd.IsZero() {
		return false
	}
	t.idleCompactEnd = now.UTC()
	t.touched = now
	return true
}

// HasIdleCompact reports whether session id currently has an active or recently-finished idle compaction record.
func (h *Turns) HasIdleCompact(id string) bool {
	if h == nil || id == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.m[id]
	return t != nil && !t.idleCompactStart.IsZero()
}

// IdleCompaction returns the standalone proto.Compaction state for an idle compaction on session id, or nil when no
// idle compaction applies (no record, real turn open, process gone, or expired).
func (h *Turns) IdleCompaction(id string, transcriptTurnOpen bool, alive func(int, string) bool, now time.Time) *proto.Compaction {
	if h == nil || id == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.m[id]
	if t == nil || t.idleCompactStart.IsZero() {
		return nil
	}
	if t.Open() || transcriptTurnOpen || (alive != nil && t.Gone(alive)) {
		t.idleCompactStart, t.idleCompactEnd = time.Time{}, time.Time{}
		return nil
	}
	if t.idleCompactEnd.IsZero() {
		if now.Sub(t.idleCompactStart) >= idleCompactMaxAge {
			t.idleCompactStart = time.Time{}
			return nil
		}
		return &proto.Compaction{State: proto.CompactionRunning, StartedAt: t.idleCompactStart}
	}
	if now.Sub(t.idleCompactEnd) >= idleCompactDoneGrace {
		t.idleCompactStart, t.idleCompactEnd = time.Time{}, time.Time{}
		return nil
	}
	end := t.idleCompactEnd
	return &proto.Compaction{State: proto.CompactionDone, StartedAt: t.idleCompactStart, FinishedAt: &end}
}

// ApplyIdleCompaction attaches standalone idle compaction state to a worker Claude session row when it is not already
// carrying managed compaction state and has no open turn. Stale or dead plugin compaction records are cleared via
// clearPlugin instead of attaching CompactionRunning.
func (h *Turns) ApplyIdleCompaction(s *proto.Session, pluginStarted time.Time, pluginPid int, pluginProcStart string, pluginTTL time.Duration, clearPlugin func(), turnOpen func() bool, alive func(int, string) bool, now time.Time) {
	if s == nil || s.Compaction != nil || (s.Agent != "" && s.Agent != "claude") {
		return
	}
	if !pluginStarted.IsZero() && (pluginTTL > 0 && now.Sub(pluginStarted) >= pluginTTL || alive != nil && !alive(pluginPid, pluginProcStart)) {
		if clearPlugin != nil {
			clearPlugin()
		}
		pluginStarted = time.Time{}
	}
	hasHook := h.HasIdleCompact(s.SessionID)
	if !hasHook && pluginStarted.IsZero() {
		return
	}
	open := turnOpen != nil && turnOpen()
	if hasHook {
		if c := h.IdleCompaction(s.SessionID, open, alive, now); c != nil {
			s.Compaction = c
			if c.State == proto.CompactionDone && s.Status == proto.StatusWorking && !open {
				s.Status = proto.StatusIdle
			}
			return
		}
	}
	if !pluginStarted.IsZero() && !open {
		s.Compaction = &proto.Compaction{State: proto.CompactionRunning, StartedAt: pluginStarted.UTC()}
	}
}

// get is a copy of the session's record.
func (h *Turns) Get(id string) (hookTurn, bool) {
	if h == nil {
		return hookTurn{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.m[id]
	if t == nil {
		return hookTurn{}, false
	}
	return *t, true
}

// forget drops the session's record: the process that reported it is gone.
func (h *Turns) Forget(id string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	delete(h.m, id)
	h.mu.Unlock()
}

// hookSignals is everything judgeHookTurn weighs for one Claude the host calls done, idle or unknown.
type hookSignals struct {
	turn       hookTurn
	spinner    bool      // the terminal title shows Claude Code's working spinner
	waiting    bool      // the title shows its waiting mark
	hasFile    bool      // there is a transcript
	fileMod    time.Time // its last write
	turnOpen   bool      // its tail has a turn started and not finished
	turnClosed bool      // its tail ends with a turn finished (turn_duration, an interrupt)
	now        time.Time
}

const (
	hookSilent = iota // the hooks have no say: the heuristics decide
	Working           // a turn is running
	Resting           // no turn is running: the host's word stands, nothing upgrades it to working
)

// judgeHookTurn decides from the hooks' counters, with the transcript and title only to catch what the hooks cannot
// say:
//
//   - prompts > Stops: a turn is open, so working, unless it ended without a Stop. Esc (and a local command that took
//     a prompt hook but never reaches Stop) fires none, so an open turn ends when the transcript says so (an interrupt
//     line after the prompt), or when it is quiet and nothing shows work: no spinner in the title and the host not
//     working. A title with Claude's waiting mark is proof enough after a few seconds; without one, a tool call can be
//     silent for a while, so it takes longer.
//   - prompts == Stops and a Stop seen: no turn, however a stale spinner in the title reads. Except a turn the hooks
//     did not announce (a background task or a /loop waking Claude, a Stop hook that sent it on): the transcript has an
//     open turn written after the Stop, then the heuristics of claudeStatus apply to it.
//   - nothing counted yet: silent.
func judgeHookTurn(s hookSignals) int {
	t := s.turn
	if !t.seen() {
		return hookSilent
	}
	if t.Open() {
		if s.hasFile && s.turnClosed && !s.fileMod.Before(t.promptAt) {
			return Resting // the turn closed in the transcript after the prompt: finished or interrupted
		}
		if s.spinner {
			return Working
		}
		last := t.promptAt
		if s.hasFile && s.fileMod.After(last) {
			last = s.fileMod
		}
		limit := hookQuietUnknown
		if s.waiting {
			limit = hookQuietWaiting
		}
		if s.now.Sub(last) >= limit {
			return Resting
		}
		return Working
	}
	if !t.stopped {
		return hookSilent
	}
	if s.hasFile && s.turnOpen && s.fileMod.After(t.stopAt.Add(hookStopGrace)) &&
		(s.spinner || s.now.Sub(s.fileMod) < ClaudeFresh) {
		return Working
	}
	return Resting
}

// recordHookTurn feeds the session's turn counters (hookturn.go) from a hook event and returns the signature of the
// reply a Stop ended the turn with. A subagent's events and a reconnecting hook's repeat do not count: they are not
// the main agent's turns.
func (h *Turns) Record(req nodeclient.Request, in hookwire.Input, now time.Time) (stopSig string) {
	sid := string(in.SessionID)
	if !req.Resume && !req.ReportOnly && (in.HookEventName == "PostToolUse" || in.HookEventName == "PostToolUseFailure") {
		defer h.readonlyProgress(sid, string(in.AgentID))
	}
	if req.Resume || in.AgentID != "" || !nodeclient.ValidSessionID(sid) {
		return ""
	}
	h.Agent(sid, req.AgentPID, req.AgentStart, now) // before counting: a new process starts from zero
	switch in.HookEventName {
	case "UserPromptSubmit":
		h.Prompt(sid, now)
	case "Stop":
		h.Stop(sid, now)
		return StopSignature(in.LastAssistantMessage)
	case "PreToolUse", "PostToolUse", "PostToolUseFailure":
		if h != nil {
			h.mu.Lock()
			if t := h.m[sid]; t != nil {
				t.idleCompactStart, t.idleCompactEnd = time.Time{}, time.Time{}
			}
			h.mu.Unlock()
		}
	case "SessionStart":
		if in.Source == "compact" {
			h.EndIdleCompact(sid, now)
		}
	}
	return ""
}

func (t hookTurn) Gone(alive func(int, string) bool) bool { return t.pid > 0 && !alive(t.pid, t.start) }
func (t hookTurn) Stopped() bool                          { return t.stopped }
func (t hookTurn) Judge(spinner, waiting, hasFile bool, fileMod time.Time, turnOpen, turnClosed bool, now time.Time) int {
	return judgeHookTurn(hookSignals{t, spinner, waiting, hasFile, fileMod, turnOpen, turnClosed, now})
}
