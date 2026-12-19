package extwire

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type NotifyCollapseID string
type NotifyActionState string

func NotifyHandOverID(installation string, key wire.NotifyOccurrenceKey) string {
	digest := sha256.Sum256([]byte(installation + "\x00" + string(key)))
	return "notify-ext:" + hex.EncodeToString(digest[:])
}

func ValidReviewWeek(ref string) bool {
	if len(ref) != 8 || ref[4:6] != "-W" {
		return false
	}
	for _, digit := range ref[:4] + ref[6:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	year, _ := strconv.Atoi(ref[:4])
	week, _ := strconv.Atoi(ref[6:])
	_, last := time.Date(year, time.December, 28, 0, 0, 0, 0, time.UTC).ISOWeek()
	return year > 0 && week > 0 && week <= last
}

// Notification levels a caller may ask for (UNNotificationInterruptionLevel). "critical" needs an Apple entitlement and
// is not offered; "passive" never alerts, which is not what this is for.
const (
	LevelActive        = "active"
	LevelTimeSensitive = "time-sensitive"
)

// NotifyRequest is the body of POST /api/v1/notify.
type NotifyRequest struct {
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	MachineID wireids.MachineID `json:"machine_id,omitempty"`
	SessionID wireids.SessionID `json:"session_id,omitempty"`
	Route     string            `json:"route,omitempty"`
	Level     string            `json:"level,omitempty"` // active (default) | time-sensitive
	// ID: the same id again replaces the earlier alert on the phone (apns-collapse-id) instead of stacking.
	ID NotifyCollapseID `json:"id,omitempty"`
	// Silent: no sound (`personad notify --silent`, docs/integrations/script-cli.md).
	Silent bool `json:"silent,omitempty"`
	// PushLevel is the ln-mode urgency: "P0" (must interrupt), "P1" (default; held for briefings in ln mode) or
	// "P2" (silent in ln mode). It is separate from Level, the APNs interruption level.
	PushLevel string `json:"push_level,omitempty"`

	// Extension notification: only accepted when the caller is an extension token (roleExtension, with the notify scope).
	UI      string              `json:"ui,omitempty"`
	State   NotifyActionState   `json:"state,omitempty"`
	Actions []wire.NotifyAction `json:"actions,omitempty"`
	// Category is the id of one of the extension's declared notification_categories (#13402, design 6.4). Extension
	// callers only; the hub resolves it against the caller's manager report (mute switch, default priority, the two
	// 400 codes). It is echoed in extension_notification.category for every accepted categorized alert.
	Category string `json:"category,omitempty"`

	OccurrenceKey wire.NotifyOccurrenceKey `json:"occurrence_key,omitempty"`
	Destination   *wire.NotifyDestination  `json:"destination,omitempty"`
	Link          string                   `json:"-"`
	CategoryOff   bool                     `json:"-"`
}

var notifyCategoryIDPattern = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`) })
var occurrencePattern = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-zA-Z0-9._:+-]{1,192}$`) })

const (
	NotifyTitleMost = 120
	NotifyBodyMost  = 1000
	// NotifyIDMost leaves room for notifyCollapse's prefix inside APNs' 64-byte apns-collapse-id.
	NotifyIDMost  = 56
	NotifyRefMost = 128 // machine_id, session_id
	notifyUIMost  = 128 // extension ui contribution id
	// notifyStateMost bounds state payload passed to ui.action.
	notifyStateMost                  = 2000
	notifyActionsMax                 = 3
	notifyActionIDMost               = 128
	notifyActionTitleMost            = 40
	notifyActionInputPlaceholderMost = 80
)

func (r *NotifyRequest) Validate() error {
	r.Title, r.Body = strings.TrimSpace(r.Title), strings.TrimSpace(r.Body)
	switch {
	case r.Title == "" && r.Body == "":
		return errors.New("title or body is required")
	case utf8.RuneCountInString(r.Title) > NotifyTitleMost:
		return errors.New("title is too long")
	case utf8.RuneCountInString(r.Body) > NotifyBodyMost:
		return errors.New("body is too long")
	case len(r.ID) > NotifyIDMost:
		return errors.New("id is too long")
	case len(r.MachineID) > NotifyRefMost || len(r.SessionID) > NotifyRefMost:
		return errors.New("machine_id or session_id is too long")
	case (r.MachineID == "") != (r.SessionID == ""):
		return errors.New("machine_id and session_id go together")
	case r.OccurrenceKey != "" && !occurrencePattern().MatchString(string(r.OccurrenceKey)):
		return errors.New("invalid notification occurrence")
	case (r.OccurrenceKey != "" || r.Destination != nil) && r.Route != "":
		return errors.New("a notification occurrence or destination cannot include a route")
	case r.Destination != nil && (!ValidReviewWeek(r.Destination.Review) || r.MachineID != "" || r.UI != "" || r.State != ""):
		return errors.New("invalid review destination")
	case r.Route != "" && !validNotifyRoute(r.Route):
		return errors.New("route must be a same-origin path of at most 256 bytes")
	}
	switch r.Level {
	case "":
		r.Level = LevelActive
	case LevelActive, LevelTimeSensitive:
	default:
		return errors.New("level must be active or time-sensitive")
	}
	switch r.PushLevel {
	case "":
		r.PushLevel = string(wire.NotificationPriorityP1)
	case string(wire.NotificationPriorityP0), string(wire.NotificationPriorityP1), string(wire.NotificationPriorityP2):
	default:
		return errors.New("push_level must be P0, P1 or P2")
	}

	if r.Category != "" && !notifyCategoryIDPattern().MatchString(r.Category) {
		return errors.New("category is not a category id")
	}

	r.UI = strings.TrimSpace(r.UI)
	if len(r.UI) > notifyUIMost {
		return errors.New("ui is too long")
	}
	if len(r.State) > notifyStateMost {
		return errors.New("state is too long")
	}
	if len(r.Actions) > notifyActionsMax {
		return errors.New("actions cannot have more than 3 buttons")
	}
	seen := make(map[string]bool, len(r.Actions))
	for i := range r.Actions {
		a := &r.Actions[i]
		a.ID, a.Title = strings.TrimSpace(a.ID), strings.TrimSpace(a.Title)
		if a.ID == "" {
			return errors.New("action id is required")
		}
		if len(a.ID) > notifyActionIDMost {
			return errors.New("action id is too long")
		}
		if seen[a.ID] {
			return errors.New("action ids must be unique")
		}
		seen[a.ID] = true
		if a.Title == "" {
			return errors.New("action title is required")
		}
		if utf8.RuneCountInString(a.Title) > notifyActionTitleMost {
			return errors.New("action title is too long")
		}
		switch a.Role {
		case "", "normal", "destructive":
		default:
			return errors.New("action role must be normal or destructive")
		}
		if a.Input != nil && utf8.RuneCountInString(a.Input.Placeholder) > notifyActionInputPlaceholderMost {
			return errors.New("action input placeholder is too long")
		}
	}
	if r.Destination != nil {
		r.Link = "/reviews/" + r.Destination.Review
	}
	return nil
}

func validNotifyRoute(route string) bool {
	valid := func(s string) bool {
		return strings.HasPrefix(s, "/") && !strings.Contains(s, "//") && !strings.Contains(s, "..") &&
			!strings.ContainsFunc(s, func(r rune) bool { return r == '\\' || unicode.IsControl(r) || unicode.IsSpace(r) })
	}
	if len(route) > 256 || !valid(route) {
		return false
	}
	decoded, err := url.PathUnescape(route)
	return err == nil && utf8.ValidString(decoded) && valid(decoded)
}
