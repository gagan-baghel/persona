package proto

import "encoding/json"

// SessionSpaceRole is Session.SpaceRole: the PaneSpaceRole of the space a session is in, in one byte so that it fits
// Session's flags (like TitleSource). Its JSON is the PaneSpaceRole string ("home"), left out for an ordinary space; a
// role this side does not know decodes as an ordinary space, as a client reads an unknown PaneSpaceRole.
type SessionSpaceRole uint8

const (
	SessionSpaceOrdinary SessionSpaceRole = iota
	SessionSpaceHome
)

// SessionSpaceRoleOf is role as a session's space role.
func SessionSpaceRoleOf(role PaneSpaceRole) SessionSpaceRole {
	if role == PaneSpaceRoleHome {
		return SessionSpaceHome
	}
	return SessionSpaceOrdinary
}

// PaneSpaceRole is the role as the pane listing writes it, "" for an ordinary space.
func (r SessionSpaceRole) PaneSpaceRole() PaneSpaceRole {
	if r == SessionSpaceHome {
		return PaneSpaceRoleHome
	}
	return ""
}

func (r SessionSpaceRole) MarshalJSON() ([]byte, error) { return json.Marshal(r.PaneSpaceRole()) }

func (r *SessionSpaceRole) UnmarshalJSON(b []byte) error {
	var role PaneSpaceRole
	if err := json.Unmarshal(b, &role); err != nil {
		return err
	}
	*r = SessionSpaceRoleOf(role)
	return nil
}
