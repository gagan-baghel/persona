package assistant

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/i18n"
)

// GET /api/v1/inbox?since=<cursor> (#4740, docs/protocol/protocol.md "Inbox delta"): the items added or changed since
// the list the cursor names, and the ids gone from it, instead of the whole list.

type inboxShape struct {
	all, lean, owner, omitFolded bool
	lang                         i18n.Lang
	read                         *inboxview.Read
}

func (s inboxShape) view() inboxview.Shape {
	return inboxview.NewShape(s.all, s.lean, s.owner, s.omitFolded, s.lang)
}

// writeInboxSince answers GET /api/v1/inbox?since=: the delta from the list since names, or the whole list, either with
// the cursor of the list now. Without the memo's bytes it answers the whole list as before, with no cursor (and every
// chain whole).
func (s *Service) writeInboxSince(w http.ResponseWriter, r *http.Request, shape inboxShape, since string) {
	shape.owner, shape.lang = fullRole(r), inboxResponseLang(w, r).Or(i18n.Default)
	shape.read = inboxview.StartRead(since == "0" && shape.all && !shape.lean && !shape.omitFolded && r.URL.Query().Get("first") == "50")
	var hints inboxview.Hints
	raws, ids, asOf, ok := s.inboxListBytes(shape, true, &hints)
	if !inboxListMemoOn || !ok {
		s.writeInboxList(w, r, shape.all, shape.omitFolded)
		return
	}
	shape.read.Listed()
	if shape.owner && len(ids) != 0 && !shape.read.Projected(s.readInboxProjection(w, r, ids, hints)) {
		return
	}
	presence := s.inboxPresence(r)
	shape.read.Answer(w, &s.inbox.snapshots, shape.view(), since, ids, raws, asOf, s.inboxTriageJSON(), presence)
}
