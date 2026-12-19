package knowledge

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
)

// The lanes go by assistant.kb_rewrite_pacing as the settings table holds it: the defaults without a document, the
// document once set, and the pacing read last while the database is down or the document is not valid.
func TestKBPacingNowFollowsTheSetting(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	st := newKBStore()
	c := kbServiceOn(t, f, st, t.TempDir(), nil)
	expire := func() {
		cur := c.kb.pacing.cur.Load()
		c.kb.pacing.cur.Store(&pacingCached{pace: cur.pace, next: time.Now().Add(-time.Second)})
	}
	if got := c.kbPacingNow(); got != kb.DefaultPacing() {
		t.Fatal("no document: not the defaults")
	}
	if err := st.PutSetting(ctx, kb.PacingSettingKey, json.RawMessage(`{"project_cooldown":"1h"}`)); err != nil {
		t.Fatal(err)
	}
	if got := c.kbPacingNow(); got != kb.DefaultPacing() {
		t.Fatal("read again before pacingFresh passed")
	}
	expire()
	want, _ := kb.ParsePacing([]byte(`{"project_cooldown":"1h"}`))
	if got := c.kbPacingNow(); got != want {
		t.Fatal("the stored document is not in force")
	}
	st.setDown(true)
	expire()
	if got := c.kbPacingNow(); got != want {
		t.Fatal("a database that is down changed the pacing")
	}
	st.setDown(false)
	if err := st.PutSetting(ctx, kb.PacingSettingKey, json.RawMessage(`{"merge_batch":0}`)); err != nil {
		t.Fatal(err)
	}
	expire()
	if got := c.kbPacingNow(); got != want {
		t.Fatal("an invalid document changed the pacing")
	}
	e, err := c.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if e.Pacing == nil || e.Pacing() != want {
		t.Fatal("the knowledge base's engine does not go by the setting")
	}
}
