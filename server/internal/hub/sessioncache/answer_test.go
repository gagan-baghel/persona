package sessioncache

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestQueryKindNamesTheRead(t *testing.T) {
	for want, q := range map[string]Query{
		"latest":       {},
		"after":        {after: true, afterSeq: 4},
		"before":       {beforeSeq: 9},
		"fold_range":   {foldRange: true},
		"before_clear": {includeBeforeClear: true},
		"strict":       {strict: true, after: true},
		"user_inputs":  {userInputs: true},
	} {
		if got := q.Kind(); got != want {
			t.Errorf("%+v: Kind() = %q, want %q", q, got, want)
		}
	}
}

func TestAnswerSaysHowTheCacheAnswered(t *testing.T) {
	k := keyOf("m", "s")
	live := Session{listed: true, rev: 1}
	fill := func() *Cache {
		c := &Cache{}
		// a screenshot the page carries without its bytes (lazy_images)
		shot := proto.Item{ID: "img#0", Seq: 1, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}}
		if !c.StoreRead(k, c.BeginRead(k), live, Query{lazyImages: true}, latestPage("h", false, shot, assistantItem(2, "two"))) {
			t.Fatal("the page must be stored")
		}
		return c
	}
	for _, tc := range []struct {
		name    string
		cache   *Cache
		session Session
		q       Query
		offline bool
		want    Answer
	}{
		{"a page that is cached", fill(), live, Query{lazyImages: true}, false, AnswerHit},
		{"nothing cached", &Cache{}, live, Query{}, false, AnswerAbsent},
		{"the transcript grew since", fill(), Session{listed: true, rev: 2}, Query{lazyImages: true}, false, AnswerRev},
		{"cached without images", fill(), live, Query{}, false, AnswerImages},
		{"folded, the cached page is not", fill(), live, Query{lazyImages: true, foldWork: true}, false, AnswerRange},
		{"an assistant conversation", fill(), Session{listed: true, rev: 1, assistant: true}, Query{lazyImages: true}, false, AnswerAssistant},
		{"a deleted conversation", fill(), Session{listed: true, rev: 1, deleted: true}, Query{lazyImages: true}, false, AnswerAbsent},
		{"a strict read", fill(), live, Query{strict: true}, false, AnswerNotCacheable},
		{"no cache at all", nil, live, Query{}, false, AnswerNotCacheable},
		{"offline: the cached tail", fill(), Session{listed: true, rev: 2}, Query{lazyImages: true}, true, AnswerStale},
		{"offline with nothing cached", &Cache{}, live, Query{}, true, AnswerAbsent},
	} {
		p, got := tc.cache.Answer(k, tc.session, tc.q, tc.offline)
		if got != tc.want {
			t.Errorf("%s: answer %v, want %v", tc.name, got, tc.want)
		}
		if !got.Served() && len(p.items) > 0 {
			t.Errorf("%s: a miss came with %d items", tc.name, len(p.items))
		}
		if _, hit := tc.cache.Lookup(k, tc.session, tc.q); !tc.offline && hit != (got == AnswerHit) {
			t.Errorf("%s: Lookup says %v, Answer %v", tc.name, hit, got)
		}
	}
}
