package runtimeextras

import (
	"bufio"
	"io"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/node/transcriptindex"
	"github.com/nwverse/persona/server/internal/proto"
)

// AgyModelList reads the first row per ID in the Antigravity CLI catalog.
// It groups effort variants and includes context windows only when explicitly reported.
func AgyModelList(r io.Reader) ([]proto.AgentModel, map[string]int, error) {
	var models []proto.AgentModel
	seen := map[string]bool{}
	var windows map[string]int
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		id, rest, ok := strings.Cut(strings.TrimSpace(scanner.Text()), "\t")
		if !ok || id == "" || strings.IndexFunc(id, unicode.IsSpace) >= 0 || seen[id] {
			continue
		}
		name, extra, hasExtra := strings.Cut(strings.TrimLeft(rest, "\t"), "\t")
		if name == "" {
			name = id
		}
		seen[id] = true
		models = append(models, proto.AgentModel{ID: id, Name: name})
		if hasExtra {
			for col := range strings.SplitSeq(extra, "\t") {
				if w := transcriptindex.ParseAgyModelWindow(col); w > 0 {
					if windows == nil {
						windows = map[string]int{}
					}
					windows[strings.ToLower(id)] = w
					models[len(models)-1].ContextWindow = w
					break
				}
			}
		}
	}
	groups := proto.CatalogVariantGroups(models)
	for i := range models {
		model := &models[i]
		if proto.IsOrchestratorModelID(model.ID) {
			model.Orchestrator = inferAgyOrchestratorSpec(model.ID, seen)
			continue
		}
		base := proto.TrimModelWindow(model.ID)
		if prefix, level, ok := proto.SplitModelEffortSuffix(base); ok && len(groups[strings.ToLower(prefix)]) > 1 {
			model.DefaultEffort, base = level, prefix
		}
		// A lone suffix is part of the name. It cannot establish a fixed
		// effort for the row merely by appearing in its own catalog.
		variants := groups[strings.ToLower(base)]
		for _, level := range proto.EffortLevels {
			if variants[level] != "" {
				model.Efforts = append(model.Efforts, level)
			}
		}
	}
	return models, windows, scanner.Err()
}

func inferAgyOrchestratorSpec(id string, seen map[string]bool) *proto.OrchestratorSpec {
	trimmed := strings.TrimSpace(id)
	if !proto.IsOrchestratorModelID(trimmed) {
		return nil
	}
	seenLower := make(map[string]string, len(seen))
	for k := range seen {
		seenLower[strings.ToLower(k)] = k
	}
	variant := "carbon"
	if rest, ok := strings.CutPrefix(strings.ToLower(trimmed), "gemini-pro-orchestrator-"); ok && rest != "" {
		variant = rest
	} else if rest, ok := strings.CutPrefix(strings.ToLower(trimmed), "gemini-orchestrator-"); ok && rest != "" {
		variant = rest
	}
	planner := pickAgyOrchestratorVariant("gemini-4-"+variant, seenLower)
	executor := pickAgyOrchestratorVariant("gemini-4-hydrogen", seenLower)
	if planner == "" && executor == "" {
		return nil
	}
	return &proto.OrchestratorSpec{
		DefaultPlanner:  planner,
		DefaultExecutor: executor,
	}
}

func pickAgyOrchestratorVariant(prefix string, seenLower map[string]string) string {
	if prefix == "" {
		return ""
	}
	if exact, ok := seenLower[strings.ToLower(prefix+"-high")]; ok {
		return exact
	}
	for _, level := range []string{"max", "xhigh", "high", "medium", "low"} {
		if exact, ok := seenLower[strings.ToLower(prefix+"-"+level)]; ok {
			return exact
		}
	}
	return seenLower[strings.ToLower(prefix)]
}
