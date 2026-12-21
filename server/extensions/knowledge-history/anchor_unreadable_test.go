package kbhistory

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestHistoryUnreadableChatMentionAndCutoff(t *testing.T) {
	t.Run("keeps_mention_hits_on_unreadable_chat", func(t *testing.T) {
		msgs := historyConv("gone", 200, recentStart(200, time.Hour), time.Hour)
		// Mention hit returned by search without SourceMessage.Mentioned pre-populated.
		m := msgs[120]
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
			convs: map[string][]history.SourceMessage{}, // unreadable
			anchors: map[int][]history.HistoryAnchor{
				m.At.Year(): {{
					Chat:     "gone",
					Position: m.Position,
					At:       m.At,
					Mention:  true,
					Message:  &m,
				}},
			},
		}
		ht := newHistoryTest(t, src)
		ht.plan(true, nil)
		ht.run()

		p, _, _ := ht.e.LoadPlan(testSource)
		if p == nil || chatOf(p, "gone") == nil {
			t.Fatalf("unlisted chat not added to plan: %+v", p)
		}
		ht.approve(p)
		ht.run()

		if got := ht.kept("gone"); !slices.Equal(got, []int{120}) {
			t.Fatalf("mention hit dropped on unreadable chat: kept %v, want [120]", got)
		}
		if st := ht.state("gone"); st.State != history.HistoryUnreadable {
			t.Fatalf("state = %+v, want unreadable", st)
		}
	})

	t.Run("honours_back_days_cutoff_on_unreadable_chat", func(t *testing.T) {
		// Pass 1 gathers 120 days of anchors while "g" is excluded; pass 2 narrows back_days to 30 and enables "g".
		gMsgs := dailyConv("g", 120, 29, 114) // pos 29 is ~90d ago, pos 114 is ~5d ago
		otherMsgs := dailyConv("other", 120, 114)
		oldMsg, recentMsg := gMsgs[29], gMsgs[114]
		anchorsByYear := map[int][]history.HistoryAnchor{}
		for _, m := range []history.SourceMessage{oldMsg, recentMsg} {
			mc := m
			anchorsByYear[m.At.Year()] = append(anchorsByYear[m.At.Year()], history.HistoryAnchor{
				Chat:     "g",
				Position: m.Position,
				At:       m.At,
				Mine:     true,
				Message:  &mc,
			})
		}
		src := &fakeHistory{
			info: history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
			chats: []history.HistoryChat{
				{ID: "g", Kind: "group"},
				{ID: "other", Kind: "group"},
			},
			convs:   map[string][]history.SourceMessage{"other": otherMsgs}, // "g" is unreadable
			anchors: anchorsByYear,
		}
		ht := newHistoryTest(t, src)
		setBack := func(days int) {
			ht.selection(func(s *testSelection) {
				s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
			})
		}
		setBack(120)
		ht.plan(true, map[string]string{"g": "off"})
		ht.run()

		// Now narrow back_days to 30 and enable "g" as a normal personal chat (w.need.Days == 30).
		setBack(30)
		ht.selection(func(s *testSelection) { s.RemoveItem(testSource, "g") })
		ht.plan(true, nil)
		ht.run()

		if got := ht.kept("g"); !slices.Equal(got, []int{114}) {
			t.Fatalf("unreadable chat ignored back_days cutoff: kept %v, want [114]", got)
		}
		if st := ht.state("g"); st.State != history.HistoryUnreadable {
			t.Fatalf("state = %+v, want unreadable", st)
		}
	})
}
