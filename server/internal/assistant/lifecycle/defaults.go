package lifecycle

import (
	"context"
	"hash/fnv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// AskTodoPrefix is the id prefix shared by questions that became to-dos. The assistant root keeps its own compatibility
// alias; the lifecycle package cannot import it without an import cycle.
const AskTodoPrefix = "todo_ask_"

// IsAskTodo reports whether id belongs to a question-to-do.
func IsAskTodo(id string) bool { return strings.HasPrefix(id, AskTodoPrefix) }

// Jitter returns a deterministic [-1,1] adjustment for one item and clock.
type Jitter func(id, clock string) float64

type defaultsConfig struct {
	policy    policy
	jitter    Jitter
	protected bool
}

// DefaultsOption customizes creation defaults in tests and at the assistant wiring boundary.
type DefaultsOption func(*defaultsConfig)

// withPolicy applies a loaded lifecycle policy.
func withPolicy(p policy) DefaultsOption {
	return func(c *defaultsConfig) { c.policy = p }
}

// WithJitter replaces the id-hash jitter source.
func WithJitter(j Jitter) DefaultsOption {
	return func(c *defaultsConfig) { c.jitter = j }
}

// WithProtectedAsk marks an irreversible or outward-facing ask, which gets no hard-expiry timestamp.
func WithProtectedAsk(protected bool) DefaultsOption {
	return func(c *defaultsConfig) { c.protected = protected }
}

// DeterministicJitter spreads first reviews and expiries by ±10% without random state. The FNV remainder is cast
// to a signed int before subtracting 1000: evaluating `h.Sum64()%2001-1000` in uint64 underflows for the ~half of
// ids whose remainder is below 1000, which clamped every such id to +1 and removed the negative half of the spread.
func DeterministicJitter(id, clock string) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(clock + "\x00" + id))
	return float64(int64(h.Sum64()%2001)-1000) / 1000
}

// ItemLifecycleDefaults fills the independent review clock for a new open to-do and, for an unprotected question, its
// observation-only expiry. The business due date and someday_until are never touched. An explicit review clock is
// kept, and an existing expiry wins for an unprotected ask.
func ItemLifecycleDefaults(row db.TodoRow, opts ...DefaultsOption) db.TodoRow {
	if row.DoneAt != nil {
		return row
	}
	cfg := defaultsConfig{policy: defaultPolicy(), jitter: DeterministicJitter}
	for _, opt := range opts {
		opt(&cfg)
	}
	p := cfg.policy
	if p.AskReviewHours <= 0 {
		p.AskReviewHours = defaultPolicy().AskReviewHours
	}
	if p.WorkReviewHours <= 0 {
		p.WorkReviewHours = defaultPolicy().WorkReviewHours
	}
	if p.AskExpiryDays <= 0 {
		p.AskExpiryDays = defaultPolicy().AskExpiryDays
	}
	at := row.CreatedAt
	if at.IsZero() {
		at = row.UpdatedAt
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	hours := p.WorkReviewHours
	clock := "work-review"
	if IsAskTodo(row.ID) {
		hours = p.AskReviewHours
		clock = "ask-review"
	}
	review := jitteredDuration(time.Duration(hours)*time.Hour, cfg.jitter(row.ID, clock))
	if row.ReviewAt == nil {
		row.ReviewAt = timePtr(at.Add(review))
	}
	if row.ReviewIntervalSec <= 0 {
		row.ReviewIntervalSec = int(review / time.Second)
	}
	if row.LifecycleState == "" {
		row.LifecycleState = db.ItemLifecycleActive
	}
	if IsAskTodo(row.ID) && !cfg.protected && row.ExpiresAt == nil {
		expiry := jitteredDuration(time.Duration(p.AskExpiryDays)*24*time.Hour, cfg.jitter(row.ID, "ask-expiry"))
		row.ExpiresAt = timePtr(at.Add(expiry))
	}
	if IsAskTodo(row.ID) && cfg.protected {
		row.ExpiresAt = nil
	}
	return row
}

// CreationDefaults is the root package's thin creation hook. A settings read failure does not block creating the
// to-do: the safe built-in clocks are used. A switched-off policy leaves the row's lifecycle fields untouched. A row
// that already carries a review clock (the ask path may apply its protected-aware defaults first) is returned as-is.
func CreationDefaults(ctx context.Context, settings SettingsReader, row db.TodoRow, protected bool) db.TodoRow {
	if row.ReviewAt != nil {
		return row
	}
	p, err := loadPolicy(ctx, settings)
	if err != nil {
		p = defaultPolicy()
	}
	if p.inactive() {
		return row
	}
	return ItemLifecycleDefaults(row, withPolicy(p), WithProtectedAsk(protected))
}

func jitteredDuration(base time.Duration, adjustment float64) time.Duration {
	adjustment = max(-1, min(1, adjustment))
	return time.Duration(float64(base) * (1 + 0.1*adjustment))
}

func timePtr(t time.Time) *time.Time { return &t }
