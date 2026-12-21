package assistantrecovery

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Fit is what a fallback must fit: need, the conversation's last request with room to answer (0 when the transcript
// has not said); prefer, the window of the model the conversation was asked to run (0 when not known); and windows,
// the windows the launcher's catalog declares by model id (none: nothing is skipped or put first).
type Fit struct {
	need, prefer int
	windows      map[string]int
}

// NewFit builds a Fit from the conversation need, the preferred window and the catalog windows.
func NewFit(need, prefer int, windows map[string]int) Fit {
	return Fit{need: need, prefer: prefer, windows: windows}
}

// Need is the tokens the fallback must hold (the last request plus room for the reply).
func (f Fit) Need() int { return f.need }

// Prefer is the asked-for model's window when known.
func (f Fit) Prefer() int { return f.prefer }

// Windows is the catalog-declared window table, keyed by model id.
func (f Fit) Windows() map[string]int { return f.windows }

// Window is m's declared window, 0 when the catalog declares none for it.
func (f Fit) Window(m proto.AgentModel) int {
	if w := f.windows[m.ID]; w > 0 {
		return w
	}
	if m.Resolved != "" {
		return f.windows[m.Resolved]
	}
	return 0
}

// Holds reports whether m's window, when known, takes the conversation.
func (f Fit) Holds(m proto.AgentModel) bool {
	w := f.Window(m)
	return w == 0 || f.need == 0 || w >= f.need
}

// Preferred reports whether m's window, when known, is at least the asked-for model's.
func (f Fit) Preferred(m proto.AgentModel) bool {
	return f.prefer > 0 && f.Window(m) >= f.prefer
}

// WindowNeed is the window a fallback needs for a conversation whose last request took tokens: that request and a
// quarter more for the reply and the next one. A model with less compacts at once, and when what survives a
// compaction is already above its limit, before every step after that (#10278).
func WindowNeed(tokens int) int {
	if tokens <= 0 {
		return 0
	}
	return tokens + tokens/4
}

// PreferWindow selects the preferred window: the first candidate model id (configured, its launcher default, the
// current model) that the catalog gives a positive window for; otherwise the window the transcript recorded.
func PreferWindow(windows map[string]int, recorded int, candidates ...string) int {
	for _, model := range candidates {
		if w := windows[model]; model != "" && w > 0 {
			return w
		}
	}
	return recorded
}

// NextModel is the next concrete entry in the launcher's own ordered list: the entries after current, then those
// before it (#10277). "default" is a placeholder, not a fallback. A configured model ID can match an alias's
// resolved model; custom entries absent from the list start at its first concrete entry. Where fit knows the windows
// (a Codex launcher's catalog), an entry whose window cannot hold the conversation is skipped, and those whose window
// is at least the asked-for model's come first; with none known the order is the list's. Nothing here invents an order
// for the named Agent presets in ModelProfile.Tiers.
func NextModel(list proto.LauncherModels, current string, used map[string]bool, fit Fit) (string, bool) {
	if list.Locked != "" {
		return "", false
	}
	at := -1
	if current == "" || current == "default" {
		for _, m := range list.Models {
			if m.Default || m.ID == "default" {
				// A failed request may never emit message_start. Resolve the default to avoid selecting its own alias again.
				current = m.Resolved
				if current == "" && m.ID != "default" {
					current = m.ID
				}
				break
			}
		}
	}
	for i, m := range list.Models {
		if current != "" && (m.ID == current || m.Resolved == current) {
			at = i
			break
		}
	}
	order := make([]int, 0, len(list.Models))
	for i := at + 1; i < len(list.Models); i++ {
		order = append(order, i)
	}
	for i := 0; i < at; i++ {
		order = append(order, i)
	}
	next := ""
	for _, i := range order {
		m := list.Models[i]
		if m.Default || m.ID == "" || m.ID == "default" || !proto.ValidModelID(m.ID) || m.ID == current ||
			(m.Resolved != "" && (m.Resolved == current || used[m.Resolved])) || used[m.ID] || !fit.Holds(m) {
			continue
		}
		if fit.Preferred(m) {
			return m.ID, true
		}
		if next == "" {
			next = m.ID
		}
	}
	return next, next != ""
}

// ResolvedDefault is the model the launcher's default stands for, when current is that default (unnamed or "default");
// "" otherwise.
func ResolvedDefault(list proto.LauncherModels, current string) string {
	if current != "" && current != "default" {
		return ""
	}
	for _, m := range list.Models {
		if m.Default || m.ID == "default" {
			if m.Resolved != "" {
				return m.Resolved
			}
			if m.ID != "default" {
				return m.ID
			}
			return ""
		}
	}
	return ""
}

const effortAuto = "auto"

// NormalizeEffort keeps the requested effort when the fallback model supports it. Otherwise it follows the launcher's
// default (auto), matching the model picker instead of making the new model refuse an unsupported level. An empty or
// already-auto effort is returned unchanged.
func NormalizeEffort(list proto.LauncherModels, id, effort string) string {
	if effort == "" || effort == effortAuto {
		return effort
	}
	i := slices.IndexFunc(list.Models, func(m proto.AgentModel) bool { return m.ID == id })
	if i < 0 || !slices.Contains(list.Models[i].Efforts, effort) {
		return effortAuto
	}
	return effort
}

// CodexWindows reads `codex debug models` ({"models":[{"slug", "context_window",
// "effective_context_window_percent", …}]}, on one line) into each model's effective window: the part of its context
// window Codex lets a conversation fill (131,072 × 95% = 124,518, the window a turn on that model reports).
func CodexWindows(out []byte) (map[string]int, error) {
	var windows map[string]int
	err := jsonLines(bytes.NewReader(out), func(line []byte) (bool, error) {
		var catalog struct {
			Models []struct {
				Slug    string `json:"slug"`
				Window  int64  `json:"context_window"`
				Percent int64  `json:"effective_context_window_percent"`
			} `json:"models"`
		}
		if json.Unmarshal(line, &catalog) != nil || catalog.Models == nil {
			return false, nil // a banner or another object: read on
		}
		windows = map[string]int{}
		for _, m := range catalog.Models {
			w := m.Window
			if m.Percent > 0 && m.Percent < 100 {
				w = w * m.Percent / 100
			}
			if m.Slug != "" && w > 0 {
				windows[m.Slug] = int(w)
			}
		}
		return true, nil
	})
	if windows != nil {
		return windows, nil
	}
	return nil, err
}
