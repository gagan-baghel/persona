package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrReviewNotFound        = errors.New("review snapshot not found")
	ErrReviewCommentNotFound = errors.New("review comment not found")
	ErrReviewCommentParent   = errors.New("review comment parent not found")
)

type ReviewSnapshot struct {
	ID                   string     `json:"id"`
	TokenHash            string     `json:"-"`
	TokenPreview         string     `json:"token_preview"`
	Title                string     `json:"title"`
	Markdown             string     `json:"markdown,omitempty"`
	SourceMachine        string     `json:"source_machine,omitempty"`
	SourceSession        string     `json:"source_session,omitempty"`
	SourceItemID         string     `json:"source_item_id,omitempty"`
	SupersedesSnapshotID string     `json:"supersedes_snapshot_id,omitempty"`
	OwnerCredentialID    string     `json:"owner_credential_id,omitempty"`
	PasscodeHash         string     `json:"-"`
	PasscodeVersion      int        `json:"-"`
	HasPasscode          bool       `json:"has_passcode"`
	Locked               bool       `json:"locked"`
	ExpiresAt            *time.Time `json:"expires_at,omitempty"`
	RevokedAt            *time.Time `json:"revoked_at,omitempty"`
	OwnerSeenAt          *time.Time `json:"owner_seen_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	CommentCount         int        `json:"comment_count"`
	UnreadCommentCount   int        `json:"unread_comment_count"`
	OpenCommentCount     int        `json:"open_comment_count"`
	ResolvedCommentCount int        `json:"resolved_comment_count"`
	AssetCount           int        `json:"asset_count"`
}

type ReviewSnapshotAsset struct {
	ID          string    `json:"id"`
	SnapshotID  string    `json:"-"`
	OriginalRef string    `json:"original_ref"`
	Filename    string    `json:"filename"`
	MimeType    string    `json:"mime_type"`
	SizeBytes   int       `json:"size_bytes"`
	SHA256      string    `json:"sha256,omitempty"`
	Data        []byte    `json:"-"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
}

type ReviewReviewerIdentity struct {
	ID          string    `json:"id"`
	CookieHash  string    `json:"-"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

type ReviewComment struct {
	ID                   string     `json:"id"`
	SnapshotID           string     `json:"-"`
	ReviewerID           string     `json:"-"`
	ParentID             *string    `json:"parent_id"`
	SectionKey           string     `json:"section_key"`
	SectionLabel         string     `json:"section_label,omitempty"`
	AuthorName           string     `json:"author_name"`
	AuthorRole           string     `json:"author_role,omitempty"`
	Visibility           string     `json:"visibility,omitempty"`
	QuoteText            string     `json:"quote_text,omitempty"`
	QuotePrefix          string     `json:"quote_prefix,omitempty"`
	QuoteSuffix          string     `json:"quote_suffix,omitempty"`
	QuoteStart           *int       `json:"quote_start,omitempty"`
	QuoteEnd             *int       `json:"quote_end,omitempty"`
	InviteID             string     `json:"invite_id,omitempty"`
	InviteLabel          string     `json:"invite_label,omitempty"`
	ResolutionStatus     string     `json:"resolution_status,omitempty"`
	ResolutionNote       string     `json:"resolution_note,omitempty"`
	ResolvedBy           string     `json:"resolved_by,omitempty"`
	ResolvedAt           *time.Time `json:"resolved_at,omitempty"`
	ResolvedInSnapshotID string     `json:"resolved_in_snapshot_id,omitempty"`
	Body                 string     `json:"body"`
	IPHash               string     `json:"-"`
	IsMine               bool       `json:"is_mine"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at,omitempty"`
	// EventID optionally records a reply audit event in the same transaction as CreateReviewComment.
	EventID string `json:"-"`
}

