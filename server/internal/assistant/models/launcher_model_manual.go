package models

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// A manual action is shared across clients and both UI surfaces, with a 30-second completion debounce.
type manualQuotaProbeKey struct{}

type manualQuotaRead struct {
	done chan struct{}
	At   time.Time `json:"-"`
	err  error
}

func (c *Component) ManualAGYQuota(ctx context.Context, machine, launcher string) ([]LauncherHealth, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var records []LauncherHealth
	var firstErr error
	for _, d := range c.host.DeviceList(ctx) {
		if err := ctx.Err(); err != nil {
			return records, err
		}
		if !d.Reachable || machine != "" && d.ID != machine {
			continue
		}
		list, known := c.LaunchersHere(ctx, d.ID)
		names := []string{}
		for _, l := range list {
			if (l.Agent == "agy" || l.Name == "agy") && (launcher == "" || l.Name == launcher) && !slices.Contains(names, l.Name) {
				names = append(names, l.Name)
			}
		}
		if !known && launcher == "agy" && !slices.Contains(names, "agy") {
			names = append(names, "agy")
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return records, err
			}
			if c.LauncherScopeErr(ctx, d.ID, name) != nil {
				continue
			}
			if err := c.ManualAGYQuotaLauncher(ctx, d.ID, name); err != nil {
				if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return records, err
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			h, _ := c.LauncherHealth(ctx, d.ID, name)
			records = append(records, h)
		}
	}
	if firstErr != nil {
		return records, firstErr
	}
	if len(records) == 0 {
		return nil, i18n.Err("assistant-start.manual_quota_no_launcher")
	}
	return records, nil
}

func (c *Component) ManualAGYQuotaLauncher(ctx context.Context, machine, launcher string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := HealthKey(machine, launcher)
	b := &c.health
	b.Mu.Lock()
	if b.ManualQuota == nil {
		b.ManualQuota = map[string]*manualQuotaRead{}
	}
	prior := b.ManualQuota[key]
	if prior != nil {
		select {
		case <-prior.done:
			if time.Since(prior.At) >= HealthRecheckThrottle {
				prior = nil
			}
		default:
		}
	}
	if prior != nil {
		b.Mu.Unlock()
		select {
		case <-prior.done:
			return prior.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	job := &manualQuotaRead{done: make(chan struct{})}
	b.ManualQuota[key] = job
	b.Mu.Unlock()
	err := c.runManualAGYQuota(ctx, machine, launcher)
	b.Mu.Lock()
	job.err, job.At = err, time.Now()
	if err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		if b.ManualQuota[key] == job {
			delete(b.ManualQuota, key)
		}
	}
	close(job.done)
	b.Mu.Unlock()
	return err
}

func (c *Component) runManualAGYQuota(ctx context.Context, machine, launcher string) error {
	models := []string{}
	h, _ := c.LauncherHealth(ctx, machine, launcher)
	// Include every known failed tier: querying a healthy default must not erase or overlook another model.
	for _, key := range h.LimitFamilies() {
		if strings.HasPrefix(key, "model:") {
			id := strings.TrimPrefix(key, "model:")
			if !slices.Contains(models, id) {
				models = append(models, id)
			}
		}
	}
	if len(models) == 0 {
		models = append(models, "")
	}
	quotaReadable := true
	for _, id := range models {
		if err := ctx.Err(); err != nil {
			return err
		}
		result, got := c.ProbeLauncherHealth(context.WithValue(ctx, manualQuotaProbeKey{}, true), machine, launcher, id)
		if !got {
			if err := ctx.Err(); err != nil {
				return err
			}
			return i18n.Err("assistant-start.manual_quota_failed")
		}
		quotaReadable = quotaReadable && result.quotaRefreshed
		result.manual = true
		c.RecordHealth(ctx, machine, launcher, result)
		if !result.Ok && ClassifyLauncherError(result.Err) != ErrKindUsageLimit {
			if detail := textfmt.Clip(textfmt.OneLine(textfmt.LauncherErrorSummary(result.Err, 240)), 240); detail != "" {
				return i18n.Err("assistant-start.manual_quota_failed_reason", i18n.Args{"reason": detail})
			}
			return i18n.Err("assistant-start.manual_quota_failed")
		}
	}
	// Only the built-in native "agy" launcher reports quota through the companion's runtime:agy stream;
	// non-native wrappers (polled independently as agy-launcher:<name>) and managed channels do not set quotaRefreshed.
	if launcher == "agy" && !quotaReadable {
		return i18n.Err("assistant-start.manual_quota_unreadable")
	}
	return nil
}

func (c *Component) manualQuotaRoutes() {
	c.host.Handle("POST /api/v1/launchers/health/quota/check", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		q := r.URL.Query()
		records, err := c.ManualAGYQuota(ctx, q.Get("machine"), q.Get("launcher"))
		if err != nil {
			apierr.Call(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"records": records})
	})
}
