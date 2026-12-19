package reviews

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const weeklyReviewKeys = "weekly_review."

type archiveStore interface {
	VisitExtensionArchives(context.Context, string, string, *time.Time, func(json.RawMessage, *extension.StoragePermission) error) error
}

// Live weeks take precedence. Earlier generations are visible only to the
// owner's clients, never to a new installation, even while it is running.
func (bridge WeeklyCompat) archive(out http.ResponseWriter, req *http.Request, slot extmgr.Installation, live []byte) error {
	if !assistantwire.DeviceRequest(req) {
		apierr.Write(out, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return nil
	}
	id := assistantwire.WeeklyReviewID(req.PathValue("id"))
	key := "index"
	var reference func([]byte) (string, int, error)
	if id != "" {
		if !extwire.ValidReviewWeek(id.String()) {
			apierr.Write(out, http.StatusNotFound, i18n.Err("http-status.not_found"))
			return nil
		}
		key, reference = "review."+id.String(), readBlobReference
	}
	list := assistantwire.WeeklyReviewList{Reviews: []assistantwire.WeeklyReviewSummary{}}
	var review assistantwire.WeeklyReview
	collect := func(data []byte) error {
		if len(data) == 0 {
			return nil
		}
		if id != "" {
			if review.ID == id {
				return nil
			}
			review = assistantwire.WeeklyReview{}
			return json.Unmarshal(data, &review)
		}
		var index assistantwire.WeeklyReviewList
		if err := json.Unmarshal(data, &index); err != nil {
			return err
		}
		list.Reviews = append(list.Reviews, index.Reviews...)
		return nil
	}
	if err := collect(live); err != nil {
		return err
	}
	ctx := req.Context()
	backend := bridge.store()
	reader, ok := backend.(archiveStore)
	if !ok {
		return storage.ErrUnavailable
	}
	err := reader.VisitExtensionArchives(ctx, WeeklyID, key, slot.ArchiveGeneration(), func(data json.RawMessage, grant *extension.StoragePermission) error {
		var state storage.State
		if len(data) > storage.DocumentMost || json.Unmarshal(data, &state) != nil || state.Validate() != nil {
			return storage.ErrCorrupt
		}
		raw, err := state.ReadArchive(grant, key, reference)
		if err != nil {
			return err
		}
		return collect(raw)
	})
	if err != nil {
		return err
	}
	var migrated bool
	if _, err := backend.Setting(ctx, weeklyMarker, &migrated); err != nil {
		return err
	}
	if !migrated {
		var raw json.RawMessage
		if _, err := backend.Setting(ctx, weeklyReviewKeys+key, &raw); err != nil {
			return err
		}
		if err := collect(raw); err != nil {
			return err
		}
	}
	if id == "" {
		slices.SortStableFunc(list.Reviews, func(a, b assistantwire.WeeklyReviewSummary) int { return strings.Compare(b.ID.String(), a.ID.String()) })
		list.Reviews = slices.CompactFunc(list.Reviews, func(a, b assistantwire.WeeklyReviewSummary) bool { return a.ID == b.ID })
		apierr.WriteJSON(out, list)
	} else if review.ID == id {
		review.Meeting = nil
		apierr.WriteJSON(out, review)
	} else {
		apierr.Write(out, http.StatusNotFound, i18n.Err("http-status.not_found"))
	}
	return nil
}
