package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/artifactrules"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	artifactPreviewTTL      = 5 * time.Minute
	artifactDraftPreviewTTL = 30 * time.Minute
	artifactDraftTTL        = 7 * 24 * time.Hour
)

func (h *Hub) artifactRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/artifacts/config", h.getArtifactsConfig)
	api.HandleFunc("GET /api/v1/artifacts", h.listArtifacts)
	api.HandleFunc("GET /api/v1/artifact-drafts", h.listArtifactDrafts)
	api.HandleFunc("POST /api/v1/artifact-drafts", h.createArtifactDraft)
	api.HandleFunc("GET /api/v1/artifact-drafts/{draft_id}", h.getArtifactDraft)
	api.HandleFunc("POST /api/v1/artifact-drafts/{draft_id}/publish", h.publishArtifactDraft)
	api.HandleFunc("POST /api/v1/artifact-drafts/{draft_id}/decline", h.declineArtifactDraft)
	api.HandleFunc("GET /api/v1/artifacts/{id}", h.getArtifact)
	api.HandleFunc("GET /api/v1/artifacts/{id}/link", h.getArtifactLink)
	api.HandleFunc("GET /api/v1/artifacts/{id}/versions", h.listArtifactVersions)
	api.HandleFunc("POST /api/v1/artifacts/{id}/restore", h.restoreArtifactVersion)
	api.HandleFunc("PATCH /api/v1/artifacts/{id}", h.updateArtifact)
	api.HandleFunc("DELETE /api/v1/artifacts/{id}", h.revokeArtifact)
	api.HandleFunc("POST /api/v1/artifacts/{id}/permanent-delete", h.permanentDeleteArtifact)
	api.HandleFunc("POST /api/v1/artifacts/{id}/republish", h.republishArtifact)
	api.HandleFunc("POST /api/v1/artifacts/{id}/preview-token", h.mintArtifactPreviewToken)
	h.artifactStateRoutes(api)
}

func (h *Hub) artifactErr(w http.ResponseWriter, r *http.Request, status int, code, key string) {
	w.Header().Set("Cache-Control", "no-store")
	writeErrCode(routeLanguageWriter{ResponseWriter: w, language: h.requestLang(r)}, status, code, i18n.Err(key))
}

// admitArtifactHumanOwner enforces live Postgres human-only interactive device admission
// for every owner artifact endpoint (no master token, no node/link, no manager/assistant,
// no extension, no watch/scoped/readonly/pair tokens, on both single-user and registered hubs).
func (h *Hub) admitArtifactHumanOwner(r *http.Request) (db.ArtifactHumanCaller, *db.DB, error) {
	if h.isMember() || forwardedLocal(r) {
		return db.ArtifactHumanCaller{}, nil, db.ErrOwnerAdmission
	}
	p, ok := r.Context().Value(principalKey{}).(principal)
	if !ok || !p.registeredDevice || p.ID == "" || p.Role != roleFull || p.PairHash != "" || p.Extension != "" || p.Machine != "" {
		return db.ArtifactHumanCaller{}, nil, db.ErrOwnerAdmission
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || len(r.Header.Values("Authorization")) != 1 || r.URL.Query().Has("token") {
		return db.ArtifactHumanCaller{}, nil, db.ErrOwnerAdmission
	}
	rawTok := strings.TrimPrefix(auth, "Bearer ")
	if rawTok == "" {
		return db.ArtifactHumanCaller{}, nil, db.ErrOwnerAdmission
	}
	issuer := h.hubID()
	s, ok := h.artifactStore()
	if !ok || issuer == "" {
		return db.ArtifactHumanCaller{}, nil, errors.New("artifacts store unavailable")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tokenHash := hashToken(rawTok)
	caller, err := s.AdmitArtifactHumanOwner(ctx, issuer, p.ID, tokenHash)
	if errors.Is(err, db.ErrArtifactOwnerEnrollmentRequired) {
		if enrollErr := h.enrollArtifactOwnerDevice(ctx, s, tokenHash); enrollErr != nil {
			return db.ArtifactHumanCaller{}, nil, enrollErr // unavailable, not "needs approval"
		}
		// Admit again whether or not this request bound the device: a concurrent first request from the same device
		// may have bound it first (enrollment then does nothing here), and the credential may have changed meanwhile.
		caller, err = s.AdmitArtifactHumanOwner(ctx, issuer, p.ID, tokenHash)
	}
	if err != nil {
		return db.ArtifactHumanCaller{}, nil, err
	}
	return caller, s, nil
}

// enrollArtifactOwnerDevice binds an interactive owner device that no owner has enrolled yet to the sole owner of a
// single-owner hub on its first owner artifact request (#27892), as its first share would (sharing_site.go,
// enrollOnFirstShare): AutoEnrollArtifactOwnerDevice runs the same transaction, checks and audit, and never creates
// an owner. Hubs with two or more owners still need an administrator to approve each new device.
func (h *Hub) enrollArtifactOwnerDevice(ctx context.Context, s *db.DB, tokenHash string) error {
	res, err := s.AutoEnrollArtifactOwnerDevice(ctx, h.hubID(), tokenHash)
	if err != nil {
		h.logf("artifacts: owner device enrollment: %v", err)
		return err
	}
	if res != nil {
		h.logf("artifacts: device %s joined the hub's owner on its first published pages request (audited)", res.Binding.CredentialID)
	}
	return nil
}

func (h *Hub) admitArtifactHumanOrWriteErr(w http.ResponseWriter, r *http.Request) (db.ArtifactHumanCaller, *db.DB, bool) {
	caller, s, err := h.admitArtifactHumanOwner(r)
	if err != nil {
		h.writeArtifactAdmissionErr(w, r, err)
		return db.ArtifactHumanCaller{}, nil, false
	}
	return caller, s, true
}

// writeArtifactAdmissionErr answers a refused owner artifact request: an interactive device that still needs an
// owner's enrollment (on a hub with two or more owners, an administrator approves it) is told so in plain words;
// any other credential is not an owner device.
func (h *Hub) writeArtifactAdmissionErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, db.ErrArtifactOwnerEnrollmentRequired):
		h.artifactErr(w, r, http.StatusForbidden, "owner_enrollment_required", "artifacts.owner_enrollment_required")
	case errors.Is(err, db.ErrOwnerAdmission):
		h.artifactErr(w, r, http.StatusForbidden, "human_owner_required", "artifacts.human_owner_required")
	default:
		h.artifactErr(w, r, http.StatusServiceUnavailable, "unavailable", "artifacts.unavailable")
	}
}

func (h *Hub) artifactPublicURL(rawToken string) string {
	origin := h.artifactsOrigin()
	if origin == "" || rawToken == "" {
		return ""
	}
	return origin + "/s/" + rawToken + "/"
}

