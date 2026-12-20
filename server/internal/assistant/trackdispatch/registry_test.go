package trackdispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/trackdispatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type testKinds string

func (k testKinds) DomainTrackKindsJSON(context.Context) (json.RawMessage, error) {
	return json.RawMessage(k), nil
}

func TestRegistryKeepsPrecedenceAndProvenance(t *testing.T) {
	order := []string{"orchestration"}
	kinds := trackdispatch.BuiltinKinds(order, map[string]assistantwire.TrackKindConfig{})
	normalize := func(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error) {
		if c.Template == "unknown" {
			return c, errors.New("invalid template")
		}
		return c, nil
	}
	const contributed = testKinds(`[
		{"id":"orchestration","extension":"conflict"},
		{"id":"qa-space","title":"Space","extension":"owner","config":{"template":"space"}},
		{"id":"qa-disabled","config":{"template":"unknown"}},
		{"id":"qa-unowned"}
	]`)
	kinds, complete := kinds.WithExtensions(t.Context(), contributed, order, normalize, t.Logf)
	if !complete {
		t.Fatal("valid extensions rejected")
	}
	if _, ok := kinds.WithExtensions(t.Context(), testKinds("{"), order, normalize, t.Logf); ok {
		t.Fatal("invalid extension response cached as complete")
	}
	newer := errors.New("future schema")
	parse := func(raw []byte) (assistantwire.TrackKindConfig, error) {
		if string(raw) == "future" {
			return assistantwire.TrackKindConfig{}, newer
		}
		if string(raw) == "invalid" {
			return assistantwire.TrackKindConfig{}, errors.New("invalid kind")
		}
		return assistantwire.TrackKindConfig{Template: "space"}, nil
	}
	kinds = kinds.WithRows([]db.TrackKind{
		{Slug: "orchestration"},
		{Slug: "qa-space", Title: "Shadow"},
		{Slug: "qa-user", Title: "Custom", Revision: 9},
		{Slug: "qa-future", Config: []byte("future")},
		{Slug: "qa-invalid", Config: []byte("invalid")},
	}, order, parse, newer, t.Logf)
	if len(kinds) != 8 || !kinds[0].Builtin() || kinds[0].OwnedBy("conflict") {
		t.Fatal("invalid kind precedence")
	}
	ext, ok := kinds.Find("qa-space")
	if !ok || !ext.Extension() || ext.Title() != "Space" || ext.Config().Template != "space" || !ext.OwnedBy("owner") || ext.OwnedBy("other") || ext.OwnedBy("") {
		t.Fatal("extension kind lost ownership or was shadowed")
	}
	unknown, _ := kinds.Find("qa-unowned")
	user, ok := kinds.Find("qa-user")
	if !ok || user.Revision() != 9 || user.Builtin() || user.Extension() || user.OwnedBy("owner") || unknown.OwnedBy("") || unknown.OwnedBy("owner") {
		t.Fatal("unowned or user kind assigned extension authority")
	}
	for name, want := range map[string]string{"qa-disabled": "invalid", "qa-future": "schema", "qa-invalid": "invalid"} {
		if got, ok := kinds.Find(name); !ok || got.Disabled() != want {
			t.Errorf("%s disabled = %q, want %q", name, got.Disabled(), want)
		}
	}
}
