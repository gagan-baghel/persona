package trackdispatch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"slices"
	"time"
)

// The options of each field.
var (
	trackUserInstructionOptions = []string{"", "space_md"}
	trackContextOptions         = []string{"engineering", "track", "none"}
	trackSupervisionOptions     = []string{"leaders", "routine", "none"}
	trackAssemblyOptions        = []string{"assistant", "track"}
	trackChannelOptions         = []string{"topics", "single"}
	trackPushCapOptions         = []string{assistantwire.LevelP0, assistantwire.LevelP1, assistantwire.LevelP2}
	trackDeepDefaultOptions     = []string{"quick", "deep"}
	trackEnterModeOptions       = []string{"none", "immersive"}
	trackTopicPolicyOptions     = []string{"new", "continue"}
)

// ParseKindConfig reads a kind's config from its stored JSON: a newer schema is errKindSchema, a field this manager does
// not know or an option it does not have is an error.
func ParseKindConfig(raw []byte, normalKindConfig func(assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error), errKindSchema error) (assistantwire.TrackKindConfig, error) {
	var head struct {
		Schema int `json:"schema"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return assistantwire.TrackKindConfig{}, err
	}
	if head.Schema > assistantwire.TrackKindSchema {
		return assistantwire.TrackKindConfig{}, errKindSchema
	}
	var c assistantwire.TrackKindConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return assistantwire.TrackKindConfig{}, err
	}
	return normalKindConfig(c)
}

// NormalKindConfig checks every field of c against its options, and gives it in a normal form (schema set, categories
// sorted, no nil lists). A usage rule looser than the assistant's own rules is an error.
func NormalKindConfig(c assistantwire.TrackKindConfig, trackTemplates []string, validTrackIcon func(string) bool, normalCategories func([]string) ([]string, bool), tightensUsage func(assistantwire.TrackUsageRule) error, errKindSchema error) (assistantwire.TrackKindConfig, error) {
	profile, err := spaceprofileadapt.Context(spaceprofileadapt.Record{Domain: c.Domain, Projects: c.Projects}, "")
	if err != nil {
		return c, err
	}
	c.Projects = profile.Projects
	if c.Schema == 0 {
		c.Schema = assistantwire.TrackKindSchema
	}
	if c.Schema > assistantwire.TrackKindSchema {
		return c, errKindSchema
	}
	if c.Schema < 0 {
		return c, errors.New("schema: not a version")
	}
	if !slices.Contains(trackTemplates, c.Template) {
		return c, fmt.Errorf("template: %q is not one of %v", c.Template, trackTemplates)
	}
	for _, f := range []struct {
		name, v string
		opts    []string
	}{
		{"user_instructions", c.UserInstructions, trackUserInstructionOptions},
		{"context", c.Context, trackContextOptions},
		{"supervision", c.Supervision, trackSupervisionOptions},
		{"assembly", c.Assembly, trackAssemblyOptions},
		{"attention.push_cap", c.Attention.PushCap, trackPushCapOptions},
		{"attention.deep_default", c.Attention.DeepDefault, trackDeepDefaultOptions},
		{"attention.enter_mode", c.Attention.EnterMode, trackEnterModeOptions},
	} {
		if !slices.Contains(f.opts, f.v) {
			return c, fmt.Errorf("%s: %q is not one of %q", f.name, f.v, f.opts)
		}
	}
	var ok bool
	if c.DefaultCategories, ok = kindCategories(c.DefaultCategories, normalCategories); !ok {
		return c, errors.New("default_categories: not an information category")
	}
	if c.TagFocus, ok = kindCategories(c.TagFocus, normalCategories); !ok {
		return c, errors.New("tag_focus: not an information category")
	}
	if c.Channels == nil {
		c.Channels = []string{}
	}
	for _, ch := range c.Channels {
		if !slices.Contains(trackChannelOptions, ch) {
			return c, fmt.Errorf("channels: %q is not one of %q", ch, trackChannelOptions)
		}
	}
	if c.Rhythms == nil {
		c.Rhythms = []assistantwire.TrackRhythm{}
	}
	for i, r := range c.Rhythms {
		if err := validRhythm(r); err != nil {
			return c, fmt.Errorf("rhythms[%d]: %w", i, err)
		}
	}
	if c.Usage == nil {
		c.Usage = []assistantwire.TrackUsageRule{}
	}
	for i, u := range c.Usage {
		if err := tightensUsage(u); err != nil {
			return c, fmt.Errorf("usage[%d]: %w", i, err)
		}
	}
	if !validTrackIcon(c.Sidebar.Icon) {
		return c, errors.New("sidebar.icon: not an icon token's name")
	}
	if len(c.Sidebar.Group) > 40 {
		return c, errors.New("sidebar.group: longer than 40 bytes")
	}
	if err := spaceprofileadapt.CheckWorkdirRoot(c.WorkDirRoot); err != nil {
		return c, err
	}
	return c, nil
}

// kindCategories is cats in a normal form (none: an empty list), and whether each is an information category.
func kindCategories(cats []string, normalCategories func([]string) ([]string, bool)) ([]string, bool) {
	out, ok := normalCategories(cats)
	if out == nil {
		out = []string{}
	}
	return out, ok
}

// validRhythm checks one scheduled task a kind gives its new tracks.
func validRhythm(r assistantwire.TrackRhythm) error {
	if r.Title == "" || len(r.Title) > 200 {
		return errors.New("title: empty or longer than 200 bytes")
	}
	if r.Prompt == "" || len(r.Prompt) > 4000 {
		return errors.New("prompt: empty or longer than 4000 bytes")
	}
	if _, err := schedule.ParseCron(r.Cron); err != nil {
		return fmt.Errorf("cron: %w", err)
	}
	if r.TZ != "" {
		if _, err := time.LoadLocation(r.TZ); err != nil {
			return fmt.Errorf("tz: %w", err)
		}
	}
	if !slices.Contains(trackTopicPolicyOptions, r.TopicPolicy) {
		return fmt.Errorf("topic_policy: %q is not one of %q", r.TopicPolicy, trackTopicPolicyOptions)
	}
	return nil
}

// EffectiveTrackConfig is a track's effective config: its kind's, with the track's own template and default categories
// and its override.
func EffectiveTrackConfig(kind assistantwire.TrackKindConfig, template string, cats []string, override []byte, normalKindConfig func(assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error), normalCategories func([]string) ([]string, bool)) (assistantwire.TrackKindConfig, error) {
	c, err := ApplyOverride(kind, override, normalKindConfig)
	if err != nil {
		return kind, err
	}
	c.Template = template
	var ok bool
	if c.DefaultCategories, ok = kindCategories(cats, normalCategories); !ok {
		return kind, errors.New("default_categories: not an information category")
	}
	return normalKindConfig(c)
}
