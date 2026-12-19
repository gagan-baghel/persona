package kbdoc

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestJSONRoundTrip(t *testing.T) {
	committed := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	updated := committed.Add(time.Hour)
	original := Commit{
		DomainID:       "7c9e6679-7425-40de-944b-e07fc1f90ae7",
		IdempotencyKey: "upload-42",
		BaseRevision:   3,
		Docs: []DocPart{
			{Kind: DocMinutes, Content: []byte("# Minutes\n\nhello"), Revision: 4},
			{Kind: DocSegments, Name: "en", Content: []byte(`[{"start":0}]`)},
		},
		Assets: []AssetPut{{
			ID:     "photo-1",
			Kind:   AssetImage,
			MIME:   "image/jpeg",
			Data:   []byte{0xff, 0xd8, 0xff, 0xe0},
			SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		}},
		ReplaceBooks: []BookPatch{{
			Book:     BookPhotos,
			Revision: 7,
			Data:     []byte(`{"next":2,"rev":7,"photos":[]}`),
		}},
	}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var back Commit
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !equalCommit(original, back) {
		t.Fatalf("commit round trip changed:\nwant %#v\ngot  %#v", original, back)
	}

	receipt := CommitReceipt{
		DomainID:    original.DomainID,
		Revision:    8,
		Created:     true,
		Assets:      []AssetRef{{ID: "photo-1", Kind: AssetImage, MIME: "image/jpeg", Bytes: 4, Revision: 1}},
		CommittedAt: committed,
	}
	if got := roundTrip(t, receipt); !reflect.DeepEqual(got, receipt) {
		t.Fatalf("receipt round trip changed:\nwant %#v\ngot  %#v", receipt, got)
	}

	snapshot := Snapshot{
		DomainID:  original.DomainID,
		Revision:  8,
		Parts:     original.Docs,
		Assets:    []AssetRef{{ID: "photo-1", Kind: AssetImage, MIME: "image/jpeg", Bytes: 4}},
		Books:     original.ReplaceBooks,
		UpdatedAt: updated,
	}
	if got := roundTrip(t, snapshot); !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("snapshot round trip changed:\nwant %#v\ngot  %#v", snapshot, got)
	}

	page := ListPage{
		Items: []Snapshot{{DomainID: "a", Revision: 1}, {DomainID: "b", Revision: 2}},
		Next:  "cursor-9",
		More:  true,
	}
	if got := roundTrip(t, page); !reflect.DeepEqual(got, page) {
		t.Fatalf("list page round trip changed:\nwant %#v\ngot  %#v", page, got)
	}

	chunk := AssetChunk{
		Ref:     AssetRef{ID: "photo-1", Kind: AssetImage, MIME: "image/jpeg", Bytes: 10, Revision: 1},
		Data:    []byte("abc"),
		Next:    3,
		HasMore: true,
	}
	if got := roundTrip(t, chunk); !reflect.DeepEqual(got, chunk) {
		t.Fatalf("asset chunk round trip changed:\nwant %#v\ngot  %#v", chunk, got)
	}
}

func TestJSONZeroAndOmit(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    any
		want string
	}{
		{"empty commit", Commit{}, `{"domain_id":""}`},
		{"commit only domain", Commit{DomainID: "d"}, `{"domain_id":"d"}`},
		{"empty list query", ListQuery{}, `{}`},
		{"empty list page", ListPage{}, `{}`},
		{"metadata only snapshot", Snapshot{DomainID: "d"}, `{"domain_id":"d","revision":0}`},
		{"asset ref minimal", AssetRef{ID: "a"}, `{"id":"a","kind":"","mime":"","bytes":0,"revision":0}`},
		{"doc part minimal", DocPart{Kind: DocMeta, Content: []byte("x")}, `{"kind":"meta","content":"eA=="}`},
		{"book patch", BookPatch{Book: BookMeeting, Revision: 1, Data: []byte("{}")}, `{"book":"meeting","revision":1,"data":"e30="}`},
		{"asset chunk zero", AssetChunk{}, `{"ref":{"id":"","kind":"","mime":"","bytes":0,"revision":0},"data":null,"has_more":false}`},
		{"receipt zero assets", CommitReceipt{DomainID: "d"}, `{"domain_id":"d","revision":0,"created":false,"unchanged":false,"assets":null,"committed_at":"0001-01-01T00:00:00Z"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.v)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("marshal = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestJSONEnumsAreStrings(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{DocMinutes, `"minutes"`},
		{AssetAudio, `"audio"`},
		{BookArtifacts, `"artifacts"`},
		{CodeConflict, `"conflict"`},
	} {
		got, err := json.Marshal(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Fatalf("%#v marshaled as %s, want %s", tc.v, got, tc.want)
		}
	}
}

func roundTrip[T any](t *testing.T, v T) T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var back T
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	return back
}

func equalCommit(a, b Commit) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	return string(ra) == string(rb)
}
