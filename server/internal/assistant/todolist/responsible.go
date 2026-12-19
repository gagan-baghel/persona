package todolist

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
)

const (
	ResponsibleNameMax = 200
	ResponsibleHintMax = 256
)

// CloneResponsible copies an optional external responsible party.
func CloneResponsible(r *db.TodoResponsible) *db.TodoResponsible {
	if r == nil {
		return nil
	}
	c := *r
	return &c
}

// CleanResponsible validates and normalizes an external responsible party.
func CleanResponsible(r db.TodoResponsible) (db.TodoResponsible, error) {
	r.Kind = strings.ToLower(strings.TrimSpace(r.Kind))
	if r.Kind != db.ResponsibleSession && r.Kind != db.ResponsiblePerson {
		return db.TodoResponsible{}, fmt.Errorf("responsible.kind must be %q or %q", db.ResponsibleSession, db.ResponsiblePerson)
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return db.TodoResponsible{}, errors.New("responsible.name cannot be empty")
	}
	if utf8.RuneCountInString(r.Name) > ResponsibleNameMax {
		return db.TodoResponsible{}, fmt.Errorf("responsible.name is longer than %d characters", ResponsibleNameMax)
	}
	r.MachineID = strings.TrimSpace(r.MachineID)
	if utf8.RuneCountInString(r.MachineID) > ResponsibleHintMax {
		return db.TodoResponsible{}, fmt.Errorf("responsible.machine_id is longer than %d characters", ResponsibleHintMax)
	}
	r.SessionID = strings.TrimSpace(r.SessionID)
	if utf8.RuneCountInString(r.SessionID) > ResponsibleHintMax {
		return db.TodoResponsible{}, fmt.Errorf("responsible.session_id is longer than %d characters", ResponsibleHintMax)
	}
	return r, nil
}

// ParseResponsiblePatch parses an optional responsible field: omitted, null to clear, or an object to validate.
func ParseResponsiblePatch(raw json.RawMessage) (set bool, val *db.TodoResponsible, err error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false, nil, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return true, nil, nil
	}
	if trimmed[0] != '{' {
		return false, nil, errors.New("responsible must be an object or null")
	}
	var in db.TodoResponsible
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return false, nil, fmt.Errorf("responsible: %w", err)
	}
	clean, err := CleanResponsible(in)
	if err != nil {
		return false, nil, err
	}
	return true, &clean, nil
}

// FormatResponsibleHints renders optional machine/session hints for plain-text tool output.
func FormatResponsibleHints(r *db.TodoResponsible) string {
	if r == nil {
		return ""
	}
	switch {
	case r.MachineID != "" && r.SessionID != "":
		return r.MachineID + "/" + r.SessionID
	case r.MachineID != "":
		return "machine " + r.MachineID
	case r.SessionID != "":
		return "session " + r.SessionID
	default:
		return ""
	}
}
