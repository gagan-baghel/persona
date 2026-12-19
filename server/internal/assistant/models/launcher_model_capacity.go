package models

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnrecovery"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// AgyCapacityCooldownInitial is the first short-lived per-model cooldown applied
	// after an upstream HTTP 503 "No capacity" failure. Unlike ErrKindUsageLimit, it
	// expires automatically without poisoning launcher health or triggering repairs.
	AgyCapacityCooldownInitial = 30 * time.Second
	// AgyCapacityCooldownMax caps consecutive short-lived capacity cooldowns.
	AgyCapacityCooldownMax = 5 * time.Minute
	// agyCapacityStreakWindow bounds how long a previous capacity failure escalates
	// the next cooldown before resetting back to AgyCapacityCooldownInitial.
	agyCapacityStreakWindow = 15 * time.Minute
)

type capacityCooldownKey struct {
	Machine  string
	Launcher string
	Scope    string
	Model    string
}

type modelCapacityCooldown struct {
	Machine    string
	Launcher   string
	Scope      string
	Model      string
	Failures   int
	RecordedAt time.Time
	Until      time.Time
	LastTurnAt time.Time
	ClearedAt  time.Time
	SeenTurns  map[string]time.Time
	Error      string
}

func capacityCooldownDelay(failures int) time.Duration {
	delay := AgyCapacityCooldownInitial
	for n := 1; n < failures && delay < AgyCapacityCooldownMax; n++ {
		delay *= 2
	}
	return min(delay, AgyCapacityCooldownMax)
}

// IsCapacityUnavailableSession reports whether sess ended on a transient upstream
// model-capacity shortage (such as Antigravity HTTP 503 "No capacity available"),
// distinct from hard user/auth errors, permanent failures, and 429 rate or quota limits.
func IsCapacityUnavailableSession(sess proto.Session, errText string) bool {
	if proto.SilentTurnKind(sess.TurnErrorKind) {
		return false
	}
	switch sess.TurnErrorKind {
	case proto.TurnErrorUser, proto.TurnErrorUsageLimit, proto.TurnErrorUnrecoverable:
		return false
	}
	if sess.TurnErrorCode == proto.TurnErrorRateLimited || sess.TurnErrorCode == proto.TurnErrorRuntimeStepDesync {
		return false
	}
	text := strings.TrimSpace(cmp.Or(errText, sess.TurnError))
	if modelretry.Permanent(text) || modelretry.RateLimited(text) {
		return false
	}
	return sess.TurnErrorCode == proto.TurnErrorCapacityUnavailable || modelretry.CapacityUnavailable(text)
}

func capacityTargetMatches(entryLauncher, entryScope, launcher, scope string) bool {
	if scope != "" && entryScope != "" {
		return entryScope == scope
	}
	return entryLauncher == launcher
}

func (c *Component) capacityModelAliases(ctx context.Context, machine, launcher, model string) []string {
	norm := strings.ToLower(strings.TrimSpace(model))
	if norm == "" {
		return nil
	}
	out := []string{norm}
	for _, m := range c.cachedLauncherModelRows(ctx, machine, launcher) {
		ids := append([]string{m.ID, m.Resolved}, m.Aliases...)
		if !slices.ContainsFunc(ids, func(id string) bool { return id != "" && strings.EqualFold(id, norm) }) {
			continue
		}
		for _, id := range ids {
			lower := strings.ToLower(strings.TrimSpace(id))
			if lower != "" && !slices.Contains(out, lower) {
				out = append(out, lower)
			}
		}
	}
	return out
}

// RecordModelCapacityCooldown records a bounded, short-lived per-(machine, launcher/scope, model)
// capacity cooldown. Repeated observations of the same failed turn are deduplicated.
func (c *Component) RecordModelCapacityCooldown(ctx context.Context, machine, launcher, scope, model, sessionID, errText string, turnAt time.Time) (time.Time, bool) {
	return c.RecordModelCapacityCooldownAt(ctx, machine, launcher, scope, model, sessionID, errText, turnAt, time.Now())
}

