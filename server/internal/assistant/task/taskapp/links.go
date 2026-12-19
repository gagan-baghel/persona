package taskapp

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// ManagedLink identifies links edited by their owning workflow.
func ManagedLink(kind, ref string) bool {
	return kind == db.PersonalTodoLinkKind || kind == db.TaskLinkInboxItemKind || kind == db.TaskLinkExternalBindingKind ||
		strings.HasPrefix(ref, db.TaskLinkInboxRefPrefix) || strings.HasPrefix(ref, db.TaskLinkBindingRefPrefix)
}

// LinkRecord projects one stored link for task details and write responses.
func LinkRecord(l db.TaskLinkRow) assistantwire.TaskLinkRecord {
	kind := l.Kind
	if kind == db.TaskLinkInboxItemKind && l.URL != "" {
		if _, codeKind, ok := NormalizeTaskLinkURL(l.URL); ok {
			kind = codeKind
		}
	}
	return assistantwire.TaskLinkRecord{
		ID: assistantwire.TaskLinkID(l.ID), Kind: assistantwire.TaskLinkKind(kind), ExternalRef: l.ExternalRef, SourceExtension: l.SourceExtension,
		Role: assistantwire.TaskLinkRole(l.Role.String()), DeliveryState: assistantwire.TaskLinkDeliveryState(l.DeliveryState), Label: l.Label, URL: l.URL,
		Meta: assistantwire.TaskLinkMetadata(l.MetaJSON), CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}

// LinkAttributes validates fields shared by generic Task link writers.
func LinkAttributes(in assistantwire.TaskLinkInput) (db.TaskLinkAttributes, error) {
	var role db.TaskLinkRole
	switch in.Role {
	case "", assistantwire.TaskLinkRoleReference:
		role = db.TaskLinkReference()
	case assistantwire.TaskLinkRoleContext:
		role = db.TaskLinkContext()
	case assistantwire.TaskLinkRoleDelivery:
		role = db.TaskLinkDelivery()
	default:
		return db.TaskLinkAttributes{}, db.ErrInvalidTaskLinkRole
	}
	if in.DeliveryState != "" && role != db.TaskLinkDelivery() {
		return db.TaskLinkAttributes{}, errors.New("delivery_state requires a delivery link")
	}
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return db.TaskLinkAttributes{}, errors.New("url must be an absolute HTTP(S) URL")
		}
	}
	return db.TaskLinkAttributes{
		Role: role, DeliveryState: string(in.DeliveryState), Label: in.Label, URL: in.URL, MetaJSON: json.RawMessage(in.Meta),
	}, nil
}
