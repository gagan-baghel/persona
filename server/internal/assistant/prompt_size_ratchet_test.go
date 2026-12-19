//go:build !assistant_shard || assistant_tools_prompts

package assistant

// The size ratchet for the assistant's prompts (docs/assistant/prompts.md "Golden tests", #6881; the proposal's
// step P0, docs/design/proposals/assistant-instructions.md 4a). The shared instructions, the MCP tool descriptions
// and the supervision events grow one rule at a time, and nothing stops a removed manual from coming back; this
// test makes growth a visible decision. It measures the UTF-8 size of every watched piece, compares it with the
// baseline in testdata/prompt_sizes.json and fails when a piece grows past it. The baseline's total only goes
// down, like the Apple token ratchet (apple/PersonaTests TokenRatchetTests): a rule that has to grow is shortened
// or moved elsewhere first. A single piece may still grow when text moves between prompts and the total falls by
// more (a move into the shared instructions shrinks the goldens it came from); such a PR says where the text moved
// to. After such a move, or a new piece, rewrite the baseline in the same PR by running
//
//	PROMPT_SIZE_UPDATE=1 go test ./internal/assistant -run PromptSizeRatchet
//
// which also adds new keys and drops removed ones, but refuses to write a larger total. Only growth fails: a piece
// that shrank or is no longer measured is noted, and lowering the baseline for it is tidying anyone can do, then or
// later (python3 scripts/ci/lower_baselines.py; docs/operations/testing.md, "Count ratchets").

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/testkit"
)

func TestPromptSizeRatchet(t *testing.T) {
	baseline := map[string]int{}
	if raw, err := os.ReadFile(promptSizeBaseline); err == nil {
		if err := json.Unmarshal(raw, &baseline); err != nil {
			t.Fatalf("%s: %v", promptSizeBaseline, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	current := promptSizePieces(t)

	if os.Getenv("PROMPT_SIZE_UPDATE") != "" {
		testkit.WritePromptSizeBaseline(t, promptSizeBaseline, baseline, current)
		return
	}

	keys := make([]string, 0, len(current)+len(baseline))
	for key := range current {
		keys = append(keys, key)
	}
	for key := range baseline {
		if _, ok := current[key]; !ok {
			keys = append(keys, key)
		}
	}
	// Sorted so a failure lists the same keys in the same order on every machine.
	sort.Strings(keys)
	for _, key := range keys {
		old, inBaseline := baseline[key]
		cur, inCurrent := current[key]
		switch {
		case !inCurrent:
			t.Logf("%s is no longer measured; lowering the baseline is tidying anyone can do: python3 scripts/ci/lower_baselines.py, or PROMPT_SIZE_UPDATE=1 go test ./internal/assistant -run PromptSizeRatchet", key)
		case !inBaseline:
			t.Errorf("%s is new at %d bytes; PROMPT_SIZE_UPDATE=1 go test ./internal/assistant -run PromptSizeRatchet adds it", key, cur)
		case cur > old && strings.HasPrefix(key, fixedPrefixKey):
			t.Errorf("%s grew from %d to %d bytes; a role's fixed prefix (instructions + supervision policy + eager tools) only goes down: shorten the text or defer a tool instead", key, old, cur)
		case cur > old:
			t.Errorf("%s grew from %d to %d bytes; growth is decided when the baseline is updated, never slipped in: when moving text between prompts, PROMPT_SIZE_UPDATE=1 go test ./internal/assistant -run PromptSizeRatchet accepts it as long as the total goes down", key, old, cur)
		case cur < old:
			t.Logf("%s shrank from %d to %d bytes; lowering the baseline is tidying anyone can do: python3 scripts/ci/lower_baselines.py, or PROMPT_SIZE_UPDATE=1 go test ./internal/assistant -run PromptSizeRatchet", key, old, cur)
		}
	}
}
