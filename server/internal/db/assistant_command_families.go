package db

import (
	"context"
	"time"
)

// ---- Long-term command-family grants (assistant_command_families) ----
//
// Unlike assistant_always, these grants are global across conversations: a family key is the
// coarse binary-plus-domain scope a card named (for example "lark-cli:base"), never an exact
// command, path, id or body, so it is safe to store in clear text and reuse in every session.

// AllowCommandFamilies persists the given family keys as the owner's long-term grants. Duplicate
// or repeated grants are idempotent.
func (d *DB) AllowCommandFamilies(ctx context.Context, tool string, families []string) error {
	if len(families) == 0 {
		return nil
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO assistant_command_families (family_key, tool_name)
		SELECT f, $2::text FROM unnest($1::text[]) AS f
		ON CONFLICT (family_key) DO NOTHING`, families, tool)
	return err
}

// CommandFamiliesAllowed reports whether every one of families has a global grant; false for none.
func (d *DB) CommandFamiliesAllowed(ctx context.Context, families []string) (bool, error) {
	if len(families) == 0 {
		return false, nil
	}
	var n int
	err := d.pool.QueryRow(ctx, `SELECT count(*) FROM assistant_command_families
		WHERE family_key = ANY($1::text[])`, families).Scan(&n)
	return err == nil && n == len(families), err
}

// CommandFamilyGrant is one persisted family grant for management surfaces and tests.
type CommandFamilyGrant struct {
	FamilyKey string    `json:"family_key"`
	ToolName  string    `json:"tool_name"`
	CreatedAt time.Time `json:"created_at"`
}

// CommandFamilyGrants lists every global family grant, newest first.
func (d *DB) CommandFamilyGrants(ctx context.Context) ([]CommandFamilyGrant, error) {
	rows, err := d.pool.Query(ctx, `SELECT family_key, tool_name, created_at FROM assistant_command_families
		ORDER BY created_at DESC, family_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := []CommandFamilyGrant{}
	for rows.Next() {
		var grant CommandFamilyGrant
		if err := rows.Scan(&grant.FamilyKey, &grant.ToolName, &grant.CreatedAt); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, rows.Err()
}

// RevokeCommandFamily removes one global family grant. It is idempotent.
func (d *DB) RevokeCommandFamily(ctx context.Context, family string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM assistant_command_families WHERE family_key = $1`, family)
	return err
}