func (h *Hub) artifactPreviewURL(rawToken string) string {
	origin := h.artifactsOrigin()
	if origin == "" || rawToken == "" {
		return ""
	}
	return origin + "/p/" + rawToken + "/"
}

func (h *Hub) mintPreviewURL(ctx context.Context, s *db.DB, issuer, ownerSubject, targetKind, targetID string, targetRev int64, ttl time.Duration, now time.Time) (string, error) {
	if h.artifactsOrigin() == "" {
		return "", errors.New("publishing origin is not configured")
	}
	rawTok, tokHash, err := newArtifactToken()
	if err != nil {
		return "", err
	}
	if err := s.CreateArtifactPreview(ctx, db.PublishedArtifactPreview{
		TokenHash:      tokHash,
		Issuer:         issuer,
		OwnerSubject:   ownerSubject,
		TargetKind:     targetKind,
		TargetID:       targetID,
		TargetRevision: targetRev,
		ExpiresAt:      now.Add(ttl),
		CreatedAt:      now,
	}); err != nil {
		return "", err
	}
	return h.artifactPreviewURL(rawTok), nil
}

func (h *Hub) resolveArtifactOriginDisplay(machineID, sessionID, storedMachineName, storedSessionTitle string) (string, string) {
	machineName := strings.TrimSpace(storedMachineName)
	sessionTitle := strings.TrimSpace(storedSessionTitle)
	if h == nil || machineID == "" {
		return machineName, sessionTitle
	}
	if m := h.localMachine(machineID); m != nil {
		if name := strings.TrimSpace(m.name()); name != "" {
			machineName = name
		}
		if sessionID != "" {
			if sess, ok := m.session(sessionID); ok {
				if title := strings.TrimSpace(sess.Title); title != "" {
					sessionTitle = title
				}
			}
		}
	}
	return machineName, sessionTitle
}

type artifactDTO struct {
	ArtifactID             string                            `json:"artifact_id"`
	Title                  string                            `json:"title"`
	Summary                string                            `json:"summary,omitempty"`
	Status                 string                            `json:"status"`
	Expired                bool                              `json:"expired"`
	CurrentVersion         int                               `json:"current_version"`
	Revision               int64                             `json:"revision"`
	NetworkLevel           string                            `json:"network_level"`
	AllowDownloads         bool                              `json:"allow_downloads"`
	EntryPath              string                            `json:"entry_path"`
	ContentSHA256          string                            `json:"content_sha256"`
	TotalBytes             int64                             `json:"total_bytes"`
	FileCount              int                               `json:"file_count"`
	SourceKind             assistantwire.ArtifactSourceKind  `json:"source_kind"`
	SourceMachineID        wireids.MachineID                 `json:"source_machine_id,omitempty"`
	SourceMachineName      string                            `json:"source_machine_name,omitempty"`
	SourceSessionID        wireids.SessionID                 `json:"source_session_id,omitempty"`
	SourceSessionTitle     string                            `json:"source_session_title,omitempty"`
	SourceTodoID           wireids.TodoID                    `json:"source_todo_id,omitempty"`
	SourceTodoTitle        string                            `json:"source_todo_title,omitempty"`
	AutoUpdateEnabled      bool                              `json:"auto_update_enabled"`
	AutoUpdateSourceKind   assistantwire.ArtifactSourceKind  `json:"auto_update_source_kind,omitempty"`
	AutoUpdateMachineID    wireids.MachineID                 `json:"auto_update_machine_id,omitempty"`
	AutoUpdateConversation string                            `json:"auto_update_conversation,omitempty"`
	CanToggleAutoUpdate    bool                              `json:"can_toggle_auto_update"`
	ExpiresAt              *time.Time                        `json:"expires_at,omitempty"`
	ExpiryReminderMuted    bool                              `json:"expiry_reminder_muted,omitempty"`
	ViewCount              int64                             `json:"view_count"`
	LastViewedAt           *time.Time                        `json:"last_viewed_at,omitempty"`
	RevokedAt              *time.Time                        `json:"revoked_at,omitempty"`
	RevokedByKind          string                            `json:"revoked_by_kind,omitempty"`
	RevokedReason          string                            `json:"revoked_reason,omitempty"`
	URL                    string                            `json:"url,omitempty"`
	LinkUnavailable        bool                              `json:"link_unavailable,omitempty"`
	Files                  []assistantwire.ArtifactFileEntry `json:"files,omitempty"`
	CreatedAt              time.Time                         `json:"created_at"`
	UpdatedAt              time.Time                         `json:"updated_at"`
	// The page's stored data (#26565): totals across every scope, and whether the owner made it read-only.
	StateBytes       int64 `json:"state_bytes"`
	StateKeyCount    int   `json:"state_key_count"`
	OwnerStateLocked bool  `json:"owner_state_locked"`
	// Whether visitors may add entries to the page's guest-append scope (#27556).
	GuestAppendEnabled bool `json:"guest_append_enabled"`
}

func (h *Hub) toArtifactDTO(a db.PublishedArtifact, includeFiles bool, now time.Time) artifactDTO {
	expired := a.Status == "active" && a.ExpiresAt != nil && !a.ExpiresAt.After(now)
	sourceKind := artifactrules.SourceKindOf(a.SourceKind, a.AutoUpdateConversation)
	sourceMachine := a.SourceMachine
	sourceSession := a.SourceSession
	if sourceMachine == "" && a.AutoUpdateMachine != "" {
		sourceMachine = a.AutoUpdateMachine
	}
	if sourceSession == "" && a.AutoUpdateConversation != "" {
		sourceSession = a.AutoUpdateConversation
	}
	machineName, sessionTitle := h.resolveArtifactOriginDisplay(sourceMachine, sourceSession, a.SourceMachineName, a.SourceSessionTitle)
	var autoKind assistantwire.ArtifactSourceKind
	if a.AutoUpdateSourceKind != "" {
		autoKind = assistantwire.ArtifactSourceKind(a.AutoUpdateSourceKind)
	} else if a.AutoUpdateConversation != "" {
		autoKind = assistantwire.ArtifactSourceAssistantTool
	}
	dto := artifactDTO{
		ArtifactID:             a.ArtifactID,
		Title:                  a.Title,
		Summary:                a.Summary,
		Status:                 a.Status,
		Expired:                expired,
		CurrentVersion:         a.CurrentVersion,
		Revision:               a.Revision,
		NetworkLevel:           a.NetworkLevel,
		AllowDownloads:         a.AllowDownloads,
		EntryPath:              a.EntryPath,
		ContentSHA256:          a.ContentSHA256,
		TotalBytes:             a.TotalBytes,
		FileCount:              a.FileCount,
		SourceKind:             sourceKind,
		SourceMachineID:        wireids.MachineID(sourceMachine),
		SourceMachineName:      machineName,
		SourceSessionID:        wireids.SessionID(sourceSession),
		SourceSessionTitle:     sessionTitle,
		SourceTodoID:           wireids.TodoID(a.SourceTodoID),
		SourceTodoTitle:        a.SourceTodoTitle,
		AutoUpdateEnabled:      a.AutoUpdateEnabled,
		AutoUpdateSourceKind:   autoKind,
		AutoUpdateMachineID:    wireids.MachineID(a.AutoUpdateMachine),
		AutoUpdateConversation: a.AutoUpdateConversation,
		CanToggleAutoUpdate:    a.AutoUpdateManager != "" && a.AutoUpdateConversation != "",
		ExpiresAt:              a.ExpiresAt,
		ExpiryReminderMuted:    a.ExpiryReminderMuted,
		ViewCount:              a.ViewCount,
		LastViewedAt:           a.LastViewedAt,
		RevokedAt:              a.RevokedAt,
		RevokedByKind:          a.RevokedByKind,
		RevokedReason:          a.RevokedReason,
		CreatedAt:              a.CreatedAt,
		UpdatedAt:              a.UpdatedAt,
		OwnerStateLocked:       a.OwnerStateLocked,
		GuestAppendEnabled:     a.GuestAppendEnabled,
	}
	if a.Status == "active" && !expired {
		if rawTok, err := h.openArtifactLinkToken(a.TokenSealed); err == nil {
			dto.URL = h.artifactPublicURL(rawTok)
		} else {
			dto.LinkUnavailable = true
		}
	}
	if includeFiles {
		var files []assistantwire.ArtifactFileEntry
		_ = json.Unmarshal(a.ManifestJSON, &files)
		dto.Files = files
	}
	return dto
}

