package memoryapp

import (
	"os"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// memoryBudgetV2On resolves the saved owner control, or both legacy switches when no control document is saved.
// Either legacy switch being unset or different from "1" keeps legacy behavior.
func memoryBudgetV2On() bool {
	legacy := memorycontrols.ParseLegacyEnv(os.Getenv).BudgetFairness()
	return memorycontrols.BudgetFairnessEnabled(legacy)
}

// budgetV2Format describes an additive rendered block. body returns exactly the
// text rendered for an entry, after escaping and line normalization. Numbered
// formats use the decimal position, a dot and a space; other formats have one
// constant prefix. fixedBytes is the non-empty block's header and footer.
type budgetV2Format struct {
	body                func(proto.AssistantEntry) string
	fixedBytes          int
	firstSeparatorBytes int
	separatorBytes      int
	prefixBytes         int
	numbered            bool
}

// inboxBudgetV2Format mirrors inboxMemoryContext: selected entries become
// "- "+oneLine(ContextBody(text)), separated by one newline and with no wrapper.
// Tags and provenance already rendered into Text therefore spend bytes exactly
// once, rather than through a separate estimate.
func inboxBudgetV2Format() budgetV2Format {
	return budgetV2Format{
		body: func(e proto.AssistantEntry) string {
			return textfmt.OneLine(prompts.ContextBody(e.Text))
		},
		separatorBytes: len("\n"),
		prefixBytes:    len("- "),
	}
}

// mostImportantWithinV2 scans from most to least important. An oversized entry
// is skipped without stopping older, smaller entries. kept marks the chosen
// indices so the returned entries retain their original stable order.
func mostImportantWithinV2(entries []proto.AssistantEntry, most int) []proto.AssistantEntry {
	return selectMostImportantWithinV2(entries, most, inboxBudgetV2Format())
}

// selectMostImportantWithinV2 uses the exact additive costs of the renderer.
// It never clips a string, so selected UTF-8 remains intact.
func selectMostImportantWithinV2(entries []proto.AssistantEntry, most int, format budgetV2Format) []proto.AssistantEntry {
	if len(entries) == 0 {
		return entries
	}
	if most < 0 {
		return entries[:0]
	}
	kept := make([]bool, len(entries))
	used, selected := 0, 0
	for i := len(entries) - 1; i >= 0; i-- {
		added := format.addedBytes(len(format.body(entries[i])), selected)
		if added > most-used {
			continue
		}
		kept[i] = true
		used += added
		selected++
	}
	out := make([]proto.AssistantEntry, 0, selected)
	for i, keep := range kept {
		if keep {
			out = append(out, entries[i])
		}
	}
	return out
}

// addedBytes is the cost of prepending one entry to selected existing entries.
// A prepended entry takes position one and shifts numbered entries by one.
func (f budgetV2Format) addedBytes(bodyBytes, selected int) int {
	added := bodyBytes + f.positionPrefixBytes(1)
	if selected == 0 {
		added += f.fixedBytes + f.firstSeparatorBytes
	} else {
		added += f.separatorBytes
	}
	if f.numbered {
		added += numberedPrefixGrowth(selected)
	}
	return added
}

func (f budgetV2Format) positionPrefixBytes(position int) int {
	if f.numbered {
		return len(strconv.Itoa(position)) + len(". ")
	}
	return f.prefixBytes
}

// numberedPrefixGrowth counts positions 9, 99, ... whose decimal width grows
// when an older entry is prepended. It is also digits(selected+1)-1.
func numberedPrefixGrowth(selected int) int {
	if selected < 9 {
		return 0
	}
	next := selected + 1
	if next <= 0 { // The largest int has the same digit count as its successor.
		return len(strconv.Itoa(selected)) - 1
	}
	return len(strconv.Itoa(next)) - 1
}
