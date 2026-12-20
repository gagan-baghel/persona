package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/artifactrules"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	meshMethodArtifactsBus          = "artifacts.bus"
	meshMethodArtifactsCardRaise    = "artifacts.card.raise"
	meshMethodArtifactsCardResolve  = "artifacts.card.resolve"
	meshMethodArtifactsDraftSettled = "artifacts.draft.settled"

	artifactPeerManagerPrefix = "mesh:"
)

type artifactBusCaller struct {
	fromHub   string
	managerID string
}

func (a artifactBusCaller) isRelayed() bool { return a.fromHub != "" }

func (a artifactBusCaller) storedManagerID() string {
	if !a.isRelayed() {
		return a.managerID
	}
	return artifactPeerManagerKey(a.fromHub, a.managerID)
}

func (a artifactBusCaller) uploadScope() string { return a.storedManagerID() }

// ownerLookupManagerID maps a caller to the manager identity evaluated by
// ResolveArtifactManagerOwner on the publishing hub. A relayed built-in assistant
// keeps BuiltinAssistantManagerID so single-owner auto-bind works automatically
// without manual binding, whereas a relayed non-builtin manager uses its scoped
// peer key so it can never be mistaken for a local manager on a registered hub.
func (a artifactBusCaller) ownerLookupManagerID() string {
	if !a.isRelayed() {
		return a.managerID
	}
	if a.managerID == assistantwire.AssistantID {
		return assistantwire.AssistantID
	}
	return a.storedManagerID()
}

func artifactPeerManagerKey(hubID, managerID string) string {
	return artifactPeerManagerPrefix + hubID + ":" + managerID
}

func parseArtifactPeerManagerKey(raw string) (hubID, managerID string, ok bool) {
	rest, ok := strings.CutPrefix(raw, artifactPeerManagerPrefix)
	if !ok {
		return "", "", false
	}
	hubID, managerID, ok = strings.Cut(rest, ":")
	if !ok || hubID == "" || managerID == "" {
		return "", "", false
	}
	return hubID, managerID, true
}

type meshArtifactsBusReq struct {
	Method    string          `json:"method"`
	ManagerID string          `json:"manager_id"`
	Params    json.RawMessage `json:"params,omitempty"`
}

type meshArtifactCardRaise struct {
	ManagerID   string            `json:"manager_id"`
	Interaction proto.Interaction `json:"interaction"`
}

type meshArtifactCardResolve struct {
	ManagerID string    `json:"manager_id"`
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

type meshArtifactDraftSettled struct {
	ManagerID string                                  `json:"manager_id"`
	Event     assistantwire.ArtifactDraftSettledEvent `json:"event"`
}

func init() {
	handleTypedBus(assistantwire.MethodArtifactsConfig, "artifacts config: ", (*Hub).busArtifactsConfig)
	handleTypedBus(assistantwire.MethodArtifactsBlobsHas, "artifacts blobs has: ", (*Hub).busArtifactsBlobsHas)
	handleTypedBus(assistantwire.MethodArtifactsBlobPut, "artifacts blob put: ", (*Hub).busArtifactsBlobPut)
	handleTypedBus(assistantwire.MethodArtifactsDraftSubmit, "artifacts draft submit: ", (*Hub).busArtifactsDraftSubmit)
	handleTypedBus(assistantwire.MethodArtifactsDraftBindCard, "artifacts draft bind card: ", (*Hub).busArtifactsDraftBindCard)
	handleTypedBus(assistantwire.MethodArtifactsDraftWithdraw, "artifacts draft withdraw: ", (*Hub).busArtifactsDraftWithdraw)
	handleTypedBus(assistantwire.MethodArtifactsUnpublish, "artifacts unpublish: ", (*Hub).busArtifactsUnpublish)
	handleTypedBus(assistantwire.MethodArtifactsConversationList, "artifacts conversation list: ", (*Hub).busArtifactsConversationList)
}

func (h *Hub) requireArtifactManagerBus(c *busConn) error {
	if c == nil || c.ident.Role != bus.RoleManager {
		return &rpc.Error{Code: "forbidden", Message: "only managers can access web publishing drafting RPCs"}
	}
	if c.managerID() == "" || strings.HasPrefix(c.managerID(), artifactPeerManagerPrefix) {
		return &rpc.Error{Code: "forbidden", Message: "invalid manager identity for web publishing"}
	}
	return nil
}

func isArtifactRPCErrorCode(code string) bool {
	switch code {
	case "forbidden", "disabled", "unavailable", "invalid_request", "invalid_bundle",
		"invalid_expiry", "missing_blob", "file_too_large", "checksum_mismatch",
		"quota_exceeded", "manager_owner_unbound", "not_found", "not_active",
		"draft_changed", "invalid_state", "origin_mismatch",
		"state_locked", "conflict", "value_too_large", "invalid_key", "invalid_value", "invalid_scope", "append_only":
		return true
	default:
		return false
	}
}

func errArtifactBusUnavailable() error {
	return &rpc.Error{Code: "unavailable", Message: "web publishing is temporarily unavailable"}
}

func errArtifactBusDisabled() error {
	return &rpc.Error{Code: "disabled", Message: "web publishing is not configured; set artifacts.public_origin in hub.json"}
}

func (h *Hub) forwardArtifactBusRPC(ctx context.Context, c *busConn, method string, params any, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return &rpc.Error{Code: "invalid_request", Message: err.Error()}
	}
	req := meshArtifactsBusReq{
		Method:    method,
		ManagerID: c.managerID(),
		Params:    raw,
	}
	if err := h.meshCall(ctx, h.centerID(), meshMethodArtifactsBus, req, out); err != nil {
		var re *rpc.Error
		if errors.As(err, &re) && isArtifactRPCErrorCode(re.Code) {
			return re
		}
		return errArtifactBusUnavailable()
	}
	return nil
}

func (h *Hub) verifyArtifactMeshMember(from string) error {
	if !h.isCenter() || from == "" || from == h.hubID() {
		return errArtifactBusUnavailable()
	}
	rec := h.recordOf(from)
	if rec == nil || rec.Center != h.hubID() {
		return &rpc.Error{Code: "forbidden", Message: "sender is not authorized for web publishing relay"}
	}
	return nil
}

