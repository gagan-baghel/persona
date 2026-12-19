package tooltelemetry

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/foldadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// capabilityScope is one usage report scope: either a concrete entry scene or the cross-scene
// aggregate. The aggregate has no single loading surface, so it never publishes a scene budget,
// loading state or recommendation.
type capabilityScope struct {
	scene toolfold.Scene
	all   bool
}

func (s capabilityScope) name() string {
	if s.all {
		return "all"
	}
	return s.scene.Name()
}

func usageWindow(window, sceneName string, now time.Time) (assistantwire.CapabilityUsage, capabilityScope, error) {
	window, sceneName = cmp.Or(window, "7d"), cmp.Or(strings.TrimSpace(sceneName), "all")
	days := 7
	switch window {
	case "7d":
	case "30d":
		days = 30
	default:
		return assistantwire.CapabilityUsage{}, capabilityScope{}, i18n.Err("assistant-capabilities.invalid_window")
	}
	scope, err := capabilityScopeFor(sceneName)
	if err != nil {
		return assistantwire.CapabilityUsage{}, scope, err
	}
	reply := assistantwire.CapabilityUsage{
		Window: window, StartDay: now.UTC().AddDate(0, 0, 1-days).Format(time.DateOnly), EndDay: now.UTC().Format(time.DateOnly),
		Scene: sceneName, LoadingScene: scope.name(),
	}
	if !scope.all {
		reply.RecommendedBudgetBytes = toolfold.SceneBudget(scope.scene)
	}
	return reply, scope, nil
}

// capabilityScopeFor parses the requested report scope. An empty value keeps the historical
// all-scenes default, and "all" is the explicit read-only aggregate. A concrete scene is only
// accepted when the loading policy owns it; the aggregate is never silently rewritten to Main.
func capabilityScopeFor(name string) (capabilityScope, error) {
	name = cmp.Or(strings.TrimSpace(name), "all")
	if name == "all" {
		return capabilityScope{all: true}, nil
	}
	scene, ok := toolfold.ParseScene(name)
	if !ok || !entryScene(scene) {
		return capabilityScope{scene: scene}, i18n.Err("assistant-capabilities.invalid_scene")
	}
	return capabilityScope{scene: scene}, nil
}