type artifactDraftDTO struct {
	DraftID               string                            `json:"draft_id"`
	SourceKind            string                            `json:"source_kind"`
	SourceConversation    string                            `json:"source_conversation,omitempty"`
	SourceMachineID       wireids.MachineID                 `json:"source_machine_id,omitempty"`
	SourceMachineName     string                            `json:"source_machine_name,omitempty"`
	SourceSessionID       wireids.SessionID                 `json:"source_session_id,omitempty"`
	SourceSessionTitle    string                            `json:"source_session_title,omitempty"`
	SourceTodoID          wireids.TodoID                    `json:"source_todo_id,omitempty"`
	SourceTodoTitle       string                            `json:"source_todo_title,omitempty"`
	AllowAutoUpdateOptIn  bool                              `json:"allow_auto_update_opt_in"`
	TargetArtifactID      string                            `json:"target_artifact_id,omitempty"`
	Status                string                            `json:"status"`
	Title                 string                            `json:"title"`
	Summary               string                            `json:"summary,omitempty"`
	NetworkLevel          string                            `json:"network_level"`
	AllowDownloads        bool                              `json:"allow_downloads"`
	EntryPath             string                            `json:"entry_path"`
	ContentSHA256         string                            `json:"content_sha256"`
	TotalBytes            int64                             `json:"total_bytes"`
	FileCount             int                               `json:"file_count"`
	Warnings              []assistantwire.ArtifactWarning   `json:"warnings"`
	SuggestedExpiryDays   int                               `json:"suggested_expiry_days"`
	CurrentExpiresAt      time.Time                         `json:"current_expires_at,omitzero"`
	CurrentExpiryLongTerm bool                              `json:"current_expiry_long_term,omitempty"`
	FallbackReason        string                            `json:"fallback_reason,omitempty"`
	Revision              int64                             `json:"revision"`
	PublishedArtifactID   string                            `json:"published_artifact_id,omitempty"`
	PublishedVersion      int                               `json:"published_version,omitempty"`
	InteractionID         string                            `json:"interaction_id,omitempty"`
	Files                 []assistantwire.ArtifactFileEntry `json:"files,omitempty"`
	ExpiresAt             time.Time                         `json:"expires_at"`
	CreatedAt             time.Time                         `json:"created_at"`
	UpdatedAt             time.Time                         `json:"updated_at"`
}

func (h *Hub) toArtifactDraftDTO(d db.PublishedArtifactDraft, includeFiles bool) artifactDraftDTO {
	var warnings []assistantwire.ArtifactWarning
	_ = json.Unmarshal(d.WarningsJSON, &warnings)
	if warnings == nil {
		warnings = []assistantwire.ArtifactWarning{}
	}
	machineName, sessionTitle := h.resolveArtifactOriginDisplay(d.SourceMachine, d.SourceConversation, d.SourceMachineName, d.SourceSessionTitle)
	dto := artifactDraftDTO{
		DraftID:              d.DraftID,
		SourceKind:           d.SourceKind,
		SourceConversation:   d.SourceConversation,
		SourceMachineID:      wireids.MachineID(d.SourceMachine),
		SourceMachineName:    machineName,
		SourceSessionID:      wireids.SessionID(d.SourceConversation),
		SourceSessionTitle:   sessionTitle,
		SourceTodoID:         wireids.TodoID(d.SourceTodoID),
		SourceTodoTitle:      d.SourceTodoTitle,
		AllowAutoUpdateOptIn: d.AllowAutoUpdateOptIn,
		TargetArtifactID:     d.TargetArtifactID,
		Status:               d.Status,
		Title:                d.Title,
		Summary:              d.Summary,
		NetworkLevel:         d.NetworkLevel,
		AllowDownloads:       d.AllowDownloads,
		EntryPath:            d.EntryPath,
		ContentSHA256:        d.ContentSHA256,
		TotalBytes:           d.TotalBytes,
		FileCount:            d.FileCount,
		Warnings:             warnings,
		SuggestedExpiryDays:  d.SuggestedExpiryDays,
		FallbackReason:       d.FallbackReason,
		Revision:             d.Revision,
		PublishedArtifactID:  d.PublishedArtifactID,
		PublishedVersion:     d.PublishedVersion,
		InteractionID:        d.InteractionID,
		ExpiresAt:            d.ExpiresAt,
		CreatedAt:            d.CreatedAt,
		UpdatedAt:            d.UpdatedAt,
	}
	if includeFiles {
		var files []assistantwire.ArtifactFileEntry
		_ = json.Unmarshal(d.ManifestJSON, &files)
		dto.Files = files
	}
	return dto
}

type artifactConfigResponse struct {
	Enabled               bool                  `json:"enabled"`
	PublicOrigin          string                `json:"public_origin"`
	Mode                  string                `json:"mode"`
	DefaultNetwork        string                `json:"default_network"`
	DefaultAllowDownloads bool                  `json:"default_allow_downloads"`
	DefaultExpiryDays     int                   `json:"default_expiry_days"`
	GloballyPaused        bool                  `json:"globally_paused"`
	Limits                ArtifactsLimitsConfig `json:"limits"`
}

type artifactListResponse struct {
	Artifacts      []artifactDTO `json:"artifacts"`
	GloballyPaused bool          `json:"globally_paused"`
}

type artifactSingleResponse struct {
	Artifact artifactDTO `json:"artifact"`
}

