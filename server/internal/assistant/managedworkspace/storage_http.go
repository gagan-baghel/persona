package managedworkspace

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

type storageMirrors interface {
	StorageInventory(context.Context, *proto.MachineGitStorageReport)
	RemoveStorageMirror(context.Context, string, repositorywire.StorageTarget, repositorywire.RepoMirrorRemovalOutcome, time.Time) repositorywire.StorageRemoval
}

type storagePreview struct {
	Target          repositorywire.StorageTarget
	Machine         string
	Expires         time.Time
	EstimatedBytes  int64
	SizePartial     bool
	TaskID          string
	OperationID     string
	Revision        int64
	ClosedAt        time.Time
	ReopenEpoch     int64
	MirrorAction    repositorywire.RepoMirrorRemovalOutcome
	MirrorUpdatedAt time.Time
}

// storagePreviewKey signs short-lived confirmations without storing a second
// inventory or registering resources. A Manager restart expires its previews.
type storagePreviewKey [32]byte

func (key storagePreviewKey) sign(p storagePreview) string {
	body, _ := json.Marshal(p)
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(body))
}

func (key storagePreviewKey) verify(selection proto.StorageReclaimSelection, machine string, now time.Time) (storagePreview, bool) {
	var p storagePreview
	decoded, err := base64.RawURLEncoding.DecodeString(selection.PreviewToken)
	if err != nil || len(decoded) <= sha256.Size {
		return p, false
	}
	body, sig := decoded[:len(decoded)-sha256.Size], decoded[len(decoded)-sha256.Size:]
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write(body)
	if !hmac.Equal(sig, mac.Sum(nil)) || json.Unmarshal(body, &p) != nil {
		return storagePreview{}, false
	}
	return p, p.Machine == machine && p.Target.ResourceID == selection.ResourceID && now.Before(p.Expires)
}

func (c Component) registerStorageRoutes(handle func(string, http.HandlerFunc), mirrors storageMirrors) {
	var key storagePreviewKey
	rand.Read(key[:])
	full := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !requestrole.Full(r) {
				apierr.WriteCode(w, http.StatusForbidden, proto.CodeReadOnly, errors.New(http.StatusText(http.StatusForbidden)))
				return
			}
			handler(w, r)
		}
	}
	handle(assistantwire.RouteMachineGitStorage, full(func(w http.ResponseWriter, r *http.Request) {
		apierr.WriteJSON(w, c.storageInventory(r.Context(), mirrors, r.PathValue("mid"), "", nil))
	}))
	handle(assistantwire.RouteMachineReclaim, full(func(w http.ResponseWriter, r *http.Request) {
		req, ok := proto.DecodeStorageReclaim(http.MaxBytesReader(w, r.Body, proto.StorageReclaimBodyLimit))
		if !ok {
			apierr.WriteCode(w, http.StatusBadRequest, "invalid_storage_selection", errors.New(http.StatusText(http.StatusBadRequest)))
			return
		}
		machine := r.PathValue("mid")
		if req.DryRun {
			outcome := req.MirrorAction
			if outcome == "" {
				outcome = repositorywire.RepoMirrorCacheDeleted
			}
			apierr.WriteJSON(w, c.storageInventory(r.Context(), mirrors, machine, outcome, &key))
			return
		}
		previews := make([]storagePreview, 0, len(req.Selections))
		now := time.Now()
		for _, selection := range req.Selections {
			p, ok := key.verify(selection, machine, now)
			if !ok {
				apierr.WriteCode(w, http.StatusConflict, "storage_preview_changed", errors.New(http.StatusText(http.StatusConflict)))
				return
			}
			previews = append(previews, p)
		}
		apierr.WriteJSON(w, c.executeStorage(r.Context(), mirrors, machine, previews))
	}))
}
