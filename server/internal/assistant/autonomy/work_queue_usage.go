package autonomy

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Launcher-group usage in the scheduled-round work queue.
//
// A patrol round had no ready number for "how many tokens went where in the past hour". The usage table already
// keeps every bucket by launcher and model, and the admission setting already says which launchers share a budget
// (assistant.admission.launcher_groups); these lines add the two up: one line per launcher group, and one for the
// usage outside every group, each with the models that used the most. A model name that does not belong under a
// group is the standing sign that something rewrites models.
//
// It is an hourly patrol reading, not a bill: nodes report with a delay, so the last minutes may be missing.

const (
	// LauncherUsageWindow is the lookback window for scheduled-round launcher-group token lines.
	LauncherUsageWindow = time.Hour
	// LauncherUsageTimeout bounds the single usage read for scheduled-round launcher-group lines.
	LauncherUsageTimeout = 2 * time.Second
	// At most launcherUsageGroups group lines, the line for usage outside every group, and a note of how many groups
	// are not shown: 4 lines of LauncherUsageLineRunes and the note, with their breaks, stay within the 600 runes
	// scheduledWorkQueueMaxRunes holds for them.
	launcherUsageGroups = 3
	launcherUsageModels = 3
	// LauncherUsageNameRunes bounds displayed group names in work-queue usage lines.
	LauncherUsageNameRunes = 20
	// LauncherUsageModelRunes bounds displayed model names in work-queue usage lines.
	LauncherUsageModelRunes = 28
	// LauncherUsageLineRunes bounds each rendered launcher-group usage line.
	LauncherUsageLineRunes = 140
)

// LauncherUsageGroup is one configured launcher group (name and member launchers) for usage aggregation.
type LauncherUsageGroup struct {
	name      string
	launchers []string
}

// NewLauncherUsageGroup builds a LauncherUsageGroup value.
func NewLauncherUsageGroup(name string, launchers []string) LauncherUsageGroup {
	return LauncherUsageGroup{name: name, launchers: launchers}
}

// LauncherUsageRow is one usage bucket row (launcher, model, token counts) for usage aggregation.
type LauncherUsageRow struct {
	launcher   string
	model      string
	input      int64
	cacheWrite int64
	cacheRead  int64
	output     int64
}

// NewLauncherUsageRow builds a LauncherUsageRow value.
func NewLauncherUsageRow(launcher, model string, input, cacheWrite, cacheRead, output int64) LauncherUsageRow {
	return LauncherUsageRow{
		launcher:   launcher,
		model:      model,
		input:      input,
		cacheWrite: cacheWrite,
		cacheRead:  cacheRead,
		output:     output,
	}
}

// launcherUsage is the tokens of one line: a launcher group's, or those outside every group.
type launcherUsage struct {
	name   string
	tokens int64
	models map[string]int64
}

func (u *launcherUsage) add(row LauncherUsageRow) {
	n := max(row.input, 0) + max(row.cacheWrite, 0) + max(row.cacheRead, 0) + max(row.output, 0)
	u.tokens += n
	if model := oneLine(row.model); model != "" && n > 0 {
		if u.models == nil {
			u.models = map[string]int64{}
		}
		u.models[model] += n
	}
}

// line is "<what>: <tokens>" and the models that used the most, within LauncherUsageLineRunes.
func (u *launcherUsage) line(what string) string {
	names := make([]string, 0, len(u.models))
	for name := range u.models {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(u.models[b], u.models[a]), strings.Compare(a, b))
	})
	line := fmt.Sprintf("%s: %d", what, u.tokens)
	for i, name := range names[:min(len(names), launcherUsageModels)] {
		if i == 0 {
			line += "; top models: "
		} else {
			line += ", "
		}
		line += clipRunes(name, LauncherUsageModelRunes)
	}
	return clipRunes(line, LauncherUsageLineRunes)
}

// FetchLauncherGroupUsage reads one hour of usage ending at now with a bounded timeout and formats
// the launcher-group usage lines. Nil when read is nil, returns an error, or exceeds LauncherUsageTimeout.
func FetchLauncherGroupUsage(
	ctx context.Context,
	now time.Time,
	groups []LauncherUsageGroup,
	read func(ctx context.Context, bounds []time.Time, detail bool, dirs []string) ([]LauncherUsageRow, error),
) []string {
	if read == nil {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, LauncherUsageTimeout)
	defer cancel()
	rows, err := read(readCtx, []time.Time{now.Add(-LauncherUsageWindow), now}, true, nil)
	if err != nil || readCtx.Err() != nil {
		return nil
	}
	return FormatLauncherGroupUsage(groups, rows)
}

// FormatLauncherGroupUsage formats the work-queue lines of tokens used across launcher groups and
// outside every group: the three highest-usage groups first, then usage outside every group, then
// how many remaining groups are not shown.
func FormatLauncherGroupUsage(groups []LauncherUsageGroup, rows []LauncherUsageRow) []string {
	byGroup := make([]*launcherUsage, len(groups))
	groupOf := map[string]*launcherUsage{} // by launcher; a launcher belongs to the first group that names it
	for i, g := range groups {
		byGroup[i] = &launcherUsage{name: g.name}
		for _, launcher := range g.launchers {
			if launcher = strings.TrimSpace(launcher); launcher != "" && groupOf[launcher] == nil {
				groupOf[launcher] = byGroup[i]
			}
		}
	}
	outside := &launcherUsage{}
	for _, row := range rows {
		if u := groupOf[strings.TrimSpace(row.launcher)]; u != nil {
			u.add(row)
		} else {
			outside.add(row)
		}
	}
	// The groups that used the most come first; equal ones keep the setting's order.
	slices.SortStableFunc(byGroup, func(a, b *launcherUsage) int { return cmp.Compare(b.tokens, a.tokens) })
	var lines []string
	for _, u := range byGroup[:min(len(byGroup), launcherUsageGroups)] {
		lines = append(lines, u.line(fmt.Sprintf("Tokens past hour, group %q", clipRunes(oneLine(u.name), LauncherUsageNameRunes))))
	}
	lines = append(lines, outside.line("Tokens past hour, not in any group"))
	if more := len(byGroup) - launcherUsageGroups; more > 0 {
		lines = append(lines, fmt.Sprintf("+%d more groups", more))
	}
	return lines
}