type artifactPermanentDeleteResponse struct {
	ArtifactID string `json:"artifact_id"`
	Deleted    bool   `json:"deleted"`
	AuditID    string `json:"audit_id"`
}

type artifactLinkResponse struct {
	URL string `json:"url"`
}

type artifactVersionDTO struct {
	Version        int       `json:"version"`
	Title          string    `json:"title"`
	NetworkLevel   string    `json:"network_level"`
	AllowDownloads bool      `json:"allow_downloads"`
	ContentSHA256  string    `json:"content_sha256"`
	TotalBytes     int64     `json:"total_bytes"`
	FileCount      int       `json:"file_count"`
	ByKind         string    `json:"by_kind"`
	ByActor        string    `json:"by_actor,omitempty"`
	Note           string    `json:"note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type artifactVersionsResponse struct {
	Versions []artifactVersionDTO `json:"versions"`
}

type artifactPreviewTokenResponse struct {
	PreviewURL string    `json:"preview_url"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type artifactDraftListResponse struct {
	Drafts []artifactDraftDTO `json:"drafts"`
}

type artifactDraftDetailResponse struct {
	Draft      artifactDraftDTO `json:"draft"`
	PreviewURL string           `json:"preview_url"`
}

type artifactDraftSingleResponse struct {
	Draft artifactDraftDTO `json:"draft"`
}

type artifactInteractionResolveResponse struct {
	OK         bool   `json:"ok"`
	Status     string `json:"status"`
	DraftID    string `json:"draft_id"`
	ArtifactID string `json:"artifact_id,omitempty"`
	Version    int    `json:"version,omitempty"`
	AutoUpdate bool   `json:"auto_update,omitempty"`
	URL        string `json:"url,omitempty"`
}

func (h *Hub) getArtifactsConfig(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := h.admitArtifactHumanOrWriteErr(w, r); !ok {
		return
	}
	origin := h.artifactsOrigin()
	limits := h.artifactLimits()
	var mode, defNet string
	var defDL bool
	if h.cfg != nil && h.cfg.Artifacts != nil {
		mode = h.cfg.Artifacts.effectiveMode()
		defNet = h.cfg.Artifacts.effectiveDefaultNetwork()
		defDL = h.cfg.Artifacts.DefaultAllowDownloads
	} else {
		mode = artifactModePath
		defNet = artifactNetStandard
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactConfigResponse{
		Enabled:               origin != "",
		PublicOrigin:          origin,
		Mode:                  mode,
		DefaultNetwork:        defNet,
		DefaultAllowDownloads: defDL,
		DefaultExpiryDays:     7,
		GloballyPaused:        h.artifacts.paused.Load(),
		Limits:                limits,
	})
}

func (h *Hub) listArtifacts(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	rows, err := s.ListArtifactsForOwner(ctx, caller.Issuer, caller.OwnerSubject)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	now := time.Now().UTC()
	usages, _ := s.ArtifactStateUsagesForOwner(ctx, caller.Issuer, caller.OwnerSubject)
	out := make([]artifactDTO, 0, len(rows))
	for _, a := range rows {
		dto := h.toArtifactDTO(a, false, now)
		if u, ok := usages[a.ArtifactID]; ok {
			dto.StateBytes, dto.StateKeyCount = u.TotalBytes(), u.TotalKeys()
		}
		out = append(out, dto)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactListResponse{
		Artifacts:      out,
		GloballyPaused: h.artifacts.paused.Load(),
	})
}

func (h *Hub) getArtifact(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	art, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"))
	if errors.Is(err, db.ErrArtifactNotFound) {
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
		return
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, true, time.Now().UTC()))})
}

