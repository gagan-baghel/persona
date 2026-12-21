// Package inboxrun implements zero-token Inbox automation: a scheduled command
// source whose stdout records become Inbox items without the triage model, and a
// run-script rule action whose verdict files, FYIs or escalates a matching item.
//
// It is an application component: the root assistant package wires it through a
// narrow Host, and the component never imports the root package (that would be a
// cycle). All configuration and audit records live in manager settings KV, so no
// database migration is needed for the first slice.
//
//persona:layer application
package inboxrun

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Setting keys are manager settings KV keys (the same store inbox_policies uses).
// They mirror the catalog keys in the settings package's standalone file.
const (
	ConfigKey = "assistant.inbox_automation"
	AuditKey  = "assistant.inbox_automation_audit"
)

// SourceID is the Inbox source every command-source item is filed under.
const SourceID = "command"

// Bounds keep registrations and runs bounded. They are deliberately tight.
const (
	MinIntervalSeconds = 60
	MaxIntervalSeconds = 24 * 3600
	MinTimeoutSeconds  = 1
	MaxTimeoutSeconds  = 300
	DefaultTimeoutSecs = 30
	MaxCommandArgs     = 32
	MaxArgLength       = 4096
	MaxPathLength      = 1024
	// MaxOutputBytes caps each command/script stdout and stderr capture.
	MaxOutputBytes = 256 << 10 // 256 KiB
	// MaxRecordBytes caps one parsed record's retained text.
	MaxRecordBytes = 8 << 10
	// MaxAuditEntries bounds the ring of persisted run records.
	MaxAuditEntries = 200
	// MaxTitleLength is the title kept on an item.
	MaxTitleLength = 200
)

// Formats a command source can parse.
const (
	FormatJSONL = "jsonl"
	FormatLines = "lines"
)

// Deterministic tiers a command source assigns without the triage model.
const (
	TierAction = "action"
	TierFYI    = "fyi"
	TierNoise  = "noise"
)

// Verdict actions a registered script may return.
const (
	VerdictDone     = "done"
	VerdictFYI      = "fyi"
	VerdictEscalate = "escalate"
)

// ValidTagKeys are the tag keys mutes/policies understand.
var ValidTagKeys = map[string]bool{"repo": true, "chat": true, "sender": true}

// NormalizeConfig fills defaults and trims fields. It does not validate paths.
func NormalizeConfig(c *Config) {
	if c == nil {
		return
	}
	for i := range c.Sources {
		s := &c.Sources[i]
		s.ID = strings.TrimSpace(s.ID)
		s.Name = strings.TrimSpace(s.Name)
		s.Command = strings.TrimSpace(s.Command)
		s.Format = strings.TrimSpace(s.Format)
		if s.Format == "" {
			s.Format = FormatLines
		}
		s.Tier = strings.TrimSpace(s.Tier)
		if s.Tier == "" {
			s.Tier = TierAction
		}
		if s.TimeoutSeconds <= 0 {
			s.TimeoutSeconds = DefaultTimeoutSecs
		}
		s.Args = cleanArgs(s.Args)
		for j := range s.Tags {
			s.Tags[j].Key = strings.TrimSpace(s.Tags[j].Key)
			s.Tags[j].Value = strings.TrimSpace(s.Tags[j].Value)
			s.Tags[j].Name = strings.TrimSpace(s.Tags[j].Name)
		}
	}
	for i := range c.Scripts {
		s := &c.Scripts[i]
		s.ID = strings.TrimSpace(s.ID)
		s.Name = strings.TrimSpace(s.Name)
		s.Path = strings.TrimSpace(s.Path)
		if s.TimeoutSeconds <= 0 {
			s.TimeoutSeconds = DefaultTimeoutSecs
		}
		s.Args = cleanArgs(s.Args)
	}
	for i := range c.Rules {
		r := &c.Rules[i]
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		r.Source = strings.TrimSpace(r.Source)
		r.Tag = strings.TrimSpace(r.Tag)
		r.Value = strings.TrimSpace(r.Value)
		r.ScriptID = strings.TrimSpace(r.ScriptID)
	}
}

func cleanArgs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

