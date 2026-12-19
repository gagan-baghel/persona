package webpublishing

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type reviewShareSummary struct {
	ID                   string    `json:"id"`
	TokenPreview         string    `json:"token_preview"`
	Title                string    `json:"title"`
	Status               string    `json:"status"`
	Locked               bool      `json:"locked"`
	HasPasscode          bool      `json:"has_passcode"`
	SourceMachine        string    `json:"source_machine,omitempty"`
	SourceSession        string    `json:"source_session,omitempty"`
	SourceItemID         string    `json:"source_item_id,omitempty"`
	SupersedesSnapshotID string    `json:"supersedes_snapshot_id,omitempty"`
	CommentCount         int       `json:"comment_count"`
	UnreadCommentCount   int       `json:"unread_comment_count"`
	OpenCommentCount     int       `json:"open_comment_count"`
	ResolvedCommentCount int       `json:"resolved_comment_count"`
	AssetCount           int       `json:"asset_count"`
	ExpiresAt            time.Time `json:"expires_at,omitzero"`
	RevokedAt            time.Time `json:"revoked_at,omitzero"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type reviewShareComment struct {
	ID               string  `json:"id"`
	ParentID         *string `json:"parent_id,omitempty"`
	SectionKey       string  `json:"section_key"`
	SectionLabel     string  `json:"section_label,omitempty"`
	AuthorName       string  `json:"author_name"`
	AuthorRole       string  `json:"author_role,omitempty"`
	Visibility       string  `json:"visibility,omitempty"`
	InviteLabel      string  `json:"invite_label,omitempty"`
	QuoteText        string  `json:"quote_text,omitempty"`
	QuoteStart       *int    `json:"quote_start,omitempty"`
	QuoteEnd         *int    `json:"quote_end,omitempty"`
	ResolutionStatus string  `json:"resolution_status,omitempty"`
	ResolutionNote   string  `json:"resolution_note,omitempty"`

	ResolvedInSnapshotID string    `json:"resolved_in_snapshot_id,omitempty"`
	Body                 string    `json:"body"`
	CreatedAt            time.Time `json:"created_at"`
}

type reviewShareCommentEvent struct {
	ID        string `json:"id"`
	CommentID string `json:"comment_id"`

	ActorName     string    `json:"actor_name"`
	EventKind     string    `json:"event_kind"`
	FromStatus    string    `json:"from_status,omitempty"`
	ToStatus      string    `json:"to_status,omitempty"`
	Note          string    `json:"note,omitempty"`
	RefSnapshotID string    `json:"ref_snapshot_id,omitempty"`
	RefSessionID  string    `json:"ref_session_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type reviewsListResult struct {
	Reviews []reviewShareSummary `json:"reviews"`
}

type reviewsGetResult struct {
	Review        reviewShareSummary        `json:"review"`
	Comments      []reviewShareComment      `json:"comments"`
	Events        []reviewShareCommentEvent `json:"events,omitempty"`
	SectionTitles map[string]string         `json:"section_titles,omitempty"`
}

func quoteUntrusted(value string) string {
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
	return strings.NewReplacer("<", `\u003c`, ">", `\u003e`).Replace(strings.TrimSuffix(out.String(), "\n"))
}

func safeReviewScalar(s string) string {
	for _, r := range s {
		if r == '<' || r == '>' || r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' {
			return quoteUntrusted(s)
		}
	}
	return s
}

