package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const renamePlanning = `{"from":"planning","to":"plans","expected_conversation_groups":` + g.Planning + `}`

// A newer manager can store keys this manager does not model. All three group writers must carry
// them through the same revision-checked transaction, without returning them in the assistant view.
func TestConversationGroupsPostgresPreserveFutureProfile(t *testing.T) {
	const future = `{"future_group_policy":{"steps":[null,false,9007199254740993]},"retired_choice":false}`
	// Only a conditional client repeats a stale snapshot. An old tab repeating a
	// completed list or move sees a no-op, and a repeated rename has no source.
	for _, tc := range []struct {
		name, method, path, body string
		repeat                   int
	}{
		{"replace", http.MethodPut, g.Groups, g.Clear, http.StatusConflict},
		{"move", http.MethodPut, g.Move, g.Trip, http.StatusConflict},
		{"rename", http.MethodPost, g.Rename, renamePlanning, http.StatusConflict},
		{"legacy-list", http.MethodPut, g.Root, `{"conversation_groups":[]}`, http.StatusOK},
		{"legacy-move", http.MethodPut, g.Move, `{"group":"trip"}`, http.StatusOK},
		{"legacy-rename", http.MethodPost, g.Rename, `{"from":"planning","to":"plans"}`, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
			s := atomicManager(t, repositorystore.New(database))
			view(t, s, "")
			if result, err := observer.Exec(t.Context(), `UPDATE settings SET value=value || $2::jsonb WHERE key=$1`, settings.ProfileKey, future); err != nil || result.RowsAffected() != 1 {
				t.Fatalf("seed future profile: %v, %v", result, err)
			}
			before := g.ObservedPair(t, observer)
			if tc.path == g.Move {
				allow := g.RejectTrip(t, observer)
				new(g.Trace).Edit(t, s, tc.method, tc.path, tc.body, http.StatusInternalServerError, false)
				if g.ObservedPair(t, observer) != before {
					t.Fatal("membership failure changed the profile, its unknown fields, or the membership ledger")
				}
				allow()
			}
			if tc.path == g.Root {
				new(g.Trace).Do(t, s, tc.method, tc.path, tc.body, http.StatusOK)
			} else {
				new(g.Trace).Edit(t, s, tc.method, tc.path, tc.body, http.StatusOK, true)
			}
			after := g.ObservedPair(t, observer)
			if after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 {
				t.Errorf("profile/membership revisions: %d/%d -> %d/%d", before[0].Rev, before[1].Rev, after[0].Rev, after[1].Rev)
			}
			var kept bool
			if err := observer.QueryRow(t.Context(), `SELECT value @> $2::jsonb FROM settings WHERE key=$1`, settings.ProfileKey, future).Scan(&kept); err != nil || !kept {
				t.Errorf("successful %s did not preserve unknown stored fields: kept=%v, err=%v", tc.name, kept, err)
			}
			r := new(g.Trace).Do(t, s, http.MethodGet, g.Root, "", http.StatusOK)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(r.Body.Bytes(), &fields); err != nil || fields["future_group_policy"] != nil || fields["retired_choice"] != nil {
				t.Fatalf("GET exposed private storage fields or was not JSON: %v", err)
			}
			repeat := new(g.Trace)
			repeat.Do(t, s, tc.method, tc.path, tc.body, tc.repeat)
			repeat.WantEvents(t, 0)
			if after != g.ObservedPair(t, observer) {
				t.Fatal("GET or repeated request rewrote the committed pair")
			}
		})
	}
}

// Only the reply is lost. The manager's real repository performed the comparison and committed the SQL transaction.
type lostRenameReply struct {
	settings.RevisionStore
	database      *db.DB
	unreadProfile atomic.Bool
	unreadBook    atomic.Bool
}

func (s *lostRenameReply) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == settings.ProfileKey && s.unreadProfile.Load() || key == convtags.BookKey && s.unreadBook.Load() {
		return false, io.ErrUnexpectedEOF
	}
	return s.RevisionStore.Setting(ctx, key, out)
}

func (s *lostRenameReply) CompareSettingsWithPendingAdmissions(ctx context.Context, expected map[string]int64, values map[string]any, edit func([]byte, []byte) ([]byte, []byte, error)) (map[string]int64, bool, error) {
	revs, saved, err := s.database.CompareSettingsWithPendingAdmissions(ctx, expected, values, edit)
	if err == nil && saved {
		s.unreadProfile.Store(true)
		s.unreadBook.Store(true)
		return nil, false, io.ErrUnexpectedEOF
	}
	return revs, saved, err
}