func (c *Component) usageRows(ctx context.Context, window assistantwire.CapabilityUsage) (map[capabilityKey]dailyRow, error) {
	store := c.database()
	if store == nil {
		return nil, errDatabaseUnavailable
	}
	result := make(map[capabilityKey]dailyRow)
	err := store.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, name, sum(calls_total)::bigint, sum(calls_direct)::bigint,
			sum(calls_folded)::bigint, sum(calls_discovered)::bigint, sum(calls_error)::bigint, sum(total_duration_ms)::bigint, max(last_used_at)
			FROM capability_usage_daily WHERE manager_id = $1 AND day BETWEEN $2::text::date AND $3::text::date
			AND ($4 = 'all' OR scene = $4) GROUP BY kind, name`, c.managerID, window.StartDay, window.EndDay, window.Scene)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row dailyRow
			if err := rows.Scan(&row.Kind, &row.Name, &row.CallsTotal, &row.CallsDirect, &row.CallsFolded, &row.CallsDiscovered, &row.CallsError, &row.TotalDurationMS, &row.LastUsedAt); err != nil {
				return err
			}
			result[capabilityKey{row.Kind, row.Name}] = row
		}
		return rows.Err()
	})
	return result, err
}

func summarizeUsage(reply assistantwire.CapabilityUsage, scope capabilityScope, rows map[capabilityKey]dailyRow, catalog Catalog,
	p pins, declared func(string) toolfold.Sensitivity, now time.Time) assistantwire.CapabilityUsage {
	if scope.all {
		return summarizeAggregateUsage(reply, rows, catalog, p, declared, now)
	}
	scene := scope.scene
	compactSurface := catalog.compactSurface(scene)
	if compactSurface {
		// Compact surfaces advertise the atomic task_* tools. Attribute historical todo_* calls to
		// them and keep the compatibility aliases out of the owner report.
		rows = canonicalTaskRows(rows)
		p = p.canonicalTaskPins()
	}
	var compact compactProjection
	var sizes map[string]int
	var definitions map[string]proto.Tool
	var states, defaultStates map[string]assistantwire.CapabilityLoadingState
	var visibility assistantwire.ToolVisibilityDecision
	if compactSurface {
		compact = catalog.projectSOTASurface(scene, p, declared, now)
		sizes, definitions, visibility = compact.sizes, compact.definitions, compact.visibility
		reply.EagerContextBytes, reply.RecommendedBudgetBytes = compact.state.UsedBytes(), compact.state.BudgetBytes()
		reply.BudgetProjection = &compact.budget
	} else {
		sizes = foldadapt.Sizes(catalog.tools)
		states, defaultStates, visibility = catalog.loadingReport(scene, p, declared, now)
		definitions = make(map[string]proto.Tool, len(catalog.tools))
		for _, tool := range catalog.tools {
			definitions[tool.Name] = tool
		}
	}
	keys := make(map[capabilityKey]bool)
	var total dailyRow
	reportable := func(key capabilityKey) bool {
		if key.kind != assistantwire.CapabilityTool {
			return true
		}
		// The catalog is the single source of truth for callable tools; compact adapters are
		// generated from it. Historical rows for disabled, retired or replaced names never
		// become zero-call ghost entries.
		return catalog.reportableTool(key.name, compactSurface)
	}
	for key, row := range rows {
		if !reportable(key) {
			continue
		}
		keys[key] = true
		total = mergeDailyRow(total, row)
	}
	for name, size := range sizes {
		if !reportable(capabilityKey{assistantwire.CapabilityTool, name}) {
			continue
		}
		keys[capabilityKey{assistantwire.CapabilityTool, name}] = true
		if states[name] == assistantwire.CapabilityStateEager {
			reply.EagerContextBytes += size
		}
	}
	for key := range p {
		if !reportable(key.capabilityKey) {
			continue
		}
		// A pin on a tool this scene does not advertise is a stale setting, not a
		// capability row. Non-tool pins stay in their own inventories.
		if _, onSurface := sizes[key.name]; key.kind == assistantwire.CapabilityTool && !onSurface {
			continue
		}
		keys[key.capabilityKey] = true
	}
	reply.Totals = usageCounts(total)
	reply.Items = make([]assistantwire.CapabilityUsageEntry, 0, len(keys))
	for key := range keys {
		item := assistantwire.CapabilityUsageEntry{
			Name: key.name, Kind: key.kind, CapabilityUsageCounts: usageCounts(rows[key]),
			EffectiveState: assistantwire.CapabilityStateExcluded, PinOverride: p.mode(key, scene),
			DefaultState:   assistantwire.CapabilityStateExcluded,
			Recommendation: assistantwire.CapabilityRecommendNone,
		}
		switch key.kind {
		case assistantwire.CapabilityTool:
			item.SchemaBytes = sizes[key.name]
			item.Source = catalog.source(key.name, item.SchemaBytes > 0)
			item.Description = toolfold.CompactDescription(definitions[key.name].Description)
			if visibility.Mode != assistantwire.ToolVisibilityFailClosed {
				name := compat.MCPToolIdentity(key.name)
				allowed := visibility.Allows(name)
				if compactSurface {
					allowed = foldadapt.SOTAVisibilityAllows(visibility, name)
				}
				item.Visibility = assistantwire.CapabilityVisibilityDisabled
				if allowed {
					item.Visibility = assistantwire.CapabilityVisibilityAllowed
				}
			}
			if compactSurface {
				item = compact.describeTool(item, declared, total.CallsTotal)
			} else {
				item.EffectiveState = cmp.Or(states[key.name], assistantwire.CapabilityStateExcluded)
				item.DefaultState = cmp.Or(defaultStates[key.name], assistantwire.CapabilityStateExcluded)
				item.SensitiveLocked = toolfold.SensitivityOf(key.name, declared) == toolfold.SensitivityHigh
				if catalog.folding && !catalog.loadAll {
					item.Recommendation = recommend(item, reply.RecommendedBudgetBytes-reply.EagerContextBytes, total.CallsTotal)
				}
			}
		case assistantwire.CapabilityMCPServer:
			item.Source = "external_mcp"
		case assistantwire.CapabilitySkill:
			item.Source = "skill"
		case assistantwire.CapabilityCLITool:
			item.Source = "cli"
		}
		reply.Items = append(reply.Items, item)
	}
	slices.SortFunc(reply.Items, func(a, b assistantwire.CapabilityUsageEntry) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(b.CallsTotal, a.CallsTotal), cmp.Compare(a.Name, b.Name))
	})
	return reply
}

// summarizeAggregateUsage builds the read-only cross-scene overview. Counters cover every recorded
// scene, legacy task aliases are attributed to their canonical task tool, and no single-scene
// loading state, budget, projection, pin suggestion or fold suggestion is produced.
func summarizeAggregateUsage(reply assistantwire.CapabilityUsage, rows map[capabilityKey]dailyRow, catalog Catalog,
	p pins, declared func(string) toolfold.Sensitivity, now time.Time) assistantwire.CapabilityUsage {
	compact := catalog.sotaMain || catalog.sotaLeader
	reportable := func(key capabilityKey) bool {
		if key.kind != assistantwire.CapabilityTool {
			return true
		}
		return catalog.reportableTool(key.name, compact)
	}
	merged := make(map[capabilityKey]dailyRow, len(rows))
	var total dailyRow
	for key, row := range rows {
		if key.kind == assistantwire.CapabilityTool {
			key.name = toolfold.CanonicalTaskTool(key.name)
		}
		if !reportable(key) {
			continue
		}
		merged[key] = mergeDailyRow(merged[key], row)
		total = mergeDailyRow(total, row)
	}
	sizes := foldadapt.Sizes(catalog.tools)
	descriptions := make(map[string]string)
	if compact {
		// Compact adapters exist only in the generated surface. Their declaration size and text
		// still describe the capability in the aggregate; main is the representative declaration.
		for _, scene := range []toolfold.Scene{toolfold.SceneMain, toolfold.SceneLeader} {
			if !catalog.compactSurface(scene) {
				continue
			}
			projection := catalog.projectSOTASurface(scene, nil, declared, now)
			for name, size := range projection.sizes {
				if toolfold.SOTAAuthority(name) == name {
					continue
				}
				if _, known := sizes[name]; known {
					continue
				}
				sizes[name] = size
				descriptions[name] = projection.definitions[name].Description
			}
		}
	}
	keys := make(map[capabilityKey]bool, len(merged)+len(sizes))
	for key := range merged {
		keys[key] = true
	}
	for name := range sizes {
		if toolfold.LegacyTaskTool(name) && catalog.reportableTool(toolfold.CanonicalTaskTool(name), compact) {
			continue // the canonical task tool reports the capability once
		}
		key := capabilityKey{assistantwire.CapabilityTool, name}
		if reportable(key) {
			keys[key] = true
		}
	}
	for key := range p {
		if key.kind == assistantwire.CapabilityTool {
			canonical := key
			canonical.name = toolfold.CanonicalTaskTool(key.name)
			if reportable(canonical.capabilityKey) {
				keys[canonical.capabilityKey] = true
			}
			continue
		}
		keys[key.capabilityKey] = true
	}
	reply.Totals = usageCounts(total)
	reply.Items = make([]assistantwire.CapabilityUsageEntry, 0, len(keys))
	for key := range keys {
		available := sizes[key.name] > 0 || toolfold.SOTAAuthority(key.name) != key.name
		item := assistantwire.CapabilityUsageEntry{
			Name: key.name, Kind: key.kind, CapabilityUsageCounts: usageCounts(merged[key]),
			EffectiveState: assistantwire.CapabilityStateAggregate, DefaultState: assistantwire.CapabilityStateAggregate,
			PinOverride: assistantwire.CapabilityPinDefault, Recommendation: assistantwire.CapabilityRecommendNone,
			SchemaBytes: sizes[key.name], Source: catalog.source(key.name, available),
		}
		switch key.kind {
		case assistantwire.CapabilityTool:
			description := catalog.toolDescription(key.name)
			if description == "" {
				description = descriptions[key.name]
			}
			item.Description = toolfold.CompactDescription(description)
			item.SensitiveLocked = toolfold.SOTASensitivityOf(key.name, declared) == toolfold.SensitivityHigh
		case assistantwire.CapabilityMCPServer:
			item.Source = "external_mcp"
		case assistantwire.CapabilitySkill:
			item.Source = "skill"
		case assistantwire.CapabilityCLITool:
			item.Source = "cli"
		}
		reply.Items = append(reply.Items, item)
	}
	slices.SortFunc(reply.Items, func(a, b assistantwire.CapabilityUsageEntry) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(b.CallsTotal, a.CallsTotal), cmp.Compare(a.Name, b.Name))
	})
	return reply
}

// canonicalTaskRows merges historical todo_* call counts into the canonical task_* capability.
func canonicalTaskRows(rows map[capabilityKey]dailyRow) map[capabilityKey]dailyRow {
	out := make(map[capabilityKey]dailyRow, len(rows))
	for key, row := range rows {
		if key.kind == assistantwire.CapabilityTool {
			key.name = toolfold.CanonicalTaskTool(key.name)
		}
		out[key] = mergeDailyRow(out[key], row)
	}
	return out
}

func mergeDailyRow(into, row dailyRow) dailyRow {
	into.CallsTotal += row.CallsTotal
	into.CallsDirect += row.CallsDirect
	into.CallsFolded += row.CallsFolded
	into.CallsDiscovered += row.CallsDiscovered
	into.CallsError += row.CallsError
	into.TotalDurationMS += row.TotalDurationMS
	if row.LastUsedAt.After(into.LastUsedAt) {
		into.LastUsedAt = row.LastUsedAt
	}
	return into
}

func (c Catalog) source(name string, available bool) string {
	switch {
	case c.extensions[name]:
		return "extension"
	case strings.HasPrefix(name, "phone_"):
		return "phone"
	case available || builtinNames()[name]:
		return "persona"
	default:
		return "unknown"
	}
}

func (c Catalog) toolDescription(name string) string {
	for _, tool := range slices.Backward(c.tools) {
		if tool.Name == name {
			return tool.Description
		}
	}
	return ""
}

func usageCounts(row dailyRow) assistantwire.CapabilityUsageCounts {
	c := assistantwire.CapabilityUsageCounts{
		CallsTotal: row.CallsTotal, CallsDirect: row.CallsDirect, CallsFolded: row.CallsFolded, CallsError: row.CallsError,
		CallsDiscovered: row.CallsDiscovered, LastUsedAt: row.LastUsedAt.UTC(),
	}
	if c.CallsTotal > 0 {
		c.FoldRate = float64(row.CallsFolded) / float64(row.CallsTotal)
		c.ErrorRate = float64(row.CallsError) / float64(row.CallsTotal)
		c.AvgDurationMS = float64(row.TotalDurationMS) / float64(row.CallsTotal)
	}
	return c
}

func recommend(item assistantwire.CapabilityUsageEntry, freeBytes int, windowCalls int64) assistantwire.CapabilityRecommendation {
	return recommendByDemand(item, freeBytes, windowCalls, item.CallsFolded, item.FoldRate)
}

func recommendSOTA(item assistantwire.CapabilityUsageEntry, freeBytes int, windowCalls int64) assistantwire.CapabilityRecommendation {
	demand := item.CallsFolded + item.CallsDiscovered
	var discoveryRate float64
	if item.CallsTotal > 0 {
		discoveryRate = float64(demand) / float64(item.CallsTotal)
	}
	return recommendByDemand(item, freeBytes, windowCalls, demand, discoveryRate)
}

func recommendByDemand(item assistantwire.CapabilityUsageEntry, freeBytes int, windowCalls, demand int64, rate float64) assistantwire.CapabilityRecommendation {
	if item.SensitiveLocked || item.PinOverride != assistantwire.CapabilityPinDefault {
		return assistantwire.CapabilityRecommendNone
	}
	if item.EffectiveState == assistantwire.CapabilityStateFolded && demand >= 5 &&
		rate >= 0.5 && item.ErrorRate <= 0.2 && item.SchemaBytes <= freeBytes {
		return assistantwire.CapabilityRecommendPin
	}
	if item.EffectiveState == assistantwire.CapabilityStateEager && item.CallsTotal == 0 && windowCalls >= 5 {
		return assistantwire.CapabilityRecommendFold
	}
	return assistantwire.CapabilityRecommendNone
}
