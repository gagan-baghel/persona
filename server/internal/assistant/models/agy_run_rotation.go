package models

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A model.run on an Antigravity account (agy or agy@<id>) that finds the account's quota used up moves on to the next
// eligible account on the same computer, but only when that computer's account pool allows crossing accounts
// (auto_fallback or pooled, docs/integrations/runtimes.md "Multiple Antigravity CLI accounts"); explicit never does. The
// used-up account cools down until the reset its CLI named, or agyRunCooldownDefault, so the next runs start on an
// account with quota left: RankAgyAccounts skips a cooling account for conversations too. A cooldown ends at its time,
// or early when a run on that account succeeds. The book lives in the manager's memory; a restart forgets it, and the
// next run that meets the limit marks it again.

const (
	agyRunCooldownDefault = 30 * time.Minute
	agyRunCooldownMax     = 7 * 24 * time.Hour
	// agyRunMaxAccounts bounds the accounts one run may try, as maxLimitFallbacks bounds a conversation's switches.
	agyRunMaxAccounts = 8
)

type agyRunCooldownKey struct{ machine, launcher, model string }

// agyRunCooldowns: which (computer, account, model) a model.run found out of quota, and until when.
type agyRunCooldowns struct {
	mu    sync.Mutex
	until map[agyRunCooldownKey]time.Time
}

// mark cools key until until, keeping a later cooldown already recorded, and forgets ones that are over.
func (b *agyRunCooldowns) mark(key agyRunCooldownKey, until, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.until == nil {
		b.until = make(map[agyRunCooldownKey]time.Time)
	}
	for k, at := range b.until {
		if !at.After(now) {
			delete(b.until, k)
		}
	}
	if until.After(b.until[key]) {
		b.until[key] = until
	}
}

// cooling is key's cooldown end while it lasts.
func (b *agyRunCooldowns) cooling(key agyRunCooldownKey, now time.Time) (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.until[key]
	if ok && !until.After(now) {
		delete(b.until, key)
		return time.Time{}, false
	}
	return until, ok
}

func (b *agyRunCooldowns) clear(key agyRunCooldownKey) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.until, key)
}

// AgyRunCooling is when the model.run cooldown of launcher on machine for model ends, while it lasts.
func (c *Component) AgyRunCooling(machine, launcher, model string, now time.Time) (time.Time, bool) {
	return c.agyRunCooling.cooling(agyRunCooldownKey{machine, launcher, model}, now)
}

// agyRunCooldownUntil is when an account that answered with the quota words should be tried again.
func agyRunCooldownUntil(words string, now time.Time) time.Time {
	if reset, ok := UsageLimitResetText(words, now); ok && reset.After(now) && reset.Sub(now) <= agyRunCooldownMax {
		return reset
	}
	return now.Add(agyRunCooldownDefault)
}

// modelRunAgyAccounts runs r on c's Antigravity account, or on the next eligible account of the same computer when
// that one is cooling or runs out of quota and the computer's pool allows it.
func (s *Component) modelRunAgyAccounts(ctx context.Context, c ai.Config, r ai.Request) (ai.Reply, error) {
	var loaded *assistantwire.AgyProfiles
	pool := func() assistantwire.AgyProfiles {
		if loaded == nil {
			profiles := s.AgyProfiles(ctx, c.ViaMachine)
			loaded = &profiles
		}
		return *loaded
	}
	key := func(launcher string) agyRunCooldownKey { return agyRunCooldownKey{c.ViaMachine, launcher, c.Model} }
	next := c.RunLauncher
	if _, cooling := s.agyRunCooling.cooling(key(next), time.Now()); cooling && pool().PoolMode.CrossAccount() {
		if alt := s.nextAgyRunAccount(ctx, c, pool(), []string{next}); alt != "" {
			s.host.Logf("model.run: %s on %s is cooling down; starting on %s", next, c.ViaMachine, alt)
			next = alt
		}
	}
	var tried []string
	for {
		run := c
		run.RunLauncher = next
		reply, err := s.modelRunOnce(ctx, run, r)
		tried = append(tried, next)
		var quota *ModelQuotaError
		if !errors.As(err, &quota) {
			if err == nil {
				s.agyRunCooling.clear(key(next))
			}
			return reply, err
		}
		now := time.Now()
		s.agyRunCooling.mark(key(next), agyRunCooldownUntil(quota.words, now), now)
		if len(tried) >= agyRunMaxAccounts || ctx.Err() != nil || !pool().PoolMode.CrossAccount() {
			return reply, err
		}
		alt := s.nextAgyRunAccount(ctx, c, pool(), tried)
		if alt == "" {
			return reply, err
		}
		s.host.Logf("model.run: %s on %s used up its quota; trying %s", next, c.ViaMachine, alt)
		next = alt
	}
}

// nextAgyRunAccount is the best-ranked account of profiles not in tried and not cooling for c's model, "" when none.
func (s *Component) nextAgyRunAccount(ctx context.Context, c ai.Config, profiles assistantwire.AgyProfiles, tried []string) string {
	var choices []string
	for _, profile := range profiles.Profiles {
		if profile.Launcher != "" && !slices.Contains(tried, profile.Launcher) && !slices.Contains(choices, profile.Launcher) {
			choices = append(choices, profile.Launcher)
		}
	}
	if ranked := s.RankAgyAccounts(ctx, c.ViaMachine, c.Model, profiles, choices); len(ranked) > 0 {
		return ranked[0]
	}
	return ""
}
