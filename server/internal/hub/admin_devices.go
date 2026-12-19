package hub

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/qrtext"
)

type ownerBindingsStore interface {
	OwnerBindings(context.Context, string) ([]db.OwnerBinding, error)
}

type ownerAutoEnrollmentsStore interface {
	OwnerAutoEnrollments(context.Context, string) ([]db.OwnerAutoEnrollment, error)
}

func (h *Hub) ownerBindingsStore() ownerBindingsStore {
	s, _ := h.store.(ownerBindingsStore)
	return s
}

func (h *Hub) ownerAutoEnrollmentsStore() ownerAutoEnrollmentsStore {
	s, _ := h.store.(ownerAutoEnrollmentsStore)
	return s
}

type adminDeviceOwner struct {
	Subject              *string `json:"owner_subject"`
	Revision             int64   `json:"binding_revision"`
	Revoked              bool    `json:"revoked"`
	Enrollable           bool    `json:"enrollable"`
	IneligibleReason     string  `json:"ineligible_reason,omitempty"`
	AutoEnrolled         bool    `json:"auto_enrolled,omitempty"`
	ApprovedByDeviceName string  `json:"approved_by_device_name,omitempty"`
}

type adminDevice struct {
	db.DeviceToken
	SharingOwner *adminDeviceOwner `json:"sharing_owner,omitempty"`
}

type adminDevicesResponse struct {
	Devices []adminDevice `json:"devices"`
}

func deviceIneligibleReason(role, kind string) string {
	switch {
	case kind == "link" || role == "link":
		return "link_credential"
	case role == "answer":
		return "answer_only_credential"
	case kind == "peer":
		return "peer_credential"
	case kind == "extension":
		return "extension_credential"
	case kind == "pair":
		return "pair_credential"
	case kind == "master" || kind == "manager":
		return "master_credential"
	default:
		return "restricted_credential"
	}
}

func deviceSharingOwner(tok db.DeviceToken, issuer string, binding *db.OwnerBinding) *adminDeviceOwner {
	if binding != nil {
		if binding.Issuer != "" && binding.Issuer != issuer {
			return &adminDeviceOwner{
				Revoked:          tok.RevokedAt != nil || binding.Revoked,
				IneligibleReason: "other_authority",
			}
		}
		revoked := tok.RevokedAt != nil || binding.Revoked
		if revoked {
			return &adminDeviceOwner{
				Subject:          binding.Subject,
				Revision:         binding.Revision,
				Revoked:          true,
				IneligibleReason: "revoked",
			}
		}
		if binding.Subject != nil {
			return &adminDeviceOwner{
				Subject:  binding.Subject,
				Revision: binding.Revision,
			}
		}
	}
	if tok.RevokedAt != nil {
		return &adminDeviceOwner{
			Revoked:          true,
			IneligibleReason: "revoked",
		}
	}
	if !db.OrdinaryOwnerCredential(tok.Role, tok.Kind) {
		return &adminDeviceOwner{
			IneligibleReason: deviceIneligibleReason(tok.Role, tok.Kind),
		}
	}
	return &adminDeviceOwner{Enrollable: true}
}

// The devices page: the credentials the hub has handed out, revoking one, and a QR code to pair a phone.

func (h *Hub) adminDeviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/devices", func(w http.ResponseWriter, r *http.Request) {
		if h.memberRefuses(w) {
			return
		}
		list := []db.DeviceToken{}
		if h.store != nil {
			var err error
			if list, err = h.store.DeviceTokens(r.Context()); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
		}
		var byID map[string]db.OwnerBinding
		var autoByID map[string]db.OwnerAutoEnrollment
		nameByID := make(map[string]string, len(list))
		for _, tok := range list {
			nameByID[tok.ID] = tok.Name
		}
		issuer := h.hubID()
		if bs := h.ownerBindingsStore(); bs != nil && issuer != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			rows, err := bs.OwnerBindings(ctx, issuer)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			byID = make(map[string]db.OwnerBinding, len(rows))
			for _, b := range rows {
				byID[b.CredentialID] = b
			}
			if as := h.ownerAutoEnrollmentsStore(); as != nil {
				if autoRows, err := as.OwnerAutoEnrollments(ctx, issuer); err == nil {
					autoByID = make(map[string]db.OwnerAutoEnrollment, len(autoRows))
					for _, e := range autoRows {
						autoByID[e.CredentialID] = e
					}
				}
			}
		}
		devices := make([]adminDevice, 0, len(list))
		for _, tok := range list {
			item := adminDevice{DeviceToken: tok}
			if byID != nil {
				var binding *db.OwnerBinding
				if b, ok := byID[tok.ID]; ok {
					binding = &b
				}
				item.SharingOwner = deviceSharingOwner(tok, issuer, binding)
				if item.SharingOwner != nil && item.SharingOwner.Subject != nil {
					if auto, ok := autoByID[tok.ID]; ok {
						item.SharingOwner.AutoEnrolled = true
						if auto.ApprovingCredentialID != "" {
							item.SharingOwner.ApprovedByDeviceName = nameByID[auto.ApprovingCredentialID]
						}
					}
				}
			}
			devices = append(devices, item)
		}
		writeJSON(w, adminDevicesResponse{Devices: devices})
	})
	mux.HandleFunc("DELETE /api/v1/admin/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		if h.memberRefuses(w) {
			return
		}
		if h.store == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("no database"))
			return
		}
		id := r.PathValue("id")
		ok, err := h.store.RevokeDeviceToken(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			writeErrCode(w, http.StatusNotFound, "not_found", errors.New("no such device"))
			return
		}
		h.revoked(id)
		h.sendRevocations(newlyReachable(nil, h.meshView()))
		h.logf("admin: device token %s revoked", id)
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/v1/admin/devices/pair", func(w http.ResponseWriter, r *http.Request) {
		if h.memberRefuses(w) {
			return
		}
		p, err := h.newPairCode(r.Context(), "")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		rows, size, err := qrtext.Rows(p.PairURL)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		h.logf("admin: pairing code for a phone")
		writeJSON(w, map[string]any{"pair_url": p.PairURL, "url": p.URL, "expires_at": p.ExpiresAt, "fp": p.FP,
			"qr": map[string]any{"size": size, "rows": rows}})
	})
}

// memberRefuses answers 409 member_hub for what the center manages for the whole group (devices): a member's admin
// page sends the user to the center's.
func (h *Hub) memberRefuses(w http.ResponseWriter) bool {
	if !h.isMember() {
		return false
	}
	c := h.centerID()
	name := h.hubNameOf(c)
	if name == "" {
		name = shortID(c)
	}
	writeErrCode(w, http.StatusConflict, "member_hub", i18n.Err("hub-admin_devices.member_hub", i18n.Args{"name": name}))
	return true
}
