package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Hub app.call handlers for settings, notifications, device descriptions, and reviews.

// assistantAppCall answers the app.call methods of this file; false for the others.
func (h *Hub) assistantAppCall(ctx context.Context, from string, p assistantwire.AppCall) (json.RawMessage, bool, error) {
	var out any
	var err error
	switch p.AppID + " " + p.Method {
	case assistantwire.AppSettings + " " + assistantwire.AppSettingsCopyTarget:
		var req assistantwire.SettingsCopyRelay
		if err := json.Unmarshal(p.Params, &req); err != nil {
			return nil, true, err
		}
		out = h.forwardSettingsCopyTarget(ctx, from, req)
	case assistantwire.AppSettings + " " + assistantwire.SettingsListFiltered:
		// Return the hub's own settings unfiltered; the manager applies filtering (settingscatalog, #23437).
		out = assistantwire.SettingsCatalog{Settings: h.selfCatalog()}
	case assistantwire.AppSettings + " " + assistantwire.SettingsList:
		list := h.selfCatalog()
		for _, s := range h.managerSettings(ctx, from) { // the mail accounts, the sources' own rules (the caller's)
			list = append(list, assistantwire.Setting{Key: s.Key, Title: s.Title, About: s.About, Value: s.Value, Actions: s.Actions})
		}
		out = assistantwire.SettingsCatalog{Settings: list}
	case assistantwire.AppNotify + " " + assistantwire.NotifyQuietGet:
		out = map[string]bool{"quiet": h.push.quietNow()}
	case assistantwire.AppNotify + " " + assistantwire.NotifyPushReady:
		out = assistantwire.NotifyPushReadyResult{Enabled: h.pushReady()}
	case assistantwire.AppDevices + " " + assistantwire.DevicesDescribeMethod:
		var req assistantwire.DevicesDescribe
		if err := json.Unmarshal(p.Params, &req); err != nil || len(req.Ids) > devicesDescribeMost {
			return nil, true, fmt.Errorf("devices.describe takes at most %d ids", devicesDescribeMost)
		}
		out, err = h.describeDevices(ctx, req.Ids, time.Now())
	case assistantwire.AppSettings + " " + assistantwire.AgentsDisplayGet:
		owner := h.defaultOwner(ctx)
		if from == owner {
			return json.RawMessage(`{}`), true, nil // the caller owns the settings
		}
		req := assistantwire.HTTPRequest{Method: http.MethodGet, Path: "/api/v1/agents/display-settings"}
		res, err := buswire.Call(ctx, h.managerCaller(owner), assistantwire.HTTPMethod, req)
		if err != nil {
			return nil, true, err
		}
		if res.Status != http.StatusOK {
			return nil, true, fmt.Errorf("Agents display settings returned HTTP %d", res.Status)
		}
		return res.Body, true, nil
	case assistantwire.AppReviews + " " + assistantwire.ReviewsList:
		var req assistantwire.ReviewsListParams
		if len(p.Params) > 0 {
			if err := json.Unmarshal(p.Params, &req); err != nil {
				return nil, true, err
			}
		}
		out, err = h.assistantReviewsList(ctx, from, req)
	case assistantwire.AppReviews + " " + assistantwire.ReviewsGet:
		var req assistantwire.ReviewsGetParams
		if err := json.Unmarshal(p.Params, &req); err != nil || strings.TrimSpace(string(req.ID)) == "" {
			return nil, true, errors.New("reviews.get requires id")
		}
		out, err = h.assistantReviewsGet(ctx, from, req)
	case assistantwire.AppSettings + " " + assistantwire.SettingsDevicePrefTargets:
		out = h.devicePrefTargets()
	case assistantwire.AppSettings + " " + assistantwire.SettingsDevicePref:
		out, err = h.relayDevicePref(ctx, p.Params)
	default:
		return nil, false, nil
	}
	if err != nil {
		return nil, true, busCodedError(err)
	}
	raw, err := json.Marshal(out)
	return raw, true, err
}

