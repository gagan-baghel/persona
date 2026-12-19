package assistantwire

import "time"

type MergeTrainState string

const (
	MergeTrainQueued           MergeTrainState = "queued"
	MergeTrainActive           MergeTrainState = "active"
	MergeTrainAwaitingApproval MergeTrainState = "awaiting_approval"
)

type MergeTrainReviewPolicy string

const (
	MergeTrainHumanReviewRequired MergeTrainReviewPolicy = "human_review_required"
	// MergeTrainApproved is the historical label for an approved PR observation.
	MergeTrainApproved MergeTrainReviewPolicy = "auto_merge"
)

// MergeTrainHeadOID identifies the observed Git commit at a pull request's head.
type MergeTrainHeadOID string

type MergeTrainQueueItem struct {
	TodoID    TaskID                 `json:"todo_id"`
	PRNumber  int                    `json:"pr_number,omitempty"`
	PRURL     string                 `json:"pr_url,omitempty"`
	State     MergeTrainState        `json:"state"`
	Policy    MergeTrainReviewPolicy `json:"policy"`
	Approved  bool                   `json:"approved"`
	Position  int                    `json:"position"`
	Conflicts bool                   `json:"conflicts"`
	HeadOID   MergeTrainHeadOID      `json:"head_oid,omitempty"`
	CheckedAt time.Time              `json:"checked_at,omitzero"`
}

type MergeTrainRepoQueue struct {
	RepoKey string                `json:"repo_key"`
	Head    *MergeTrainQueueItem  `json:"head,omitempty"`
	Queue   []MergeTrainQueueItem `json:"queue"`
}

type MergeTrainTodoBadge struct {
	RepoKey    string          `json:"repo_key"`
	Position   int             `json:"position"`
	AheadPRURL string          `json:"ahead_pr_url,omitempty"`
	State      MergeTrainState `json:"state"`
}

// MergeTrainSnapshot projects saved PR observations and their positions in each repository.
type MergeTrainSnapshot struct {
	Repos  []MergeTrainRepoQueue          `json:"repos"`
	ByTodo map[TaskID]MergeTrainTodoBadge `json:"by_todo"`
}
