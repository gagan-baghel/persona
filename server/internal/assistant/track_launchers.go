package assistant

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// trackLaunchers answers GET /api/v1/assistant/tracks/launchers: a narrow, read-only list of healthy launchers
// available on the assistant's machine for starting a space conversation, plus the global default.
// Granted to extensions with the spaces scope so space-conversations can offer launcher/model selection before start.
func (s *Service) trackLaunchers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := assistantwire.TrackLaunchers{Launchers: []assistantwire.TrackLauncher{}}
	mid := s.settings(ctx).MachineID
	d, ok := s.device(ctx, mid)
	if !ok {
		apierr.WriteJSON(w, out)
		return
	}
	if !d.ExternalInventory {
		ctx = context.WithValue(ctx, models.PickerDiscoveryDeadline{}, time.Now().Add(models.LauncherSyncTimeout+models.PickerSlack()))
	}
	all, list, _, err := s.models().AssistantPickerLaunchers(ctx, d, false, s.requestLang(r))
	if err != nil {
		apierr.WriteJSON(w, out)
		return
	}
	def := s.models().PickerDefault(ctx, r, all)
	defLauncher, _ := def["provider"].(string)
	defModel, _ := def["model"].(string)
	defEffort, _ := def["effort"].(string)
	out.Default = assistantwire.TrackLauncherDefault{
		Launcher: strings.TrimSpace(defLauncher),
		Model:    strings.TrimSpace(defModel),
		Effort:   strings.TrimSpace(defEffort),
	}
	shown, _ := s.models().WithHealth(ctx, mid, list, defLauncher)
	stored := s.models().StoredLaunchers(ctx)
	space := strings.TrimSpace(r.URL.Query().Get("space"))
	for _, l := range shown {
		isExt := proto.IsExternalLauncher(l.Name) || l.Source == proto.ExternalLauncherSource
		if isExt && space != "" && !s.externalSpaceAllowed(ctx, space) {
			continue
		}
		display := l.DisplayName
		if j := slices.IndexFunc(stored, func(m models.StoredLauncher) bool { return m.Name == l.Name }); j >= 0 && proto.CanonicalLauncherSource(l.Source) == "persona" && stored[j].DisplayName != "" {
			display = stored[j].DisplayName
		}
		var models []string
		defModel := strings.TrimSpace(l.Model)
		if isExt && l.External != nil {
			for _, m := range l.External.Models {
				if proto.ValidModelID(m.ID) {
					models = append(models, m.ID)
					if m.Default && defModel == "" {
						defModel = m.ID
					}
				}
			}
		} else if defModel != "" {
			models = append(models, defModel)
		}
		out.Launchers = append(out.Launchers, assistantwire.TrackLauncher{
			Name:         l.Name,
			DisplayName:  display,
			Agent:        l.AgentType,
			DefaultModel: defModel,
			Models:       models,
		})
	}
	apierr.WriteJSON(w, out)
}
