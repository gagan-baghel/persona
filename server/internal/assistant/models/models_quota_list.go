package models

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/quota"
)

// Every gateway's quota together (#29464, docs/integrations/launchers.md "Quota"): GET /api/v1/launchers/quotas, what
// the Resources page lists as its gateway quotas. Each launcher with a gateway address is read as
// GET /api/v1/launchers/{name}/quota reads it (LauncherQuota, through the same one-minute cache), and the launchers
// that share a gateway and a key name are one entry, so a client draws the list without asking per launcher or
// merging anything itself. A launcher no quota extension knows, or with no gateway, is left out; one that could not be
// read is an entry with why, in the request's language.

// quotaListReads is how many launchers are read at once: each may wait on its gateway.
const quotaListReads = 4

var errQuotaMachineOffline = i18n.Err("assistant-models_launchers.quota_machine_offline")

// gatewayQuotaLauncher is a launcher of an entry: its name and the name shown for it ("" shows Name).
type gatewayQuotaLauncher struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
}

// gatewayQuota is one entry of the list: a gateway and key with its report, or a launcher that could not be read with
// the reason (Error, no report).
type gatewayQuota struct {
	Launchers []gatewayQuotaLauncher `json:"launchers"`
	Machine   string                 `json:"machine,omitempty"`
	CheckedAt time.Time              `json:"checked_at"`
	Quota     *quota.Report          `json:"quota,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

// quotaRead is one launcher's read: its entry (nil when there is nothing to list) and the key that merges it.
type quotaRead struct {
	key   string
	entry *gatewayQuota
}

// LauncherQuotas reads every launcher with a gateway (at most quotaListReads at a time) and merges them by gateway and
// key name; lang is the language the reasons are written in.
func (c *Component) LauncherQuotas(ctx context.Context, lang i18n.Lang) []gatewayQuota {
	var views []LauncherView
	for _, v := range c.LauncherViews(ctx) {
		if v.BaseURL != "" {
			views = append(views, v)
		}
	}
	reads := make([]quotaRead, len(views))
	slots := make(chan struct{}, quotaListReads)
	var wg sync.WaitGroup
	for i, v := range views {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			reads[i] = c.readGatewayQuota(ctx, v, lang)
		}()
	}
	wg.Wait()
	out := []gatewayQuota{}
	at := map[string]int{}
	for _, r := range reads {
		if r.entry == nil {
			continue
		}
		if i, ok := at[r.key]; ok {
			out[i].Launchers = append(out[i].Launchers, r.entry.Launchers...)
			continue
		}
		at[r.key] = len(out)
		out = append(out, *r.entry)
	}
	// the gateways by name and key, then the ones that could not be read
	slices.SortStableFunc(out, func(a, b gatewayQuota) int {
		if (a.Quota == nil) != (b.Quota == nil) {
			if a.Quota == nil {
				return 1
			}
			return -1
		}
		if a.Quota == nil {
			return cmp.Compare(a.Launchers[0].Name, b.Launchers[0].Name)
		}
		return cmp.Or(cmp.Compare(cmp.Or(a.Quota.GatewayName, a.Quota.Gateway), cmp.Or(b.Quota.GatewayName, b.Quota.Gateway)),
			cmp.Compare(a.Quota.KeyName, b.Quota.KeyName))
	})
	return out
}

// readGatewayQuota reads one launcher. Its entry merges with others of the same gateway and key name; a report with
// no key name, and a failure, stay the launcher's own.
func (c *Component) readGatewayQuota(ctx context.Context, v LauncherView, lang i18n.Lang) quotaRead {
	who := []gatewayQuotaLauncher{{Name: v.Name, DisplayName: v.DisplayName}}
	e, err := c.LauncherQuota(ctx, v.Name, "", false)
	fail := func(cause error) quotaRead {
		return quotaRead{key: "\x00" + v.Name, entry: &gatewayQuota{Launchers: who, CheckedAt: time.Now().UTC(), Error: i18n.Localize(cause, lang)}}
	}
	switch {
	case errors.Is(err, ErrNoLauncher):
		return quotaRead{}
	case errors.Is(err, apierr.ErrOffline):
		return fail(errQuotaMachineOffline)
	case err != nil && ctx.Err() != nil:
		return fail(i18n.Err("http-status.timeout"))
	case err != nil:
		return fail(err)
	case e.Cause != nil && (errors.Is(e.Cause, ErrNoGateway) || strings.Contains(e.Cause.Error(), errUnsupported.Error())):
		return quotaRead{} // no quota extension reads this gateway: nothing to list
	case e.Cause != nil:
		r := fail(e.Cause)
		r.entry.Machine, r.entry.CheckedAt = e.machine, e.at.UTC()
		return r
	}
	report := e.report
	key := "\x00" + v.Name
	if report.KeyName != "" {
		key = report.Gateway + "\x00" + report.KeyName
	}
	return quotaRead{key: key, entry: &gatewayQuota{Launchers: who, Machine: e.machine, CheckedAt: e.at.UTC(), Quota: &report}}
}

// launcherQuotasRoute is GET /api/v1/launchers/quotas: {"gateways": [...]}, an empty list with no gateway to read;
// LauncherQuotaRoutes registers it beside the one launcher's route.
func (c *Component) launcherQuotasRoute() {
	c.host.Handle("GET /api/v1/launchers/quotas", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		apierr.WriteJSON(w, map[string]any{"gateways": c.LauncherQuotas(ctx, c.RequestCtxLang(r.Context()))})
	})
}