// ReviewCommentEvent records status changes, fix notes, linked revisions, replies, or session handoffs.
type ReviewCommentEvent struct {
	ID            string    `json:"id"`
	SnapshotID    string    `json:"snapshot_id"`
	CommentID     string    `json:"comment_id"`
	ActorRole     string    `json:"actor_role"`
	ActorName     string    `json:"actor_name"`
	EventKind     string    `json:"event_kind"`
	FromStatus    string    `json:"from_status,omitempty"`
	ToStatus      string    `json:"to_status,omitempty"`
	Note          string    `json:"note,omitempty"`
	RefSnapshotID string    `json:"ref_snapshot_id,omitempty"`
	RefSessionID  string    `json:"ref_session_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// ReviewCommentResolutionUpdate updates a review comment's fix status/notes and writes an audit event.
type ReviewCommentResolutionUpdate struct {
	EventID              string
	ResolutionStatus     *string
	ResolutionNote       *string
	ResolvedBy           string
	ResolvedInSnapshotID *string
	HandoffSessionID     *string
	ActorRole            string
	ActorName            string
	Now                  time.Time
}

// ReviewSnapshotInvite represents a reviewer-specific invite link for a snapshot.
type ReviewSnapshotInvite struct {
	ID             string     `json:"id"`
	SnapshotID     string     `json:"snapshot_id"`
	ReviewerLabel  string     `json:"reviewer_label"`
	BypassPasscode bool       `json:"bypass_passcode"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// ReviewCommentDigestBatch groups undigested comments for one active snapshot.
type ReviewCommentDigestBatch struct {
	Snapshot ReviewSnapshot
	Comments []ReviewComment
}

type ReviewSnapshotUpdate struct {
	Title        *string
	Locked       *bool
	PasscodeHash *string
	BumpPasscode bool
	ExpiresAt    *time.Time
	ClearExpiry  bool
}

func (d *DB) CreateReviewSnapshot(ctx context.Context, snap ReviewSnapshot, assets []ReviewSnapshotAsset) (ReviewSnapshot, error) {
	var created ReviewSnapshot
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO review_snapshots (
				id, token_hash, token_preview, title, markdown,
				source_machine, source_session, source_item_id, supersedes_snapshot_id, owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10,$11,$12,$13,$14)
			RETURNING id, token_hash, token_preview, title, markdown,
				source_machine, source_session, source_item_id, COALESCE(supersedes_snapshot_id, ''), owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at, revoked_at, owner_seen_at, created_at, updated_at`,
			snap.ID, snap.TokenHash, snap.TokenPreview, snap.Title, snap.Markdown,
			snap.SourceMachine, snap.SourceSession, snap.SourceItemID, snap.SupersedesSnapshotID, snap.OwnerCredentialID,
			snap.PasscodeHash, snap.PasscodeVersion, snap.Locked, snap.ExpiresAt,
		).Scan(
			&created.ID, &created.TokenHash, &created.TokenPreview, &created.Title, &created.Markdown,
			&created.SourceMachine, &created.SourceSession, &created.SourceItemID, &created.SupersedesSnapshotID, &created.OwnerCredentialID,
			&created.PasscodeHash, &created.PasscodeVersion, &created.Locked, &created.ExpiresAt, &created.RevokedAt,
			&created.OwnerSeenAt, &created.CreatedAt, &created.UpdatedAt,
		)
		if err != nil {
			return err
		}
		created.HasPasscode = created.PasscodeHash != ""
		created.AssetCount = len(assets)
		for _, a := range assets {
			if _, err := tx.Exec(ctx, `
				INSERT INTO review_snapshot_assets (id, snapshot_id, original_ref, filename, mime_type, size_bytes, sha256, data)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
				a.ID, created.ID, a.OriginalRef, a.Filename, a.MimeType, a.SizeBytes, a.SHA256, a.Data,
			); err != nil {
				return err
			}
		}
		return nil
	})
	return created, err
}

// ReviewSnapshotListScope restricts review snapshot listing before LIMIT is applied.
type ReviewSnapshotListScope struct {
	AllowedMachines   []string
	ExcludedMachines  []string
	RestrictToAllowed bool
}

func (d *DB) ListReviewSnapshots(ctx context.Context, sourceMachine, sourceSession string) ([]ReviewSnapshot, error) {
	return d.ListReviewSnapshotsScoped(ctx, sourceMachine, sourceSession, ReviewSnapshotListScope{})
}

