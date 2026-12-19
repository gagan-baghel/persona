package memoryquality

import (
	"net/http"
	"os"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/memorylab"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Serve registers the owner-only replay report. The report is computed on demand and has no write side effects.
func Serve(handle func(string, http.HandlerFunc)) {
	handle(assistantwire.RouteGetMemoryQualityReport, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		response := assistantwire.MemoryQualityReportResponse{Enabled: memorylab.ConfigFromEnv(os.Getenv).EvalEnabled()}
		if response.Enabled {
			report, err := memorylab.Evaluate(memorylab.LiveTaskLoopReplay())
			if err != nil {
				apierr.Write(w, http.StatusServiceUnavailable, err)
				return
			}
			wire := memorylab.ProjectEvalReport(report)
			response.Report = &wire
		}
		apierr.WriteJSON(w, response)
	})
}
