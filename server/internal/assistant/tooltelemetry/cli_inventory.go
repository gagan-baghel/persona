package tooltelemetry

import (
	"context"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// CLIInventoryRoute exposes the node's redacted scan after the manager resolves the target from owned sessions.
func CLIInventoryRoute(handle func(string, http.HandlerFunc), inventory func(context.Context, string, string, string) assistantwire.CLICapabilities) {
	handle(assistantwire.RouteCLICapabilities, fullCapabilityOnly(func(w http.ResponseWriter, r *http.Request) {
		ctx, query := r.Context(), r.URL.Query()
		launcher := strings.TrimSpace(query.Get("launcher"))
		if len(launcher) > 255 || strings.ContainsAny(launcher, "\x00\r\n") {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("cli-capabilities.invalid_launcher"))
			return
		}
		out := inventory(ctx, query.Get("machine_id"), query.Get("session_id"), launcher)
		lang := i18n.From(ctx)
		out.StatusText = i18n.T(lang, "cli-capabilities.status_"+string(out.Status))
		for i, tool := range out.Tools {
			out.Tools[i].Description = i18n.T(lang, tool.DescriptionKey())
		}
		apierr.WriteJSON(w, out)
	}))
}

// unavailableCLIInventory still answers the built-in list for a named engine when the computer cannot be read.
func unavailableCLIInventory(launcher string, status assistantwire.CLICapabilitiesStatus) assistantwire.CLICapabilities {
	engine := assistantwire.EngineForCLIName(launcher)
	tools := assistantwire.CLIBuiltins(engine)
	if tools == nil {
		tools = []assistantwire.CLIBuiltinTool{}
	}
	return assistantwire.CLICapabilities{Launcher: launcher, Engine: engine, Status: status, Tools: tools,
		Servers: []assistantwire.LocalMCPServer{}, Files: []assistantwire.CLIConfigFile{}}
}