func (d *DB) ListReviewSnapshotsScoped(ctx context.Context, sourceMachine, sourceSession string, scope ReviewSnapshotListScope) ([]ReviewSnapshot, error) {
	if scope.RestrictToAllowed && len(scope.AllowedMachines) == 0 {
		return []ReviewSnapshot{}, nil
	}
	allowed := scope.AllowedMachines
	if allowed == nil {
		allowed = []string{}
	}
	excluded := scope.ExcludedMachines
	if excluded == nil {
		excluded = []string{}
	}
	rows, err := d.pool.Query(ctx, `
		SELECT s.id, s.token_preview, s.title,
			s.source_machine, s.source_session, s.source_item_id, COALESCE(s.supersedes_snapshot_id, ''), s.owner_credential_id,
			(s.passcode_hash <> ''), s.locked, s.expires_at, s.revoked_at, s.owner_seen_at, s.created_at, s.updated_at,
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = s.id),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = s.id AND c.author_role = 'reviewer' AND (s.owner_seen_at IS NULL OR c.created_at > s.owner_seen_at)),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = s.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('open', 'in_progress')),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = s.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('resolved', 'wontfix')),
			(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = s.id)
		FROM review_snapshots s
		WHERE ($1 = '' OR s.source_machine = $1)
		  AND ($2 = '' OR s.source_session = $2)
		  AND (NOT $3::boolean OR (s.source_machine <> '' AND s.source_machine = ANY($4::text[])))
		  AND (cardinality($5::text[]) = 0 OR NOT (s.source_machine = ANY($5::text[])))
		ORDER BY s.created_at DESC, s.id DESC
		LIMIT 200`,
		sourceMachine, sourceSession, scope.RestrictToAllowed, allowed, excluded,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewSnapshot{}
	for rows.Next() {
		var s ReviewSnapshot
		if err := rows.Scan(
			&s.ID, &s.TokenPreview, &s.Title,
			&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.SupersedesSnapshotID, &s.OwnerCredentialID,
			&s.HasPasscode, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.OwnerSeenAt, &s.CreatedAt, &s.UpdatedAt,
			&s.CommentCount, &s.UnreadCommentCount, &s.OpenCommentCount, &s.ResolvedCommentCount, &s.AssetCount,
		); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) ReviewSnapshotByID(ctx context.Context, id string) (*ReviewSnapshot, []ReviewSnapshotAsset, []ReviewComment, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		SELECT id, token_preview, title, markdown,
			source_machine, source_session, source_item_id, COALESCE(supersedes_snapshot_id, ''), owner_credential_id,
			passcode_hash, passcode_version, locked, expires_at, revoked_at, owner_seen_at, created_at, updated_at
		FROM review_snapshots WHERE id = $1`, id,
	).Scan(
		&s.ID, &s.TokenPreview, &s.Title, &s.Markdown,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.SupersedesSnapshotID, &s.OwnerCredentialID,
		&s.PasscodeHash, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.OwnerSeenAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	s.HasPasscode = s.PasscodeHash != ""
	assets, err := d.reviewAssetsMeta(ctx, s.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	comments, err := d.reviewComments(ctx, s.ID, "", true)
	if err != nil {
		return nil, nil, nil, err
	}
	s.AssetCount = len(assets)
	s.CommentCount = len(comments)
	unread, openCnt, resolvedCnt := 0, 0, 0
	for _, c := range comments {
		role := c.AuthorRole
		if role == "" {
			role = "reviewer"
		}
		if role == "reviewer" {
			if s.OwnerSeenAt == nil || c.CreatedAt.After(*s.OwnerSeenAt) {
				unread++
			}
			if c.ParentID == nil {
				switch c.ResolutionStatus {
				case "", "open", "in_progress":
					openCnt++
				case "resolved", "wontfix":
					resolvedCnt++
				}
			}
		}
	}
	s.UnreadCommentCount = unread
	s.OpenCommentCount = openCnt
	s.ResolvedCommentCount = resolvedCnt
	return &s, assets, comments, nil
}

func (d *DB) ReviewSnapshotByTokenHash(ctx context.Context, tokenHash string) (*ReviewSnapshot, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		SELECT id, token_hash, token_preview, title, markdown,
			source_machine, source_session, source_item_id, owner_credential_id,
			passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at
		FROM review_snapshots WHERE token_hash = $1`, tokenHash,
	).Scan(
		&s.ID, &s.TokenHash, &s.TokenPreview, &s.Title, &s.Markdown,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.OwnerCredentialID,
		&s.PasscodeHash, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	s.HasPasscode = s.PasscodeHash != ""
	return &s, nil
}

func (d *DB) UpdateReviewSnapshot(ctx context.Context, id string, upd ReviewSnapshotUpdate) (*ReviewSnapshot, error) {
	var updated ReviewSnapshot
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var cur ReviewSnapshot
		err := tx.QueryRow(ctx, `
			SELECT id, token_preview, title, markdown,
				source_machine, source_session, source_item_id, owner_credential_id,
				passcode_hash, passcode_version, locked, expires_at, revoked_at, created_at, updated_at
			FROM review_snapshots WHERE id = $1 FOR UPDATE`, id,
		).Scan(
			&cur.ID, &cur.TokenPreview, &cur.Title, &cur.Markdown,
			&cur.SourceMachine, &cur.SourceSession, &cur.SourceItemID, &cur.OwnerCredentialID,
			&cur.PasscodeHash, &cur.PasscodeVersion, &cur.Locked, &cur.ExpiresAt, &cur.RevokedAt, &cur.CreatedAt, &cur.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		if upd.Title != nil {
			cur.Title = *upd.Title
		}
		if upd.Locked != nil {
			cur.Locked = *upd.Locked
		}
		if upd.PasscodeHash != nil {
			cur.PasscodeHash = *upd.PasscodeHash
		}
		if upd.BumpPasscode {
			cur.PasscodeVersion++
		}
		if upd.ClearExpiry {
			cur.ExpiresAt = nil
		} else if upd.ExpiresAt != nil {
			t := *upd.ExpiresAt
			cur.ExpiresAt = &t
		}
		err = tx.QueryRow(ctx, `
			UPDATE review_snapshots
			SET title = $2, locked = $3, passcode_hash = $4, passcode_version = $5, expires_at = $6, updated_at = now()
			WHERE id = $1
			RETURNING id, token_preview, title,
				source_machine, source_session, source_item_id, COALESCE(supersedes_snapshot_id, ''), owner_credential_id,
				(passcode_hash <> ''), passcode_version, locked, expires_at, revoked_at, owner_seen_at, created_at, updated_at,
				(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id),
				(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.author_role = 'reviewer' AND (review_snapshots.owner_seen_at IS NULL OR c.created_at > review_snapshots.owner_seen_at)),
				(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('open', 'in_progress')),
				(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('resolved', 'wontfix')),
				(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = review_snapshots.id)`,
			id, cur.Title, cur.Locked, cur.PasscodeHash, cur.PasscodeVersion, cur.ExpiresAt,
		).Scan(
			&updated.ID, &updated.TokenPreview, &updated.Title,
			&updated.SourceMachine, &updated.SourceSession, &updated.SourceItemID, &updated.SupersedesSnapshotID, &updated.OwnerCredentialID,
			&updated.HasPasscode, &updated.PasscodeVersion, &updated.Locked, &updated.ExpiresAt, &updated.RevokedAt,
			&updated.OwnerSeenAt, &updated.CreatedAt, &updated.UpdatedAt,
			&updated.CommentCount, &updated.UnreadCommentCount, &updated.OpenCommentCount, &updated.ResolvedCommentCount, &updated.AssetCount,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (d *DB) RevokeReviewSnapshot(ctx context.Context, id string) (*ReviewSnapshot, error) {
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		UPDATE review_snapshots
		SET revoked_at = COALESCE(revoked_at, now()), updated_at = now()
		WHERE id = $1
		RETURNING id, token_preview, title,
			source_machine, source_session, source_item_id, COALESCE(supersedes_snapshot_id, ''), owner_credential_id,
			(passcode_hash <> ''), passcode_version, locked, expires_at, revoked_at, owner_seen_at, created_at, updated_at,
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.author_role = 'reviewer' AND (review_snapshots.owner_seen_at IS NULL OR c.created_at > review_snapshots.owner_seen_at)),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('open', 'in_progress')),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('resolved', 'wontfix')),
			(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = review_snapshots.id)`, id,
	).Scan(
		&s.ID, &s.TokenPreview, &s.Title,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.SupersedesSnapshotID, &s.OwnerCredentialID,
		&s.HasPasscode, &s.PasscodeVersion, &s.Locked, &s.ExpiresAt, &s.RevokedAt,
		&s.OwnerSeenAt, &s.CreatedAt, &s.UpdatedAt,
		&s.CommentCount, &s.UnreadCommentCount, &s.OpenCommentCount, &s.ResolvedCommentCount, &s.AssetCount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (d *DB) ReviewSnapshotAssetsMeta(ctx context.Context, snapshotID string) ([]ReviewSnapshotAsset, error) {
	return d.reviewAssetsMeta(ctx, snapshotID)
}

func (d *DB) reviewAssetsMeta(ctx context.Context, snapshotID string) ([]ReviewSnapshotAsset, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, original_ref, filename, mime_type, size_bytes, sha256, created_at
		FROM review_snapshot_assets
		WHERE snapshot_id = $1
		ORDER BY created_at ASC, id ASC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewSnapshotAsset{}
	for rows.Next() {
		var a ReviewSnapshotAsset
		a.SnapshotID = snapshotID
		if err := rows.Scan(&a.ID, &a.OriginalRef, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *DB) ReviewSnapshotAsset(ctx context.Context, snapshotID, assetID string) (*ReviewSnapshotAsset, error) {
	var a ReviewSnapshotAsset
	a.SnapshotID = snapshotID
	err := d.pool.QueryRow(ctx, `
		SELECT id, original_ref, filename, mime_type, size_bytes, sha256, data, created_at
		FROM review_snapshot_assets
		WHERE snapshot_id = $1 AND id = $2`, snapshotID, assetID,
	).Scan(&a.ID, &a.OriginalRef, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &a.Data, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (d *DB) ReviewReviewerByCookieHash(ctx context.Context, cookieHash string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := d.pool.QueryRow(ctx, `
		UPDATE review_reviewer_identities
		SET last_seen_at = now()
		WHERE cookie_hash = $1
		RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`, cookieHash,
	).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) CreateReviewReviewer(ctx context.Context, id, cookieHash string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := d.pool.QueryRow(ctx, `
		INSERT INTO review_reviewer_identities (id, cookie_hash)
		VALUES ($1, $2)
		RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`, id, cookieHash,
	).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) UpdateReviewReviewerName(ctx context.Context, snapshotID, reviewerID, displayName string) (*ReviewReviewerIdentity, error) {
	var r ReviewReviewerIdentity
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE review_reviewer_identities
			SET display_name = $2, updated_at = now(), last_seen_at = now()
			WHERE id = $1
			RETURNING id, cookie_hash, display_name, created_at, updated_at, last_seen_at`,
			reviewerID, displayName,
		).Scan(&r.ID, &r.CookieHash, &r.DisplayName, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt)
		if err != nil {
			return err
		}
		if snapshotID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE review_comments
				SET author_name = $3
				WHERE snapshot_id = $1 AND reviewer_id = $2`,
				snapshotID, reviewerID, displayName,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) IsReviewUnlocked(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM review_snapshot_unlocks u
			LEFT JOIN review_snapshot_invites i
			  ON i.id = u.invite_id AND i.snapshot_id = u.snapshot_id
			WHERE u.snapshot_id = $1
			  AND u.reviewer_id = $2
			  AND u.passcode_version = $3
			  AND (
				u.invite_id IS NULL
				OR (
				  i.id IS NOT NULL
				  AND i.bypass_passcode
				  AND i.revoked_at IS NULL
				  AND (i.expires_at IS NULL OR i.expires_at > now())
				)
			  )
		)`, snapshotID, reviewerID, passcodeVersion,
	).Scan(&ok)
	return ok, err
}

