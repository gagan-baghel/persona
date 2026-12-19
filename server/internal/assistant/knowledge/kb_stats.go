package knowledge

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

// The knowledge base at a glance (docs/assistant/knowledge.md "App API", hub feature kb_stats): GET /api/v1/kb/stats,
// for the Overview. The counts are the lists' own (Engine.List, in memory); the disk use is a walk of the data
// directory with a stat a file, which takes about a second at a few hundred thousand files, so it is kept
// kbStatsDiskEvery; the index's state is its manifest's.

// kbStatsDiskEvery is how long a measure of the data directory's size is used again.
const kbStatsDiskEvery = 10 * time.Minute

// kbDiskUse is the data directory's last measure (kb.Store.DiskUse). mu is held through a walk, so requests that
// come meanwhile wait for its answer instead of walking again.
type kbDiskUse struct {
	mu           sync.Mutex
	dir          string // the data directory measured
	at           time.Time
	files, index int64
}

// measure is dir's size, measured again when the last measure is older than kbStatsDiskEvery or of another
// directory.
func (u *kbDiskUse) measure(ctx context.Context, st *kb.Store, now time.Time) (assistantwire.KBDiskUse, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.dir != st.Dir || u.at.IsZero() || now.Sub(u.at) >= kbStatsDiskEvery || now.Before(u.at) {
		files, index, err := st.DiskUse(ctx)
		if err != nil {
			return assistantwire.KBDiskUse{}, err
		}
		u.dir, u.at, u.files, u.index = st.Dir, now, files, index
	}
	return assistantwire.KBDiskUse{Bytes: u.files, IndexBytes: u.index, MeasuredAt: u.at.UTC()}, nil
}

// kbStats is GET /api/v1/kb/stats' answer from e.
func (s *Component) kbStats(ctx context.Context, e *kb.Engine, now time.Time) (assistantwire.KBStats, error) {
	disk, err := s.kbDisk.measure(ctx, e.Store, now)
	if err != nil {
		return assistantwire.KBStats{}, err
	}
	n := func(kind string) int { return len(e.List(kind, "")) }
	c := assistantwire.KBEntryCounts{Projects: n(kb.KindProject), Topics: n(kb.KindTopic), Chats: n(kb.KindChat),
		People: n(kb.KindPerson), Docs: n(kb.KindDoc), Meetings: n(kb.KindMeeting), Events: n(kb.KindEvent),
		Recordings: n(kb.KindRecording)}
	c.Total = c.Projects + c.Topics + c.Chats + c.People + c.Docs + c.Meetings + c.Events + c.Recordings
	idx := assistantwire.KBSearchIndex{Ready: e.Store.SearchIndexReady()}
	if at := e.Store.SearchIndexUpdated(); !at.IsZero() {
		idx.UpdatedAt = at.UTC()
	}
	return assistantwire.KBStats{Entries: c, Disk: disk, Search: idx}, nil
}

// kbStatsRoutes is GET /api/v1/kb/stats, with the other knowledge-base routes' answers while it is off or not open
// (engine). A walk that fails is logged; the answer says only that the hub could not.
func (c *Component) kbStatsRoutes(engine func(http.ResponseWriter, *http.Request) *kb.Engine) {
	c.route(assistantwire.KBStatsRoute, func(w http.ResponseWriter, r *http.Request) {
		e := engine(w, r)
		if e == nil {
			return
		}
		out, err := c.kbStats(r.Context(), e, time.Now())
		if err != nil {
			if r.Context().Err() == nil {
				c.host.Logf("kb: stats: measuring the data directory: %v", err)
			}
			apierr.Write(w, http.StatusInternalServerError, i18n.Err("http-status.internal"))
			return
		}
		apierr.WriteJSON(w, out)
	})
}