func (h *Hub) meshHandleArtifactsBus(ctx context.Context, from string, params json.RawMessage) (any, error) {
	if err := h.verifyArtifactMeshMember(from); err != nil {
		return nil, err
	}
	var req meshArtifactsBusReq
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpc.Error{Code: "invalid_request", Message: "invalid relayed web publishing request"}
	}
	if req.ManagerID == "" || strings.HasPrefix(req.ManagerID, artifactPeerManagerPrefix) {
		return nil, &rpc.Error{Code: "forbidden", Message: "invalid manager identity for web publishing"}
	}
	caller := artifactBusCaller{fromHub: from, managerID: req.ManagerID}
	raw := req.Params
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	switch req.Method {
	case assistantwire.MethodArtifactsConfig.Name:
		return h.handleArtifactsConfig()
	case assistantwire.MethodArtifactsBlobsHas.Name:
		var p assistantwire.ArtifactBlobsHasParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsBlobsHas(ctx, p)
	case assistantwire.MethodArtifactsBlobPut.Name:
		var p assistantwire.ArtifactBlobPutParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsBlobPut(ctx, caller, p)
	case assistantwire.MethodArtifactsDraftSubmit.Name:
		var p assistantwire.ArtifactDraftSubmitParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsDraftSubmit(ctx, caller, p)
	case assistantwire.MethodArtifactsDraftBindCard.Name:
		var p assistantwire.ArtifactDraftBindCardParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsDraftBindCard(ctx, caller, p)
	case assistantwire.MethodArtifactsDraftWithdraw.Name:
		var p assistantwire.ArtifactDraftWithdrawParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsDraftWithdraw(ctx, caller, p)
	case assistantwire.MethodArtifactsUnpublish.Name:
		var p assistantwire.ArtifactUnpublishParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsUnpublish(ctx, caller, p)
	case assistantwire.MethodArtifactsConversationList.Name:
		var p assistantwire.ArtifactConversationListParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsConversationList(ctx, caller, p)
	case assistantwire.MethodArtifactsStateList.Name:
		var p assistantwire.ArtifactStateListParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateList(ctx, caller, p)
	case assistantwire.MethodArtifactsStateGet.Name:
		var p assistantwire.ArtifactStateGetParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateGet(ctx, caller, p)
	case assistantwire.MethodArtifactsStateSet.Name:
		var p assistantwire.ArtifactStateSetParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateSet(ctx, caller, p)
	case assistantwire.MethodArtifactsStateDelete.Name:
		var p assistantwire.ArtifactStateDeleteParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateDelete(ctx, caller, p)
	case assistantwire.MethodArtifactsStateBindCard.Name:
		var p assistantwire.ArtifactStateBindCardParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateBindCard(caller, p)
	case assistantwire.MethodArtifactsStateCancel.Name:
		var p assistantwire.ArtifactStateCancelParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsStateCancel(caller, p)
	case assistantwire.MethodArtifactsGuestAppendSet.Name:
		var p assistantwire.ArtifactGuestAppendSetParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpc.Error{Code: "invalid_request", Message: err.Error()}
		}
		return h.handleArtifactsGuestAppendSet(ctx, caller, p)
	default:
		return nil, &rpc.Error{Code: "invalid_request", Message: "unknown web publishing method"}
	}
}

func (h *Hub) relayMemberArtifactCardRaise(managerID string, ix proto.Interaction) {
	if !h.isMember() || managerID == "" || ix.ID == "" {
		return
	}
	centerID := h.centerID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.meshCall(ctx, centerID, meshMethodArtifactsCardRaise, meshArtifactCardRaise{
			ManagerID:   managerID,
			Interaction: ix,
		}, nil)
	}()
}

func (h *Hub) relayMemberArtifactCardResolve(managerID, interactionID string, createdAt time.Time) {
	if !h.isMember() || managerID == "" || interactionID == "" {
		return
	}
	centerID := h.centerID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.meshCall(ctx, centerID, meshMethodArtifactsCardResolve, meshArtifactCardResolve{
			ManagerID: managerID,
			ID:        interactionID,
			CreatedAt: createdAt,
		}, nil)
	}()
}

func (h *Hub) meshHandleArtifactsCardRaise(ctx context.Context, from string, params json.RawMessage) (any, error) {
	if err := h.verifyArtifactMeshMember(from); err != nil {
		return nil, err
	}
	var req meshArtifactCardRaise
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpc.Error{Code: "invalid_request", Message: "invalid confirmation card payload"}
	}
	if req.ManagerID == "" || strings.HasPrefix(req.ManagerID, artifactPeerManagerPrefix) ||
		req.Interaction.ID == "" || req.Interaction.Kind != proto.IxQuestion || req.Interaction.ToolName != assistantwire.ArtifactToolName {
		return nil, &rpc.Error{Code: "invalid_request", Message: "invalid web publishing confirmation card"}
	}
	s, ok := h.artifactStore()
	if !ok || h.hubID() == "" {
		return nil, errArtifactBusUnavailable()
	}
	storedMgr := artifactPeerManagerKey(from, req.ManagerID)
	draft, err := s.GetPendingArtifactDraftByInteraction(ctx, h.hubID(), req.Interaction.ID)
	boundDraft := err == nil && draft.SourceManager == storedMgr
	boundState := !boundDraft && h.hasPendingArtifactStateInteraction(h.hubID(), storedMgr, req.Interaction.ID)
	if !boundDraft && !boundState {
		return nil, &rpc.Error{Code: "not_found", Message: "bound confirmation not found for confirmation card"}
	}
	ix := req.Interaction
	ix.Manager = storedMgr
	ix.MirrorOf = ""
	f := &h.reported
	f.mu.Lock()
	if f.interactions == nil {
		f.interactions = map[string]proto.Interaction{}
	}
	if existing, exists := f.interactions[ix.ID]; exists && existing.Manager != "" && existing.Manager != storedMgr {
		f.mu.Unlock()
		return nil, &rpc.Error{Code: "forbidden", Message: "confirmation card belongs to another manager"}
	}
	f.interactions[ix.ID] = ix
	f.mu.Unlock()
	h.broadcast(proto.NewInteractionEvent(ix))
	return map[string]any{"ok": true}, nil
}