func (d *DB) RecordReviewUnlock(ctx context.Context, snapshotID, reviewerID string, passcodeVersion int, inviteID string) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO review_snapshot_unlocks (snapshot_id, reviewer_id, passcode_version, invite_id)
		VALUES ($1, $2, $3, NULLIF($4, ''))
		ON CONFLICT (snapshot_id, reviewer_id)
		DO UPDATE SET
			passcode_version = EXCLUDED.passcode_version,
			invite_id = EXCLUDED.invite_id,
			unlocked_at = now()
		WHERE EXCLUDED.invite_id IS NULL
		   OR review_snapshot_unlocks.passcode_version <> EXCLUDED.passcode_version
		   OR review_snapshot_unlocks.invite_id IS NOT NULL`,
		snapshotID, reviewerID, passcodeVersion, inviteID,
	)
	return err
}

const reviewCommentColumns = `id, snapshot_id, COALESCE(reviewer_id, ''), parent_id, section_key, section_label, author_name, author_role, visibility, quote_text, quote_prefix, quote_suffix, quote_start, quote_end, invite_id, invite_label, resolution_status, resolution_note, resolved_by, resolved_at, COALESCE(resolved_in_snapshot_id, ''), body, created_at, updated_at`

func scanReviewCommentFields(c *ReviewComment) []any {
	return []any{
		&c.ID, &c.SnapshotID, &c.ReviewerID, &c.ParentID, &c.SectionKey, &c.SectionLabel,
		&c.AuthorName, &c.AuthorRole, &c.Visibility,
		&c.QuoteText, &c.QuotePrefix, &c.QuoteSuffix, &c.QuoteStart, &c.QuoteEnd, &c.InviteID, &c.InviteLabel,
		&c.ResolutionStatus, &c.ResolutionNote, &c.ResolvedBy, &c.ResolvedAt, &c.ResolvedInSnapshotID,
		&c.Body, &c.CreatedAt, &c.UpdatedAt,
	}
}

func (d *DB) ReviewComments(ctx context.Context, snapshotID, viewerReviewerID string) ([]ReviewComment, error) {
	return d.reviewComments(ctx, snapshotID, viewerReviewerID, false)
}

func (d *DB) reviewComments(ctx context.Context, snapshotID, viewerReviewerID string, includeInternal bool) ([]ReviewComment, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+reviewCommentColumns+`
		FROM review_comments
		WHERE snapshot_id = $1
		  AND ($2 OR visibility = 'public')
		ORDER BY created_at ASC, id ASC`, snapshotID, includeInternal,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewComment{}
	for rows.Next() {
		var c ReviewComment
		if err := rows.Scan(scanReviewCommentFields(&c)...); err != nil {
			return nil, err
		}
		c.IsMine = viewerReviewerID != "" && c.ReviewerID != "" && c.ReviewerID == viewerReviewerID
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) CreateReviewComment(ctx context.Context, c ReviewComment) (ReviewComment, error) {
	authorRole := c.AuthorRole
	if authorRole == "" {
		authorRole = "reviewer"
	}
	visibility := c.Visibility
	if visibility == "" {
		visibility = "public"
	}
	resStatus := c.ResolutionStatus
	if resStatus == "" {
		resStatus = "open"
	}
	var digestedAt *time.Time
	if authorRole == "owner" {
		now := time.Now().UTC()
		digestedAt = &now
	}
	var created ReviewComment
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if c.ParentID != nil && *c.ParentID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM review_comments WHERE snapshot_id = $1 AND id = $2)`,
				c.SnapshotID, *c.ParentID,
			).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrReviewCommentParent
			}
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO review_comments (
				id, snapshot_id, reviewer_id, parent_id, section_key, section_label,
				author_name, author_role, visibility,
				quote_text, quote_prefix, quote_suffix, quote_start, quote_end, invite_id, invite_label,
				resolution_status, resolution_note, resolved_by, resolved_at, resolved_in_snapshot_id,
				body, ip_hash, digested_at
			)
			VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,NULLIF($21,''),$22,$23,$24)
			RETURNING `+reviewCommentColumns,
			c.ID, c.SnapshotID, c.ReviewerID, c.ParentID, c.SectionKey, c.SectionLabel,
			c.AuthorName, authorRole, visibility,
			c.QuoteText, c.QuotePrefix, c.QuoteSuffix, c.QuoteStart, c.QuoteEnd, c.InviteID, c.InviteLabel,
			resStatus, c.ResolutionNote, c.ResolvedBy, c.ResolvedAt, c.ResolvedInSnapshotID,
			c.Body, c.IPHash, digestedAt,
		).Scan(scanReviewCommentFields(&created)...)
		if err != nil {
			return err
		}
		if c.ParentID != nil && *c.ParentID != "" && c.EventID != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO review_comment_events (id, snapshot_id, comment_id, actor_role, actor_name, event_kind, note)
				VALUES ($1,$2,$3,$4,$5,'reply',$6)`,
				c.EventID, c.SnapshotID, *c.ParentID, authorRole, c.AuthorName, c.Body,
			); err != nil {
				return err
			}
		}
		created.IsMine = c.ReviewerID != ""
		return nil
	})
	return created, err
}

