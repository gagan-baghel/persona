package assistantwire

import "time"

// Hub-owned external document review shares exposed to the assistant over app.call.
const (
	// AppReviews is the hub's static snapshot review app.
	AppReviews = "reviews"
	// ReviewsList: ReviewsListParams -> ReviewsListResult.
	ReviewsList = "reviews.list"
	// ReviewsGet: ReviewsGetParams -> ReviewsGetResult.
	ReviewsGet = "reviews.get"
)

// Named contract ID types for static document review shares.
type (
	// ReviewShareID identifies a static document review share/snapshot.
	ReviewShareID string
	// ReviewShareSourceItemID identifies the source transcript item a share originated from.
	ReviewShareSourceItemID string
	// ReviewShareCommentID identifies a comment on a review share.
	ReviewShareCommentID string
	// ReviewShareCommentEventID identifies a resolution/activity event for a review share comment.
	ReviewShareCommentEventID string
	// ReviewShareSessionID identifies an assistant session referenced by a review event.
	ReviewShareSessionID string
)

// ReviewShareStatus is the lifecycle state of a review snapshot share.
type ReviewShareStatus string

const (
	ReviewShareStatusActive  ReviewShareStatus = "active"
	ReviewShareStatusLocked  ReviewShareStatus = "locked"
	ReviewShareStatusExpired ReviewShareStatus = "expired"
	ReviewShareStatusRevoked ReviewShareStatus = "revoked"
)

// Valid reports whether s is a declared ReviewShareStatus.
func (s ReviewShareStatus) Valid() bool {
	return s == ReviewShareStatusActive || s == ReviewShareStatusLocked ||
		s == ReviewShareStatusExpired || s == ReviewShareStatusRevoked
}

// ReviewResolutionStatus is the resolution state of a review comment thread.
type ReviewResolutionStatus string

const (
	ReviewResolutionOpen       ReviewResolutionStatus = "open"
	ReviewResolutionInProgress ReviewResolutionStatus = "in_progress"
	ReviewResolutionResolved   ReviewResolutionStatus = "resolved"
	ReviewResolutionWontFix    ReviewResolutionStatus = "wontfix"
)

// Valid reports whether s is a declared ReviewResolutionStatus.
func (s ReviewResolutionStatus) Valid() bool {
	return s == ReviewResolutionOpen || s == ReviewResolutionInProgress ||
		s == ReviewResolutionResolved || s == ReviewResolutionWontFix
}

// ReviewAuthorRole identifies who posted a review comment or resolution event.
type ReviewAuthorRole string

const (
	ReviewAuthorOwner    ReviewAuthorRole = "owner"
	ReviewAuthorReviewer ReviewAuthorRole = "reviewer"
)

// Valid reports whether r is a declared ReviewAuthorRole.
func (r ReviewAuthorRole) Valid() bool {
	return r == ReviewAuthorOwner || r == ReviewAuthorReviewer
}

// ReviewCommentEventKind names the action recorded by a review comment event.
type ReviewCommentEventKind string

const (
	ReviewCommentEventResolutionNote ReviewCommentEventKind = "resolution_note"
	ReviewCommentEventHandoffSession ReviewCommentEventKind = "handoff_session"
	ReviewCommentEventLinkedSnapshot ReviewCommentEventKind = "linked_snapshot"
	ReviewCommentEventStatusChange   ReviewCommentEventKind = "status_change"
	ReviewCommentEventReply          ReviewCommentEventKind = "reply"
)

// Valid reports whether k is a declared ReviewCommentEventKind.
func (k ReviewCommentEventKind) Valid() bool {
	return k == ReviewCommentEventResolutionNote || k == ReviewCommentEventHandoffSession ||
		k == ReviewCommentEventLinkedSnapshot || k == ReviewCommentEventStatusChange ||
		k == ReviewCommentEventReply
}

// ReviewsListParams filters review shares returned by reviews.list.
type ReviewsListParams struct {
	SourceMachine  string `json:"source_machine,omitempty"`
	SourceSession  string `json:"source_session,omitempty"`
	IncludeRevoked bool   `json:"include_revoked,omitempty"`
}

// ReviewsGetParams requests one review share and optionally its comments via reviews.get.
type ReviewsGetParams struct {
	ID              ReviewShareID `json:"id"`
	IncludeComments bool          `json:"include_comments,omitempty"`
	SectionKey      string        `json:"section_key,omitempty"`
}