// devicesDescribeMost is how many devices one devices.describe names.
const devicesDescribeMost = 16

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func (h *Hub) assistantReviewsList(ctx context.Context, from string, req assistantwire.ReviewsListParams) (assistantwire.ReviewsListResult, error) {
	store := h.reviewStore()
	if store == nil {
		return assistantwire.ReviewsListResult{}, errors.New("review store unavailable")
	}
	sourceMachine := strings.TrimSpace(req.SourceMachine)
	sourceSession := strings.TrimSpace(req.SourceSession)
	if sourceMachine != "" && !h.reviewOwnedBy(ctx, from, sourceMachine) {
		return assistantwire.ReviewsListResult{}, noDevice(sourceMachine)
	}
	allowed, excluded, restrict := h.reviewMachineScope(ctx, from)
	snaps, err := store.ListReviewSnapshotsScoped(ctx, sourceMachine, sourceSession, db.ReviewSnapshotListScope{
		AllowedMachines:   allowed,
		ExcludedMachines:  excluded,
		RestrictToAllowed: restrict,
	})
	if err != nil {
		return assistantwire.ReviewsListResult{}, err
	}
	now := time.Now().UTC()
	out := assistantwire.ReviewsListResult{
		Reviews: make([]assistantwire.ReviewShareSummary, 0, len(snaps)),
	}
	for _, s := range snaps {
		if !req.IncludeRevoked && s.RevokedAt != nil {
			continue
		}
		if !h.reviewOwnedBy(ctx, from, s.SourceMachine) {
			continue
		}
		out.Reviews = append(out.Reviews, reviewShareSummaryWire(s, now))
	}
	return out, nil
}

func (h *Hub) assistantReviewsGet(ctx context.Context, from string, req assistantwire.ReviewsGetParams) (assistantwire.ReviewsGetResult, error) {
	store := h.reviewStore()
	if store == nil {
		return assistantwire.ReviewsGetResult{}, errors.New("review store unavailable")
	}
	snap, _, comments, err := store.ReviewSnapshotByID(ctx, strings.TrimSpace(string(req.ID)))
	if err != nil {
		return assistantwire.ReviewsGetResult{}, err
	}
	if !h.reviewOwnedBy(ctx, from, snap.SourceMachine) {
		return assistantwire.ReviewsGetResult{}, db.ErrReviewNotFound
	}
	now := time.Now().UTC()
	sectionTitles := reviewSectionLabels(snap.Markdown)
	enriched := enrichCommentsSectionLabels(comments, snap.Markdown)
	sectionKey := strings.TrimSpace(req.SectionKey)
	wireComments := make([]assistantwire.ReviewShareComment, 0)
	if req.IncludeComments || sectionKey != "" {
		for _, c := range enriched {
			if sectionKey != "" && c.SectionKey != sectionKey {
				continue
			}
			wireComments = append(wireComments, assistantwire.ReviewShareComment{
				ID:                   assistantwire.ReviewShareCommentID(c.ID),
				ParentID:             c.ParentID,
				SectionKey:           c.SectionKey,
				SectionLabel:         c.SectionLabel,
				AuthorName:           c.AuthorName,
				AuthorRole:           assistantwire.ReviewAuthorRole(c.AuthorRole),
				Visibility:           c.Visibility,
				InviteLabel:          c.InviteLabel,
				QuoteText:            c.QuoteText,
				QuoteStart:           c.QuoteStart,
				QuoteEnd:             c.QuoteEnd,
				ResolutionStatus:     assistantwire.ReviewResolutionStatus(c.ResolutionStatus),
				ResolutionNote:       c.ResolutionNote,
				ResolvedBy:           c.ResolvedBy,
				ResolvedAt:           derefTime(c.ResolvedAt),
				ResolvedInSnapshotID: assistantwire.ReviewShareID(c.ResolvedInSnapshotID),
				Body:                 c.Body,
				CreatedAt:            c.CreatedAt,
			})
		}
	}
	events, err := store.ReviewCommentEvents(ctx, snap.ID)
	if err != nil {
		events = nil
	}
	wireEvents := make([]assistantwire.ReviewShareCommentEvent, 0, len(events))
	for _, ev := range events {
		wireEvents = append(wireEvents, assistantwire.ReviewShareCommentEvent{
			ID:            assistantwire.ReviewShareCommentEventID(ev.ID),
			CommentID:     assistantwire.ReviewShareCommentID(ev.CommentID),
			ActorRole:     assistantwire.ReviewAuthorRole(ev.ActorRole),
			ActorName:     ev.ActorName,
			EventKind:     assistantwire.ReviewCommentEventKind(ev.EventKind),
			FromStatus:    assistantwire.ReviewResolutionStatus(ev.FromStatus),
			ToStatus:      assistantwire.ReviewResolutionStatus(ev.ToStatus),
			Note:          ev.Note,
			RefSnapshotID: assistantwire.ReviewShareID(ev.RefSnapshotID),
			RefSessionID:  assistantwire.ReviewShareSessionID(ev.RefSessionID),
			CreatedAt:     ev.CreatedAt,
		})
	}
	return assistantwire.ReviewsGetResult{
		Review:        reviewShareSummaryWire(*snap, now),
		Comments:      wireComments,
		Events:        wireEvents,
		SectionTitles: sectionTitles,
	}, nil
}

