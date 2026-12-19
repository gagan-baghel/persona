package reworkescalation

import (
	"context"
	"encoding/json"
	"testing"
)

func TestParseDefaultsOff(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(""), []byte("null")} {
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", raw, err)
		}
		if cfg.Enabled() {
			t.Fatal("master switch must default off")
		}
		if !cfg.IdleFailure() || cfg.TopAction() != TopRetryTop {
			t.Fatalf("unexpected defaults: idle=%v top=%s", cfg.IdleFailure(), cfg.TopAction())
		}
		if got := cfg.Ladder("dev"); len(got) != 3 || got[0] != ActionRetry || got[1] != ActionNext || got[2] != ActionStay {
			t.Fatalf("default ladder = %v", got)
		}
		if !cfg.Counts("repeated_error") || cfg.Counts("external_input") || cfg.Counts("substantive_new") {
			t.Fatalf("default exclusion wrong: %v", cfg.ExcludedKinds())
		}
	}
}

func TestParseFullConfig(t *testing.T) {
	raw := json.RawMessage(`{
		"enabled": true,
		"idle_failure": false,
		"top_action": "owner",
		"excluded_kinds": ["external_input"],
		"ladders": {"dev": ["effort+", "next", "stay"], "review": ["retry"]}
	}`)
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled() || cfg.IdleFailure() || cfg.TopAction() != TopOwner {
		t.Fatalf("flags not parsed: %+v", cfg)
	}
	if !cfg.Counts("substantive_new") { // only external_input excluded now
		t.Fatal("substantive_new should count with the custom exclusion list")
	}
	if got := cfg.Ladder("dev"); len(got) != 3 || got[0] != ActionEffortUp {
		t.Fatalf("dev ladder = %v", got)
	}
	if got := cfg.Ladder("review"); len(got) != 1 || got[0] != ActionRetry {
		t.Fatalf("review ladder = %v", got)
	}
	// An unknown tier still gets the default.
	if got := cfg.Ladder("core"); got[1] != ActionNext {
		t.Fatalf("unknown tier should default: %v", got)
	}
}

func TestParseRejectsBadValues(t *testing.T) {
	bad := []string{
		`{"top_action":"nope"}`,
		`{"excluded_kinds":["no_progress"]}`,
		`{"ladders":{"dev":["retry","bogus"]}}`,
		`{"ladders":{"":["retry"]}}`,
		`{not json`,
	}
	for _, b := range bad {
		if _, err := Parse(json.RawMessage(b)); err == nil {
			t.Errorf("expected error for %s", b)
		}
	}
}

type memSettingStore struct {
	raw   json.RawMessage
	found bool
}

func (m memSettingStore) Setting(_ context.Context, _ string, out any) (bool, error) {
	if !m.found {
		return false, nil
	}
	*out.(*json.RawMessage) = m.raw
	return true, nil
}

func TestLoadMissingAndCorrupt(t *testing.T) {
	cfg, err := Load(context.Background(), memSettingStore{})
	if err != nil || cfg.Enabled() {
		t.Fatalf("missing store: cfg=%+v err=%v", cfg, err)
	}
	if _, err := Load(context.Background(), memSettingStore{found: true, raw: json.RawMessage(`{bad`)}); err == nil {
		t.Fatal("corrupt document must fail closed with an error")
	}
	cfg, err = Load(context.Background(), memSettingStore{found: true, raw: json.RawMessage(`{"enabled":true,"ladders":{"dev":["next"]}}`)})
	if err != nil || !cfg.Enabled() || cfg.Ladder("dev")[0] != "next" {
		t.Fatalf("valid load: %+v err=%v", cfg, err)
	}
}

func TestDocumentNormalizesMissingToEmptyObject(t *testing.T) {
	raw, err := Document(context.Background(), nil)
	if err != nil || string(raw) != `{}` {
		t.Fatalf("nil store document = %q, %v", raw, err)
	}
	for _, store := range []memSettingStore{{}, {found: true, raw: json.RawMessage(`null`)}, {found: true, raw: json.RawMessage(`  `)}} {
		raw, err := Document(context.Background(), store)
		if err != nil || string(raw) != `{}` {
			t.Fatalf("missing/null document = %q, %v", raw, err)
		}
	}
	saved := json.RawMessage(`{"enabled":true}`)
	raw, err = Document(context.Background(), memSettingStore{found: true, raw: saved})
	if err != nil || string(raw) != string(saved) {
		t.Fatalf("saved document = %q, %v", raw, err)
	}
}

func TestEqualSemanticDocuments(t *testing.T) {
	base, err := Parse(json.RawMessage(`{"enabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	withDefaults, err := Parse(json.RawMessage(`{"enabled":true,"idle_failure":true,"top_action":"retry_top","excluded_kinds":["external_input","substantive_new"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !Equal(base, withDefaults) {
		t.Fatal("omitted fields must compare equal to their normalized defaults")
	}
	other, err := Parse(json.RawMessage(`{"enabled":true,"ladders":{"dev":["retry","next","stay"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if Equal(base, other) {
		t.Fatal("an explicitly stored tier ladder is a distinct document even with default cells")
	}
	off, err := Parse(json.RawMessage(`{"enabled":false}`))
	if err != nil || Equal(base, off) {
		t.Fatalf("enabled and disabled must differ: %v", err)
	}
}
