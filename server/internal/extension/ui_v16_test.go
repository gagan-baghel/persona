package extension

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestFitHeaderThumbnail(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "extension", "examples", "View.v16-header-thumbnail.json"))
	if err != nil {
		t.Fatal(err)
	}
	slot, _ := Slot("nav_page")
	example := string(raw)
	for version := 4; version <= UIVersion; version++ {
		view := decodeVersionedView(t, example)
		want := decodeVersionedView(t, example)
		if version < 6 {
			view.Sections[0].Items[0].Thumbnail = &wire.Thumbnail{URL: "https://example.com/cover.jpg", Aspect: wire.ThumbnailAspectSquare}
		}
		if version < 16 {
			want.Sections[0].Items[0].Thumbnail = nil
		}
		if dropped, err := Fit(&view, slot, version); err != nil || len(dropped) != 0 || !reflect.DeepEqual(view, want) {
			t.Fatalf("v%d: %v, dropped %v, got %+v", version, err, dropped, items(&view))
		}
		if version >= 5 {
			result := ActionResult{Items: decodeVersionedView(t, example).Sections[0].Items}
			if err := FitResult(&result, slot, version); err != nil || !reflect.DeepEqual(result.Items, items(&want)) {
				t.Fatalf("v%d action result: %v, got %+v", version, err, result.Items)
			}
		}
	}
	legacy := decodeVersionedView(t, example)
	if _, err := Fit(&legacy, slot, 3); err != nil {
		t.Fatal(err)
	}
	got := items(&legacy)
	if len(got) != 4 || got[0].Type != wire.ComponentText || got[0].Text != "Field recordings\nNew · Live\nSounds of the coast" ||
		got[1].Title != "Tracks" || got[1].Value != "8" || got[2].Title != "Duration" || got[2].Value != "32 min" ||
		got[3].Action == nil || got[3].Action.ID != "play" {
		t.Fatalf("v3 fallback: %+v", got)
	}
}

func TestHeaderThumbnailIsSnapshotOnly(t *testing.T) {
	raw := []byte(`{"sections":[{"key":"albums","items":[{"type":"header","key":"album","title":"Album","thumbnail":{"ref":"cover"}}]}]}`)
	if err := wire.CheckViewJSON(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.DecodeCheckedStreamViewJSON(raw); err == nil {
		t.Fatal("stream protocol 1 accepted a snapshot-only header thumbnail")
	}
}

func TestFitRejectsHeaderPicturesBeforeDowngrade(t *testing.T) {
	slot, _ := Slot("nav_page")
	header := UIElem{Type: wire.ComponentHeader, Title: "Album", Avatar: &wire.Avatar{Text: "A"}, Thumbnail: &wire.Thumbnail{Ref: "cover"}}
	view := View{Sections: []Section{{Items: []UIElem{header}}}}
	if _, err := Fit(&view, slot, 15); err == nil {
		t.Fatal("accepted both avatar and thumbnail for an older client")
	}
}
