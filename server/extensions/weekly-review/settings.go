package weeklyreview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

const settingKey = "settings"

func defaultSettings() reviewSettings {
	return reviewSettings{
		Enabled: false, Weekday: 5, Time: "17:00",
		Sources: reviewSettingsSources{
			Todos: true, Assistant: true, Conversations: true, Agents: true, Chats: true, Knowledge: true,
		},
		Call: reviewCallModeRing,
	}
}

func settingsOf(stored json.RawMessage) reviewSettings {
	if len(stored) == 0 {
		return defaultSettings()
	}
	settings, err := parseSettings(stored, defaultSettings())
	if err != nil {
		return defaultSettings()
	}
	return settings
}

func parseSettings(raw json.RawMessage, base reviewSettings) (reviewSettings, error) {
	var settings reviewSettings
	if err := strictFields(raw, []string{"enabled", "weekday", "time", "sources"}, "call"); err != nil {
		return settings, err
	}
	var top struct {
		Enabled *bool                      `json:"enabled"`
		Weekday int                        `json:"weekday"`
		Time    string                     `json:"time"`
		Sources map[string]json.RawMessage `json:"sources"`
		Call    json.RawMessage            `json:"call"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&top); err != nil {
		return settings, err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return settings, errors.New("unexpected trailing JSON value")
	}
	if top.Enabled == nil {
		return settings, errors.New("enabled must be true or false")
	}
	if top.Sources == nil {
		return settings, errors.New("sources must be an object")
	}
	settings.Enabled, settings.Weekday, settings.Time, settings.Sources, settings.Call = *top.Enabled, top.Weekday, top.Time, base.Sources, base.Call
	if top.Call != nil {
		var mode *reviewCallMode
		if err := json.Unmarshal(top.Call, &mode); err != nil || mode == nil || !mode.Valid() {
			return settings, errors.New(`call must be "ring" or "notify"`)
		}
		settings.Call = *mode
	}
	if settings.Call == (reviewCallMode{}) {
		settings.Call = reviewCallModeRing
	}
	for name, on := range map[string]*bool{
		"todos": &settings.Sources.Todos, "assistant": &settings.Sources.Assistant, "conversations": &settings.Sources.Conversations,
		"agents": &settings.Sources.Agents, "chats": &settings.Sources.Chats, "knowledge": &settings.Sources.Knowledge,
	} {
		raw, ok := top.Sources[name]
		if !ok {
			continue
		}
		var flag *bool
		if err := json.Unmarshal(raw, &flag); err != nil || flag == nil {
			return settings, fmt.Errorf("sources.%s must be true or false", name)
		}
		*on = *flag
	}
	if settings.Weekday < 1 || settings.Weekday > 7 {
		return settings, errors.New("weekday must be 1 (Monday) to 7 (Sunday)")
	}
	if _, ok := clockOf(settings.Time); !ok {
		return settings, errors.New(`time must be "HH:MM", 00:00 to 23:59`)
	}
	return settings, nil
}

func strictFields(raw json.RawMessage, required []string, optional ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return errors.New("must be an object with " + strings.Join(required, ", "))
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return errors.New(name + " is missing")
		}
	}
	for name := range fields {
		if !slices.Contains(required, name) && !slices.Contains(optional, name) {
			return errors.New("only " + strings.Join(append(slices.Clone(required), optional...), ", ") + " are allowed")
		}
	}
	return nil
}

func storedSettings(settings reviewSettings) json.RawMessage {
	if settings.Call == reviewCallModeRing {
		settings.Call = reviewCallMode{}
	}
	raw, _ := json.Marshal(settings)
	return raw
}

func clockOf(value string) (int, bool) {
	at, err := time.Parse("15:04", value)
	if err != nil || len(value) != 5 {
		return 0, false
	}
	return at.Hour()*60 + at.Minute(), true
}
