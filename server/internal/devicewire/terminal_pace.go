package devicewire

import (
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// TerminalPace is an optional client hint. The zero value uses the mobile-safe cadence.
type TerminalPace string

const (
	TerminalPaceDesktopLocal  TerminalPace = "desktop_local"
	TerminalPaceDesktopRemote TerminalPace = "desktop_remote"
	TerminalPaceMobile        TerminalPace = "mobile"
)

func (p *TerminalPace) UnmarshalJSON(data []byte) error {
	var value string
	*p = ""
	if json.Unmarshal(data, &value) == nil {
		switch pace := TerminalPace(value); pace {
		case TerminalPaceDesktopLocal, TerminalPaceDesktopRemote, TerminalPaceMobile:
			*p = pace
		}
	}
	return nil
}

// Gap is the target time between writes on an uncongested link.
func (p TerminalPace) Gap() time.Duration {
	switch p {
	case TerminalPaceDesktopLocal:
		return 8 * time.Millisecond
	case TerminalPaceDesktopRemote:
		return 16 * time.Millisecond
	default:
		return 30 * time.Millisecond
	}
}

// MethodTerminalPace updates a live stream's target without starting another watch.
const MethodTerminalPace = "terminal.pace"

type TerminalPaceParams struct {
	SessionID wireids.SessionID `json:"session_id"`
	Pace      TerminalPace      `json:"pace,omitempty"`
}