func (h *Hub) meshHandleArtifactsCardResolve(_ context.Context, from string, params json.RawMessage) (any, error) {
	if err := h.verifyArtifactMeshMember(from); err != nil {
		return nil, err
	}
	var req meshArtifactCardResolve
	if err := json.Unmarshal(params, &req); err != nil || req.ManagerID == "" || req.ID == "" {
		return nil, &rpc.Error{Code: "invalid_request", Message: "invalid confirmation card resolution"}
	}
	storedMgr := artifactPeerManagerKey(from, req.ManagerID)
	h.cancelPendingArtifactStateByInteraction(storedMgr, req.ID)
	h.clearRelayedArtifactCard(storedMgr, req.ID, req.CreatedAt)
	return map[string]any{"ok": true}, nil
}

func (h *Hub) clearRelayedArtifactCard(storedManager, interactionID string, createdAt time.Time) {
	if storedManager == "" || interactionID == "" {
		return
	}
	f := &h.reported
	f.mu.Lock()
	current, exists := f.interactions[interactionID]
	if !exists || current.Manager != storedManager {
		f.mu.Unlock()
		return
	}
	if !createdAt.IsZero() && !current.CreatedAt.IsZero() && !current.CreatedAt.Equal(createdAt) {
		f.mu.Unlock()
		return
	}
	delete(f.interactions, interactionID)
	f.mu.Unlock()
	h.push.withdraw(current.ID, current.CreatedAt)
	h.push.resolvedPushOver(current.ID)
	h.broadcastInteractionResolved(current, interactionResolvedEvent(current))
}

func (h *Hub) meshHandleArtifactsDraftSettled(_ context.Context, from string, params json.RawMessage) (any, error) {
	if !h.isMember() || from == "" || from != h.centerID() {
		return nil, &rpc.Error{Code: "forbidden", Message: "unauthorized draft settlement"}
	}
	var req meshArtifactDraftSettled
	if err := json.Unmarshal(params, &req); err != nil || req.ManagerID == "" {
		return nil, &rpc.Error{Code: "invalid_request", Message: "invalid draft settlement payload"}
	}
	_ = h.notifyBus(req.ManagerID, assistantwire.EventArtifactDraftSettled, req.Event)
	return map[string]any{"ok": true}, nil
}

func (h *Hub) busArtifactsConfig(ctx context.Context, c *busConn, _ buswire.None) (assistantwire.ArtifactBusConfig, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactBusConfig{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactBusConfig
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsConfig.Name, buswire.None{}, &out); err != nil {
			return assistantwire.ArtifactBusConfig{}, err
		}
		return out, nil
	}
	return h.handleArtifactsConfig()
}

func (h *Hub) handleArtifactsConfig() (assistantwire.ArtifactBusConfig, error) {
	origin := h.artifactsOrigin()
	if origin == "" {
		return assistantwire.ArtifactBusConfig{Enabled: false}, nil
	}
	limits := h.artifactLimits()
	return assistantwire.ArtifactBusConfig{
		Enabled:         true,
		PublicOrigin:    origin,
		Mode:            h.cfg.Artifacts.effectiveMode(),
		DefaultNetwork:  h.cfg.Artifacts.effectiveDefaultNetwork(),
		DefaultExpiry:   7,
		MaxSiteBytes:    limits.MaxSiteBytes,
		MaxFileBytes:    limits.MaxFileBytes,
		MaxFilesPerSite: limits.MaxFilesPerSite,
		GloballyPaused:  h.artifacts.paused.Load(),
	}, nil
}

