// Package reportline writes a supervised task's progress line: the small model's one-sentence paraphrase of its
// agent's latest report, in the user's language (#3181, docs/assistant/unified-entry.md "Progress tray"). A task's
// agent reports in its own words, often in another language than the user's, in Markdown, with internal ids; the
// Progress row shows the line instead, and the report's own text when there is none.
//
// The paraphrase is a model call of the triage's use (agent.triage), so it is paced (Lines): at most one per task per
// window, the newest report in a window getting the line when it ends, and none at all when the owner turned report
// lines off (Key). The report itself is kept and shown whatever happens here: only the line waits or is left out.
//
//persona:layer application
package reportline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// Purpose is the model use that writes the line.
	Purpose = "agent.triage"
	// Timeout bounds one paraphrase; a report that waits longer is likely replaced by then anyway.
	Timeout = 45 * time.Second
	// Key is the owner's setting: {"enabled": bool, "debounce_seconds": int}, every field optional.
	Key = "assistant.report_lines"
	// SettingTimeout bounds the read of the setting a report waits for (as infotag.StoreTimeout bounds a category
	// read): a database that does not answer holds report_to_supervisor no longer, and the defaults apply.
	SettingTimeout = 5 * time.Second

	defaultDebounce    = 60 * time.Second
	maxDebounceSeconds = 3600
)

// Lines paces the lines by task. The zero Lines is ready and reads the machine's clock.
type Lines struct {
	window Window
}

// SetClock makes l read c (nil: the machine's clock); its timers give up a setting read too.
func (l *Lines) SetClock(c Clock) { l.window.SetClock(c) }

// Stop drops the lines waiting for their window, and every one asked for later that would wait, and returns once a
// line already being asked for is handed to its write: for a process (or a test) that is ending.
func (l *Lines) Stop() { l.window.Stop() }

// Report asks for the line of task's latest report: write writes it (it calls the model; its caller made it for
// that report, so a newer one replaces it). With report lines off nothing is written, and a line still waiting for an
// older report is dropped. Otherwise write runs at once when no line of the task was asked for in the last window, or
// else once when the window ends, as the latest report's write, unless report lines were turned off meanwhile: the
// reports in between get no line of their own. st holds the setting (nil: the defaults); Report reads it once, given
// up after SettingTimeout, and the write that waited reads it again before it runs.
func (l *Lines) Report(ctx context.Context, st platform.Store, task string, write func()) {
	p := l.setting(ctx, st)
	if !p.enabled {
		l.window.Cancel(task)
		return
	}
	ctx = context.WithoutCancel(ctx)
	l.window.RunOrWait(task, p.debounce, func() bool {
		write()
		return true
	}, func() bool {
		if !l.setting(ctx, st).enabled {
			return false
		}
		write()
		return true
	})
}

