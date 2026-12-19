package health

import (
	_ "embed"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Generated from MuscleMap by scripts/assets/convert_musclemap.py. The asset
// carries the pinned source and full upstream MIT notice in the release binary.
//
//go:embed strength_muscle_paths.json
var strengthMusclePathsJSON string

type strengthMusclePath struct {
	Muscle string `json:"muscle"`
	D      string `json:"d"`
}

var strengthMusclePaths = readStrengthMusclePaths()

func readStrengthMusclePaths() []strengthMusclePath {
	var asset struct {
		Nodes []strengthMusclePath `json:"nodes"`
	}
	// Muscle text and the rest of the page still work if the asset cannot load.
	if json.Unmarshal([]byte(strengthMusclePathsJSON), &asset) != nil {
		return nil
	}
	return asset.Nodes
}

func strengthMuscleLegend(l i18n.Lang, primary, secondary []string) []wire.Component {
	var items []wire.Component
	for _, group := range []struct {
		label string
		keys  []string
	}{{"muscle_primary", primary}, {"muscle_secondary", secondary}} {
		// Personal labels can be long. Keep each line within the wire text limit.
		for start := 0; start < len(group.keys); start += 8 {
			names := strengthMuscleList(l, group.keys[start:min(start+8, len(group.keys))])
			items = append(items, wire.Component{Type: wire.ComponentText,
				Text: strengthText(l, group.label, i18n.Args{"muscles": names})})
		}
	}
	return items
}

func strengthMuscleComponents(l i18n.Lang, primary, secondary []string) []wire.Component {
	items := strengthMuscleLegend(l, primary, secondary)
	if len(items) == 0 {
		return nil
	}

	neutral := json.RawMessage(`"gray"`)
	highlight := json.RawMessage(`"blue"`)
	inactiveOpacity := json.RawMessage(`0.28`)
	secondaryOpacity := json.RawMessage(`0.72`)
	outline := json.RawMessage(`2`)
	nodes := make([]wire.DiagramNode, 0, len(strengthMusclePaths))
	hasHighlight := false
	for _, p := range strengthMusclePaths {
		node := wire.DiagramNode{Kind: wire.DiagramNodeKindPath, D: p.D, FillColor: &neutral, Opacity: &inactiveOpacity}
		switch {
		case p.Muscle != "" && slices.Contains(primary, p.Muscle):
			node.FillColor, node.Opacity = &highlight, nil
			hasHighlight = true
		case p.Muscle != "" && slices.Contains(secondary, p.Muscle):
			node.StrokeColor, node.StrokeWidth, node.Opacity = &highlight, &outline, &secondaryOpacity
			hasHighlight = true
		}
		nodes = append(nodes, node)
	}

	if !hasHighlight {
		return items
	}
	diagram := wire.Component{Type: wire.ComponentDiagram, ViewBox: []float64{0, 0, 458, 428}, DiagramNodes: nodes,
		Alt: strengthText(l, "muscle_diagram")}
	return append([]wire.Component{diagram}, items...)
}

func strengthMappedMuscles(keys []string) []string {
	var mapped []string
	for _, key := range keys {
		if slices.ContainsFunc(strengthMusclePaths, func(p strengthMusclePath) bool { return p.Muscle == key }) {
			mapped = append(mapped, key)
		}
	}
	return mapped
}

func strengthSessionMuscles(exercises []assistantwire.StrengthExercise) (primary, secondary []string) {
	for _, e := range exercises {
		p, s := strengthMuscleGroups(e)
		primary = append(primary, strengthMappedMuscles(p)...)
		secondary = append(secondary, strengthMappedMuscles(s)...)
	}
	slices.Sort(primary)
	primary = slices.Compact(primary)
	slices.Sort(secondary)
	secondary = slices.DeleteFunc(slices.Compact(secondary), func(key string) bool { return slices.Contains(primary, key) })
	return primary, secondary
}
