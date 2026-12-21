// Package wire defines the value formats shared by the Lark sync algorithms
// and the runtime that reads and writes their cursors.
//
//persona:layer contract
package wire

import "time"

// LinkStatus is the last attempt recorded for a queued document.
type LinkStatus string

const (
	LinkPending      LinkStatus = ""
	LinkForbidden    LinkStatus = "forbidden"
	LinkScopeMissing LinkStatus = "scope_missing"
	LinkFailed       LinkStatus = "failed"
)

func (s LinkStatus) Valid() bool {
	switch s {
	case LinkPending, LinkForbidden, LinkScopeMissing, LinkFailed:
		return true
	}
	return false
}

// ObjectType identifies a cloud object in a link or a stored queue entry.
// Unknown values remain readable when replaying a newer cursor.
type ObjectType string

const (
	ObjDocx     ObjectType = "docx"
	ObjDoc      ObjectType = "doc"
	ObjSheet    ObjectType = "sheet"
	ObjBitable  ObjectType = "bitable"
	ObjFile     ObjectType = "file"
	ObjMindnote ObjectType = "mindnote"
	ObjSlides   ObjectType = "slides"
	ObjWiki     ObjectType = "wiki"
	ObjMinutes  ObjectType = "minutes"
)

func (t ObjectType) Valid() bool {
	switch t {
	case ObjDocx, ObjDoc, ObjSheet, ObjBitable, ObjFile, ObjMindnote, ObjSlides, ObjWiki, ObjMinutes:
		return true
	}
	return false
}

// PendingLink retains the JSON layout of the binding's linked-document queue.
type PendingLink struct {
	Token         string     `json:"token"`
	ObjType       ObjectType `json:"obj_type"`
	URL           string     `json:"url,omitempty"`
	Alias         string     `json:"alias,omitempty"`
	Title         string     `json:"title,omitempty"`
	Entries       []string   `json:"entries,omitempty"`
	Signals       []string   `json:"signals,omitempty"`
	Edited        int64      `json:"edited,omitempty"`
	MessageAt     int64      `json:"message_at,omitempty"`
	Backfill      bool       `json:"backfill,omitempty"`
	Status        LinkStatus `json:"status,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	LastAttemptAt int64      `json:"last_attempt_at,omitempty"`
	RetryAfter    int64      `json:"retry_after,omitempty"`
	Attempts      int        `json:"attempts,omitempty"`
}

// PendingLinksState is the JSON envelope for the linked-document queue.
type PendingLinksState struct {
	AuthEpoch string        `json:"auth_epoch,omitempty"`
	Items     []PendingLink `json:"items,omitempty"`
}

// LinkCandidate describes a historical reference before it joins the queue.
type LinkCandidate struct {
	Token     string
	ObjType   ObjectType
	URL       string
	MessageAt time.Time
}

// LinkReference is a URL found in an external item and its timestamp.
type LinkReference struct {
	URL string
	At  time.Time
}