// ReviewShareSummary describes one review share without exposing raw capability tokens, passcode hashes, or reviewer secrets.
type ReviewShareSummary struct {
	ID                   ReviewShareID           `json:"id"`
	TokenPreview         string                  `json:"token_preview"`
	Title                string                  `json:"title"`
	Status               ReviewShareStatus       `json:"status"`
	Locked               bool                    `json:"locked"`
	HasPasscode          bool                    `json:"has_passcode"`
	SourceMachine        string                  `json:"source_machine,omitempty"`
	SourceSession        string                  `json:"source_session,omitempty"`
	SourceItemID         ReviewShareSourceItemID `json:"source_item_id,omitempty"`
	SupersedesSnapshotID ReviewShareID           `json:"supersedes_snapshot_id,omitempty"`
	CommentCount         int                     `json:"comment_count"`
	UnreadCommentCount   int                     `json:"unread_comment_count"`
	OpenCommentCount     int                     `json:"open_comment_count"`
	ResolvedCommentCount int                     `json:"resolved_comment_count"`
	AssetCount           int                     `json:"asset_count"`
	ExpiresAt            time.Time               `json:"expires_at,omitzero"`
	RevokedAt            time.Time               `json:"revoked_at,omitzero"`
	CreatedAt            time.Time               `json:"created_at"`
	UpdatedAt            time.Time               `json:"updated_at"`
}

// ReviewShareComment describes a comment on a review share without exposing IP hashes or cookie identities.
type ReviewShareComment struct {
	ID                   ReviewShareCommentID   `json:"id"`
	ParentID             *string                `json:"parent_id,omitempty"`
	SectionKey           string                 `json:"section_key"`
	SectionLabel         string                 `json:"section_label,omitempty"`
	AuthorName           string                 `json:"author_name"`
	AuthorRole           ReviewAuthorRole       `json:"author_role,omitempty"`
	Visibility           string                 `json:"visibility,omitempty"`
	InviteLabel          string                 `json:"invite_label,omitempty"`
	QuoteText            string                 `json:"quote_text,omitempty"`
	QuoteStart           *int                   `json:"quote_start,omitempty"`
	QuoteEnd             *int                   `json:"quote_end,omitempty"`
	ResolutionStatus     ReviewResolutionStatus `json:"resolution_status,omitempty"`
	ResolutionNote       string                 `json:"resolution_note,omitempty"`
	ResolvedBy           string                 `json:"resolved_by,omitempty"`
	ResolvedAt           time.Time              `json:"resolved_at,omitzero"`
	ResolvedInSnapshotID ReviewShareID          `json:"resolved_in_snapshot_id,omitempty"`
	Body                 string                 `json:"body"`
	CreatedAt            time.Time              `json:"created_at"`
}

// ReviewShareCommentEvent describes a resolution/activity event for a review share comment.
type ReviewShareCommentEvent struct {
	ID            ReviewShareCommentEventID `json:"id"`
	CommentID     ReviewShareCommentID      `json:"comment_id"`
	ActorRole     ReviewAuthorRole          `json:"actor_role"`
	ActorName     string                    `json:"actor_name"`
	EventKind     ReviewCommentEventKind    `json:"event_kind"`
	FromStatus    ReviewResolutionStatus    `json:"from_status,omitempty"`
	ToStatus      ReviewResolutionStatus    `json:"to_status,omitempty"`
	Note          string                    `json:"note,omitempty"`
	RefSnapshotID ReviewShareID             `json:"ref_snapshot_id,omitempty"`
	RefSessionID  ReviewShareSessionID      `json:"ref_session_id,omitempty"`
	CreatedAt     time.Time                 `json:"created_at"`
}

// ReviewsListResult answers reviews.list.
type ReviewsListResult struct {
	Reviews []ReviewShareSummary `json:"reviews"`
}

// ReviewsGetResult answers reviews.get.
type ReviewsGetResult struct {
	Review        ReviewShareSummary        `json:"review"`
	Comments      []ReviewShareComment      `json:"comments"`
	Events        []ReviewShareCommentEvent `json:"events,omitempty"`
	SectionTitles map[string]string         `json:"section_titles,omitempty"`
}
