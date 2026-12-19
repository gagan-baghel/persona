package tooltelemetry

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/shellcmd"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func (c *Component) inspectRoute(handle func(string, http.HandlerFunc), catalog func(context.Context) Catalog,
	sensitivity func() func(string) toolfold.Sensitivity, inventory Inventory) {
	handle(assistantwire.RouteCapabilityInspect, fullCapabilityOnly(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, query := r.Context(), r.URL.Query()
		name := query.Get("name")
		if name == "" {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.inspect_name_required"))
			return
		}
		switch assistantwire.CapabilityUsageKind(query.Get("kind")) {
		case assistantwire.CapabilityTool:
			scope, err := capabilityScopeFor(query.Get("scene"))
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
			current := catalog(ctx)
			if scope.all {
				c.serveAggregateToolInspection(w, current, name, sensitivity())
				return
			}
			c.serveToolInspection(w, ctx, current, name, scope.scene, sensitivity())
		case assistantwire.CapabilitySkill:
			inventory.serveSkillInspection(w, ctx, name, query)
		default:
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.inspect_invalid_kind"))
		}
	}))
}

// serveAggregateToolInspection answers the read-only cross-scene view. It never reads or implies a
// concrete scene's pins, budget or loading state.
func (c *Component) serveAggregateToolInspection(w http.ResponseWriter, catalog Catalog, name string, declared func(string) toolfold.Sensitivity) {
	out, ok, err := catalog.inspectAggregateTool(name, declared, time.Now())
	if err != nil {
		c.unavailable(w, err)
		return
	}
	if !ok {
		apierr.WriteCode(w, http.StatusNotFound, "capability_tool_unknown", i18n.Err("assistant-capabilities.inspect_tool_not_found"))
		return
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) serveToolInspection(w http.ResponseWriter, ctx context.Context, catalog Catalog, name string, scene toolfold.Scene, declared func(string) toolfold.Sensitivity) {
	compact := catalog.compactSurface(scene)
	tool, ok := catalog.tool(name)
	if !compact && !ok {
		apierr.WriteCode(w, http.StatusNotFound, "capability_tool_unknown", i18n.Err("assistant-capabilities.inspect_tool_not_found"))
		return
	}
	p, err := c.readPins(ctx)
	if err != nil {
		c.unavailable(w, err)
		return
	}
	var out assistantwire.CapabilityToolInspection
	if compact {
		out, ok, err = catalog.inspectCompactTool(name, scene, p, declared, time.Now())
	} else {
		out, err = catalog.inspectTool(tool, scene, p, declared, time.Now())
	}
	if err != nil {
		c.unavailable(w, err)
		return
	}
	if !ok {
		apierr.WriteCode(w, http.StatusNotFound, "capability_tool_unknown", i18n.Err("assistant-capabilities.inspect_tool_not_found"))
		return
	}
	apierr.WriteJSON(w, out)
}

func (s Inventory) serveSkillInspection(w http.ResponseWriter, ctx context.Context, name string, query url.Values) {
	in := assistantwire.SkillInspectRequest{
		Name: name, File: cmp.Or(query.Get("file"), assistantwire.SkillInspectEntry),
		Scope: cmp.Or(assistantwire.SkillInspectScope(query.Get("scope")), assistantwire.SkillInspectShared),
	}
	if !assistantwire.ValidSkillInspectFile(in.File) {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.inspect_invalid_file"))
		return
	}
	machine := query.Get("machine_id")
	switch in.Scope {
	case assistantwire.SkillInspectShared:
	case assistantwire.SkillInspectCLI:
		in.Launcher = strings.TrimSpace(query.Get("launcher"))
		if machine == "" || in.Launcher == "" {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.inspect_cli_target_required"))
			return
		}
		if len(in.Launcher) > 255 || !shellcmd.NameRe.MatchString(in.Launcher) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("cli-capabilities.invalid_launcher"))
			return
		}
	default:
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.inspect_invalid_scope"))
		return
	}
	out := assistantwire.CapabilitySkillInspection{Kind: assistantwire.CapabilitySkill, Name: name, Scope: in.Scope,
		SkillInspection: s.inspectSkill(ctx, machine, in)}
	if out.Status != assistantwire.SkillInspectReady {
		out.StatusText = i18n.T(i18n.From(ctx), "assistant-capabilities.inspect_skill_"+string(out.Status))
	}
	apierr.WriteJSON(w, out)
}