func (h *Hub) busArtifactsBlobsHas(ctx context.Context, c *busConn, p assistantwire.ArtifactBlobsHasParams) (assistantwire.ArtifactBlobsHasResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactBlobsHasResult{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactBlobsHasResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsBlobsHas.Name, p, &out); err != nil {
			return assistantwire.ArtifactBlobsHasResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsBlobsHas(ctx, p)
}

func (h *Hub) handleArtifactsBlobsHas(ctx context.Context, p assistantwire.ArtifactBlobsHasParams) (assistantwire.ArtifactBlobsHasResult, error) {
	if h.artifactsOrigin() == "" {
		return assistantwire.ArtifactBlobsHasResult{}, errArtifactBusDisabled()
	}
	if len(p.Hashes) > 2000 {
		return assistantwire.ArtifactBlobsHasResult{}, &rpc.Error{Code: "invalid_request", Message: "too many hashes"}
	}
	valid := make([]string, 0, len(p.Hashes))
	for _, hash := range p.Hashes {
		if isValidArtifactSHA256(hash) {
			valid = append(valid, hash)
		}
	}
	s, ok := h.artifactStore()
	if !ok {
		return assistantwire.ArtifactBlobsHasResult{}, errArtifactBusUnavailable()
	}
	dbHas, err := s.HasArtifactBlobs(ctx, valid)
	if err != nil {
		return assistantwire.ArtifactBlobsHasResult{}, err
	}
	present := make([]string, 0, len(dbHas))
	for _, hash := range valid {
		if dbHas[hash] && h.artifactBlobExistsOnDisk(hash) {
			present = append(present, hash)
		}
	}
	return assistantwire.ArtifactBlobsHasResult{Present: present}, nil
}

func (h *Hub) busArtifactsBlobPut(ctx context.Context, c *busConn, p assistantwire.ArtifactBlobPutParams) (assistantwire.ArtifactBlobPutResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactBlobPutResult{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactBlobPutResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsBlobPut.Name, p, &out); err != nil {
			return assistantwire.ArtifactBlobPutResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsBlobPut(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsBlobPut(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactBlobPutParams) (assistantwire.ArtifactBlobPutResult, error) {
	if h.artifactsOrigin() == "" {
		return assistantwire.ArtifactBlobPutResult{}, errArtifactBusDisabled()
	}
	if !isValidArtifactSHA256(p.SHA256) {
		return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "invalid_request", Message: "invalid sha256"}
	}
	limits := h.artifactLimits()
	if p.TotalBytes < 0 || p.TotalBytes > limits.MaxFileBytes {
		return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "file_too_large", Message: "blob exceeds max_file_bytes"}
	}
	if p.Offset < 0 || p.Offset+int64(len(p.Data)) > p.TotalBytes {
		return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "invalid_request", Message: "chunk exceeds declared total_bytes"}
	}

	key := caller.uploadScope() + ":" + p.SHA256
	now := time.Now().UTC()

	h.artifacts.uploadsMu.Lock()
	if h.artifacts.uploads == nil {
		h.artifacts.uploads = map[string]*artifactChunkUpload{}
	}
	u := h.artifacts.uploads[key]
	if p.Offset == 0 {
		u = &artifactChunkUpload{
			sha256:     p.SHA256,
			totalBytes: p.TotalBytes,
			buf:        make([]byte, 0, p.TotalBytes),
			updatedAt:  now,
		}
		h.artifacts.uploads[key] = u
	}
	if u == nil || u.totalBytes != p.TotalBytes || u.received != p.Offset {
		h.artifacts.uploadsMu.Unlock()
		return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "invalid_request", Message: "out-of-order chunk upload"}
	}
	u.buf = append(u.buf, p.Data...)
	u.received += int64(len(p.Data))
	u.updatedAt = now
	received := u.received
	done := p.Done || received == u.totalBytes
	var full []byte
	if done {
		if received != u.totalBytes {
			h.artifacts.uploadsMu.Unlock()
			return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "invalid_request", Message: "incomplete blob upload"}
		}
		full = u.buf
		delete(h.artifacts.uploads, key)
	}
	h.artifacts.uploadsMu.Unlock()

	if !done {
		return assistantwire.ArtifactBlobPutResult{SHA256: p.SHA256, SizeBytes: received, Complete: false}, nil
	}
	sum := sha256.Sum256(full)
	if hex.EncodeToString(sum[:]) != p.SHA256 {
		return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "checksum_mismatch", Message: "uploaded blob sha256 mismatch"}
	}
	if _, err := h.putArtifactBlobBytes(ctx, full, limits.MaxTotalHubBytes, now); err != nil {
		if errors.Is(err, db.ErrArtifactQuotaExceeded) {
			return assistantwire.ArtifactBlobPutResult{}, &rpc.Error{Code: "quota_exceeded", Message: "published pages storage quota exceeded"}
		}
		return assistantwire.ArtifactBlobPutResult{}, err
	}
	return assistantwire.ArtifactBlobPutResult{SHA256: p.SHA256, SizeBytes: int64(len(full)), Complete: true}, nil
}

func errArtifactManagerOwnerUnbound() error {
	return &rpc.Error{
		Code:    "manager_owner_unbound",
		Message: "This assistant isn't bound to a sharing owner yet. Ask an administrator to bind it under Server admin › Sharing › Sharing owners › Assistants, then try again.",
	}
}