// ValidateConfig checks the whole registration and returns the first problem. It is
// the server-side boundary: callers must persist only a valid config.
func ValidateConfig(c Config) error {
	NormalizeConfig(&c)
	if len(c.Sources) > 32 || len(c.Scripts) > 32 || len(c.Rules) > 128 {
		return fmt.Errorf("too many registrations (sources/scripts max 32, rules max 128)")
	}
	sourceIDs := map[string]bool{}
	for i, s := range c.Sources {
		if s.ID == "" {
			return fmt.Errorf("sources[%d]: id is required", i)
		}
		if sourceIDs[s.ID] {
			return fmt.Errorf("source %q: duplicate id", s.ID)
		}
		sourceIDs[s.ID] = true
		if err := validateAbsPath(s.Command, "command"); err != nil {
			return fmt.Errorf("source %q: %w", s.ID, err)
		}
		if s.IntervalSeconds < MinIntervalSeconds || s.IntervalSeconds > MaxIntervalSeconds {
			return fmt.Errorf("source %q: interval_seconds must be %d..%d", s.ID, MinIntervalSeconds, MaxIntervalSeconds)
		}
		if s.TimeoutSeconds < MinTimeoutSeconds || s.TimeoutSeconds > MaxTimeoutSeconds {
			return fmt.Errorf("source %q: timeout_seconds must be %d..%d", s.ID, MinTimeoutSeconds, MaxTimeoutSeconds)
		}
		if s.Format != FormatJSONL && s.Format != FormatLines {
			return fmt.Errorf("source %q: format must be jsonl or lines", s.ID)
		}
		if s.Tier != TierAction && s.Tier != TierFYI && s.Tier != TierNoise {
			return fmt.Errorf("source %q: tier must be action, fyi or noise", s.ID)
		}
		if err := validateArgs(s.Args); err != nil {
			return fmt.Errorf("source %q: %w", s.ID, err)
		}
		for _, t := range s.Tags {
			if !ValidTagKeys[t.Key] || t.Value == "" {
				return fmt.Errorf("source %q: tags need a valid key (repo/chat/sender) and value", s.ID)
			}
		}
	}
	scriptIDs := map[string]bool{}
	for i, sc := range c.Scripts {
		if sc.ID == "" {
			return fmt.Errorf("scripts[%d]: id is required", i)
		}
		if scriptIDs[sc.ID] {
			return fmt.Errorf("script %q: duplicate id", sc.ID)
		}
		scriptIDs[sc.ID] = true
		if err := validateAbsPath(sc.Path, "script path"); err != nil {
			return fmt.Errorf("script %q: %w", sc.ID, err)
		}
		if sc.TimeoutSeconds < MinTimeoutSeconds || sc.TimeoutSeconds > MaxTimeoutSeconds {
			return fmt.Errorf("script %q: timeout_seconds must be %d..%d", sc.ID, MinTimeoutSeconds, MaxTimeoutSeconds)
		}
		if err := validateArgs(sc.Args); err != nil {
			return fmt.Errorf("script %q: %w", sc.ID, err)
		}
	}
	for i, r := range c.Rules {
		if r.ID == "" {
			return fmt.Errorf("rules[%d]: id is required", i)
		}
		if r.Source == "" {
			return fmt.Errorf("rule %q: source is required", r.ID)
		}
		if !ValidTagKeys[r.Tag] || r.Value == "" {
			return fmt.Errorf("rule %q: tag must be repo/chat/sender with a value", r.ID)
		}
		if !scriptIDs[r.ScriptID] {
			return fmt.Errorf("rule %q: unknown script_id %q", r.ID, r.ScriptID)
		}
	}
	return nil
}

func validateAbsPath(p, what string) error {
	if p == "" {
		return fmt.Errorf("%s is required", what)
	}
	if len(p) > MaxPathLength {
		return fmt.Errorf("%s is too long", what)
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%s must be an absolute path", what)
	}
	// No shell metacharacters are interpreted (we exec argv directly), but a
	// path containing separators tricks or a trailing NUL is rejected.
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("%s contains an invalid character", what)
	}
	return nil
}

func validateArgs(args []string) error {
	if len(args) > MaxCommandArgs {
		return fmt.Errorf("at most %d arguments", MaxCommandArgs)
	}
	for _, a := range args {
		if len(a) > MaxArgLength || strings.ContainsRune(a, 0) {
			return fmt.Errorf("an argument is too long or invalid")
		}
	}
	return nil
}

// DecodeConfig parses a persisted config JSON. A missing/empty document is the
// zero config (feature off).
func DecodeConfig(raw json.RawMessage) (Config, error) {
	var c Config
	if len(raw) == 0 || string(raw) == "null" {
		return c, nil
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("decode inbox automation config: %w", err)
	}
	NormalizeConfig(&c)
	return c, nil
}

// NextDue reports whether a source is due given its last run. A zero last run
// means due immediately.
func NextDue(lastRun time.Time, interval time.Duration, now time.Time) bool {
	if lastRun.IsZero() {
		return true
	}
	return !now.Before(lastRun.Add(interval))
}
