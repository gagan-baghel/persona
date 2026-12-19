package profileexport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

func readOnly(ctx context.Context, url string, sets db.Sets, read func(pgx.Tx) error) error {
	database, err := db.AttachReadOnly(ctx, url, sets)
	if err != nil {
		return errors.New("cannot open the profile database read-only")
	}
	defer database.Close()
	return db.ReadSnapshot(ctx, database, read)
}

func (profile *profile) load(ctx context.Context, src source, todos bool) error {
	if machine := src.assistant["machine"]; machine != nil {
		src.assistant["machine_id"] = machine
	}
	if len(src.assistant) > 0 {
		profile.setting("assistant", src.assistant)
	}
	if len(src.ai) > 0 {
		profile.models["ai"] = src.ai
		profile.credential("Model provider", "Default AI", "model access")
	}
	if src.inboxRules != "" {
		profile.setting("inbox.rules", src.inboxRules)
	}
	err := readOnly(ctx, src.managerURL, db.ManagerSet, func(tx pgx.Tx) error {
		return profile.readManager(ctx, tx, todos)
	})
	if err != nil {
		return err
	}
	for _, configured := range src.configured {
		if !extension.ValidID(configured.ID) || credentialText.MatchString(configured.ID) {
			return errors.New("invalid configured extension ID")
		}
		if !slices.ContainsFunc(profile.extensions, func(item installation) bool { return item.ID == configured.ID }) {
			profile.extensions = append(profile.extensions, installation{slot: configured.ID, ID: configured.ID, Source: "manager.json", Enabled: !configured.Disabled, Config: portable(configured.Config)})
		}
	}
	if src.hubURL == "" {
		return nil
	}
	return readOnly(ctx, src.hubURL, db.HubSet, func(tx pgx.Tx) error {
		var present bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass('hub_settings') IS NOT NULL`).Scan(&present); err != nil {
			return err
		}
		if !present {
			profile.skipped = append(profile.skipped, "hub_settings")
			return nil
		}
		return profile.readSettings(ctx, tx, `SELECT key, value FROM hub_settings WHERE key IN ('look','user_locale')`)
	})
}

func (profile *profile) readSettings(ctx context.Context, tx pgx.Tx, query string, args ...any) error {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var value any
		if err := rows.Scan(&key, &value); err != nil {
			return err
		}
		profile.setting(key, value)
	}
	return rows.Err()
}

func (profile *profile) readManager(ctx context.Context, tx pgx.Tx, todos bool) error {
	rows, err := tx.Query(ctx, `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = ANY($1)`, strings.Fields(`settings todos pt_items todo_category_assignments
		assistant_external_watches park_watches subscriptions plugins mail_accounts connector_secrets plugin_secrets`))
	if err != nil {
		return err
	}
	columns := map[string][]string{}
	var table, column string
	_, err = pgx.ForEachRow(rows, []any{&table, &column}, func() error {
		columns[table] = append(columns[table], column)
		return nil
	})
	if err != nil {
		return err
	}
	has := func(table string) bool {
		if columns[table] != nil {
			return true
		}
		profile.skipped = append(profile.skipped, table)
		return false
	}
	if has("settings") {
		keys := slices.Concat(catalogKeys, layoutKeys, modelKeys, strings.Fields(`assistant assistant.notes assistant.tasks assistant.routines assistant.places inbox.rules inbox.agent_rules user_locale`))
		if todos {
			keys = append(keys, settings.DirectionsKey)
		}
		if err := profile.readSettings(ctx, tx, `SELECT key, value FROM settings WHERE key = ANY($1)
			OR starts_with(key, 'model_config.') OR starts_with(key, 'ui_placements/') OR starts_with(key, 'inbox.rules.') ORDER BY key`, keys); err != nil {
			return err
		}
	}
	if todos && has("todos") {
		if err := profile.readTodos(ctx, tx, columns, has); err != nil {
			return err
		}
	}
	if err := profile.readRules(ctx, tx, has); err != nil {
		return err
	}
	if has("plugins") {
		if err := profile.readInstallations(ctx, tx, slices.Contains(columns["plugins"], "public_id")); err != nil {
			return err
		}
	}
	return profile.readCredentials(ctx, tx, has)
}

func (profile *profile) readTodos(ctx context.Context, tx pgx.Tx, columns map[string][]string, has func(string) bool) error {
	selection := `SELECT t.title, t.notes`
	for _, name := range strings.Fields("priority due_at due_date remind_at project someday_until tags") {
		if slices.Contains(columns["todos"], name) {
			selection += ", t." + name
			if name == "due_date" {
				selection += "::text"
			}
		}
	}
	from := ` FROM todos t`
	if has("pt_items") {
		selection += `, p.todo_id IS NOT NULL AS personal`
		if slices.Contains(columns["pt_items"], "checklist") {
			selection += `, p.section, p.checklist`
		}
		from += ` LEFT JOIN pt_items p ON p.todo_id=t.id`
	}
	if has("todo_category_assignments") {
		selection += `, c.category_id`
		from += ` LEFT JOIN todo_category_assignments c ON c.todo_id=t.id`
	}
	rows, err := tx.Query(ctx, selection+from+` WHERE t.done_at IS NULL ORDER BY t.id`)
	if err != nil {
		return err
	}
	profile.todos, err = pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return err
	}
	for _, todo := range profile.todos {
		if todo["checklist"] != nil {
			todo["checklist"] = records(todo["checklist"], "title done")
		}
		portable(todo)
	}
	return nil
}

func (profile *profile) readRules(ctx context.Context, tx pgx.Tx, has func(string) bool) error {
	for _, rule := range []struct{ table, query string }{
		{"assistant_external_watches", `SELECT title, external_ref, pre_filter, on_match, one_shot, status, instruction, new_conversation, space FROM assistant_external_watches WHERE status <> 'completed' ORDER BY id`},
		{"park_watches", `SELECT machine, command, condition, until_at FROM park_watches WHERE NOT stopped AND until_at > now() ORDER BY park_at`},
		{"subscriptions", `SELECT connector, source, data FROM subscriptions ORDER BY id`},
	} {
		if !has(rule.table) {
			continue
		}
		rows, err := tx.Query(ctx, rule.query)
		if err != nil {
			return err
		}
		entries, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if rule.table == "subscriptions" {
				entry["data"] = fields(entry["data"], "label source_name extension recipe to_inbox to_kb interval_seconds daily_at triage_rules fallback_tier state")
			}
			portable(entry)
		}
		profile.routines[rule.table] = entries
	}
	return nil
}

func (profile *profile) readInstallations(ctx context.Context, tx pgx.Tx, publicIDs bool) error {
	public := "id"
	if publicIDs {
		public = "COALESCE(NULLIF(public_id,''), id)"
	}
	rows, err := tx.Query(ctx, `SELECT id, `+public+`, version, source, enabled, config FROM plugins ORDER BY id`)
	if err != nil {
		return err
	}
	var item installation
	_, err = pgx.ForEachRow(rows, []any{&item.slot, &item.ID, &item.Version, &item.Source, &item.Enabled, &item.Config}, func() error {
		if !extension.ValidID(item.slot) || !extension.ValidID(item.ID) || credentialText.MatchString(item.ID) {
			return errors.New("invalid extension ID")
		}
		item.Config = portable(item.Config)
		item.Version = portable(item.Version).(string)
		item.Source = portable(item.Source).(string)
		profile.extensions = append(profile.extensions, item)
		return nil
	})
	return err
}

func (profile *profile) readCredentials(ctx context.Context, tx pgx.Tx, has func(string) bool) error {
	for _, account := range []struct{ table, query, kind, purpose string }{
		{"mail_accounts", `SELECT email FROM mail_accounts`, "Mail account", "mail sync"},
		{"connector_secrets", `SELECT connector FROM connector_secrets`, "Connector", "connected service"},
		{"plugin_secrets", `SELECT plugin || ' / ' || name FROM plugin_secrets`, "Extension secret", "extension access"},
	} {
		if !has(account.table) {
			continue
		}
		rows, err := tx.Query(ctx, account.query)
		if err != nil {
			return err
		}
		var name string
		_, err = pgx.ForEachRow(rows, []any{&name}, func() error {
			profile.credential(account.kind, name, account.purpose)
			return nil
		})
		if err != nil {
			return fmt.Errorf("read %s names: %w", account.table, err)
		}
	}
	return nil
}
