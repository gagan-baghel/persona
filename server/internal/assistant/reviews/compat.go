//persona:layer application
package reviews

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	WeeklySetting      = "assistant.weekly_review"
	weeklySettingsPath = "/api/v1/weekly-review/settings"
)

type InstallationHost interface {
	Available() bool
	BuiltinInstallation(context.Context, string) (extmgr.Installation, error)
	CapabilityExtensions(context.Context) ([]assistantwire.IntegrationExtensionRead, error)
}

type WeeklyCompat struct {
	host  InstallationHost
	store func() platform.Store
}

func NewWeeklyCompat(host InstallationHost) WeeklyCompat { return WeeklyCompat{host: host} }

func (bridge WeeklyCompat) Enabled(ctx context.Context) bool {
	if bridge.host == nil || !bridge.host.Available() {
		return false
	}
	slot, err := bridge.host.BuiltinInstallation(ctx, WeeklyID)
	return err == nil && slot.Enabled()
}

func BindWeekly(resolve func() WeeklyCompat, register func(string, http.HandlerFunc), store func() platform.Store) {
	for _, route := range []string{assistantwire.WeeklyReviewsRoute, assistantwire.WeeklyReviewRoute,
		assistantwire.WeeklyReviewStartRoute, assistantwire.WeeklyReviewMeetingRoute,
		assistantwire.WeeklyReviewSettingsRoute, assistantwire.WeeklyReviewSettingsPutRoute} {
		register(route, func(out http.ResponseWriter, req *http.Request) {
			bridge := resolve()
			bridge.store = store
			if err := bridge.forward(out, req, route); err != nil {
				apierr.Write(out, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			}
		})
	}
}

func (bridge WeeklyCompat) forward(out http.ResponseWriter, req *http.Request, route string) error {
	var slot extmgr.Installation
	var err error
	if bridge.host != nil {
		slot, err = bridge.host.BuiltinInstallation(req.Context(), WeeklyID)
		if err != nil && !errors.Is(err, extmgr.ErrNoProvider) {
			return err
		}
	}
	if !slot.Enabled() {
		switch route {
		case assistantwire.WeeklyReviewsRoute, assistantwire.WeeklyReviewRoute:
			return bridge.archive(out, req, slot, nil)
		case assistantwire.WeeklyReviewStartRoute:
			out.Header().Set("Allow", "GET, HEAD")
			out.WriteHeader(http.StatusMethodNotAllowed)
		default:
			http.NotFound(out, req)
		}
		return nil
	}
	if !assistantwire.DeviceRequest(req) || route == assistantwire.WeeklyReviewMeetingRoute && !extmgr.OwnerAppointmentRequest(req) {
		apierr.Write(out, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return nil
	}
	_, path, _ := strings.Cut(route, " ")
	if strings.Contains(path, "{id}") {
		id := req.PathValue("id")
		if !extwire.ValidReviewWeek(id) {
			apierr.Write(out, http.StatusNotFound, i18n.Err("http-status.not_found"))
			return nil
		}
		path = strings.Replace(path, "{id}", id, 1)
	}
	var limit int64
	switch route {
	case assistantwire.WeeklyReviewMeetingRoute:
		limit = 1 << 10
	case assistantwire.WeeklyReviewSettingsPutRoute:
		limit = 8 << 10
	}
	var data []byte
	if limit > 0 {
		data, err = io.ReadAll(http.MaxBytesReader(out, req.Body, limit))
		if err != nil {
			if errors.As(err, new(*http.MaxBytesError)) {
				apierr.Write(out, http.StatusRequestEntityTooLarge, i18n.Err("http-status.too_large"))
			} else {
				apierr.Write(out, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			}
			return nil
		}
	}
	forward := req.Clone(req.Context())
	forward.Header.Del("If-Match")
	switch route {
	case assistantwire.WeeklyReviewMeetingRoute, assistantwire.WeeklyReviewsRoute, assistantwire.WeeklyReviewRoute:
		return bridge.dispatchReview(out, forward, slot, path, data)
	}
	forward.Body, forward.ContentLength, forward.TransferEncoding = io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
	return slot.Dispatch(out, forward, path)
}

type reviewReply struct {
	body   bytes.Buffer
	header http.Header
	status int
	over   bool
}

func (reply *reviewReply) Header() http.Header    { return reply.header }
func (reply *reviewReply) WriteHeader(status int) { reply.status = status }
func (reply *reviewReply) Write(data []byte) (int, error) {
	if reply.status == 0 {
		reply.status = http.StatusOK
	}
	if reply.body.Len()+len(data) > storage.DocumentMost {
		reply.over = true
		return len(data), nil
	}
	return reply.body.Write(data)
}

type ownerPick struct {
	assistantwire.WeeklyReviewMeetingPick
	Preview  bool                       `json:"preview,omitempty"`
	Approval wire.AppointmentApprovalID `json:"approval_id,omitempty"`
}

type appointmentReader interface {
	Appointment(context.Context, wire.AppointmentRef) (db.TodoAppointment, error)
}

func (bridge WeeklyCompat) dispatchReview(out http.ResponseWriter, req *http.Request, slot extmgr.Installation, path string, data []byte) error {
	var pick ownerPick
	if req.Method == http.MethodPost {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&pick.WeeklyReviewMeetingPick) != nil || decoder.Decode(&struct{}{}) != io.EOF || !pick.Choice.Valid() {
			apierr.Write(out, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return nil
		}
		pick.Preview = pick.Choice == assistantwire.WeeklyReviewMeetingChoiceSlot || pick.Choice == assistantwire.WeeklyReviewMeetingChoiceCall
		data, _ = json.Marshal(pick)
	}
	for {
		req.Body, req.ContentLength, req.TransferEncoding = io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
		reply := &reviewReply{header: make(http.Header)}
		if err := slot.Dispatch(reply, req, path); err != nil {
			return err
		}
		if reply.over {
			return storage.ErrUnavailable
		}
		raw := reply.body.Bytes()
		if reply.status == http.StatusNotFound && req.Method != http.MethodPost && req.PathValue("id") != "" {
			return bridge.archive(out, req, slot, nil)
		}
		if reply.status != http.StatusOK {
			out.Header().Set("Content-Type", reply.header.Get("Content-Type"))
			out.WriteHeader(reply.status)
			_, err := out.Write(raw)
			return err
		}
		if req.PathValue("id") == "" {
			return bridge.archive(out, req, slot, raw)
		}
		if !pick.Preview {
			return projectReview(out, req, slot, raw)
		}
		var preview struct {
			ID      assistantwire.WeeklyReviewID       `json:"id"`
			Meeting *assistantwire.WeeklyReviewMeeting `json:"meeting"`
			Book    *wire.AppointmentBookParams        `json:"book"`
			Ring    *wire.AppointmentRingParams        `json:"ring"`
		}
		if err := json.Unmarshal(raw, &preview); err != nil || preview.ID.String() != req.PathValue("id") {
			return extension.ErrIdentity
		}
		var ref wire.AppointmentRef
		switch pick.Choice {
		case assistantwire.WeeklyReviewMeetingChoiceSlot:
			at, err := time.Parse(time.RFC3339, pick.At)
			if err != nil || preview.Ring != nil {
				return extension.ErrIdentity
			}
			if preview.Book == nil {
				if preview.Meeting == nil || preview.Meeting.State != assistantwire.WeeklyReviewMeetingStateBooked || preview.Meeting.At != pick.At {
					return extension.ErrIdentity
				}
				return projectReview(out, req, slot, raw)
			}
			if !preview.Book.DueAt.Equal(at) {
				return extension.ErrIdentity
			}
			ref = preview.Book.ExternalRef
		case assistantwire.WeeklyReviewMeetingChoiceCall:
			if preview.Book != nil || preview.Ring == nil || preview.Ring.Occurrence.NavigationRef.String() != preview.ID.String() {
				return extension.ErrIdentity
			}
			ref = preview.Ring.Occurrence.ExternalRef
		}
		row, err := slot.Appointment(req.Context(), ref)
		if err != nil {
			return err
		}
		id, revoke, err := appointments.AuthorizeOwner(slot.AppointmentRevision(), row, preview.Book, preview.Ring)
		if err != nil {
			return err
		}
		defer revoke()
		pick.Preview, pick.Approval = false, id
		data, _ = json.Marshal(pick)
	}
}

func projectReview(out http.ResponseWriter, req *http.Request, slot appointmentReader, raw []byte) error {
	var result struct {
		assistantwire.WeeklyReview
		Meeting *struct {
			assistantwire.WeeklyReviewMeeting
			Reference wire.AppointmentRef `json:"appointment_ref"`
		} `json:"meeting"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.ID.String() != req.PathValue("id") {
		return extension.ErrIdentity
	}
	review := result.WeeklyReview
	if meeting := result.Meeting; meeting != nil {
		review.Meeting = &meeting.WeeklyReviewMeeting
		meeting.TodoID = ""
		if meeting.State == assistantwire.WeeklyReviewMeetingStateBooked && extmgr.OwnerAppointmentRequest(req) {
			ref := meeting.Reference
			if ref == "" {
				ref = wire.AppointmentRef(review.ID)
			}
			row, err := slot.Appointment(req.Context(), ref)
			if err != nil {
				return err
			}
			if at, err := time.Parse(time.RFC3339, meeting.At); err == nil && row.DueAt != nil && row.DueAt.Truncate(time.Second).Equal(at) {
				meeting.TodoID = wireids.TodoID(row.TodoID)
			}
		}
	}
	apierr.WriteJSON(out, review)
	return nil
}

func readBlobReference(data []byte) (string, int, error) {
	var ref reviewBlob
	err := json.Unmarshal(data, &ref)
	return ref.Handle, ref.Bytes, err
}

func (bridge WeeklyCompat) Setting(ctx context.Context) (assistantwire.WeeklyReviewSettings, error) {
	if bridge.host == nil {
		return assistantwire.WeeklyReviewSettings{}, storage.ErrUnavailable
	}
	var effective assistantwire.WeeklyReviewSettings
	slot, err := bridge.host.BuiltinInstallation(ctx, WeeklyID)
	if err == nil {
		_, err = slot.CallJSON(ctx, http.MethodGet, weeklySettingsPath, nil, "", &effective)
	}
	return effective, err
}

type weeklyPreview struct {
	Before assistantwire.WeeklyReviewSettings `json:"before"`
	After  assistantwire.WeeklyReviewSettings `json:"after"`
}

func describeSetting(lang i18n.Lang, value assistantwire.WeeklyReviewSettings) string {
	say := func(key string) string { return i18n.T(lang, "assistant-settings_tool.weekly_review_"+key) }
	state := say("off")
	if value.Enabled {
		state = say("on")
	}
	var sources []string
	for _, source := range []struct {
		key string
		on  bool
	}{
		{"todos", value.Sources.Todos}, {"assistant", value.Sources.Assistant}, {"conversations", value.Sources.Conversations},
		{"agents", value.Sources.Agents}, {"chats", value.Sources.Chats}, {"knowledge", value.Sources.Knowledge},
	} {
		if source.on {
			sources = append(sources, say("source_"+source.key))
		}
	}
	if len(sources) == 0 {
		sources = append(sources, say("source_none"))
	}
	return i18n.T(lang, "assistant-settings_tool.weekly_review_line", i18n.Args{
		"state": state, "weekday": say("weekday_" + strconv.Itoa(value.Weekday%7)), "time": value.Time,
		"sources": strings.Join(sources, "+"), "call": say("call_" + string(value.Call)),
	})
}

type settingsCaller interface {
	CallJSON(context.Context, string, string, json.RawMessage, string, any) (string, error)
}

type weeklyChange struct {
	weeklyPreview
	slot     settingsCaller
	revision string
}

func (bridge WeeklyCompat) PrepareSetting(ctx context.Context, raw json.RawMessage) (weeklyChange, error) {
	if bridge.host == nil {
		return weeklyChange{}, storage.ErrUnavailable
	}
	slot, err := bridge.host.BuiltinInstallation(ctx, WeeklyID)
	if err != nil {
		return weeklyChange{}, err
	}
	var proposal weeklyPreview
	revision, err := slot.CallJSON(ctx, http.MethodPost, weeklySettingsPath+"/preview", raw, "", &proposal)
	if err != nil {
		return weeklyChange{}, err
	}
	if revision == "" {
		return weeklyChange{}, approval.ErrNotApplied
	}
	return weeklyChange{proposal, slot, revision}, nil
}

func (change weeklyChange) CardText(lang i18n.Lang) string {
	return i18n.T(lang, "assistant-settings_tool.change_weekly_review", i18n.Args{"before": describeSetting(lang, change.Before), "after": describeSetting(lang, change.After)})
}

func (change weeklyChange) Apply(ctx context.Context) (string, error) {
	after, _ := json.Marshal(change.After)
	var saved assistantwire.WeeklyReviewSettings
	_, err := change.slot.CallJSON(ctx, http.MethodPut, weeklySettingsPath, after, change.revision, &saved)
	if errors.Is(err, extension.ErrSettingsMoved) || errors.Is(err, storage.ErrStale) {
		return "", approval.ErrStale
	}
	if err != nil {
		return "", err
	}
	result, _ := json.Marshal(saved)
	return string(result), nil
}

func (bridge WeeklyCompat) Switch(ctx context.Context, change assistantwire.ModuleSwitchUpdate, actor string) error {
	if bridge.host == nil || change.Module != WeeklyID || !change.State.Valid() {
		return extension.ErrIdentity
	}
	slot, err := bridge.host.BuiltinInstallation(ctx, WeeklyID)
	if err != nil {
		return err
	}
	return slot.SetEnabled(ctx, change.State == assistantwire.ModuleSwitchStateEnabled, actor)
}

func (bridge WeeklyCompat) Project(ctx context.Context, view *assistantwire.ModuleSwitchView, features []string) ([]string, error) {
	if bridge.host == nil {
		return nil, extension.ErrIdentity
	}
	rows, err := bridge.host.CapabilityExtensions(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.ID != WeeklyID || row.Provider.Module != WeeklyID || !row.Provider.HotAlias {
			continue
		}
		loaded := row.Provider.Loaded
		view.Loaded = withAlias(view.Loaded, WeeklyID, loaded)
		view.HotReload = withAlias(view.HotReload, WeeklyID, true)
		view.Disabled = withAlias(view.Disabled, WeeklyID, !loaded)
		view.Enabled = withAlias(view.Enabled, WeeklyID, false)
		return withAlias(features, "module."+WeeklyID, loaded), nil
	}
	return nil, extension.ErrIdentity
}

func withAlias(values []string, id string, present bool) []string {
	result := slices.DeleteFunc(slices.Clone(values), func(value string) bool { return value == id })
	if present {
		result = append(result, id)
		slices.Sort(result)
	}
	return result
}
