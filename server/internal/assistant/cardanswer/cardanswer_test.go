package cardanswer

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func header(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

// Who answers is read off what the hub set on the relayed request, never a body: a device with its id, name, declared
// platform and role (the owner's own unless the credential is scoped), an extension, or a credential with no device.
func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    http.Header
		want db.CardAnswerer
	}{
		{"owner's browser", header(assistantwire.RoleHeader, "full", assistantwire.DeviceIDHeader, "dev_web",
			assistantwire.DeviceNameHeader, "Work browser", assistantwire.ClientHeader, "web/1"),
			db.CardAnswerer{Kind: db.AnsweredOnDevice, DeviceID: "dev_web", Device: "Work browser", Platform: "web", Role: "full", Owner: true}},
		{"answer-only watch", header(assistantwire.RoleHeader, "answer", assistantwire.DeviceIDHeader, "dev_watch",
			assistantwire.DeviceNameHeader, "Watch", assistantwire.ClientHeader, "watchos/2"),
			db.CardAnswerer{Kind: db.AnsweredOnDevice, DeviceID: "dev_watch", Device: "Watch", Platform: "watchos", Role: "answer", Owner: true}},
		{"scoped integration", header(assistantwire.RoleHeader, "scoped", assistantwire.DeviceIDHeader, "dev_agent"),
			db.CardAnswerer{Kind: db.AnsweredOnDevice, DeviceID: "dev_agent", Role: "scoped"}},
		{"extension", header(assistantwire.RoleHeader, "extension", assistantwire.ExtensionHeader, "ext.example",
			assistantwire.DeviceIDHeader, "dev_ignored"),
			db.CardAnswerer{Kind: db.AnsweredByExtension, Extension: "ext.example", Role: "extension"}},
		{"hub token", header(assistantwire.RoleHeader, "full"), db.CardAnswerer{Kind: db.AnsweredWithToken, Role: "full"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Of(tc.h); got != tc.want {
				t.Fatalf("Of = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := InChannel("lark"); got != (db.CardAnswerer{Kind: db.AnsweredInChannel, Channel: "lark"}) {
		t.Fatalf("InChannel = %+v", got)
	}
}

func TestNotOwnerAndOccurrence(t *testing.T) {
	for role, want := range map[string]bool{"full": false, "answer": false, "": false, "extension": true, "scoped": true} {
		if got := NotOwner(header(assistantwire.RoleHeader, role)); got != want {
			t.Fatalf("NotOwner(%q) = %v", role, got)
		}
	}
	if at, err := Occurrence(http.Header{}); at != nil || err != nil {
		t.Fatalf("no occurrence: %v %v", at, err)
	}
	want := time.Date(2026, 12, 4, 9, 44, 26, 123456789, time.UTC)
	if at, err := Occurrence(header(assistantwire.InteractionCreatedAtHeader, want.Format(time.RFC3339Nano))); err != nil || at == nil || !at.Equal(want) {
		t.Fatalf("occurrence: %v %v", at, err)
	}
	if _, err := Occurrence(header(assistantwire.InteractionCreatedAtHeader, "yesterday")); err == nil {
		t.Fatal("an invalid occurrence was taken")
	}
}

// An extension's token sees how a card was answered, not which of the owner's devices; the kept record is unchanged.
func TestForExtension(t *testing.T) {
	kept := &db.CardAnswerer{Kind: db.AnsweredOnDevice, DeviceID: "dev_web", Device: "Work browser", Platform: "web", Role: "full", Owner: true}
	shown := ForExtension(kept)
	if shown.DeviceID != "" || shown.Device != "" || shown.Kind != db.AnsweredOnDevice || shown.Platform != "web" || !shown.Owner {
		t.Fatalf("shown = %+v", shown)
	}
	if kept.Device != "Work browser" || ForExtension(nil) != nil {
		t.Fatalf("kept = %+v", kept)
	}
}

type store struct {
	id         string
	occurrence *time.Time
	got        db.CardAnswerer
	err        error
}

func (s *store) RecordInteractionAnswerer(_ context.Context, id string, occurrence *time.Time, a db.CardAnswerer) error {
	s.id, s.occurrence, s.got = id, occurrence, a
	return s.err
}

func TestRecord(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 44, 26, 0, time.UTC)
	a := db.CardAnswerer{Kind: db.AnsweredOnDevice, DeviceID: "dev_web"}
	logf := func(string, ...any) {}

	st := &store{}
	Record(st, "ix_1", &at, a, logf)
	if st.id != "ix_1" || st.occurrence != &at || st.got != a {
		t.Fatalf("recorded %+v", st)
	}
	Record(&store{err: errors.New("database down")}, "ix_2", nil, a, logf) // a failed write
	Record(struct{}{}, "ix_4", nil, a, logf)                               // not a Store
	Record(nil, "ix_5", nil, a, nil)                                       // no store at all
}