func reviewShareSummaryWire(s db.ReviewSnapshot, now time.Time) assistantwire.ReviewShareSummary {
	return assistantwire.ReviewShareSummary{
		ID:                   assistantwire.ReviewShareID(s.ID),
		TokenPreview:         s.TokenPreview,
		Title:                s.Title,
		Status:               assistantwire.ReviewShareStatus(reviewSnapshotStatus(s, now)),
		Locked:               s.Locked,
		HasPasscode:          s.HasPasscode,
		SourceMachine:        s.SourceMachine,
		SourceSession:        s.SourceSession,
		SourceItemID:         assistantwire.ReviewShareSourceItemID(s.SourceItemID),
		SupersedesSnapshotID: assistantwire.ReviewShareID(s.SupersedesSnapshotID),
		CommentCount:         s.CommentCount,
		UnreadCommentCount:   s.UnreadCommentCount,
		OpenCommentCount:     s.OpenCommentCount,
		ResolvedCommentCount: s.ResolvedCommentCount,
		AssetCount:           s.AssetCount,
		ExpiresAt:            derefTime(s.ExpiresAt),
		RevokedAt:            derefTime(s.RevokedAt),
		CreatedAt:            s.CreatedAt,
		UpdatedAt:            s.UpdatedAt,
	}
}

// describeDevices names the owner's active full or read-only signed-in devices matching ids (#21320).
func (h *Hub) describeDevices(ctx context.Context, ids []wireids.DeviceID, now time.Time) (assistantwire.DevicesDescribed, error) {
	out := assistantwire.DevicesDescribed{Devices: []assistantwire.OwnerDevice{}}
	if h.store == nil || len(ids) == 0 {
		return out, nil
	}
	list, err := h.store.DeviceTokens(ctx)
	if err != nil {
		return out, err
	}
	for _, t := range list {
		if !slices.Contains(ids, wireids.DeviceID(t.ID)) || t.RevokedAt != nil || (t.ExpiresAt != nil && !t.ExpiresAt.After(now)) ||
			(t.Role != roleFull && t.Role != roleAnswer) {
			continue
		}
		kind := assistantwire.OwnerDeviceKind(t.Kind)
		if !kind.Valid() {
			kind = assistantwire.OwnerDeviceKindOther
		}
		out.Devices = append(out.Devices, assistantwire.OwnerDevice{ID: wireids.DeviceID(t.ID), Name: t.Name, Kind: kind})
	}
	return out, nil
}

// noDevice is device.call's and app.call's error for a machine the hub does not have.
func noDevice(id string) error { return fmt.Errorf("%w %q", assistantwire.ErrNoDevice, id) }
