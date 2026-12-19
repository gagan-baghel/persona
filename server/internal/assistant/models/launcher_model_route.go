package models

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A model_route failure ("Unknown model ID: X", #35897) is evidence against the one model that could not be routed,
// not against the channel: the same launcher still starts a different model it lists. The record keeps that model
// (RouteModel) so the gates that know which model a start asks for can let another one through; a gate that does
// not know (a start on the launcher's default, which is what a check runs) still finds the launcher unusable.

// failedRouteModel is the model a model_route failure names: the one the result says it ran, else the one its words
// name after "Unknown model ID:". "" when neither says: the failure then holds against the whole launcher.
func failedRouteModel(model, errText string) string {
	if m := strings.TrimSpace(model); m != "" {
		return m
	}
	const marker = "unknown model id:"
	i := strings.Index(strings.ToLower(errText), marker)
	if i < 0 {
		return ""
	}
	rest := errText[i+len(marker):]
	if j := strings.IndexAny(rest, "\r\n"); j >= 0 {
		rest = rest[:j]
	}
	return strings.Trim(strings.TrimSpace(rest), "\"'`.,;")
}

// nextRouteModel is the RouteModel a record keeps after a result of kind on it: the failing model while every
// model_route failure in a row that names one names the same one, "" (the whole launcher) once two different models
// fail to route, a failure names none, or anything else is recorded. A record from before RouteModel names none and
// takes the next failure's model.
func nextRouteModel(old LauncherHealth, kind string, r HealthResult, cleanErr string) string {
	if r.Ok || kind != ErrKindModelRoute {
		return ""
	}
	model := failedRouteModel(r.Model, cleanErr)
	if model == "" || old.RouteModelOnly() && !proto.SameLauncherModel(old.RouteModel, model) {
		return ""
	}
	return model
}

// RouteModelOnly reports whether r fails only on its RouteModel: a failing model_route record that names the model.
func (r LauncherHealth) RouteModelOnly() bool {
	return r.Kind == ErrKindModelRoute && r.RouteModel != "" && r.Failing()
}

// routeSpares reports whether r's model_route failure leaves model on launcher usable: model is named and is neither
// the model that failed to route nor one of that model's known aliases on the launcher.
func (c *Component) routeSpares(ctx context.Context, r LauncherHealth, machine, launcher, model string) bool {
	model = strings.TrimSpace(model)
	if !r.RouteModelOnly() || model == "" {
		return false
	}
	if proto.SameLauncherModel(model, r.RouteModel) {
		return false
	}
	return !modelsMatch(model, r.RouteModel, c.LauncherModelAliases(ctx, machine, launcher, model),
		c.LauncherModelAliases(ctx, machine, launcher, r.RouteModel))
}

// LauncherUnusableFor is LauncherUnusable for a start that asks for model ("" for the launcher's default): a
// model_route failure on another model leaves it usable; any other failure is the launcher's (#35897).
func (c *Component) LauncherUnusableFor(ctx context.Context, machine, launcher, model string) (LauncherHealth, bool) {
	r, bad := c.LauncherUnusable(ctx, machine, launcher)
	if bad && c.routeSpares(ctx, r, machine, launcher, model) {
		return r, false
	}
	return r, bad
}

// LauncherUnusableNowFor is LauncherUnusableNow for a start that asks for model: a model_route failure on another
// model neither refuses it nor spends a probe on the launcher's default.
func (c *Component) LauncherUnusableNowFor(ctx context.Context, machine, launcher, model string) (LauncherHealth, bool) {
	if r, bad := c.LauncherUnusableFor(ctx, machine, launcher, model); !bad {
		return r, false
	}
	r, bad := c.LauncherUnusableNow(ctx, machine, launcher)
	if bad && c.routeSpares(ctx, r, machine, launcher, model) {
		return r, false
	}
	return r, bad
}

// dropSparedRouteFlags leaves out of a launch's unhealthy flags those whose every failing record is a model_route
// failure on a model other than model ("": nothing is left out).
func (c *Component) dropSparedRouteFlags(ctx context.Context, d ExecDecl, flags []assistantwire.LaunchMachineFlagInput, model string) []assistantwire.LaunchMachineFlagInput {
	if strings.TrimSpace(model) == "" || len(flags) == 0 {
		return flags
	}
	spared := func(f assistantwire.LaunchMachineFlagInput) bool {
		routes, found := d.unhealthyPairRoutes[f.Machine], false
		for i, pair := range d.unhealthyPairs[f.Machine] {
			if pair != [2]string{f.Runtime, f.Channel} {
				continue
			}
			if i >= len(routes) || !c.routeSpares(ctx, routes[i], f.Machine, routes[i].Launcher, model) {
				return false
			}
			found = true
		}
		return found
	}
	return slices.DeleteFunc(slices.Clone(flags), spared)
}

func presetModel(p *assistantwire.LaunchPresetInput) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.Model)
}