func writeReviewSummary(b *strings.Builder, indent string, r reviewShareSummary) {
	fmt.Fprintf(b, "%sid: %s | title: %s | status: %s | token_preview: %s | locked: %t | has_passcode: %t | comments: %d | unread: %d | open: %d | resolved: %d | assets: %d",
		indent,
		safeReviewScalar(r.ID),
		quoteUntrusted(r.Title),
		safeReviewScalar(r.Status),
		safeReviewScalar(r.TokenPreview),
		r.Locked,
		r.HasPasscode,
		r.CommentCount,
		r.UnreadCommentCount,
		r.OpenCommentCount,
		r.ResolvedCommentCount,
		r.AssetCount,
	)
	if r.SourceMachine != "" {
		fmt.Fprintf(b, " | source_machine: %s", safeReviewScalar(r.SourceMachine))
	}
	if r.SourceSession != "" {
		fmt.Fprintf(b, " | source_session: %s", safeReviewScalar(r.SourceSession))
	}
	if r.SourceItemID != "" {
		fmt.Fprintf(b, " | source_item_id: %s", safeReviewScalar(r.SourceItemID))
	}
	if r.SupersedesSnapshotID != "" {
		fmt.Fprintf(b, " | supersedes: %s", safeReviewScalar(r.SupersedesSnapshotID))
	}
	if !r.ExpiresAt.IsZero() {
		fmt.Fprintf(b, " | expires_at: %s", r.ExpiresAt.UTC().Format(time.RFC3339))
	}
	if !r.RevokedAt.IsZero() {
		fmt.Fprintf(b, " | revoked_at: %s", r.RevokedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(b, " | created_at: %s | updated_at: %s\n",
		r.CreatedAt.UTC().Format(time.RFC3339),
		r.UpdatedAt.UTC().Format(time.RFC3339),
	)
}

func formatReviewSharesList(res reviewsListResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "count: %d\n", len(res.Reviews))
	for _, r := range res.Reviews {
		writeReviewSummary(&b, "  - ", r)
	}
	return b.String()
}

func formatReviewCommentsGet(res reviewsGetResult, includeComments bool) string {
	var b strings.Builder
	b.WriteString("review:\n")
	writeReviewSummary(&b, "  ", res.Review)
	if !includeComments {
		b.WriteString("comments: omitted (include_comments=false)\n")
		return b.String()
	}
	fmt.Fprintf(&b, "comments (%d):\n", len(res.Comments))
	for _, c := range res.Comments {
		fmt.Fprintf(&b, "  - id: %s", safeReviewScalar(c.ID))
		if c.ParentID != nil && *c.ParentID != "" {
			fmt.Fprintf(&b, " | parent_id: %s", safeReviewScalar(*c.ParentID))
		}
		secLabel := strings.TrimSpace(c.SectionLabel)
		if secLabel == "" && res.SectionTitles != nil {
			secLabel = strings.TrimSpace(res.SectionTitles[c.SectionKey])
		}
		fmt.Fprintf(&b, " | section_key: %s", quoteUntrusted(c.SectionKey))
		if secLabel != "" {
			fmt.Fprintf(&b, " | section_label: %s", quoteUntrusted(secLabel))
		}
		if c.AuthorRole != "" {
			fmt.Fprintf(&b, " | author_role: %s", safeReviewScalar(c.AuthorRole))
		}
		if c.Visibility == "internal" {
			b.WriteString(" | visibility: internal")
		}
		if c.ResolutionStatus != "" {
			fmt.Fprintf(&b, " | resolution_status: %s", safeReviewScalar(c.ResolutionStatus))
		}
		fmt.Fprintf(&b, " | created_at: %s\n", c.CreatedAt.UTC().Format(time.RFC3339))
		fmt.Fprintf(&b, "    author_name: %s\n", quoteUntrusted(c.AuthorName))
		if c.InviteLabel != "" {
			fmt.Fprintf(&b, "    invite_label: %s\n", quoteUntrusted(c.InviteLabel))
		}
		if c.QuoteText != "" {
			fmt.Fprintf(&b, "    quote_text: %s", quoteUntrusted(c.QuoteText))
			if c.QuoteStart != nil && c.QuoteEnd != nil {
				fmt.Fprintf(&b, " (range: %d-%d)", *c.QuoteStart, *c.QuoteEnd)
			}
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "    body: %s\n", quoteUntrusted(c.Body))
		if c.ResolutionNote != "" || c.ResolvedInSnapshotID != "" {
			fmt.Fprintf(&b, "    resolution_note: %s", quoteUntrusted(c.ResolutionNote))
			if c.ResolvedInSnapshotID != "" {
				fmt.Fprintf(&b, " | resolved_in_snapshot: %s", safeReviewScalar(c.ResolvedInSnapshotID))
			}
			b.WriteByte('\n')
		}
	}
	if len(res.Events) > 0 {
		fmt.Fprintf(&b, "events (%d):\n", len(res.Events))
		for _, ev := range res.Events {
			fmt.Fprintf(&b, "  - comment_id: %s | kind: %s | actor: %s",
				safeReviewScalar(ev.CommentID),
				safeReviewScalar(ev.EventKind),
				quoteUntrusted(ev.ActorName),
			)
			if ev.FromStatus != "" || ev.ToStatus != "" {
				fmt.Fprintf(&b, " | transition: %s -> %s", safeReviewScalar(ev.FromStatus), safeReviewScalar(ev.ToStatus))
			}
			if ev.RefSnapshotID != "" {
				fmt.Fprintf(&b, " | ref_snapshot: %s", safeReviewScalar(ev.RefSnapshotID))
			}
			if ev.RefSessionID != "" {
				fmt.Fprintf(&b, " | ref_session: %s", safeReviewScalar(ev.RefSessionID))
			}
			if ev.Note != "" {
				fmt.Fprintf(&b, " | note: %s", quoteUntrusted(ev.Note))
			}
			fmt.Fprintf(&b, " | at: %s\n", ev.CreatedAt.UTC().Format(time.RFC3339))
		}
	}
	return b.String()
}
