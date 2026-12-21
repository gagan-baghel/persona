package trackdispatch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The fields a track may set apart from its kind (config_override). Template and default categories are the track's
// own columns, not part of its override.
var trackOverridable = []string{"tag_focus", "rhythms", "attention", "usage", "capture_target", "sidebar", "supervisor", "workdir_root", "dispatch", "domain", "projects", "context", "supervision", "assembly"}

// ApplyOverride is kind config c with what a track sets apart (override, a JSON object of trackOverridable
// fields; the sidebar's icon only). The track's usage rules come on top of its kind's, so a track can only tighten.
func ApplyOverride(c assistantwire.TrackKindConfig, override []byte, normalKindConfig func(assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error)) (assistantwire.TrackKindConfig, error) {
	if len(bytes.TrimSpace(override)) == 0 {
		return c, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(override, &fields); err != nil {
		return c, fmt.Errorf("config_override: %w", err)
	}
	strict := func(raw json.RawMessage, v any) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		return dec.Decode(v)
	}
	out := c
	out.Usage = slices.Clone(c.Usage)
	for name, raw := range fields {
		var err error
		switch name {
		case "domain":
			err = strict(raw, &out.Domain)
		case "projects":
			out.Projects = nil
			err = strict(raw, &out.Projects)
		case "context":
			err = strict(raw, &out.Context)
		case "supervision":
			err = strict(raw, &out.Supervision)
		case "assembly":
			err = strict(raw, &out.Assembly)
		case "space_privacy":
			err = strict(raw, &out.SpacePrivacy)
		case "tag_focus":
			err = strict(raw, &out.TagFocus)
		case "rhythms":
			out.Rhythms = nil
			err = strict(raw, &out.Rhythms)
		case "attention":
			err = strict(raw, &out.Attention) // only the fields given change
		case "usage":
			var more []assistantwire.TrackUsageRule
			if err = strict(raw, &more); err == nil {
				out.Usage = append(out.Usage, more...)
			}
		case "capture_target":
			err = strict(raw, &out.CaptureTarget)
		case "supervisor": // legacy rows awaiting migration
			err = spaceprofileadapt.CheckSupervisorJSON(string(raw))
		case "sidebar":
			var sb struct {
				Icon *string `json:"icon"`
			}
			if err = strict(raw, &sb); err == nil && sb.Icon != nil {
				out.Sidebar.Icon = *sb.Icon
			}
		case "workdir_root":
			err = strict(raw, &out.WorkDirRoot)
		case "dispatch":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				out.Dispatch = nil
			} else {
				var dp assistantwire.TrackDispatchDefaults
				if out.Dispatch != nil {
					dp = *out.Dispatch
				}
				if err = strict(raw, &dp); err == nil {
					out.Dispatch = &dp
				}
			}
		default:
			return c, fmt.Errorf("config_override: a track cannot set %q (only %q)", name, trackOverridable)
		}
		if err != nil {
			return c, fmt.Errorf("config_override.%s: %w", name, err)
		}
	}
	out, err := normalKindConfig(out)
	if err != nil {
		return c, fmt.Errorf("config_override: %w", err)
	}
	return out, nil
}

func ApplyEdit(row db.Track, in assistantwire.TrackChange) db.Track {
	if in.Title != nil {
		row.Title = strings.TrimSpace(*in.Title)
	}
	if in.Icon != nil {
		row.Icon = *in.Icon
	}
	if in.Description != nil {
		row.Description = *in.Description
	}
	if in.DefaultCategories != nil {
		row.DefaultCategories = *in.DefaultCategories
	}
	if in.Template != nil {
		row.Template = *in.Template
	}
	if in.Archived != nil {
		switch {
		case *in.Archived && row.ArchivedAt == nil:
			now := time.Now().UTC()
			row.ArchivedAt = &now
		case !*in.Archived:
			row.ArchivedAt = nil
		}
	}
	return row
}
