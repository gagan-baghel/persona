package dispatchmatch

import (
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func ParentPreviewReceipt(result []assistantwire.ParentPreview) (string, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return "Parent preview only. No plan was saved or dispatched. For confirm_parent, verify the scope and choose explicitly: " +
		"continue the original delivery with continues and continues_why, set part_of for a separate delivery in the same matter, " +
		"or leave it unset for independent work. Use after only for a prerequisite. Call task_plan again without preview_parents to dispatch.\n" +
		string(raw), nil
}

func ParentSignals(source string, links []string, refs map[string]bool, similar, sameDir bool) []assistantwire.ParentEvidence {
	var evidence []assistantwire.ParentEvidence
	if source != "" {
		evidence = append(evidence, assistantwire.ParentEvidence{Kind: assistantwire.ParentEvidenceSourceTask, Detail: source})
	}
	for _, link := range links {
		if refs[link] {
			evidence = append(evidence, assistantwire.ParentEvidence{Kind: assistantwire.ParentEvidenceRepositoryLink, Detail: link})
			break
		}
	}
	if similar {
		detail := "Similar task title."
		if sameDir {
			detail = "Similar task title and shared working directory."
		}
		evidence = append(evidence, assistantwire.ParentEvidence{Kind: assistantwire.ParentEvidencePossibleDuplicate, Detail: detail})
	}
	return evidence
}

func SelectParents(matches []assistantwire.ParentCandidate, visible func(wireids.TodoID) bool) []assistantwire.ParentCandidate {
	priority := map[assistantwire.ParentEvidenceKind]int{
		assistantwire.ParentEvidenceSourceTask:        0,
		assistantwire.ParentEvidenceRepositoryLink:    1,
		assistantwire.ParentEvidencePossibleDuplicate: 2,
	}
	slices.SortStableFunc(matches, func(a, b assistantwire.ParentCandidate) int {
		return priority[a.Evidence[0].Kind] - priority[b.Evidence[0].Kind]
	})
	var selected []assistantwire.ParentCandidate
	roots := map[wireids.TodoID]bool{}
	for _, match := range matches {
		root := match.SuggestedPartOf
		if !visible(match.TodoID) || !visible(root) || roots[root] {
			continue
		}
		selected = append(selected, match)
		roots[root] = true
		if len(selected) == 4 {
			break
		}
	}
	return selected
}
