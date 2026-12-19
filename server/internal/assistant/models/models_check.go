package models

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models/fallback"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const LauncherCheckTimeout = 100 * time.Second

var errNoLauncherCheckMachine = errors.New("no machine to test on")

// CheckModelProvider is Model Settings' existing "Test connection": one bounded real request for a direct provider,
// or the node launcher check on the requested (otherwise the assistant's) computer. It never changes a model binding.
// A direct provider's request failure is returned in check, as the HTTP route has always reported it.
func (c *Component) CheckModelProvider(ctx context.Context, provider ModelProvider, machine, purpose string) (string, proto.LauncherCheck, error) {
	name := strings.TrimPrefix(provider.ID, "launcher.")
	if provider.Kind == proto.KindFallback {
		return c.checkFallbackProvider(ctx, name, machine, purpose)
	}
	if provider.Kind == "api" {
		started := time.Now()
		config, err := c.ApiConfig(ctx, assistantwire.ModelBinding{Provider: provider.ID, Model: provider.Model, Effort: provider.Effort})
		answer := ""
		if err == nil {
			answer, err = c.AiClient(config).Complete(ctx, "", prompts.RenderLauncherCheck(), 128)
		}
		result := proto.LauncherCheck{Agent: "api", Model: config.Model, Answer: textfmt.Clip(textfmt.OneLine(answer), 200), OK: err == nil,
			Millis: int(time.Since(started).Milliseconds())}
		if err != nil {
			message := err.Error()
			if explanation := directCallFailureExplanation(c.RequestCtxLang(ctx), err); explanation != "" {
				message = explanation + ": " + message
			}
			result.Error = textfmt.Clip(textfmt.OneLine(message), 400)
		}
		return "", result, nil
	}
	if proto.IsExternalLauncher(name) {
		return "", proto.LauncherCheck{}, i18n.Err("external-adapter.scope_required")
	}
	if _, ok := c.host.Device(ctx, machine); !ok {
		machine = c.host.Settings(ctx).machineID
	}
	if _, ok := c.host.Device(ctx, machine); !ok {
		return "", proto.LauncherCheck{}, errNoLauncherCheckMachine
	}
	if err := c.LauncherScopeErr(ctx, machine, name); err != nil {
		return "", proto.LauncherCheck{}, err
	}
	observed, _ := c.LauncherHealth(ctx, machine, name)
	var res proto.LauncherCheck
	params := map[string]any{"name": name}
	switch {
	case purpose == "assistant":
		params["purpose"] = purpose
	case purpose == "model_run" || slices.Contains(BackgroundModelGroupIDs, purpose):
		params["purpose"] = "model_run"
	}
	if err := c.host.Call(ctx, machine, assistantwire.DeviceLaunchersCheck, params, &res); err != nil {
		return "", proto.LauncherCheck{}, err
	}
	// A node from before the cleanup still answers with the terminal's escapes and startup noise in it.
	CleanCheck(&res)
	if res.OK {
		c.RecordTestPassed(ctx, machine, name, res, observed)
	}
	return machine, res, nil
}

func (c *Component) checkFallbackProvider(ctx context.Context, name, machine, purpose string) (string, proto.LauncherCheck, error) {
	lang := c.RequestCtxLang(ctx)
	targets := fallback.Expand(managedLaunchersOf(c.StoredLaunchers(ctx)), name, "", "")
	m, res := fallback.CheckChain(lang, name, targets, func(t proto.FallbackTarget) (string, proto.LauncherCheck) {
		subKind := "launcher"
		if ln, ok := strings.CutPrefix(t.Provider, "launcher."); ok {
			if sl, found := c.ManagedNamed(ctx, ln); found && (sl.Kind == "api" || (MessagesAPI(sl.API) && sl.LaunchBaseURL() != "")) {
				subKind = "api"
			}
		} else if strings.HasPrefix(t.Provider, "legacy.") {
			subKind = "api"
		}
		m, r, err := c.CheckModelProvider(ctx, ModelProvider{ID: t.Provider, Kind: subKind, Model: t.Model, Effort: t.Effort}, machine, purpose)
		if err != nil {
			r = proto.LauncherCheck{Agent: subKind, Model: t.Model, OK: false, Error: i18n.Localize(err, lang)}
		}
		return m, r
	})
	return m, res, nil
}

// The four background API categories have their own model_config records. Uses that only inherit from a category stay
// out of persona_settings: changing the category here has the same effect as changing it in Model Settings.
var BackgroundModelGroupIDs = []string{"kb", "inbox.triage", "agent.delegate", "translate"}
