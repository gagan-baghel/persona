package materialalgo

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func jpegBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func gifBytes(w, h int) []byte {
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func validArtifact() ArtifactUpsert {
	return ArtifactUpsert{ID: "a1", Kind: ArtifactDoc, Source: ArtifactSourceChat, Title: "T", URL: "https://e.com/x"}
}

func TestCheckArtifactValidAndNormalizes(t *testing.T) {
	in := validArtifact()
	in.Sharer = "  Alice   Bob "
	in.Title = "  Hello   world  "
	in.URL = "  https://Example.com/A/../b?x=1#frag  "
	in.Caption = " cap "
	in.ShareID = " s1 "
	out, err := CheckArtifact(in)
	if err != nil {
		t.Fatalf("valid: %v", err)
	}
	if out.Sharer != "Alice Bob" || out.Title != "Hello world" {
		t.Fatalf("whitespace collapse = %q / %q", out.Sharer, out.Title)
	}
	if out.ShareID != "s1" {
		t.Fatalf("ShareID trim = %q", out.ShareID)
	}
	// CleanArtifactURL validates and re-serializes but does not canonicalize
	// case/fragment/path (CanonicalArtifactURL does that for matching).
	if want := "https://Example.com/A/../b?x=1#frag"; out.URL != want {
		t.Fatalf("URL = %q, want %q", out.URL, want)
	}
}

func TestCheckArtifactErrors(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*ArtifactUpsert)
		want string
	}{
		{"empty id", func(a *ArtifactUpsert) { a.ID = "  " }, "id is required"},
		{"bad kind", func(a *ArtifactUpsert) { a.Kind = "video" }, "unknown kind"},
		{"bad source", func(a *ArtifactUpsert) { a.Source = "email" }, "unknown source"},
		{"oversize image bytes", func(a *ArtifactUpsert) { a.ImageData = make([]byte, MaxArtifactImageBytes+1) }, "image exceeds"},
		{"invalid image", func(a *ArtifactUpsert) { a.ImageData = []byte("not an image") }, "invalid image data"},
		{"gif mime", func(a *ArtifactUpsert) { a.ImageData = gifBytes(2, 2) }, "image mime must be"},
		{"side too large", func(a *ArtifactUpsert) { a.ImageData = pngBytes(MaxArtifactImageSide+1, 1) }, "image side exceeds"},
		{"truncated png", func(a *ArtifactUpsert) { a.ImageData = pngBytes(4, 4)[:33] }, "truncated or corrupt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := validArtifact()
			tc.mut(&a)
			_, err := CheckArtifact(a)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if !strings.HasPrefix(err.Error(), ErrBadArtifact.Error()+":") {
				t.Fatalf("not wrapped on ErrBadArtifact: %v", err)
			}
		})
	}
}

func TestCheckArtifactAcceptsJPEGAndPNG(t *testing.T) {
	for name, data := range map[string][]byte{"png": pngBytes(3, 4), "jpeg": jpegBytes(3, 4)} {
		a := validArtifact()
		a.ImageData = data
		out, err := CheckArtifact(a)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Width != 3 || out.Height != 4 {
			t.Fatalf("%s dims = %d x %d", name, out.Width, out.Height)
		}
		if !out.Mime.Valid() {
			t.Fatalf("%s mime %q invalid", name, out.Mime)
		}
	}
	// No image clears the derived fields.
	a := validArtifact()
	a.Mime = MIMEPNG
	a.Width, a.Height = 9, 9
	out, err := CheckArtifact(a)
	if err != nil {
		t.Fatal(err)
	}
	if out.Mime != "" || out.Width != 0 || out.Height != 0 {
		t.Fatalf("empty image should clear dims: %+v", out)
	}
}

func TestCheckArtifactClipsLongFields(t *testing.T) {
	a := validArtifact()
	a.Title = strings.Repeat("t", MaxArtifactTitle+50)
	a.Content = strings.Repeat("c", MaxArtifactContent+50)
	a.URL = "https://e.com/" + strings.Repeat("u", MaxArtifactURL)
	out, err := CheckArtifact(a)
	if err != nil {
		t.Fatal(err)
	}
	// The SDK clip keeps the cap runes and appends one ellipsis rune.
	if r := []rune(out.Title); len(r) > MaxArtifactTitle+1 || !strings.HasSuffix(out.Title, "…") {
		t.Fatalf("title not clipped: %d runes", len(r))
	}
	if r := []rune(out.Content); len(r) > MaxArtifactContent+1 || !strings.HasSuffix(out.Content, "…") {
		t.Fatalf("content not clipped: %d runes", len(r))
	}
	if r := []rune(out.URL); len(r) > MaxArtifactURL+1 { // clip keeps cap runes + ellipsis
		t.Fatalf("url too long: %d runes", len(r))
	}
}

