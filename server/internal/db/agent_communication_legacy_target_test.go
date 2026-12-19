package db

import (
	"encoding/json"
	"io/fs"
	"testing"
)

func TestAgentCommunicationLegacyTargetMigration(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	const key = "assistant.standing_authorizations"
	raw := `{
		"revision": 7,
		"authorizations": [
			{"id":"sa_delegation","messages":{"channel":"larkcli","target":"","scenario":"assistant_message","identity":"user","delegation":{"recipients":["oc_example"]}}},
			{"id":"sa_already_safe","messages":{"channel":"larkcli","target":"agent_communication","scenario":"assistant_message","identity":"user","delegation":{"recipients":["oc_example"]}}},
			{"id":"sa_legacy_wide","messages":{"channel":"larkcli","target":"","scenario":"assistant_message","identity":"bot"}}
		]
	}`
	if _, err := d.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2::jsonb)`, key, raw); err != nil {
		t.Fatal(err)
	}
	sqlBytes, err := fs.ReadFile(migrations, "migrations/manager/20261206074940_agent_communication_legacy_target.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, string(sqlBytes)); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Revision       int64 `json:"revision"`
		Authorizations []struct {
			ID       string `json:"id"`
			Messages struct {
				Target     string          `json:"target"`
				Delegation json.RawMessage `json:"delegation"`
			} `json:"messages"`
		} `json:"authorizations"`
	}
	var stored []byte
	if err := d.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(stored, &got); err != nil {
		t.Fatal(err)
	}
	if got.Revision != 8 || len(got.Authorizations) != 3 {
		t.Fatalf("revision=%d grants=%d", got.Revision, len(got.Authorizations))
	}
	want := map[string]string{"sa_delegation": "agent_communication", "sa_already_safe": "agent_communication", "sa_legacy_wide": ""}
	for _, grant := range got.Authorizations {
		if grant.Messages.Target != want[grant.ID] {
			t.Errorf("%s target=%q want %q", grant.ID, grant.Messages.Target, want[grant.ID])
		}
		if grant.ID == "sa_delegation" && len(grant.Messages.Delegation) == 0 {
			t.Error("delegation details were removed")
		}
	}
}