// UpdateReviewCommentResolution updates a comment's resolution state, fix note, or linked follow-up snapshot and logs an event.
func (d *DB) UpdateReviewCommentResolution(ctx context.Context, snapshotID, commentID string, upd ReviewCommentResolutionUpdate) (*ReviewComment, *ReviewCommentEvent, error) {
	now := upd.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	actorRole := upd.ActorRole
	if actorRole == "" {
		actorRole = "owner"
	}
	var updated ReviewComment
	var ev ReviewCommentEvent
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var cur ReviewComment
		err := tx.QueryRow(ctx, `
			SELECT `+reviewCommentColumns+`
			FROM review_comments
			WHERE snapshot_id = $1 AND id = $2
			FOR UPDATE`, snapshotID, commentID,
		).Scan(scanReviewCommentFields(&cur)...)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReviewCommentNotFound
		}
		if err != nil {
			return err
		}
		prevStatus := cur.ResolutionStatus
		if prevStatus == "" {
			prevStatus = "open"
		}
		nextStatus := prevStatus
		if upd.ResolutionStatus != nil && *upd.ResolutionStatus != "" {
			nextStatus = *upd.ResolutionStatus
		}
		nextNote := cur.ResolutionNote
		if upd.ResolutionNote != nil {
			nextNote = *upd.ResolutionNote
		}
		nextResolvedBy := cur.ResolvedBy
		nextResolvedAt := cur.ResolvedAt
		if nextStatus == "resolved" || nextStatus == "wontfix" {
			if upd.ResolvedBy != "" {
				nextResolvedBy = upd.ResolvedBy
			} else if nextResolvedBy == "" {
				nextResolvedBy = upd.ActorName
			}
			if prevStatus != nextStatus || nextResolvedAt == nil {
				t := now
				nextResolvedAt = &t
			}
		} else {
			nextResolvedAt = nil
		}
		nextRefSnap := cur.ResolvedInSnapshotID
		if upd.ResolvedInSnapshotID != nil {
			nextRefSnap = *upd.ResolvedInSnapshotID
		}
		err = tx.QueryRow(ctx, `
			UPDATE review_comments
			SET resolution_status = $3,
				resolution_note = $4,
				resolved_by = $5,
				resolved_at = $6,
				resolved_in_snapshot_id = NULLIF($7, ''),
				updated_at = $8
			WHERE snapshot_id = $1 AND id = $2
			RETURNING `+reviewCommentColumns,
			snapshotID, commentID, nextStatus, nextNote, nextResolvedBy, nextResolvedAt, nextRefSnap, now,
		).Scan(scanReviewCommentFields(&updated)...)
		if err != nil {
			return err
		}

		kind := "resolution_note"
		if upd.HandoffSessionID != nil && *upd.HandoffSessionID != "" {
			kind = "handoff_session"
		} else if upd.ResolvedInSnapshotID != nil && *upd.ResolvedInSnapshotID != cur.ResolvedInSnapshotID {
			kind = "linked_snapshot"
		} else if upd.ResolutionStatus != nil && *upd.ResolutionStatus != prevStatus {
			kind = "status_change"
		}
		noteText := nextNote
		if upd.ResolutionNote != nil {
			noteText = *upd.ResolutionNote
		} else if kind == "handoff_session" && upd.HandoffSessionID != nil {
			noteText = *upd.HandoffSessionID
		}
		refSession := ""
		if upd.HandoffSessionID != nil {
			refSession = *upd.HandoffSessionID
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO review_comment_events (
				id, snapshot_id, comment_id, actor_role, actor_name, event_kind,
				from_status, to_status, note, ref_snapshot_id, ref_session_id, created_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12)
			RETURNING id, snapshot_id, comment_id, actor_role, actor_name, event_kind,
				from_status, to_status, note, COALESCE(ref_snapshot_id, ''), ref_session_id, created_at`,
			upd.EventID, snapshotID, commentID, actorRole, upd.ActorName, kind,
			prevStatus, nextStatus, noteText, nextRefSnap, refSession, now,
		).Scan(
			&ev.ID, &ev.SnapshotID, &ev.CommentID, &ev.ActorRole, &ev.ActorName, &ev.EventKind,
			&ev.FromStatus, &ev.ToStatus, &ev.Note, &ev.RefSnapshotID, &ev.RefSessionID, &ev.CreatedAt,
		)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return &updated, &ev, nil
}

// ReviewCommentEvents returns chronological activity & resolution ledger events for a snapshot.
func (d *DB) ReviewCommentEvents(ctx context.Context, snapshotID string) ([]ReviewCommentEvent, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, snapshot_id, comment_id, actor_role, actor_name, event_kind,
			from_status, to_status, note, COALESCE(ref_snapshot_id, ''), ref_session_id, created_at
		FROM review_comment_events
		WHERE snapshot_id = $1
		ORDER BY created_at ASC, id ASC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewCommentEvent{}
	for rows.Next() {
		var e ReviewCommentEvent
		if err := rows.Scan(
			&e.ID, &e.SnapshotID, &e.CommentID, &e.ActorRole, &e.ActorName, &e.EventKind,
			&e.FromStatus, &e.ToStatus, &e.Note, &e.RefSnapshotID, &e.RefSessionID, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const reviewInviteColumns = `id, snapshot_id, reviewer_label, bypass_passcode, expires_at, revoked_at, last_used_at, created_at`

func scanReviewInviteFields(inv *ReviewSnapshotInvite) []any {
	return []any{
		&inv.ID, &inv.SnapshotID, &inv.ReviewerLabel, &inv.BypassPasscode,
		&inv.ExpiresAt, &inv.RevokedAt, &inv.LastUsedAt, &inv.CreatedAt,
	}
}

// CreateReviewInvite creates a reviewer-specific invite for an existing snapshot.
func (d *DB) CreateReviewInvite(ctx context.Context, inv ReviewSnapshotInvite) (ReviewSnapshotInvite, error) {
	var created ReviewSnapshotInvite
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM review_snapshots WHERE id = $1)`, inv.SnapshotID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrReviewNotFound
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO review_snapshot_invites (id, snapshot_id, reviewer_label, bypass_passcode, expires_at)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING `+reviewInviteColumns,
			inv.ID, inv.SnapshotID, inv.ReviewerLabel, inv.BypassPasscode, inv.ExpiresAt,
		).Scan(scanReviewInviteFields(&created)...)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" {
			return ErrReviewNotFound
		}
		return err
	})
	return created, err
}

// ListReviewInvites returns all invites for snapshotID, newest first.
func (d *DB) ListReviewInvites(ctx context.Context, snapshotID string) ([]ReviewSnapshotInvite, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+reviewInviteColumns+`
		FROM review_snapshot_invites
		WHERE snapshot_id = $1
		ORDER BY created_at DESC, id DESC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewSnapshotInvite{}
	for rows.Next() {
		var inv ReviewSnapshotInvite
		if err := rows.Scan(scanReviewInviteFields(&inv)...); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// ReviewInviteByID returns a single invite belonging to snapshotID, or ErrReviewNotFound.
func (d *DB) ReviewInviteByID(ctx context.Context, snapshotID, inviteID string) (*ReviewSnapshotInvite, error) {
	var inv ReviewSnapshotInvite
	err := d.pool.QueryRow(ctx, `
		SELECT `+reviewInviteColumns+`
		FROM review_snapshot_invites
		WHERE snapshot_id = $1 AND id = $2`, snapshotID, inviteID,
	).Scan(scanReviewInviteFields(&inv)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

// RevokeReviewInvite idempotently marks an invite revoked and clears invite-derived unlocks, or returns ErrReviewNotFound.
func (d *DB) RevokeReviewInvite(ctx context.Context, snapshotID, inviteID string) (*ReviewSnapshotInvite, error) {
	var inv ReviewSnapshotInvite
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE review_snapshot_invites
			SET revoked_at = COALESCE(revoked_at, now())
			WHERE snapshot_id = $1 AND id = $2
			RETURNING `+reviewInviteColumns,
			snapshotID, inviteID,
		).Scan(scanReviewInviteFields(&inv)...)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			DELETE FROM review_snapshot_unlocks
			WHERE snapshot_id = $1 AND invite_id = $2`,
			snapshotID, inviteID,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

// MarkReviewInviteUsed updates last_used_at for inviteID.
func (d *DB) MarkReviewInviteUsed(ctx context.Context, inviteID string, at time.Time) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE review_snapshot_invites
		SET last_used_at = $2
		WHERE id = $1`, inviteID, at.UTC(),
	)
	return err
}

const (
	defaultReviewDigestLimit = 100
	maxReviewDigestLimit     = 500
)

func normalizeReviewDigestLimit(limit int) int {
	if limit <= 0 {
		return defaultReviewDigestLimit
	}
	if limit > maxReviewDigestLimit {
		return maxReviewDigestLimit
	}
	return limit
}

type pendingReviewCommentRow struct {
	snapshot ReviewSnapshot
	comment  ReviewComment
}

func groupReviewCommentDigests(rows []pendingReviewCommentRow) []ReviewCommentDigestBatch {
	batches := []ReviewCommentDigestBatch{}
	indexBySnapshot := make(map[string]int, len(rows))
	for _, r := range rows {
		idx, ok := indexBySnapshot[r.snapshot.ID]
		if !ok {
			idx = len(batches)
			indexBySnapshot[r.snapshot.ID] = idx
			batches = append(batches, ReviewCommentDigestBatch{
				Snapshot: r.snapshot,
				Comments: []ReviewComment{},
			})
		}
		batches[idx].Comments = append(batches[idx].Comments, r.comment)
	}
	return batches
}

// PendingReviewCommentDigests returns undigested comments (created at or before createdBefore)
// grouped per non-revoked, non-expired snapshot, ordered oldest first.
func (d *DB) PendingReviewCommentDigests(ctx context.Context, createdBefore time.Time, limit int) ([]ReviewCommentDigestBatch, error) {
	if createdBefore.IsZero() {
		createdBefore = time.Now().UTC()
	}
	limit = normalizeReviewDigestLimit(limit)
	rows, err := d.pool.Query(ctx, `
		SELECT
			s.id, s.token_preview, s.title, s.markdown,
			s.source_machine, s.source_session, s.source_item_id, COALESCE(s.supersedes_snapshot_id, ''), s.owner_credential_id,
			(s.passcode_hash <> ''), s.locked, s.expires_at, s.revoked_at, s.owner_seen_at, s.created_at, s.updated_at,
			c.id, c.snapshot_id, COALESCE(c.reviewer_id, ''), c.parent_id, c.section_key, c.section_label,
			c.author_name, c.author_role, c.visibility,
			c.quote_text, c.quote_prefix, c.quote_suffix, c.quote_start, c.quote_end, c.invite_id, c.invite_label,
			c.resolution_status, c.resolution_note, c.resolved_by, c.resolved_at, COALESCE(c.resolved_in_snapshot_id, ''),
			c.body, c.created_at, c.updated_at
		FROM review_comments c
		JOIN review_snapshots s ON s.id = c.snapshot_id
		WHERE c.digested_at IS NULL
		  AND c.author_role = 'reviewer'
		  AND c.created_at <= $1
		  AND s.revoked_at IS NULL
		  AND (s.expires_at IS NULL OR s.expires_at > now())
		ORDER BY c.created_at ASC, c.id ASC
		LIMIT $2`,
		createdBefore.UTC(), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var collected []pendingReviewCommentRow
	for rows.Next() {
		var row pendingReviewCommentRow
		dest := append([]any{
			&row.snapshot.ID, &row.snapshot.TokenPreview, &row.snapshot.Title, &row.snapshot.Markdown,
			&row.snapshot.SourceMachine, &row.snapshot.SourceSession, &row.snapshot.SourceItemID, &row.snapshot.SupersedesSnapshotID, &row.snapshot.OwnerCredentialID,
			&row.snapshot.HasPasscode, &row.snapshot.Locked, &row.snapshot.ExpiresAt, &row.snapshot.RevokedAt, &row.snapshot.OwnerSeenAt, &row.snapshot.CreatedAt, &row.snapshot.UpdatedAt,
		}, scanReviewCommentFields(&row.comment)...)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		collected = append(collected, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return groupReviewCommentDigests(collected), nil
}

// MarkReviewSnapshotSeen updates owner_seen_at on a review snapshot and returns its refreshed summary.
func (d *DB) MarkReviewSnapshotSeen(ctx context.Context, id string, at time.Time) (*ReviewSnapshot, error) {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var s ReviewSnapshot
	err := d.pool.QueryRow(ctx, `
		UPDATE review_snapshots
		SET owner_seen_at = GREATEST(COALESCE(owner_seen_at, $2), $2)
		WHERE id = $1
		RETURNING id, token_preview, title,
			source_machine, source_session, source_item_id, COALESCE(supersedes_snapshot_id, ''), owner_credential_id,
			(passcode_hash <> ''), locked, expires_at, revoked_at, owner_seen_at, created_at, updated_at,
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.author_role = 'reviewer' AND (review_snapshots.owner_seen_at IS NULL OR c.created_at > review_snapshots.owner_seen_at)),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('open', 'in_progress')),
			(SELECT count(*) FROM review_comments c WHERE c.snapshot_id = review_snapshots.id AND c.parent_id IS NULL AND c.author_role = 'reviewer' AND c.resolution_status IN ('resolved', 'wontfix')),
			(SELECT count(*) FROM review_snapshot_assets a WHERE a.snapshot_id = review_snapshots.id)`,
		id, at.UTC(),
	).Scan(
		&s.ID, &s.TokenPreview, &s.Title,
		&s.SourceMachine, &s.SourceSession, &s.SourceItemID, &s.SupersedesSnapshotID, &s.OwnerCredentialID,
		&s.HasPasscode, &s.Locked, &s.ExpiresAt, &s.RevokedAt, &s.OwnerSeenAt, &s.CreatedAt, &s.UpdatedAt,
		&s.CommentCount, &s.UnreadCommentCount, &s.OpenCommentCount, &s.ResolvedCommentCount, &s.AssetCount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// MarkReviewCommentsDigested idempotently marks commentIDs as digested at the given timestamp.
func (d *DB) MarkReviewCommentsDigested(ctx context.Context, commentIDs []string, at time.Time) error {
	if len(commentIDs) == 0 {
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE review_comments
		SET digested_at = COALESCE(digested_at, $2)
		WHERE id = ANY($1::text[])`,
		commentIDs, at.UTC(),
	)
	return err
}
