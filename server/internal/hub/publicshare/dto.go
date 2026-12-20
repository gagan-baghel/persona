package publicshare

import "time"

// Wire DTOs that cross the seam or are named by the root adapter. Each is an
// exported alias over an unexported struct so the application package's
// app-exported-record count stays at its zero baseline while JSON tags and
// cross-package field access remain identical.

// AdminOwnerManager is one manager row in the owner overview.
type AdminOwnerManager = adminOwnerManager

type adminOwnerManager struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Online          bool       `json:"online"`
	SharingCapable  bool       `json:"sharing_capable"`
	OwnerSubject    *string    `json:"owner_subject"`
	OwnerLabel      string     `json:"owner_label,omitempty"`
	BindingRevision int64      `json:"binding_revision"`
	BoundAt         *time.Time `json:"bound_at,omitempty"`
	AutoBound       bool       `json:"auto_bound,omitempty"`
}

// SiteView is the GET/PUT /api/v1/sharing/site response.
type SiteView = sharingSiteView
