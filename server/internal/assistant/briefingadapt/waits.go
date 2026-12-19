package briefingadapt

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

// SettingKey is the persona_settings key of waits (kept in the assistant's settings, field briefing_waits).
const SettingKey = "assistant.briefing_waits"

type WaitRules interface {
	CardAfter() time.Duration
	OrphanAfter() time.Duration
	StalledAfter(int) time.Duration
	SilentAfter(int) time.Duration
	FoldDirection(*modapi.BriefDirection)
}

func Setting(prompts modapi.PromptPort) modapi.Setting {
	return modapi.Setting{Key: SettingKey, Value: value, Check: check, Describe: describe(prompts)}
}

// waits tunes the deterministic wait lists, not the supervisor's own signals. The defaults deliberately reuse the
// existing supervision floors: a working agent is stalled after 20 minutes, any other silent session after two hours,
// an offline agent is orphaned after ten minutes, and an unanswered card waits three minutes (the core's test pins
// them to superviseStallMin, superviseSilentMin, orphanOfflineAfter and superviseNeedsAfter). MaxRows is a display
// bound per direction; owner-wait rows are always kept in full.
type waits struct {
	StalledMinutes int `json:"stalled_minutes"`
	SilentMinutes  int `json:"silent_minutes"`
	OrphanMinutes  int `json:"orphan_minutes"`
	CardMinutes    int `json:"card_minutes"`
	MaxRows        int `json:"max_rows"`
}

// Defaults are the waits when none are set.
func Defaults() waits {
	return waits{StalledMinutes: 20, SilentMinutes: 120, OrphanMinutes: 10, CardMinutes: 3, MaxRows: 15}
}

// WaitsOf returns the waits in force for what is stored: the defaults when nothing (or nothing readable) is.
func WaitsOf(stored json.RawMessage) waits {
	def := Defaults()
	raw := bytes.TrimSpace(stored)
	if len(raw) == 0 || string(raw) == "null" {
		return def
	}
	out := def
	if json.Unmarshal(raw, &out) != nil {
		return def
	}
	if out.StalledMinutes < 1 || out.StalledMinutes > 7*24*60 {
		out.StalledMinutes = def.StalledMinutes
	}
	if out.SilentMinutes < 1 || out.SilentMinutes > 7*24*60 {
		out.SilentMinutes = def.SilentMinutes
	}
	if out.OrphanMinutes < 1 || out.OrphanMinutes > 7*24*60 {
		out.OrphanMinutes = def.OrphanMinutes
	}
	if out.CardMinutes < 1 || out.CardMinutes > 7*24*60 {
		out.CardMinutes = def.CardMinutes
	}
	if out.MaxRows < 1 || out.MaxRows > 100 {
		out.MaxRows = def.MaxRows
	}
	return out
}

// Validate says whether w may be stored.
func (w waits) Validate() error {
	for _, n := range []int{w.StalledMinutes, w.SilentMinutes, w.OrphanMinutes, w.CardMinutes} {
		if n < 1 || n > 7*24*60 {
			return errors.New("minute thresholds must be whole numbers, 1–10080")
		}
	}
	if w.MaxRows < 1 || w.MaxRows > 100 {
		return errors.New("max_rows must be a whole number, 1–100")
	}
	return nil
}

func value(stored json.RawMessage) json.RawMessage {
	raw, _ := json.Marshal(WaitsOf(stored))
	return raw
}

func check(proposed json.RawMessage) (json.RawMessage, error) {
	var next *waits
	dec := json.NewDecoder(bytes.NewReader(proposed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&next); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("value must be the whole BriefingWaits object, or null for the defaults")
	}
	if next == nil {
		return nil, nil
	}
	if err := next.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(next)
}

// describe words the waits for the approval card in lang, through prompts (the host's catalog).
func describe(prompts modapi.PromptPort) func(json.RawMessage, string) string {
	return func(v json.RawMessage, lang string) string {
		w := WaitsOf(v)
		return prompts.Translate(lang, "assistant-settings_tool.briefing_waits_line", map[string]any{"stalled": w.StalledMinutes,
			"silent": w.SilentMinutes, "orphan": w.OrphanMinutes, "cards": w.CardMinutes, "rows": w.MaxRows})
	}
}