func (h *Hub) busArtifactsDraftSubmit(ctx context.Context, c *busConn, p assistantwire.ArtifactDraftSubmitParams) (assistantwire.ArtifactDraftSubmitResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactDraftSubmitResult{}, err
	}
	if h.isMember() {
		p.SourceMachineName, p.SourceSessionTitle = h.resolveArtifactOriginDisplay(
			strings.TrimSpace(string(p.MachineID)),
			strings.TrimSpace(string(p.ConversationID)),
			p.SourceMachineName,
			p.SourceSessionTitle,
		)
		var out assistantwire.ArtifactDraftSubmitResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsDraftSubmit.Name, p, &out); err != nil {
			return assistantwire.ArtifactDraftSubmitResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsDraftSubmit(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsDraftSubmit(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactDraftSubmitParams) (assistantwire.ArtifactDraftSubmitResult, error) {
	if h.artifactsOrigin() == "" {
		return assistantwire.ArtifactDraftSubmitResult{}, errArtifactBusDisabled()
	}
	s, ok := h.artifactStore()
	if !ok {
		return assistantwire.ArtifactDraftSubmitResult{}, errArtifactBusUnavailable()
	}
	issuer := h.hubID()
	ownerSubject, err := s.ResolveArtifactManagerOwner(ctx, issuer, caller.ownerLookupManagerID())
	if err != nil {
		if errors.Is(err, db.ErrOwnerAdmission) {
			return assistantwire.ArtifactDraftSubmitResult{}, errArtifactManagerOwnerUnbound()
		}
		return assistantwire.ArtifactDraftSubmitResult{}, err
	}
	storedMgr := caller.storedManagerID()

	limits := h.artifactLimits()
	entries, totalBytes, err := artifactrules.ValidateManifestEntries(p.Files, artifactBundleLimits(limits))
	if err != nil {
		return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_bundle", Message: err.Error()}
	}

	// Verify every referenced blob exists and matches size, and load text files for scanning.
	scanInputs := make([]artifactrules.File, 0, len(entries))
	for i := range entries {
		data, err := h.readArtifactBlob(entries[i].SHA256)
		if err != nil {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "missing_blob", Message: fmt.Sprintf("missing blob %s for %s", entries[i].SHA256, entries[i].Path)}
		}
		if int64(len(data)) != entries[i].SizeBytes {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_bundle", Message: fmt.Sprintf("size mismatch for %s", entries[i].Path)}
		}
		if artifactrules.IsTextFile(entries[i].Path, string(entries[i].ContentType)) {
			scanInputs = append(scanInputs, artifactrules.NewFile(
				entries[i].Path,
				string(entries[i].ContentType),
				data,
			))
		}
	}

	mode := h.cfg.Artifacts.effectiveMode()
	var warnings []assistantwire.ArtifactWarning
	if mode == "" || mode == artifactModePath {
		warnings = append(warnings, artifactrules.DetectAbsoluteAssetWarnings(scanInputs)...)
	}
	hasSecretWarning := false
	if h.cfg.Artifacts.secretScanEnabled() {
		secFindings := artifactrules.ScanSecrets(scanInputs)
		if len(secFindings) > 0 {
			hasSecretWarning = true
			warnings = append(warnings, secFindings...)
		}
	}

	sourceKind := p.SourceKind
	if sourceKind == "" {
		sourceKind = assistantwire.ArtifactSourceAssistantTool
	}
	if sourceKind != assistantwire.ArtifactSourceAssistantTool && sourceKind != assistantwire.ArtifactSourceAgentSession {
		return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_request", Message: "invalid source_kind"}
	}

	now := time.Now().UTC()

	targetID := string(p.TargetArtifactID)
	var target *db.PublishedArtifact
	if targetID != "" {
		found, err := s.GetArtifactForOwner(ctx, issuer, ownerSubject, targetID)
		if err != nil {
			if errors.Is(err, db.ErrArtifactNotFound) {
				return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "not_found", Message: "target artifact not found"}
			}
			return assistantwire.ArtifactDraftSubmitResult{}, err
		}
		target = &found
	}

	title := strings.TrimSpace(p.Title)
	if title == "" && target != nil {
		title = target.Title
	}
	if title == "" {
		title = "Untitled page"
	}
	title = textfmt.CutBytes(title, 200)
	summary := strings.TrimSpace(p.Summary)
	if summary == "" && target != nil {
		summary = target.Summary
	}
	summary = textfmt.CutBytes(summary, 1000)
	machineID := strings.TrimSpace(string(p.MachineID))
	convID := strings.TrimSpace(string(p.ConversationID))
	sourceMachineName := proto.BoundedListText(strings.TrimSpace(p.SourceMachineName), 128)
	sourceSessionTitle := proto.BoundedListText(strings.TrimSpace(p.SourceSessionTitle), 200)
	sourceMachineName, sourceSessionTitle = h.resolveArtifactOriginDisplay(machineID, convID, sourceMachineName, sourceSessionTitle)
	sourceTodoID := proto.BoundedListText(strings.TrimSpace(string(p.SourceTodoID)), 128)
	sourceTodoTitle := proto.BoundedListText(strings.TrimSpace(p.SourceTodoTitle), 200)

	netLevel := strings.ToLower(strings.TrimSpace(p.NetworkLevel))
	if netLevel == "" {
		if target != nil {
			netLevel = target.NetworkLevel
		} else {
			netLevel = h.cfg.Artifacts.effectiveDefaultNetwork()
		}
	}
	if !validArtifactNetworkLevel(netLevel) {
		return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_request", Message: "invalid network_level"}
	}
	if !p.DownloadsPolicy.Valid() {
		return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_request", Message: "invalid downloads_policy"}
	}
	allowDL := h.cfg.Artifacts.DefaultAllowDownloads
	switch p.DownloadsPolicy {
	case assistantwire.ArtifactDownloadsAllow:
		allowDL = true
	case assistantwire.ArtifactDownloadsDeny:
		allowDL = false
	default:
		if target != nil {
			allowDL = target.AllowDownloads
		}
	}
	suggestedDays := 7
	if target != nil {
		suggestedDays = assistantwire.ArtifactExpiryKeepCurrent
	}
	if p.SuggestedExpiryDays != nil {
		if _, valid := artifactrules.ParseExpiryDays(*p.SuggestedExpiryDays, now); !valid {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "invalid_expiry", Message: "invalid suggested_expiry_days"}
		}
		suggestedDays = *p.SuggestedExpiryDays
	}

	var currentExpiresAt time.Time
	var currentExpiryLongTerm bool
	if target != nil {
		if target.ExpiresAt != nil {
			currentExpiresAt = *target.ExpiresAt
		}
		currentExpiryLongTerm = target.ExpiresAt == nil
	}

	manifestJSON, _ := json.Marshal(entries)
	warningsJSON, _ := json.Marshal(warnings)
	contentSHA := artifactrules.ComputeContentSHA256(entries, netLevel, allowDL)

	// Check whether updating an existing artifact is eligible for direct auto-update.
	var fallbackReason string
	if target != nil {
		switch {
		case h.artifacts.paused.Load():
			fallbackReason = "globally_paused"
		case !p.Interactive:
			fallbackReason = "unattended_caller"
		case target.Status != "active" || (target.ExpiresAt != nil && !target.ExpiresAt.After(now)):
			fallbackReason = "artifact_inactive"
		case !target.AutoUpdateEnabled:
			fallbackReason = "auto_update_disabled"
		case !db.ArtifactAutoUpdateSourceKindMatches(target.AutoUpdateSourceKind, string(sourceKind)) ||
			target.AutoUpdateManager != storedMgr ||
			target.AutoUpdateMachine != machineID ||
			target.AutoUpdateConversation != convID ||
			convID == "":
			fallbackReason = "conversation_changed"
		case artifactNetworkRankForHub(netLevel) > artifactNetworkRankForHub(target.NetworkLevel):
			fallbackReason = "network_escalated"
		case !target.AllowDownloads && allowDL:
			fallbackReason = "downloads_escalated"
		case hasSecretWarning:
			fallbackReason = "secret_warning"
		default:
			updated, err := s.AutoUpdateArtifact(ctx, db.ArtifactAutoUpdateInput{
				ArtifactID:     target.ArtifactID,
				Issuer:         issuer,
				OwnerSubject:   ownerSubject,
				SourceKind:     string(sourceKind),
				Manager:        storedMgr,
				Machine:        machineID,
				MachineName:    sourceMachineName,
				Conversation:   convID,
				SessionTitle:   sourceSessionTitle,
				TodoID:         sourceTodoID,
				TodoTitle:      sourceTodoTitle,
				Title:          title,
				Summary:        summary,
				NetworkLevel:   netLevel,
				AllowDownloads: allowDL,
				EntryPath:      "index.html",
				ManifestJSON:   manifestJSON,
				ContentSHA256:  contentSHA,
				TotalBytes:     totalBytes,
				FileCount:      len(entries),
				Note:           strings.TrimSpace(p.Note),
				MaxVersions:    limits.MaxVersionsPerSite,
				Now:            now,
			})
			if err == nil {
				var pubURL string
				if rawTok, err := h.openArtifactLinkToken(updated.TokenSealed); err == nil {
					pubURL = h.artifactPublicURL(rawTok)
				}
				var expTime time.Time
				if updated.ExpiresAt != nil {
					expTime = *updated.ExpiresAt
				}
				return assistantwire.ArtifactDraftSubmitResult{
					Status:                assistantwire.ArtifactSubmitAutoUpdated,
					ContentSHA256:         updated.ContentSHA256,
					Title:                 updated.Title,
					Summary:               updated.Summary,
					Warnings:              warnings,
					NetworkLevel:          updated.NetworkLevel,
					AllowDownloads:        updated.AllowDownloads,
					SuggestedExpiryDays:   suggestedDays,
					CurrentExpiresAt:      expTime,
					CurrentExpiryLongTerm: updated.ExpiresAt == nil,
					FileCount:             updated.FileCount,
					TotalBytes:            updated.TotalBytes,
					ArtifactID:            assistantwire.ArtifactID(updated.ArtifactID),
					Version:               updated.CurrentVersion,
					URL:                   pubURL,
					ExpiresAt:             expTime,
				}, nil
			}
			if !errors.Is(err, db.ErrArtifactAutoUpdateBlocked) {
				return assistantwire.ArtifactDraftSubmitResult{}, err
			}
			fallbackReason = "auto_update_blocked"
		}
	}

	// Never allow auto-update opt-in for non-interactive callers or missing conversation IDs.
	allowAutoOptIn := p.Interactive && p.AllowAutoUpdateOptIn && convID != ""

	draft, err := s.CreateArtifactDraft(ctx, db.ArtifactDraftInput{
		Issuer:              issuer,
		OwnerSubject:        ownerSubject,
		SourceKind:          string(sourceKind),
		SourceManager:       storedMgr,
		SourceMachine:       machineID,
		SourceMachineName:   sourceMachineName,
		SourceConversation:  convID,
		SourceSessionTitle:  sourceSessionTitle,
		SourceTodoID:        sourceTodoID,
		SourceTodoTitle:     sourceTodoTitle,
		AllowAutoUpdateOpt:  allowAutoOptIn,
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
		FallbackReason:      fallbackReason,
		ExpiresAt:           now.Add(artifactDraftTTL),
		Now:                 now,
	}, limits.MaxPendingDraftsPerOwner)
	if err != nil {
		if errors.Is(err, db.ErrArtifactQuotaExceeded) {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "quota_exceeded", Message: "too many pending drafts"}
		}
		if errors.Is(err, db.ErrArtifactNotActive) {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "not_active", Message: "target published page is not active"}
		}
		if errors.Is(err, db.ErrArtifactNotFound) {
			return assistantwire.ArtifactDraftSubmitResult{}, &rpc.Error{Code: "not_found", Message: "target artifact not found"}
		}
		return assistantwire.ArtifactDraftSubmitResult{}, err
	}

	previewURL, err := h.mintPreviewURL(ctx, s, issuer, ownerSubject, "draft", draft.DraftID, draft.Revision, artifactDraftPreviewTTL, now)
	if err != nil {
		return assistantwire.ArtifactDraftSubmitResult{}, err
	}

	return assistantwire.ArtifactDraftSubmitResult{
		Status:                assistantwire.ArtifactSubmitPendingConfirmation,
		DraftID:               assistantwire.ArtifactDraftID(draft.DraftID),
		Revision:              draft.Revision,
		ContentSHA256:         draft.ContentSHA256,
		PreviewURL:            previewURL,
		Title:                 draft.Title,
		Summary:               draft.Summary,
		FallbackReason:        fallbackReason,
		Warnings:              warnings,
		NetworkLevel:          draft.NetworkLevel,
		AllowDownloads:        draft.AllowDownloads,
		SuggestedExpiryDays:   draft.SuggestedExpiryDays,
		CurrentExpiresAt:      currentExpiresAt,
		CurrentExpiryLongTerm: currentExpiryLongTerm,
		AllowAutoUpdateOptIn:  draft.AllowAutoUpdateOptIn,
		FileCount:             draft.FileCount,
		TotalBytes:            draft.TotalBytes,
	}, nil
}

