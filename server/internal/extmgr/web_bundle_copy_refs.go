package extmgr

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	webBundleCopyTTL   = 30 * time.Second
	webBundleCopyLimit = 256
)

type webBundleCopy struct {
	use    extwire.WebBundleUse
	meta   extwire.WebBundleProtectedCopyRef
	value  []byte
	expiry *time.Timer
}

func (s *webBundleUses) dropCopyLocked(ref string) {
	if entry, ok := s.copies[ref]; ok {
		entry.expiry.Stop()
		clear(entry.value)
		delete(s.copies, ref)
	}
}

func (s *webBundleUses) storeCopy(lease *WebBundleLease, raw json.RawMessage) *extwire.WebBundleProtectedCopyRef {
	var payload wire.ProtectedCopy
	if wire.ValidateJSON("ProtectedCopy", raw) != nil || json.Unmarshal(raw, &payload) != nil || len(payload.Value) > 4096 ||
		strings.Contains(payload.Label, payload.Value) || strings.Contains(payload.Toast, payload.Value) {
		return nil
	}
	if payload.ClearAfterSeconds == 0 {
		payload.ClearAfterSeconds = 30
	}
	var token [16]byte
	rand.Read(token[:])
	ref := hex.EncodeToString(token[:])
	meta := extwire.WebBundleProtectedCopyRef{Ref: ref, ExpiresAt: time.Now().Add(webBundleCopyTTL),
		ClearAfterSeconds: payload.ClearAfterSeconds, Label: payload.Label, Toast: payload.Toast}
	encoded, err := json.Marshal(extwire.WebBundleActionResponse{ProtectedCopy: &meta})
	if err != nil || len(encoded) > extwire.WebBundleActionBytesMost {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if lease.Context().Err() != nil {
		return nil
	}
	if len(s.copies) >= webBundleCopyLimit {
		now := time.Now()
		for key, entry := range s.copies {
			if !now.Before(entry.meta.ExpiresAt) {
				s.dropCopyLocked(key)
			}
		}
		if len(s.copies) >= webBundleCopyLimit {
			return nil
		}
	}
	if s.copies == nil {
		s.copies = make(map[string]webBundleCopy)
	}
	expiry := time.AfterFunc(time.Until(meta.ExpiresAt), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.dropCopyLocked(ref)
	})
	s.copies[ref] = webBundleCopy{use: lease.use, meta: meta, value: []byte(payload.Value), expiry: expiry}
	return &meta
}

func (s *webBundleUses) takeCopy(lease *WebBundleLease, ref string) (extwire.WebBundleCopyRefConsumeResponse, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.copies[ref]
	if !ok || entry.use != lease.use || lease.Context().Err() != nil {
		return extwire.WebBundleCopyRefConsumeResponse{}, false
	}
	defer s.dropCopyLocked(ref)
	if !time.Now().Before(entry.meta.ExpiresAt) {
		return extwire.WebBundleCopyRefConsumeResponse{}, false
	}
	return extwire.WebBundleCopyRefConsumeResponse{Text: string(entry.value), Sensitive: true,
		ClearAfterSeconds: entry.meta.ClearAfterSeconds, Label: entry.meta.Label, Toast: entry.meta.Toast}, true
}

func (h *Manager) protectWebBundleCopy(w http.ResponseWriter, r *http.Request, lease *WebBundleLease, raw json.RawMessage) {
	defer clear(raw)
	if err := lease.Check(); err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	ref := h.webBundleUses.storeCopy(lease, raw)
	if ref == nil {
		writeExtensionResponseError(w, r, http.StatusBadGateway, "web_bundle_action_failed", i18n.Err("web-bundle.action_failed"))
		return
	}
	writeJSON(w, extwire.WebBundleActionResponse{ProtectedCopy: ref})
}

func (h *Manager) consumeWebBundleCopy(w http.ResponseWriter, r *http.Request, lease *WebBundleLease) {
	if err := lease.Check(); err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	result, ok := h.webBundleUses.takeCopy(lease, r.PathValue("ref"))
	if !ok {
		writeExtensionResponseError(w, r, http.StatusNotFound, "web_bundle_copy_ref_gone", i18n.Err("web-bundle.copy_ref_gone"))
		return
	}
	writeJSON(w, result)
}