func (w waits) CardAfter() time.Duration   { return time.Duration(w.CardMinutes) * time.Minute }
func (w waits) OrphanAfter() time.Duration { return time.Duration(w.OrphanMinutes) * time.Minute }

func (w waits) StalledAfter(expect int) time.Duration {
	return max(time.Duration(w.StalledMinutes)*time.Minute, time.Duration(expect)*time.Minute*3/2)
}

func (w waits) SilentAfter(expect int) time.Duration {
	return max(time.Duration(w.SilentMinutes)*time.Minute, time.Duration(expect)*time.Minute*3/2)
}

// OwnerWait says whether a row of kind waits on the owner: such rows are never folded.
func OwnerWait(kind string) bool {
	return kind == "needs_user" || kind == "question" || kind == "permission" || kind == "private"
}

// FoldDirection keeps every owner wait and exhausted park, then up to MaxRows other waits. Each group is oldest first.
func (w waits) FoldDirection(d *modapi.BriefDirection) {
	if d == nil {
		return
	}
	rows := append([]modapi.BriefWait{}, d.Waits...)
	slices.SortStableFunc(rows, func(a, b modapi.BriefWait) int {
		if ao, bo := OwnerWait(a.Kind), OwnerWait(b.Kind); ao != bo {
			if ao {
				return -1
			}
			return 1
		}
		if af, bf := a.Kind == "park_follow_up", b.Kind == "park_follow_up"; af != bf {
			if af {
				return -1
			}
			return 1
		}
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return cmp.Or(strings.Compare(a.TodoID, b.TodoID), strings.Compare(a.InteractionID, b.InteractionID))
	})
	maxRows := max(0, w.MaxRows)
	keep := len(rows)
	for i, row := range rows {
		if !OwnerWait(row.Kind) && row.Kind != "park_follow_up" {
			keep = min(len(rows), i+maxRows)
			break
		}
	}
	d.Waits, d.More = rows[:keep], len(rows)-keep
}

// DirectionIDs indexes the main conversation first, then each active supervisor in directory order.
func DirectionIDs(main string, supervisors []string) ([]string, map[string]int) {
	var ids []string
	index := make(map[string]int, len(supervisors)+1)
	for _, id := range append([]string{main}, supervisors...) {
		if _, seen := index[id]; id != "" && !seen {
			index[id] = len(ids)
			ids = append(ids, id)
		}
	}
	return ids, index
}

// WaitLine combines the board's elapsed time with the owner's local deadline.
func WaitLine(l i18n.Lang, w modapi.BriefWait, elapsed string, loc *time.Location) string {
	line := i18n.T(l, "assistant-briefing.wait_line", i18n.Args{"title": w.Title,
		"kind": i18n.T(l, "assistant-briefing.wait_kind_"+w.Kind), "wait": elapsed})
	if !w.Until.IsZero() {
		line = i18n.T(l, "assistant-briefing.wait_until", i18n.Args{"line": line, "time": w.Until.In(loc).Format("2006-01-02 15:04")})
	}
	if w.Reason != "" && w.Kind != "private" {
		line += " — " + w.Reason
	}
	return line
}

// FormatDisabledRoutines uses the same wait wording as the board. Legacy rows have no disable time.
func FormatDisabledRoutines(l i18n.Lang, rows []modapi.BriefDisabledRoutine, elapsed func(time.Time) string) {
	for i := range rows {
		r := &rows[i]
		args := i18n.Args{"title": r.Title, "direction": r.Direction}
		if r.DisabledAt == nil {
			r.Line = i18n.T(l, "assistant-briefing.disabled_unknown", args)
		} else {
			args["wait"] = elapsed(*r.DisabledAt)
			r.Line = i18n.T(l, "assistant-briefing.disabled_line", args)
		}
	}
	slices.SortFunc(rows, func(a, b modapi.BriefDisabledRoutine) int {
		return cmp.Or(cmp.Compare(a.Direction, b.Direction), cmp.Compare(a.ID, b.ID))
	})
}