// setting is the setting in force for a report, its read given up after SettingTimeout on l's clock: one that fails
// or is given up keeps the defaults.
func (l *Lines) setting(ctx context.Context, st platform.Store) pacing {
	if st == nil {
		return defaults
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	t := l.window.AfterFunc(SettingTimeout, cancel)
	defer t.Stop()
	p, _ := stored(ctx, st)
	return p
}

// Paraphrase is m's line for a report of kind of task title, text as kept for the supervisor (at most 2000
// characters), in locale's language; "" when there is no model, it fails or says nothing (logged with logf, unless
// the model is paused).
func Paraphrase(ctx context.Context, m *ai.Client, locale, title, kind, text string, logf func(string, ...any)) string {
	most := Max(locale)
	lang := answerlang.Of(locale)
	// Reasoning models think first: a small max_tokens comes back empty (todo_titles.go).
	out, err := m.Complete(ctx,
		prompts.RenderAgentReportLine(prompts.AgentReportLine{Language: lang, Max: most}),
		prompts.RenderAgentReportLineInput(prompts.AgentReportLineInput{Language: lang,
			Task: textfmt.Clip(textfmt.OneLine(title), 120), Kind: kind, Text: textfmt.ClipMiddle(text, 1500)}), 300)
	if err != nil {
		if !ai.IsPaused(err) {
			logf("report line: %v", err)
		}
		return ""
	}
	return Clean(out, most)
}

// Max is how long the line may be in a language: 30 characters in Chinese and Japanese (as the triage's work line), 60
// in the others.
func Max(locale string) int {
	if l := i18n.Lang(locale); i18n.Valid(l) && l != i18n.ZhHans && l != i18n.Ja {
		return 60
	}
	return 30
}

// Clean is the model's answer as a line: its first non-empty line without quotes, Markdown marks or a final full stop,
// at most twice most characters (the rows cut it to fit anyway).
func Clean(out string, most int) string {
	line := ""
	for l := range strings.SplitSeq(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	line = strings.Trim(line, "「」『』《》\"'“”`*_# ") // i18n-ignore: quotes and marks a model wraps its answer in
	line = strings.TrimRight(line, "。.")          // i18n-ignore: a final full stop in the model's answer
	return textfmt.Clip(textfmt.OneLine(line), 2*most)
}

// setting is the stored document; a field left out keeps its default.
type setting struct {
	Enabled         *bool `json:"enabled,omitempty"`
	DebounceSeconds *int  `json:"debounce_seconds,omitempty"`
}

// pacing is the setting in force.
type pacing struct {
	enabled  bool
	debounce time.Duration
}

// merged is p with what doc sets, each field checked before it becomes a duration: an invalid one is an error.
func (p pacing) merged(doc setting) (pacing, error) {
	if doc.Enabled != nil {
		p.enabled = *doc.Enabled
	}
	if n := doc.DebounceSeconds; n != nil {
		if *n < 0 || *n > maxDebounceSeconds {
			return p, fmt.Errorf("%s debounce_seconds must be between 0 and %d", Key, maxDebounceSeconds)
		}
		p.debounce = time.Duration(*n) * time.Second
	}
	return p, nil
}

func (p pacing) document() setting {
	secs := int(p.debounce / time.Second)
	return setting{Enabled: &p.enabled, DebounceSeconds: &secs}
}

// defaults is the setting with nothing stored: on, 60 seconds.
var defaults = pacing{enabled: true, debounce: defaultDebounce}

// stored is the setting in force: the defaults under what the owner stored. A stored document that is not one or is
// out of range keeps the defaults; err is st's, failing to read it (with the defaults).
func stored(ctx context.Context, st platform.Store) (pacing, error) {
	if st == nil {
		return defaults, nil
	}
	var raw json.RawMessage
	if found, err := st.Setting(ctx, Key, &raw); err != nil || !found {
		return defaults, err
	}
	var doc setting
	if json.Unmarshal(raw, &doc) != nil {
		return defaults, nil
	}
	if merged, err := defaults.merged(doc); err == nil {
		return merged, nil
	}
	return defaults, nil
}

// Document is the setting in force as JSON, every field present (persona_settings get).
func Document(ctx context.Context, st platform.Store) (string, error) {
	p, err := stored(ctx, st)
	if err != nil {
		return "", fmt.Errorf("%s: %w", Key, err)
	}
	raw, err := json.Marshal(p.document())
	return string(raw), err
}

// Set checks a sparse document for the setting and merges it over the one in force (persona_settings set). It answers
// as the settings tool's changes do: an unchanged setting only its summary; a change the card's text, for the owner's
// approval, and apply, which stores it.
func Set(ctx context.Context, st platform.Store, raw json.RawMessage) (summary string, card func(i18n.Lang) string,
	apply func(context.Context) (string, error), err error) {
	var doc setting
	if err := decodeObject(raw, &doc); err != nil {
		return "", nil, nil, fmt.Errorf("%s must be a JSON object with enabled or debounce_seconds: %w", Key, err)
	}
	before, err := stored(ctx, st)
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s: %w", Key, err)
	}
	after, err := before.merged(doc)
	if err != nil {
		return "", nil, nil, err
	}
	if after == before {
		return Key + " is unchanged", nil, nil, nil
	}
	if st == nil {
		return "", nil, nil, fmt.Errorf("%s needs the database", Key)
	}
	beforeRaw, _ := json.Marshal(before.document())
	afterRaw, _ := json.Marshal(after.document())
	card = func(l i18n.Lang) string {
		return i18n.T(l, "assistant-settings_tool.change_report_lines", i18n.Args{"before": string(beforeRaw), "after": string(afterRaw)})
	}
	apply = func(ctx context.Context) (string, error) {
		if err := st.PutSetting(ctx, Key, after.document()); err != nil {
			return "", err
		}
		return Key + " saved; it applies from the next report", nil
	}
	return "", card, apply, nil
}

// decodeObject decodes raw, one JSON object with no field out lacks and nothing after it, into out.
func decodeObject(raw json.RawMessage, out any) error {
	if t := strings.TrimSpace(string(raw)); !strings.HasPrefix(t, "{") {
		return errors.New("not an object")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more after the object")
	}
	return nil
}