func TestCleanArtifactURL(t *testing.T) {
	cases := map[string]string{
		"":                   "",
		"   ":                "",
		"not a url":          "",
		"/relative/path":     "",
		"ftp://host/x":       "",
		"http://host":        "http://host",
		"https://host/a":     "https://host/a",
		"  https://host/a  ": "https://host/a",
		"HTTP://HOST/A":      "http://HOST/A", // url.String lowercases the scheme, not the host
	}
	for in, want := range cases {
		if got := CleanArtifactURL(in); got != want {
			t.Errorf("CleanArtifactURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameArtifactURL(t *testing.T) {
	pairs := []struct{ a, b string }{
		{"https://Example.com/A", "https://example.com/A/"},
		{"https://example.com/a#frag", "https://example.com/a"},
		{"HTTP://Example.COM/x", "http://example.com/x"},
	}
	for _, p := range pairs {
		if !SameArtifactURL(p.a, p.b) {
			t.Errorf("should match: %q vs %q", p.a, p.b)
		}
	}
	non := [][2]string{
		{"", "https://e.com"},
		{"https://a.com", "https://b.com"},
		{"https://e.com/a", "https://e.com/b"},
		{"not-url", "https://e.com"},
	}
	for _, p := range non {
		if SameArtifactURL(p[0], p[1]) {
			t.Errorf("should not match: %q vs %q", p[0], p[1])
		}
	}
}

func TestFindExistingArtifact(t *testing.T) {
	list := []StoredArtifact{
		{N: 1, ID: "id-1", ShareID: "share-1", URL: "https://a.com/x"},
		{N: 2, ID: "id-2", ShareID: "", URL: "https://b.com/y"},
	}
	if FindExistingArtifact(list, ArtifactUpsert{ID: "id-2"}) != 1 {
		t.Fatal("id match")
	}
	if FindExistingArtifact(list, ArtifactUpsert{ID: "new", ShareID: "share-1"}) != 0 {
		t.Fatal("share id match")
	}
	if FindExistingArtifact(list, ArtifactUpsert{ID: "new", URL: "https://A.com/x/"}) != 0 {
		t.Fatal("canonical url match")
	}
	if FindExistingArtifact(list, ArtifactUpsert{ID: "new", ShareID: "s", URL: "https://c.com"}) != -1 {
		t.Fatal("no match")
	}
	// ID wins even when other keys differ.
	if FindExistingArtifact(list, ArtifactUpsert{ID: "id-1", ShareID: "other"}) != 0 {
		t.Fatal("id priority")
	}
}

func TestArtifactCitedChanged(t *testing.T) {
	b := ArtifactBook{Artifacts: []StoredArtifact{{N: 1}, {N: 2}}}
	if ArtifactCitedChanged(b, map[int]bool{1: true}, map[int]bool{1: true}) {
		t.Fatal("unchanged")
	}
	if !ArtifactCitedChanged(b, map[int]bool{}, map[int]bool{2: true}) {
		t.Fatal("toggle should change")
	}
}

func TestRoomArtifactsEligibilityAndVersion(t *testing.T) {
	b := ArtifactBook{Artifacts: []StoredArtifact{
		// queued, version 2, none delivered -> eligible, Updated false.
		{N: 1, Version: 2, RoomQueued: true},
		// queued but already delivered at version 2 -> skipped.
		{N: 2, Version: 2, RoomQueued: true, RoomSentVersion: 2},
		// queued, sent version 1 < version 3 -> eligible, Updated true.
		{N: 3, Version: 3, RoomQueued: true, RoomSentVersion: 1},
		// not queued -> skipped.
		{N: 4, Version: 1, RoomQueued: false},
		// version zero normalizes to 1.
		{N: 5, Version: 0, RoomQueued: true},
	}}
	out := RoomArtifacts(b, nil, 2*time.Minute)
	if len(out) != 3 {
		t.Fatalf("eligible = %d: %+v", len(out), out)
	}
	if out[0].Version != 2 || out[0].Updated {
		t.Fatalf("first = %+v", out[0])
	}
	if out[1].N != 3 || !out[1].Updated || out[1].Version != 3 {
		t.Fatalf("third = %+v", out[1])
	}
	if out[2].N != 5 || out[2].Version != 1 {
		t.Fatalf("zero version = %+v", out[2])
	}
	// Cited is mapped from the map.
	cited := map[int]bool{1: true}
	out = RoomArtifacts(b, cited, 0)
	if !out[0].Cited {
		t.Fatal("cited map not applied")
	}
}

func TestRoomArtifactsCoalesceNotBeforeCap(t *testing.T) {
	queuedAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	// RoomNotBefore later than the queued-at + window cap: the cap wins.
	b := ArtifactBook{Artifacts: []StoredArtifact{{
		N: 1, Version: 1, RoomQueued: true,
		RoomNotBefore:    queuedAt.Add(10 * time.Minute),
		LastRoomQueuedAt: queuedAt,
	}}}
	out := RoomArtifacts(b, nil, 2*time.Minute)
	if len(out) != 1 {
		t.Fatal("want one")
	}
	wantCap := queuedAt.Add(2 * time.Minute).UTC()
	if !out[0].NotBefore.Equal(wantCap) {
		t.Fatalf("NotBefore = %v, want cap %v", out[0].NotBefore, wantCap)
	}
	// A not-before inside the window is kept as-is.
	b.Artifacts[0].RoomNotBefore = queuedAt.Add(30 * time.Second)
	out = RoomArtifacts(b, nil, 2*time.Minute)
	if !out[0].NotBefore.Equal(queuedAt.Add(30 * time.Second)) {
		t.Fatalf("NotBefore = %v", out[0].NotBefore)
	}
	// window zero disables coalesce entirely.
	b.Artifacts[0].RoomNotBefore = queuedAt.Add(10 * time.Minute)
	out = RoomArtifacts(b, nil, 0)
	if !out[0].NotBefore.IsZero() {
		t.Fatalf("window 0 must yield zero NotBefore, got %v", out[0].NotBefore)
	}
}