func TestConversationGroupsPostgresLostRenameReply(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	st := &lostRenameReply{RevisionStore: repositorystore.New(database), database: database}
	s := atomicManager(t, st)
	initial := view(t, s, "")
	if tags := initial.row(t, g.Other).Tags; g.JSON(t, initial.Groups) != g.Planning || tags == nil || !slices.Equal(*tags, []string{"planning", "keep"}) {
		t.Fatal("writer did not read the original group and membership")
	}
	before := g.ObservedPair(t, observer)
	trace := new(g.Trace)
	response := g.HTTP(trace.Context(t.Context()), s, "full", http.MethodPost, g.Rename, renamePlanning)
	var outcome struct {
		Code, Delivered string
		Retryable       *bool
	}
	if err := json.Unmarshal(response.Body.Bytes(), &outcome); err != nil || response.Code != http.StatusBadGateway || outcome.Code != w.CodeAssistantInDoubt || outcome.Delivered != "unknown" || outcome.Retryable == nil || *outcome.Retryable {
		t.Fatalf("unacknowledged write returned HTTP %d: %s", response.Code, response.Body)
	}
	trace.WantEvents(t, 0)
	after := g.ObservedPair(t, observer)
	var profile struct {
		Groups []w.ConversationGroup `json:"conversation_groups"`
	}
	var book convtags.Records
	if err := json.Unmarshal([]byte(after[0].JSON), &profile); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(after[1].JSON), &book); err != nil {
		t.Fatal(err)
	}
	wantGroups := []w.ConversationGroup{{Tag: "plans", Color: "blue"}}
	wantTags := []string{"plans", "keep"}
	if after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 || !slices.Equal(profile.Groups, wantGroups) || book[g.Other] == nil || !slices.Equal(book[g.Other].Tags, wantTags) {
		t.Fatalf("independent SQL observer did not see the committed rename: %+v", after)
	}
	// The old profile is not a last-good fallback for this read: we know it may be wrong.
	new(g.Trace).Do(t, s, http.MethodGet, g.Root, "", http.StatusServiceUnavailable)
	st.unreadProfile.Store(false)
	// A readable profile does not make the fleet's old tag projection authoritative.
	unavailable := new(g.Trace)
	unavailable.Do(t, s, http.MethodGet, g.Root+"?tag=planning", "", http.StatusServiceUnavailable)
	unavailable.WantEvents(t, 0)
	st.unreadBook.Store(false)
	visible := view(t, s, "")
	tags := visible.row(t, g.Other).Tags
	if !slices.Equal(visible.Groups, wantGroups) || tags == nil || !slices.Equal(*tags, wantTags) {
		t.Fatalf("GET after committed rename returned groups %s and tags %s; database has %s and %s", g.JSON(t, visible.Groups), g.JSON(t, tags), g.JSON(t, wantGroups), g.JSON(t, wantTags))
	}
	if got := view(t, s, "?tag=planning").Conversations; len(got) != 0 {
		t.Fatalf("old tag still selected %d conversations", len(got))
	}
	filtered := view(t, s, "?tag=plans")
	filtered.row(t, g.Main)
	filtered.row(t, g.Other)
	if g.ObservedPair(t, observer) != after {
		t.Fatal("reading the result wrote a second time")
	}
}

func TestConversationGroupsPostgresSettingsOnlyRename(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	// A different manager accepted the message. Hiding this manager's admission methods does not remove its durable receipt.
	seq, err := database.InsertChannelAdmission(t.Context(), db.ChannelAdmission{ChannelAdmissionRef: db.ChannelAdmissionRef{Channel: "examplechat", Topic: "topic"}, MessageID: "first", Payload: []byte(`{"Message":{"default_tags":["planning"]}}`)}, nil)
	if err != nil || seq == 0 {
		t.Fatalf("accept message: seq=%d err=%v", seq, err)
	}
	st := struct{ settings.RevisionStore }{repositorystore.New(database)}
	s := atomicManager(t, st)
	before := g.ObservedPair(t, observer)
	if cap := view(t, s, "").Conditional; cap == nil || *cap {
		t.Error("settings-only manager advertised full group write support")
	}
	receipt := func() g.Row {
		t.Helper()
		var row g.Row
		if err := observer.QueryRow(t.Context(), `SELECT revision, convert_from(payload,'UTF8') FROM plugin_channel_admissions WHERE seq=$1`, seq).Scan(&row.Rev, &row.JSON); err != nil {
			t.Fatal(err)
		}
		return row
	}
	accepted := receipt()
	for _, edit := range g.BatchOnly() {
		edit.Refused(t, s)
		if after, pending := g.ObservedPair(t, observer), receipt(); after != before || pending != accepted {
			t.Fatalf("%s changed settings or the accepted message: before %v %v; after %v %v", edit.Path, before, accepted, after, pending)
		}
	}
}
