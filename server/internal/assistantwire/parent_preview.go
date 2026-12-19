package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

type ParentEvidenceKind string

const (
	ParentEvidenceSourceTask        ParentEvidenceKind = "source_task"
	ParentEvidenceRepositoryLink    ParentEvidenceKind = "repository_link"
	ParentEvidencePossibleDuplicate ParentEvidenceKind = "possible_duplicate"
)

func (k ParentEvidenceKind) Valid() bool {
	switch k {
	case ParentEvidenceSourceTask, ParentEvidenceRepositoryLink, ParentEvidencePossibleDuplicate:
		return true
	}
	return false
}

type ParentEvidence struct {
	Kind   ParentEvidenceKind `json:"kind"`
	Detail string             `json:"detail"`
}

type ParentCandidate struct {
	TodoID          wireids.TodoID   `json:"todo_id"`
	Title           string           `json:"title"`
	SuggestedPartOf wireids.TodoID   `json:"suggested_part_of"`
	Evidence        []ParentEvidence `json:"evidence"`
}

type ParentPreview struct {
	TaskNumber       int               `json:"task_number"`
	PartOf           wireids.TodoID    `json:"part_of,omitempty"`
	ConfirmParent    bool              `json:"confirm_parent"`
	ParentCandidates []ParentCandidate `json:"parent_candidates,omitempty"`
}