func (h *Hub) getArtifactLink(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	art, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"))
	if errors.Is(err, db.ErrArtifactNotFound) {
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
		return
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	now := time.Now().UTC()
	if art.Status != "active" || (art.ExpiresAt != nil && !art.ExpiresAt.After(now)) {
		h.artifactErr(w, r, http.StatusConflict, "not_active", "artifacts.not_active")
		return
	}
	rawTok, err := h.openArtifactLinkToken(art.TokenSealed)
	if err != nil {
		h.artifactErr(w, r, http.StatusConflict, "link_key_unavailable", "artifacts.link_key_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactLinkResponse{URL: h.artifactPublicURL(rawTok)})
}

func (h *Hub) listArtifactVersions(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	vers, err := s.ListArtifactVersionsForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"))
	if errors.Is(err, db.ErrArtifactNotFound) {
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
		return
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	out := make([]artifactVersionDTO, 0, len(vers))
	for _, v := range vers {
		out = append(out, artifactVersionDTO{
			Version:        v.Version,
			Title:          v.Title,
			NetworkLevel:   v.NetworkLevel,
			AllowDownloads: v.AllowDownloads,
			ContentSHA256:  v.ContentSHA256,
			TotalBytes:     v.TotalBytes,
			FileCount:      v.FileCount,
			ByKind:         v.ByKind,
			ByActor:        v.ByActor,
			Note:           v.Note,
			CreatedAt:      v.CreatedAt,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactVersionsResponse{Versions: out})
}

func (h *Hub) restoreArtifactVersion(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	var in struct {
		Version          int   `json:"version"`
		ExpectedRevision int64 `json:"expected_revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.Version <= 0 || in.ExpectedRevision <= 0 {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	art, err := s.RestoreArtifactVersionForOwnerCred(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"),
		in.Version, in.ExpectedRevision, caller.CredentialID, caller.CredentialID, h.artifactLimits().MaxVersionsPerSite, now)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, false, now))})
}

func (h *Hub) updateArtifact(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedRevision    int64   `json:"expected_revision"`
		Title               *string `json:"title,omitempty"`
		ExpiresInDays       *int    `json:"expires_in_days,omitempty"`
		AutoUpdateEnabled   *bool   `json:"auto_update_enabled,omitempty"`
		NetworkLevel        *string `json:"network_level,omitempty"`
		AllowDownloads      *bool   `json:"allow_downloads,omitempty"`
		ExpiryReminderMuted *bool   `json:"expiry_reminder_muted,omitempty"`
		OwnerStateLocked    *bool   `json:"owner_state_locked,omitempty"`
		GuestAppendEnabled  *bool   `json:"guest_append_enabled,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.ExpectedRevision <= 0 {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	now := time.Now().UTC()
	patch := db.ArtifactUpdatePatch{
		ExpectedRevision:    in.ExpectedRevision,
		AutoUpdateEnabled:   in.AutoUpdateEnabled,
		AllowDownloads:      in.AllowDownloads,
		ExpiryReminderMuted: in.ExpiryReminderMuted,
		OwnerStateLocked:    in.OwnerStateLocked,
		GuestAppendEnabled:  in.GuestAppendEnabled,
		ByCredentialID:      caller.CredentialID,
		Now:                 now,
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || len(t) > 200 {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
			return
		}
		patch.Title = &t
	}
	if in.ExpiresInDays != nil {
		exp, valid := artifactrules.ParseExpiryDays(*in.ExpiresInDays, now)
		if !valid {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_expiry", "artifacts.invalid_expiry")
			return
		}
		patch.ExpiresAtSet = true
		patch.ExpiresAt = exp
	}
	if in.NetworkLevel != nil {
		nl := strings.ToLower(strings.TrimSpace(*in.NetworkLevel))
		if !validArtifactNetworkLevel(nl) {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
			return
		}
		patch.NetworkLevel = &nl
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	art, err := s.UpdateArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"), patch)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, false, now))})
}

func (h *Hub) revokeArtifact(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedRevision int64 `json:"expected_revision"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
			return
		}
	}
	if in.ExpectedRevision <= 0 {
		if q := r.URL.Query().Get("expected_revision"); q != "" {
			if n, err := strconv.ParseInt(q, 10, 64); err == nil {
				in.ExpectedRevision = n
			}
		}
	}
	if in.ExpectedRevision <= 0 {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	art, err := s.RevokeArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"), in.ExpectedRevision, caller.CredentialID, now)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, false, now))})
}

func (h *Hub) permanentDeleteArtifact(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedRevision int64 `json:"expected_revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.ExpectedRevision <= 0 {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	res, err := s.PermanentDeleteArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"), in.ExpectedRevision, caller.CredentialID, now)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	h.clearArtifactViews(res.ArtifactID)
	for _, draft := range res.RevokedDrafts {
		h.notifyArtifactDraftSettled(draft, "withdrawn", "", 0, false, "", nil)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactPermanentDeleteResponse{
		ArtifactID: res.ArtifactID,
		Deleted:    true,
		AuditID:    strconv.FormatInt(res.AuditID, 10),
	})
}

func (h *Hub) republishArtifact(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	if h.artifactsOrigin() == "" {
		h.artifactErr(w, r, http.StatusConflict, "disabled", "artifacts.disabled")
		return
	}
	var in struct {
		ExpectedRevision int64 `json:"expected_revision"`
		ExpiresInDays    *int  `json:"expires_in_days,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.ExpectedRevision <= 0 {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	days := 7
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
	}
	now := time.Now().UTC()
	expiresAt, valid := artifactrules.ParseExpiryDays(days, now)
	if !valid {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_expiry", "artifacts.invalid_expiry")
		return
	}
	rawTok, tokHash, err := newArtifactToken()
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	sealed, err := h.sealArtifactLinkToken(rawTok)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	art, err := s.RepublishArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"),
		in.ExpectedRevision, tokHash, sealed, expiresAt, caller.CredentialID, h.artifactLimits().MaxActivePerOwner, now)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	dto := h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, false, now))
	dto.URL = h.artifactPublicURL(rawTok)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: dto})
}

func (h *Hub) mintArtifactPreviewToken(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	if h.artifactsOrigin() == "" {
		h.artifactErr(w, r, http.StatusConflict, "disabled", "artifacts.disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	art, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("id"))
	if errors.Is(err, db.ErrArtifactNotFound) {
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
		return
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	now := time.Now().UTC()
	previewURL, err := h.mintPreviewURL(ctx, s, caller.Issuer, caller.OwnerSubject, "artifact", art.ArtifactID, art.Revision, artifactPreviewTTL, now)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactPreviewTokenResponse{PreviewURL: previewURL, ExpiresAt: now.Add(artifactPreviewTTL)})
}

func (h *Hub) listArtifactDrafts(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	drafts, err := s.ListArtifactDraftsForOwner(ctx, caller.Issuer, caller.OwnerSubject, now)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	out := make([]artifactDraftDTO, 0, len(drafts))
	targetCache := map[string]*db.PublishedArtifact{}
	for _, d := range drafts {
		dto := h.toArtifactDraftDTO(d, false)
		if d.TargetArtifactID != "" {
			t, seen := targetCache[d.TargetArtifactID]
			if !seen {
				if found, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, d.TargetArtifactID); err == nil {
					t = &found
				}
				targetCache[d.TargetArtifactID] = t
			}
			if t != nil {
				if t.ExpiresAt != nil {
					dto.CurrentExpiresAt = *t.ExpiresAt
				}
				dto.CurrentExpiryLongTerm = t.ExpiresAt == nil
			}
		}
		out = append(out, dto)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactDraftListResponse{Drafts: out})
}

func (h *Hub) getArtifactDraft(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	draft, err := s.GetArtifactDraftForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("draft_id"))
	if errors.Is(err, db.ErrArtifactNotFound) {
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
		return
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	now := time.Now().UTC()
	var previewURL string
	if draft.Status == "pending" && draft.ExpiresAt.After(now) && h.artifactsOrigin() != "" {
		previewURL, _ = h.mintPreviewURL(ctx, s, caller.Issuer, caller.OwnerSubject, "draft", draft.DraftID, draft.Revision, artifactPreviewTTL, now)
	}
	dto := h.toArtifactDraftDTO(draft, true)
	if draft.TargetArtifactID != "" {
		if target, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, draft.TargetArtifactID); err == nil {
			if target.ExpiresAt != nil {
				dto.CurrentExpiresAt = *target.ExpiresAt
			}
			dto.CurrentExpiryLongTerm = target.ExpiresAt == nil
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactDraftDetailResponse{
		Draft:      dto,
		PreviewURL: previewURL,
	})
}

func (h *Hub) createArtifactDraft(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	if h.artifactsOrigin() == "" {
		h.artifactErr(w, r, http.StatusConflict, "disabled", "artifacts.disabled")
		return
	}
	limits := h.artifactLimits()
	maxBody := limits.MaxSiteBytes + (1 << 20)
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))

	q := r.URL.Query()
	reuseDraftID := strings.TrimSpace(q.Get("draft_id"))
	title := strings.TrimSpace(q.Get("title"))
	hasSummary := q.Has("summary")
	summary := strings.TrimSpace(q.Get("summary"))
	netLevel := strings.ToLower(strings.TrimSpace(q.Get("network")))
	targetID := strings.TrimSpace(q.Get("target_artifact_id"))
	allowDL := h.cfg != nil && h.cfg.Artifacts != nil && h.cfg.Artifacts.DefaultAllowDownloads
	hasAllowDL := false
	if rawDL := strings.TrimSpace(q.Get("allow_downloads")); rawDL != "" {
		if parsed, err := strconv.ParseBool(rawDL); err == nil {
			allowDL = parsed
			hasAllowDL = true
		}
	}
	suggestedDays := 7
	hasExpiry := false
	if rawDays := strings.TrimSpace(q.Get("expires_in_days")); rawDays != "" {
		if n, err := strconv.Atoi(rawDays); err == nil {
			suggestedDays = n
			hasExpiry = true
		}
	}

	var files []artifactrules.File
	switch ct {
	case "application/zip", "application/x-zip-compressed":
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			h.artifactErr(w, r, http.StatusRequestEntityTooLarge, "site_too_large", "artifacts.site_too_large")
			return
		}
		files, err = artifactrules.ExtractZip(raw, artifactBundleLimits(limits))
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_bundle", err)
			return
		}
	case "text/html":
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limits.MaxFileBytes+1))
		if err != nil || int64(len(raw)) > limits.MaxFileBytes {
			h.artifactErr(w, r, http.StatusRequestEntityTooLarge, "file_too_large", "artifacts.file_too_large")
			return
		}
		files = []artifactrules.File{artifactrules.NewFile("index.html", "", raw)}
	case "application/json", "":
		var in struct {
			DraftID             string  `json:"draft_id"`
			Title               string  `json:"title"`
			Summary             *string `json:"summary"`
			NetworkLevel        string  `json:"network_level"`
			AllowDownloads      *bool   `json:"allow_downloads"`
			TargetArtifactID    string  `json:"target_artifact_id"`
			SuggestedExpiryDays *int    `json:"suggested_expiry_days"`
			HTML                string  `json:"html"`
			Files               []struct {
				Path          string `json:"path"`
				ContentBase64 string `json:"content_base64"`
				ContentText   string `json:"content_text"`
			} `json:"files"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody*2)).Decode(&in); err != nil {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
			return
		}
		if strings.TrimSpace(in.DraftID) != "" {
			reuseDraftID = strings.TrimSpace(in.DraftID)
		}
		if strings.TrimSpace(in.Title) != "" {
			title = strings.TrimSpace(in.Title)
		}
		if in.Summary != nil {
			summary = strings.TrimSpace(*in.Summary)
			hasSummary = true
		}
		if strings.TrimSpace(in.NetworkLevel) != "" {
			netLevel = strings.ToLower(strings.TrimSpace(in.NetworkLevel))
		}
		if in.AllowDownloads != nil {
			allowDL = *in.AllowDownloads
			hasAllowDL = true
		}
		if strings.TrimSpace(in.TargetArtifactID) != "" {
			targetID = strings.TrimSpace(in.TargetArtifactID)
		}
		if in.SuggestedExpiryDays != nil {
			suggestedDays = *in.SuggestedExpiryDays
			hasExpiry = true
		}
		if len(in.Files) > 0 {
			for _, f := range in.Files {
				var data []byte
				if f.ContentBase64 != "" {
					var err error
					data, err = base64.StdEncoding.DecodeString(f.ContentBase64)
					if err != nil {
						h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
						return
					}
				} else {
					data = []byte(f.ContentText)
				}
				files = append(files, artifactrules.NewFile(f.Path, "", data))
			}
		} else if in.HTML != "" {
			files = []artifactrules.File{artifactrules.NewFile("index.html", "", []byte(in.HTML))}
		}
	default:
		h.artifactErr(w, r, http.StatusUnsupportedMediaType, "invalid_request", "artifacts.invalid_request")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC()

	var target *db.PublishedArtifact
	if targetID != "" {
		found, err := s.GetArtifactForOwner(ctx, caller.Issuer, caller.OwnerSubject, targetID)
		if errors.Is(err, db.ErrArtifactNotFound) {
			h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
			return
		}
		if err != nil {
			h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
			return
		}
		if found.Status != "active" || (found.ExpiresAt != nil && !found.ExpiresAt.After(now)) {
			h.artifactErr(w, r, http.StatusConflict, "not_active", "artifacts.not_active")
			return
		}
		target = &found
		if title == "" {
			title = target.Title
		}
		if !hasSummary {
			summary = target.Summary
		}
		if netLevel == "" {
			netLevel = target.NetworkLevel
		}
		if !hasAllowDL {
			allowDL = target.AllowDownloads
		}
		if !hasExpiry {
			suggestedDays = assistantwire.ArtifactExpiryKeepCurrent
		}
	}

	if title == "" {
		title = "Untitled page"
	}
	title = textfmt.CutBytes(title, 200)
	if netLevel == "" {
		netLevel = h.cfg.Artifacts.effectiveDefaultNetwork()
	}
	if !validArtifactNetworkLevel(netLevel) {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	if !(targetID != "" && suggestedDays == assistantwire.ArtifactExpiryKeepCurrent) {
		if _, valid := artifactrules.ParseExpiryDays(suggestedDays, now); !valid {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_expiry", "artifacts.invalid_expiry")
			return
		}
	}

	mode := h.cfg.Artifacts.effectiveMode()
	entries, warnings, err := artifactrules.ValidateFiles(files, artifactBundleLimits(limits), mode)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_bundle", err)
		return
	}
	if h.cfg.Artifacts.secretScanEnabled() {
		warnings = append(warnings, artifactrules.ScanSecrets(files)...)
	}

	// Persist content-addressed blobs with hub-wide quota enforcement.
	for _, f := range files {
		if _, err := h.putArtifactBlobBytes(ctx, f.Bytes(), limits.MaxTotalHubBytes, now); err != nil {
			h.writeArtifactMutationErr(w, r, err)
			return
		}
	}

	var totalBytes int64
	for _, e := range entries {
		totalBytes += e.SizeBytes
	}
	manifestJSON, _ := json.Marshal(entries)
	warningsJSON, _ := json.Marshal(warnings)
	contentSHA := artifactrules.ComputeContentSHA256(entries, netLevel, allowDL)

	draftIn := db.ArtifactDraftInput{
		DraftID:             reuseDraftID,
		Issuer:              caller.Issuer,
		OwnerSubject:        caller.OwnerSubject,
		SourceKind:          "owner_upload",
		AllowAutoUpdateOpt:  false,
		TargetArtifactID:    targetID,
		Title:               title,
		Summary:             summary,
		NetworkLevel:        netLevel,
		AllowDownloads:      allowDL,
		EntryPath:           "index.html",
		ManifestJSON:        manifestJSON,
		ContentSHA256:       contentSHA,
		TotalBytes:          totalBytes,
		FileCount:           len(entries),
		WarningsJSON:        warningsJSON,
		SuggestedExpiryDays: suggestedDays,
		ExpiresAt:           now.Add(artifactDraftTTL),
		Now:                 now,
	}
	var draft db.PublishedArtifactDraft
	statusCode := http.StatusCreated
	if reuseDraftID != "" {
		draft, err = s.UpdateOwnerArtifactDraft(ctx, draftIn, caller.CredentialID)
		statusCode = http.StatusOK
	} else {
		draft, err = s.CreateArtifactDraft(ctx, draftIn, limits.MaxPendingDraftsPerOwner)
	}
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}

	previewURL, err := h.mintPreviewURL(ctx, s, caller.Issuer, caller.OwnerSubject, "draft", draft.DraftID, draft.Revision, artifactDraftPreviewTTL, now)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	dto := h.toArtifactDraftDTO(draft, true)
	if target != nil {
		if target.ExpiresAt != nil {
			dto.CurrentExpiresAt = *target.ExpiresAt
		}
		dto.CurrentExpiryLongTerm = target.ExpiresAt == nil
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(artifactDraftDetailResponse{
		Draft:      dto,
		PreviewURL: previewURL,
	})
}

func (h *Hub) publishArtifactDraft(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	if h.artifactsOrigin() == "" {
		h.artifactErr(w, r, http.StatusConflict, "disabled", "artifacts.disabled")
		return
	}
	var in struct {
		ExpectedRevision int64  `json:"expected_revision"`
		ContentSHA256    string `json:"content_sha256"`
		Confirmed        bool   `json:"confirmed"`
		ExpiresInDays    *int   `json:"expires_in_days,omitempty"`
		AutoUpdate       bool   `json:"auto_update"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil ||
		!in.Confirmed || in.ExpectedRevision <= 0 || strings.TrimSpace(in.ContentSHA256) == "" {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	draftID := r.PathValue("draft_id")
	draftBefore, err := s.GetArtifactDraftForOwner(ctx, caller.Issuer, caller.OwnerSubject, draftID)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	now := time.Now().UTC()
	var expiresAt *time.Time
	var expiresAtSet bool
	if in.ExpiresInDays != nil {
		if *in.ExpiresInDays == assistantwire.ArtifactExpiryKeepCurrent && draftBefore.TargetArtifactID != "" {
			// Explicitly preserve the target page's current expiry.
		} else {
			exp, valid := artifactrules.ParseExpiryDays(*in.ExpiresInDays, now)
			if !valid {
				h.artifactErr(w, r, http.StatusBadRequest, "invalid_expiry", "artifacts.invalid_expiry")
				return
			}
			expiresAt = exp
			expiresAtSet = true
		}
	} else if draftBefore.TargetArtifactID == "" {
		exp, valid := artifactrules.ParseExpiryDays(draftBefore.SuggestedExpiryDays, now)
		if !valid {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_expiry", "artifacts.invalid_expiry")
			return
		}
		expiresAt = exp
		expiresAtSet = true
	}

	rawTok, tokHash, err := newArtifactToken()
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	sealed, err := h.sealArtifactLinkToken(rawTok)
	if err != nil {
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
		return
	}
	limits := h.artifactLimits()
	art, err := s.PublishArtifactDraft(ctx, db.ArtifactPublishInput{
		DraftID:          draftID,
		Issuer:           caller.Issuer,
		OwnerSubject:     caller.OwnerSubject,
		ExpectedRevision: in.ExpectedRevision,
		ContentSHA256:    in.ContentSHA256,
		TokenHash:        tokHash,
		TokenSealed:      sealed,
		ExpiresAt:        expiresAt,
		ExpiresAtSet:     expiresAtSet,
		AutoUpdate:       in.AutoUpdate,
		ByActor:          caller.CredentialID,
		ByCredentialID:   caller.CredentialID,
		MaxActivePerUser: limits.MaxActivePerOwner,
		MaxVersions:      limits.MaxVersionsPerSite,
		Now:              now,
	})
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}

	dto := h.withArtifactStateUsage(ctx, s, art, h.toArtifactDTO(art, false, now))
	if draftBefore.TargetArtifactID == "" {
		dto.URL = h.artifactPublicURL(rawTok)
	}
	h.notifyArtifactDraftSettled(draftBefore, "published", art.ArtifactID, art.CurrentVersion, art.AutoUpdateEnabled, dto.URL, art.ExpiresAt)

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactSingleResponse{Artifact: dto})
}

func (h *Hub) declineArtifactDraft(w http.ResponseWriter, r *http.Request) {
	caller, s, ok := h.admitArtifactHumanOrWriteErr(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedRevision int64 `json:"expected_revision"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	draft, err := s.DeclineArtifactDraftForOwner(ctx, caller.Issuer, caller.OwnerSubject, r.PathValue("draft_id"), in.ExpectedRevision, caller.CredentialID, now)
	if err != nil {
		h.writeArtifactMutationErr(w, r, err)
		return
	}
	h.notifyArtifactDraftSettled(draft, "declined", "", 0, false, "", nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactDraftSingleResponse{Draft: h.toArtifactDraftDTO(draft, false)})
}

func (h *Hub) notifyArtifactDraftSettled(draft db.PublishedArtifactDraft, status, artifactID string, version int, autoUpdate bool, url string, expiresAt *time.Time) {
	if draft.SourceManager == "" {
		return
	}
	var expTime time.Time
	if expiresAt != nil {
		expTime = *expiresAt
	}
	ev := assistantwire.ArtifactDraftSettledEvent{
		DraftID:        assistantwire.ArtifactDraftID(draft.DraftID),
		InteractionID:  wireids.InteractionID(draft.InteractionID),
		ConversationID: wireids.ConversationID(draft.SourceConversation),
		Status:         assistantwire.ArtifactDraftStatus(status),
		ArtifactID:     assistantwire.ArtifactID(artifactID),
		Version:        version,
		AutoUpdate:     autoUpdate,
		URL:            url,
		ExpiresAt:      expTime,
	}
	if memberHubID, memberMgrID, relayed := parseArtifactPeerManagerKey(draft.SourceManager); relayed {
		if draft.InteractionID != "" {
			h.clearRelayedArtifactCard(draft.SourceManager, draft.InteractionID, time.Time{})
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = h.meshCall(ctx, memberHubID, meshMethodArtifactsDraftSettled, meshArtifactDraftSettled{
				ManagerID: memberMgrID,
				Event:     ev,
			}, nil)
		}()
		return
	}
	_ = h.notifyBus(draft.SourceManager, assistantwire.EventArtifactDraftSettled, ev)
}

func (h *Hub) writeArtifactMutationErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, db.ErrOwnerAdmission):
		h.artifactErr(w, r, http.StatusForbidden, "human_owner_required", "artifacts.human_owner_required")
	case errors.Is(err, db.ErrArtifactNotFound):
		h.artifactErr(w, r, http.StatusNotFound, "not_found", "artifacts.not_found")
	case errors.Is(err, db.ErrArtifactDraftChanged):
		h.artifactErr(w, r, http.StatusConflict, "draft_changed", "artifacts.draft_changed")
	case errors.Is(err, db.ErrArtifactRevisionConflict):
		h.artifactErr(w, r, http.StatusConflict, "revision_conflict", "artifacts.revision_conflict")
	case errors.Is(err, db.ErrArtifactQuotaExceeded):
		h.artifactErr(w, r, http.StatusConflict, "quota_exceeded", "artifacts.quota_exceeded")
	case errors.Is(err, db.ErrArtifactNotActive):
		h.artifactErr(w, r, http.StatusConflict, "not_active", "artifacts.not_active")
	case errors.Is(err, db.ErrArtifactInvalidState):
		h.artifactErr(w, r, http.StatusConflict, "invalid_state", "artifacts.invalid_state")
	case errors.Is(err, db.ErrArtifactNotRevoked):
		h.artifactErr(w, r, http.StatusConflict, "not_revoked", "artifacts.not_revoked")
	default:
		h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
	}
}

// artifactInteractionGate intercepts POST /api/v1/interactions/{id}/resolve when id
// corresponds to a Hub-tracked web publishing confirmation card (IxQuestion).
//
// This allows iPhone (with zero iOS changes) and Web to confirm or decline a draft
// using the standard question card while enforcing strictly human-only interactive
// device credentials, owner-subject isolation, and draft revision + content_sha256
// verification directly on the center Hub (zero bus publish RPC).
//
// Returns handled=true if this function has already written the HTTP response.
func (h *Hub) artifactInteractionGate(w http.ResponseWriter, r *http.Request, interactionID string, res proto.Resolution) bool {
	if interactionID == "" {
		return false
	}
	s, ok := h.artifactStore()
	if !ok || h.hubID() == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	draft, err := s.GetPendingArtifactDraftByInteraction(ctx, h.hubID(), interactionID)
	if errors.Is(err, db.ErrArtifactNotFound) {
		return h.artifactStateInteractionGate(w, r, interactionID, res)
	}
	if err != nil {
		h.artifactErr(w, r, http.StatusServiceUnavailable, "unavailable", "artifacts.unavailable")
		return true
	}

	caller, _, admitErr := h.admitArtifactHumanOwner(r)
	if admitErr != nil {
		h.writeArtifactAdmissionErr(w, r, admitErr)
		return true
	}
	if caller.OwnerSubject != draft.OwnerSubject {
		h.artifactErr(w, r, http.StatusForbidden, "human_owner_required", "artifacts.human_owner_required")
		return true
	}

	var binding db.ArtifactInteractionBinding
	if err := json.Unmarshal(draft.InteractionBindingJSON, &binding); err != nil ||
		binding.Revision != draft.Revision || binding.ContentSHA256 != draft.ContentSHA256 {
		h.artifactErr(w, r, http.StatusConflict, "draft_changed", "artifacts.draft_changed")
		return true
	}

	// Determine owner's explicit choice from the IxQuestion resolution.
	var action string // "publish" | "publish_auto" | "decline"
	if res.Cancel || res.Dismiss {
		action = "decline"
	} else if len(res.Answers) == 1 {
		var chosen string
		for q, a := range res.Answers {
			if binding.QuestionText == "" || q == binding.QuestionText {
				chosen = a
			}
		}
		switch {
		case chosen != "" && chosen == binding.PublishLabel:
			action = "publish"
		case chosen != "" && binding.PublishAutoLabel != "" && chosen == binding.PublishAutoLabel:
			action = "publish_auto"
		case chosen != "" && chosen == binding.DeclineLabel:
			action = "decline"
		}
	}
	if action == "" {
		h.artifactErr(w, r, http.StatusBadRequest, "invalid_request", "artifacts.invalid_request")
		return true
	}

	now := time.Now().UTC()
	var settledStatus, artifactID, publishedURL string
	var publishedVer int
	var autoUpdate bool
	var expiresAt *time.Time

	if action == "decline" {
		updated, err := s.DeclineArtifactDraftForOwner(ctx, caller.Issuer, caller.OwnerSubject, draft.DraftID, binding.Revision, caller.CredentialID, now)
		if err != nil {
			h.writeArtifactMutationErr(w, r, err)
			return true
		}
		settledStatus = updated.Status
	} else {
		if h.artifactsOrigin() == "" {
			h.artifactErr(w, r, http.StatusConflict, "disabled", "artifacts.disabled")
			return true
		}
		var exp *time.Time
		var expSet bool
		if draft.TargetArtifactID != "" && draft.SuggestedExpiryDays == assistantwire.ArtifactExpiryKeepCurrent {
			// Preserve the target page's current expiry when the update draft did not request a change.
		} else {
			parsed, valid := artifactrules.ParseExpiryDays(draft.SuggestedExpiryDays, now)
			if !valid {
				if draft.TargetArtifactID == "" {
					parsed, _ = artifactrules.ParseExpiryDays(7, now)
					exp = parsed
					expSet = true
				}
			} else {
				exp = parsed
				expSet = true
			}
		}
		rawTok, tokHash, err := newArtifactToken()
		if err != nil {
			h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
			return true
		}
		sealed, err := h.sealArtifactLinkToken(rawTok)
		if err != nil {
			h.artifactErr(w, r, http.StatusInternalServerError, "unavailable", "artifacts.unavailable")
			return true
		}
		limits := h.artifactLimits()
		art, err := s.PublishArtifactDraft(ctx, db.ArtifactPublishInput{
			DraftID:          draft.DraftID,
			Issuer:           caller.Issuer,
			OwnerSubject:     caller.OwnerSubject,
			ExpectedRevision: binding.Revision,
			ContentSHA256:    binding.ContentSHA256,
			TokenHash:        tokHash,
			TokenSealed:      sealed,
			ExpiresAt:        exp,
			ExpiresAtSet:     expSet,
			AutoUpdate:       action == "publish_auto",
			ByActor:          caller.CredentialID,
			ByCredentialID:   caller.CredentialID,
			MaxActivePerUser: limits.MaxActivePerOwner,
			MaxVersions:      limits.MaxVersionsPerSite,
			Now:              now,
		})
		if err != nil {
			h.writeArtifactMutationErr(w, r, err)
			return true
		}
		settledStatus = "published"
		artifactID = art.ArtifactID
		publishedVer = art.CurrentVersion
		autoUpdate = art.AutoUpdateEnabled
		expiresAt = art.ExpiresAt
		if draft.TargetArtifactID == "" {
			publishedURL = h.artifactPublicURL(rawTok)
		} else if tok, err := h.openArtifactLinkToken(art.TokenSealed); err == nil {
			publishedURL = h.artifactPublicURL(tok)
		}
	}

	h.notifyArtifactDraftSettled(draft, settledStatus, artifactID, publishedVer, autoUpdate, publishedURL, expiresAt)

	// If the interaction is currently tracked in fleetCache and its manager is online,
	// let fleet_link.go forward the resolution so the waiting question card resolves cleanly.
	_, pending := h.pendingInteraction(interactionID)
	if pending && draft.SourceManager != "" && h.busConnOf(draft.SourceManager) != nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, artifactInteractionResolveResponse{
		OK:         true,
		Status:     settledStatus,
		DraftID:    draft.DraftID,
		ArtifactID: artifactID,
		Version:    publishedVer,
		AutoUpdate: autoUpdate,
		URL:        publishedURL,
	})
	return true
}