// RecordModelCapacityCooldownAt is RecordModelCapacityCooldown at an explicit clock reading.
func (c *Component) RecordModelCapacityCooldownAt(_ context.Context, machine, launcher, scope, model, sessionID, errText string, turnAt, now time.Time) (time.Time, bool) {
	machine = strings.TrimSpace(machine)
	launcher = strings.TrimSpace(launcher)
	scope = proto.AgyAccountScope(launcher, strings.TrimSpace(scope))
	normModel := strings.ToLower(strings.TrimSpace(model))
	if machine == "" || launcher == "" || normModel == "" {
		return time.Time{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	turnAt = turnAt.UTC()
	key := capacityCooldownKey{Machine: machine, Launcher: launcher, Scope: scope, Model: normModel}

	b := &c.health
	b.Mu.Lock()
	defer b.Mu.Unlock()
	if b.CapacityCooldowns == nil {
		b.CapacityCooldowns = map[capacityCooldownKey]modelCapacityCooldown{}
	}
	maps.DeleteFunc(b.CapacityCooldowns, func(_ capacityCooldownKey, e modelCapacityCooldown) bool {
		lastActivity := e.RecordedAt
		if e.ClearedAt.After(lastActivity) {
			lastActivity = e.ClearedAt
		}
		return !e.Until.After(now) && now.Sub(lastActivity) > agyCapacityStreakWindow
	})
	existing, had := b.CapacityCooldowns[key]
	if had && !existing.ClearedAt.IsZero() && !turnAt.IsZero() && !turnAt.After(existing.ClearedAt) {
		return existing.Until, existing.Until.After(now)
	}
	if had && sessionID != "" && !turnAt.IsZero() {
		if seenAt, seen := existing.SeenTurns[sessionID]; seen && !turnAt.After(seenAt) {
			return existing.Until, existing.Until.After(now)
		}
	}
	failures := 1
	if had && existing.Failures > 0 && now.Sub(existing.RecordedAt) <= agyCapacityStreakWindow {
		failures = existing.Failures + 1
	}
	base := now
	if !turnAt.IsZero() && turnAt.Before(now) {
		base = turnAt
	}
	rawUntil := base.Add(capacityCooldownDelay(failures)).UTC()
	if !rawUntil.After(now) {
		if had && existing.Until.After(now) {
			return existing.Until, true
		}
		return time.Time{}, false
	}
	until := rawUntil
	if had && existing.Until.After(until) {
		until = existing.Until
	}
	lastTurnAt := turnAt
	if had && existing.LastTurnAt.After(lastTurnAt) {
		lastTurnAt = existing.LastTurnAt
	}
	seenTurns := existing.SeenTurns
	if seenTurns != nil {
		maps.DeleteFunc(seenTurns, func(_ string, ts time.Time) bool {
			return now.Sub(ts) > agyCapacityStreakWindow
		})
	}
	if sessionID != "" && !turnAt.IsZero() {
		if seenTurns == nil {
			seenTurns = map[string]time.Time{}
		}
		seenTurns[sessionID] = turnAt
	}
	b.CapacityCooldowns[key] = modelCapacityCooldown{
		Machine:    machine,
		Launcher:   launcher,
		Scope:      scope,
		Model:      normModel,
		Failures:   failures,
		RecordedAt: now,
		Until:      until,
		LastTurnAt: lastTurnAt,
		ClearedAt:  existing.ClearedAt,
		SeenTurns:  seenTurns,
		Error:      textfmt.LauncherErrorSummary(errText, 160),
	}
	return until, true
}

// ClearModelCapacityCooldown clears any active capacity cooldown for (machine, launcher/scope, model)
// after a successful turn on that model without disturbing other models or hard quota records.
func (c *Component) ClearModelCapacityCooldown(ctx context.Context, machine, launcher, scope, model string, at time.Time) {
	machine = strings.TrimSpace(machine)
	launcher = strings.TrimSpace(launcher)
	scope = proto.AgyAccountScope(launcher, strings.TrimSpace(scope))
	aliases := c.capacityModelAliases(ctx, machine, launcher, model)
	if machine == "" || launcher == "" || len(aliases) == 0 {
		return
	}
	b := &c.health
	b.Mu.Lock()
	defer b.Mu.Unlock()
	if len(b.CapacityCooldowns) == 0 {
		return
	}
	atUTC := at.UTC()
	for k, e := range b.CapacityCooldowns {
		if e.Machine != machine || !capacityTargetMatches(e.Launcher, e.Scope, launcher, scope) {
			continue
		}
		if !slices.Contains(aliases, e.Model) {
			continue
		}
		if at.IsZero() {
			delete(b.CapacityCooldowns, k)
			continue
		}
		if e.LastTurnAt.After(atUTC) {
			continue
		}
		e.Until = time.Time{}
		e.Failures = 0
		e.LastTurnAt = time.Time{}
		e.Error = ""
		if atUTC.After(e.ClearedAt) {
			e.ClearedAt = atUTC
		}
		maps.DeleteFunc(e.SeenTurns, func(_ string, ts time.Time) bool {
			return !ts.After(e.ClearedAt)
		})
		b.CapacityCooldowns[k] = e
	}
}

// ModelCapacityCooldown reports whether (machine, launcher/scope, model) is currently in a
// short-lived capacity cooldown at now, returning the cooldown deadline when active.
func (c *Component) ModelCapacityCooldown(ctx context.Context, machine, launcher, scope, model string, now time.Time) (time.Time, bool) {
	machine = strings.TrimSpace(machine)
	launcher = strings.TrimSpace(launcher)
	scope = proto.AgyAccountScope(launcher, strings.TrimSpace(scope))
	aliases := c.capacityModelAliases(ctx, machine, launcher, model)
	if machine == "" || launcher == "" || len(aliases) == 0 {
		return time.Time{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	b := &c.health
	b.Mu.Lock()
	defer b.Mu.Unlock()
	var latest time.Time
	for _, e := range b.CapacityCooldowns {
		if e.Machine != machine || !e.Until.After(now) {
			continue
		}
		if !capacityTargetMatches(e.Launcher, e.Scope, launcher, scope) {
			continue
		}
		if !slices.Contains(aliases, e.Model) {
			continue
		}
		if latest.IsZero() || e.Until.After(latest) {
			latest = e.Until
		}
	}
	return latest, !latest.IsZero()
}

// OtherHealthyModel returns a model of launcher other than current that one turn may run on instead: not cooling down
// after a capacity shortage and not out of quota, in turnrecovery.PickOtherModel's order, or "" when none is available.
func (c *Component) OtherHealthyModel(ctx context.Context, machine, launcher, scope, current string, now time.Time) string {
	rows, err := c.LauncherModelRows(ctx, machine, launcher, false)
	if err != nil {
		return ""
	}
	return turnrecovery.PickOtherModel(current, rows.Models, func(id string) bool {
		_, cooling := c.ModelCapacityCooldown(ctx, machine, launcher, scope, id, now)
		_, out := c.ModelQuotaUnavailable(ctx, machine, launcher, id)
		return cooling || out
	})
}
