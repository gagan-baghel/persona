package publicshare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// hashToken is the sha256-hex credential hash the root auth model uses. It is
// the same digest as reviewTokenHash in access.go; kept local for the caller
// admission path's historical name.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// captureHumanSubmission runs before to-do, project or model-context augmentation.
// A cached principal or a caller-supplied provenance descriptor is not evidence.
// The brief DB admission is released here, never held across session startup.
//
// The trusted-submission context key itself is owned by the root delegation
// protocol (held_starts.go/fleet_link.go/project_review.go read it), so storing
// and reading the submission goes through the Host key bridge.
func (h *Sharing) captureHumanSubmission(r *http.Request, text string) *http.Request {
	id, role, _, ok := h.host.Principal(r.Context())
	if !ok || id == "" || role != roleFullShare || !h.host.HasStore() || h.host.IsMember() {
		return r
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return r
	}
	hash := hashToken(strings.TrimPrefix(auth, "Bearer "))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	token, err := h.host.DeviceTokenByHash(ctx, hash)
	if err != nil || token == nil || token.ID != id || token.Role != roleFullShare || token.Kind == "link" {
		return r
	}
	caller := devicewire.Caller{Kind: devicewire.CallerKindDevice, Issuer: h.host.HubID(), CredentialID: devicewire.CredentialID(token.ID), AdmissionID: devicewire.AdmissionID(rand.Text())}
	if s := h.host.OwnerAuth(); s != nil {
		if binding, release, err := s.AdmitOwner(ctx, h.host.HubID(), hash); err == nil {
			caller.OwnerSubject = *binding.Subject
			caller.BindingRevision = binding.Revision
			release()
		}
	}
	out := devicewire.WithCaller(r.Context(), caller)
	submission := devicewire.Submission{ID: devicewire.SubmissionID(rand.Text()), Kind: devicewire.SubmissionKindHumanInput, OriginalText: text}
	out = h.host.WithTrustedSubmission(out, submission)
	return r.WithContext(out)
}

// captureOwnerAnswer reuses full-device admission, without carrying a human
// message submission. Owner-only operations also check the enrolled device binding.
func (h *Sharing) captureOwnerAnswer(r *http.Request) *http.Request {
	admitted := h.captureHumanSubmission(r, "")
	if _, ok := h.host.TrustedSubmission(admitted.Context()); ok {
		ctx := devicewire.WithCaller(r.Context(), devicewire.CallerOf(admitted.Context()))
		return r.WithContext(devicewire.WithOwnerAnswer(ctx))
	}
	return r
}
