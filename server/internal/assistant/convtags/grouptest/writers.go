package grouptest

import (
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

const Attention = "/api/v1/modules/task-workspace/attention-prefs?manager=assistant"

type Writer struct {
	Name, Method, Path, Body string
	Writes                   []string
}

func Writers() []Writer {
	return []Writer{
		{"ordinary profile", http.MethodPut, Root, `{"notes":"losing edit"}`, []string{settings.ProfileKey}},
		{"ordinary tags", http.MethodPut, Root + "/conversations/" + Main + "/tags", `{"tags":["personal"]}`, []string{convtags.BookKey}},
		{"profile and digest", http.MethodPatch, Root, `{"notes":"losing edit","todos_v2_digest_window_minutes":120}`, []string{settings.ProfileKey, DigestRow}},
		{"retention", http.MethodPatch, Root, `{"notes":"losing edit","workspace_cleanup_retention":"off"}`, []string{settings.ProfileKey, taskworkspace.RetentionSettingKey}},
		{"retention and digest", http.MethodPatch, Root, `{"notes":"losing edit","workspace_cleanup_retention":"off","todos_v2_digest_window_minutes":120}`, []string{settings.ProfileKey, taskworkspace.RetentionSettingKey, DigestRow}},
		{"standalone digest", http.MethodPut, Attention, `{"digest_window_minutes":120}`, []string{DigestRow}},
	}
}
func SeedSideRows(t *testing.T, st *CompositeStore) {
	t.Helper()
	Put(t, st, taskworkspace.RetentionSettingKey, taskworkspace.RetentionSetting{Override: "24h", Since: time.Unix(100, 0).UTC()})
	Put(t, st, DigestRow, 60)
	Put(t, st, db.ModulesSettingKey, map[string]any{"enabled": []string{"task-workspace"}})
}
func (w Writer) Lose(t *testing.T, st *CompositeStore, loser, winner http.Handler, machine string) {
	t.Helper()
	pair := Pair(t, st)
	expected := map[string]int64{settings.ProfileKey: pair[0].Rev}
	if w.Path == Root+"/conversations/"+Main+"/tags" {
		expected[convtags.BookKey] = pair[1].Rev
		expected[db.ConversationDeletionsKey] = 0
	}
	LosingWriter(t, st, winner, machine, expected, w.Writes, []string{taskworkspace.RetentionSettingKey, DigestRow}, func(p *Trace) { p.Refusal(t, loser, w.Method, w.Path, w.Body) })
}
