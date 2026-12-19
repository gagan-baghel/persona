package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

// failingSettingsStore is a store whose setting reads fail (the database is away).
type failingSettingsStore struct {
	*platformtest.MemStore
	readErr error
}

func (f *failingSettingsStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if f.readErr != nil {
		return false, f.readErr
	}
	return f.MemStore.Setting(ctx, key, out)
}

// assistant.kb_rewrite_pacing takes the values at its bounds and refuses everything else (text after the document
// included); a change goes through Postgres and back, its card reads in every language, and a store that cannot be
// read makes no change instead of passing for "unchanged".
func TestKBRewritePacingValidationAndPostgres(t *testing.T) {
	t.Run("Bounds", func(t *testing.T) {
		validCases := []string{
			``,
			`null`,
			`{}`,
			`{"chat_min_interval":"0s","chat_min_lines":1,"project_cooldown":"0s","distill_cooldown":"0s","merge_batch":1,"merge_wait":"0s"}`,
			`{"chat_min_interval":"168h","chat_min_lines":1000,"project_cooldown":"168h","distill_cooldown":"168h","merge_batch":40,"merge_wait":"168h"}`,
			`{"project_cooldown":"-0s"}`,
		}
		for _, tc := range validCases {
			if _, err := kb.ParsePacing([]byte(tc)); err != nil {
				t.Errorf("valid input %q rejected: %v", tc, err)
			}
		}

		invalidCases := []struct {
			name string
			raw  string
		}{
			{"negative_ns", `{"chat_min_interval":"-1ns"}`},
			{"negative_project", `{"project_cooldown":"-1s"}`},
			{"negative_distill", `{"distill_cooldown":"-1m"}`},
			{"negative_merge_wait", `{"merge_wait":"-1h"}`},
			{"over_max_wait_1ns", `{"project_cooldown":"168h1ns"}`},
			{"huge_duration", `{"merge_wait":"999999999999h"}`},
			{"empty_duration_str", `{"chat_min_interval":""}`},
			{"chat_lines_zero", `{"chat_min_lines":0}`},
			{"chat_lines_neg", `{"chat_min_lines":-5}`},
			{"chat_lines_over_max", `{"chat_min_lines":1001}`},
			{"chat_lines_float", `{"chat_min_lines":12.5}`},
			{"chat_lines_string", `{"chat_min_lines":"50"}`},
			{"merge_batch_zero", `{"merge_batch":0}`},
			{"merge_batch_neg", `{"merge_batch":-1}`},
			{"merge_batch_over_max", `{"merge_batch":41}`},
			{"unknown_field", `{"unknown_key":"1h"}`},
			{"json_array", `[]`},
			{"json_string", `"{}"`},
			{"json_number", `42`},
			{"truncated_json", `{"project_cooldown":"1h"`},
		}
		for _, tc := range invalidCases {
			if _, err := kb.ParsePacing([]byte(tc.raw)); err == nil {
				t.Errorf("invalid case %s (%q) was accepted", tc.name, tc.raw)
			}
		}
	})

	t.Run("TextAfterTheDocument", func(t *testing.T) {
		for _, raw := range []string{
			`{"project_cooldown":"1h"} trailing_garbage`,
			`{"project_cooldown":"1h"}{"project_cooldown":"2h"}`,
		} {
			if got, err := kb.ParsePacing([]byte(raw)); err == nil {
				t.Errorf("ParsePacing took text after the document in %q -> %+v", raw, got)
			}
		}
	})

	t.Run("Postgres", func(t *testing.T) {
		database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
		st := repositorystore.New(database)
		ctx := t.Context()

		get := settings.KBRewritePacingGet(func() platform.Store { return st })
		gotDefault, err := get(ctx)
		if err != nil {
			t.Fatalf("get defaults on empty Postgres: %v", err)
		}
		if !strings.Contains(gotDefault, `"project_cooldown":"4h0m0s"`) {
			t.Fatalf("unexpected defaults: %s", gotDefault)
		}

		// Set custom pacing and apply to real Postgres.
		summary, cardText, applyFn, err := settings.SetKBRewritePacing(ctx, json.RawMessage(`{"project_cooldown":"2h","merge_batch":10}`), st)
		if err != nil || summary != "" || cardText == nil || applyFn == nil {
			t.Fatalf("SetKBRewritePacing = (%q, %v, %v, %v)", summary, cardText != nil, applyFn != nil, err)
		}

		// The card reads in every language, with the change in short and no placeholder left.
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			title := i18n.T(lang, "assistant-settings_tool.title_kb_rewrite_pacing")
			body := cardText(lang)
			if title == "" || strings.Contains(title, "title_kb_rewrite_pacing") {
				t.Errorf("locale %s missing title: %q", lang, title)
			}
			if body == "" || strings.Contains(body, "{changes}") || strings.Contains(body, "change_kb_rewrite_pacing") {
				t.Errorf("locale %s bad card body: %q", lang, body)
			}
			if !strings.Contains(body, "project_cooldown: 4h → 2h; merge_batch: 20 → 10") {
				t.Errorf("locale %s card does not say the change: %q", lang, body)
			}
		}

		appliedMsg, err := applyFn(ctx)
		if err != nil || !strings.Contains(appliedMsg, settings.KBRewritePacingKey) {
			t.Fatalf("apply to Postgres = (%q, %v)", appliedMsg, err)
		}

		// The row, as another connection reads it.
		var stored string
		if err := observer.QueryRow(ctx, `SELECT value::text FROM settings WHERE key=$1`, settings.KBRewritePacingKey).Scan(&stored); err != nil {
			t.Fatalf("query settings row from Postgres: %v", err)
		}
		p, err := kb.ParsePacing([]byte(stored))
		if err != nil {
			t.Fatalf("Postgres row %s failed ParsePacing: %v", stored, err)
		}
		want, _ := kb.ParsePacing([]byte(`{"project_cooldown":"2h","merge_batch":10}`))
		if p != want {
			t.Fatalf("Postgres stored %+v != want %+v", p, want)
		}

		// The same pacing again changes nothing.
		noopSummary, noopCard, noopApply, err := settings.SetKBRewritePacing(ctx, json.RawMessage(`{"project_cooldown":"2h","merge_batch":10}`), st)
		if err != nil || noopCard != nil || noopApply != nil || !strings.Contains(noopSummary, "unchanged") {
			t.Fatalf("re-setting identical pacing = (%q, card=%v, apply=%v, err=%v)", noopSummary, noopCard != nil, noopApply != nil, err)
		}
	})

	t.Run("StoreAway", func(t *testing.T) {
		ctx := t.Context()
		st := &failingSettingsStore{MemStore: &platformtest.MemStore{}}
		if err := st.PutSetting(ctx, settings.KBRewritePacingKey, json.RawMessage(`{"project_cooldown":"1h"}`)); err != nil {
			t.Fatal(err)
		}
		// The database is away while the owner sets the defaults back.
		st.readErr = errors.New("connection refused")
		summary, _, _, err := settings.SetKBRewritePacing(ctx, json.RawMessage(`{}`), st)
		if err == nil {
			t.Fatalf("SetKBRewritePacing with the store away = %q, no error", summary)
		}
	})

	// A stored document this version cannot read (written by hand, or by a later version) is replaced even by the
	// defaults, which the knowledge base already runs by: the card says the stored one cannot be read, in each language.
	t.Run("UnreadableDocumentReplaced", func(t *testing.T) {
		database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
		st := repositorystore.New(database)
		ctx := t.Context()
		if err := database.PutSetting(ctx, settings.KBRewritePacingKey, json.RawMessage(`{"chat_min_interval":"bad_duration"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := settings.KBRewritePacing(ctx, st); err == nil {
			t.Fatal("reading an unreadable document: no error")
		}
		summary, cardText, apply, err := settings.SetKBRewritePacing(ctx, json.RawMessage(`{}`), st)
		if err != nil || cardText == nil || apply == nil {
			t.Fatalf("setting the defaults over an unreadable document = (%q, card=%v, apply=%v, %v)", summary, cardText != nil, apply != nil, err)
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			body := cardText(lang)
			if strings.Contains(body, "replace_kb_rewrite_pacing") || strings.Contains(body, "{settings}") ||
				!strings.Contains(body, "chat_min_interval: 3h; chat_min_lines: 50; project_cooldown: 4h") {
				t.Errorf("locale %s card: %q", lang, body)
			}
		}
		if _, err := apply(ctx); err != nil {
			t.Fatal(err)
		}
		var stored string
		if err := observer.QueryRow(ctx, `SELECT value::text FROM settings WHERE key=$1`, settings.KBRewritePacingKey).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if pace, err := kb.ParsePacing([]byte(stored)); err != nil || pace != kb.DefaultPacing() {
			t.Fatalf("the row after the reset: %s (%v)", stored, err)
		}
	})
}