func artifactNetworkRankForHub(level string) int {
	switch level {
	case artifactNetOffline:
		return 0
	case artifactNetStandard:
		return 1
	case artifactNetOpen:
		return 2
	default:
		return 99
	}
}

func (h *Hub) busArtifactsDraftBindCard(ctx context.Context, c *busConn, p assistantwire.ArtifactDraftBindCardParams) (buswire.None, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return buswire.None{}, err
	}
	if h.isMember() {
		var out buswire.None
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsDraftBindCard.Name, p, &out); err != nil {
			return buswire.None{}, err
		}
		return out, nil
	}
	return h.handleArtifactsDraftBindCard(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsDraftBindCard(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactDraftBindCardParams) (buswire.None, error) {
	if p.DraftID == "" || p.InteractionID == "" || p.PublishLabel == "" || p.DeclineLabel == "" || p.ExpectedRevision <= 0 {
		return buswire.None{}, &rpc.Error{Code: "invalid_request", Message: "draft_id, expected_revision, interaction_id, publish_label and decline_label are required"}
	}
	s, ok := h.artifactStore()
	if !ok {
		return buswire.None{}, errArtifactBusUnavailable()
	}
	err := s.BindArtifactDraftInteraction(ctx, h.hubID(), caller.storedManagerID(), string(p.DraftID), p.ExpectedRevision, string(p.InteractionID), db.ArtifactInteractionBinding{
		QuestionText:     p.QuestionText,
		PublishLabel:     p.PublishLabel,
		PublishAutoLabel: p.PublishAutoLabel,
		DeclineLabel:     p.DeclineLabel,
	}, time.Now().UTC())
	if err != nil {
		if errors.Is(err, db.ErrArtifactDraftChanged) {
			return buswire.None{}, &rpc.Error{Code: "draft_changed", Message: "draft changed"}
		}
		if errors.Is(err, db.ErrArtifactInvalidState) {
			return buswire.None{}, &rpc.Error{Code: "invalid_state", Message: "auto-update option not permitted for this draft"}
		}
		if errors.Is(err, db.ErrArtifactNotFound) {
			return buswire.None{}, &rpc.Error{Code: "not_found", Message: "draft not found"}
		}
		return buswire.None{}, err
	}
	return buswire.None{}, nil
}

func (h *Hub) busArtifactsDraftWithdraw(ctx context.Context, c *busConn, p assistantwire.ArtifactDraftWithdrawParams) (assistantwire.ArtifactDraftWithdrawResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactDraftWithdrawResult{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactDraftWithdrawResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsDraftWithdraw.Name, p, &out); err != nil {
			return assistantwire.ArtifactDraftWithdrawResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsDraftWithdraw(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsDraftWithdraw(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactDraftWithdrawParams) (assistantwire.ArtifactDraftWithdrawResult, error) {
	if p.DraftID == "" {
		return assistantwire.ArtifactDraftWithdrawResult{}, &rpc.Error{Code: "invalid_request", Message: "draft_id is required"}
	}
	s, ok := h.artifactStore()
	if !ok {
		return assistantwire.ArtifactDraftWithdrawResult{}, errArtifactBusUnavailable()
	}
	issuer := h.hubID()
	ownerSubject, err := s.ResolveArtifactManagerOwner(ctx, issuer, caller.ownerLookupManagerID())
	if err != nil {
		if errors.Is(err, db.ErrOwnerAdmission) {
			return assistantwire.ArtifactDraftWithdrawResult{}, errArtifactManagerOwnerUnbound()
		}
		return assistantwire.ArtifactDraftWithdrawResult{}, err
	}
	if p.SourceKind == assistantwire.ArtifactSourceAgentSession && (p.MachineID == "" || p.ConversationID == "") {
		return assistantwire.ArtifactDraftWithdrawResult{}, &rpc.Error{Code: "invalid_request", Message: "machine_id and conversation_id are required for agent_session draft withdrawal"}
	}
	storedMgr := caller.storedManagerID()
	draft, err := s.WithdrawArtifactDraftByManager(ctx, issuer, ownerSubject, storedMgr, string(p.DraftID), string(p.SourceKind), string(p.MachineID), string(p.ConversationID), time.Now().UTC())
	if errors.Is(err, db.ErrArtifactNotFound) {
		return assistantwire.ArtifactDraftWithdrawResult{}, &rpc.Error{Code: "not_found", Message: "draft not found"}
	}
	if err != nil {
		return assistantwire.ArtifactDraftWithdrawResult{}, err
	}
	if caller.isRelayed() && draft.InteractionID != "" {
		h.clearRelayedArtifactCard(storedMgr, draft.InteractionID, time.Time{})
	}
	return assistantwire.ArtifactDraftWithdrawResult{
		DraftID:   assistantwire.ArtifactDraftID(draft.DraftID),
		Status:    assistantwire.ArtifactDraftStatus(draft.Status),
		Withdrawn: draft.Status == "withdrawn",
	}, nil
}

func (h *Hub) busArtifactsUnpublish(ctx context.Context, c *busConn, p assistantwire.ArtifactUnpublishParams) (assistantwire.ArtifactUnpublishResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactUnpublishResult{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactUnpublishResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsUnpublish.Name, p, &out); err != nil {
			return assistantwire.ArtifactUnpublishResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsUnpublish(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsUnpublish(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactUnpublishParams) (assistantwire.ArtifactUnpublishResult, error) {
	if !p.Interactive {
		return assistantwire.ArtifactUnpublishResult{}, &rpc.Error{Code: "forbidden", Message: "only interactive owner conversations can unpublish a live page"}
	}
	if p.ArtifactID == "" || p.ConversationID == "" {
		return assistantwire.ArtifactUnpublishResult{}, &rpc.Error{Code: "invalid_request", Message: "artifact_id and conversation_id are required"}
	}
	s, ok := h.artifactStore()
	if !ok {
		return assistantwire.ArtifactUnpublishResult{}, errArtifactBusUnavailable()
	}
	issuer := h.hubID()
	ownerSubject, err := s.ResolveArtifactManagerOwner(ctx, issuer, caller.ownerLookupManagerID())
	if err != nil {
		if errors.Is(err, db.ErrOwnerAdmission) {
			return assistantwire.ArtifactUnpublishResult{}, errArtifactManagerOwnerUnbound()
		}
		return assistantwire.ArtifactUnpublishResult{}, err
	}
	art, revokedNow, err := s.RevokeArtifactByAssistant(
		ctx, issuer, ownerSubject, caller.storedManagerID(), string(p.MachineID), string(p.ConversationID),
		string(p.ArtifactID), p.Reason, time.Now().UTC(),
	)
	if errors.Is(err, db.ErrArtifactNotFound) {
		return assistantwire.ArtifactUnpublishResult{}, &rpc.Error{Code: "not_found", Message: "published page not found"}
	}
	if errors.Is(err, db.ErrArtifactOriginMismatch) {
		return assistantwire.ArtifactUnpublishResult{}, &rpc.Error{Code: "origin_mismatch", Message: "only the conversation that published this page can take it down"}
	}
	if err != nil {
		return assistantwire.ArtifactUnpublishResult{}, err
	}
	return assistantwire.ArtifactUnpublishResult{
		ArtifactID:  assistantwire.ArtifactID(art.ArtifactID),
		Status:      assistantwire.ArtifactStatus(art.Status),
		Unpublished: revokedNow,
	}, nil
}

func (h *Hub) busArtifactsConversationList(ctx context.Context, c *busConn, p assistantwire.ArtifactConversationListParams) (assistantwire.ArtifactConversationListResult, error) {
	if err := h.requireArtifactManagerBus(c); err != nil {
		return assistantwire.ArtifactConversationListResult{}, err
	}
	if h.isMember() {
		var out assistantwire.ArtifactConversationListResult
		if err := h.forwardArtifactBusRPC(ctx, c, assistantwire.MethodArtifactsConversationList.Name, p, &out); err != nil {
			return assistantwire.ArtifactConversationListResult{}, err
		}
		return out, nil
	}
	return h.handleArtifactsConversationList(ctx, artifactBusCaller{managerID: c.managerID()}, p)
}

func (h *Hub) handleArtifactsConversationList(ctx context.Context, caller artifactBusCaller, p assistantwire.ArtifactConversationListParams) (assistantwire.ArtifactConversationListResult, error) {
	s, ok := h.artifactStore()
	if !ok {
		return assistantwire.ArtifactConversationListResult{}, errArtifactBusUnavailable()
	}
	issuer := h.hubID()
	ownerSubject, err := s.ResolveArtifactManagerOwner(ctx, issuer, caller.ownerLookupManagerID())
	if err != nil {
		if errors.Is(err, db.ErrOwnerAdmission) {
			return assistantwire.ArtifactConversationListResult{}, errArtifactManagerOwnerUnbound()
		}
		return assistantwire.ArtifactConversationListResult{}, err
	}
	storedMgr := caller.storedManagerID()
	now := time.Now().UTC()
	arts, err := s.ListArtifactsForOwner(ctx, issuer, ownerSubject)
	if err != nil {
		return assistantwire.ArtifactConversationListResult{}, err
	}
	origins, err := s.ListArtifactOriginConversationsForOwner(ctx, issuer, ownerSubject)
	if err != nil {
		return assistantwire.ArtifactConversationListResult{}, err
	}
	drafts, err := s.ListArtifactDraftsForOwner(ctx, issuer, ownerSubject, now)
	if err != nil {
		return assistantwire.ArtifactConversationListResult{}, err
	}
	listSourceKind := p.SourceKind
	if listSourceKind == "" {
		listSourceKind = assistantwire.ArtifactSourceAssistantTool
	}
	artOut := make([]assistantwire.ArtifactSummaryItem, 0, len(arts))
	for _, a := range arts {
		orig, hasOrig := origins[a.ArtifactID]
		sameConv := artifactMatchesCallerSession(a, orig, hasOrig, listSourceKind, storedMgr, string(p.MachineID), string(p.ConversationID))
		if listSourceKind == assistantwire.ArtifactSourceAgentSession && !sameConv {
			continue
		}
		var expTime time.Time
		if a.ExpiresAt != nil {
			expTime = *a.ExpiresAt
		}
		machineName, sessionTitle := h.resolveArtifactOriginDisplay(a.SourceMachine, a.SourceSession, a.SourceMachineName, a.SourceSessionTitle)
		artOut = append(artOut, assistantwire.ArtifactSummaryItem{
			ArtifactID:         assistantwire.ArtifactID(a.ArtifactID),
			Title:              a.Title,
			Status:             assistantwire.ArtifactStatus(a.Status),
			CurrentVersion:     a.CurrentVersion,
			NetworkLevel:       a.NetworkLevel,
			AllowDownloads:     a.AllowDownloads,
			FileCount:          a.FileCount,
			TotalBytes:         a.TotalBytes,
			AutoUpdateEnabled:  a.AutoUpdateEnabled,
			SameConversation:   sameConv,
			SourceKind:         artifactrules.SourceKindOf(a.SourceKind, a.AutoUpdateConversation),
			SourceMachineID:    wireids.MachineID(a.SourceMachine),
			SourceMachineName:  machineName,
			SourceSessionID:    wireids.SessionID(a.SourceSession),
			SourceSessionTitle: sessionTitle,
			SourceTodoID:       wireids.TodoID(a.SourceTodoID),
			SourceTodoTitle:    a.SourceTodoTitle,
			ExpiresAt:          expTime,
			GuestAppend:        a.GuestAppendEnabled,
			UpdatedAt:          a.UpdatedAt,
		})
	}
	draftOut := make([]assistantwire.ArtifactDraftSummaryItem, 0, len(drafts))
	for _, d := range drafts {
		if listSourceKind == assistantwire.ArtifactSourceAgentSession {
			if d.SourceKind != string(assistantwire.ArtifactSourceAgentSession) ||
				d.SourceManager != storedMgr ||
				d.SourceMachine != string(p.MachineID) ||
				d.SourceConversation != string(p.ConversationID) {
				continue
			}
		}
		machineName, sessionTitle := h.resolveArtifactOriginDisplay(d.SourceMachine, d.SourceConversation, d.SourceMachineName, d.SourceSessionTitle)
		draftOut = append(draftOut, assistantwire.ArtifactDraftSummaryItem{
			DraftID:            assistantwire.ArtifactDraftID(d.DraftID),
			Title:              d.Title,
			Status:             assistantwire.ArtifactDraftStatus(d.Status),
			Revision:           d.Revision,
			TargetArtifact:     assistantwire.ArtifactID(d.TargetArtifactID),
			NetworkLevel:       d.NetworkLevel,
			AllowDownloads:     d.AllowDownloads,
			FileCount:          d.FileCount,
			TotalBytes:         d.TotalBytes,
			SourceKind:         assistantwire.ArtifactSourceKind(d.SourceKind),
			SourceMachineID:    wireids.MachineID(d.SourceMachine),
			SourceMachineName:  machineName,
			SourceSessionID:    wireids.SessionID(d.SourceConversation),
			SourceSessionTitle: sessionTitle,
			SourceTodoID:       wireids.TodoID(d.SourceTodoID),
			SourceTodoTitle:    d.SourceTodoTitle,
			ExpiresAt:          d.ExpiresAt,
			UpdatedAt:          d.UpdatedAt,
		})
	}
	return assistantwire.ArtifactConversationListResult{
		Artifacts: artOut,
		Drafts:    draftOut,
	}, nil
}
