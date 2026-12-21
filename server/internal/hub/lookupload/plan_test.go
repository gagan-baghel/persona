package lookupload

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/nwverse/persona/server/internal/lookmedia"
)

var cropStub = lookmedia.NewCrop(0, 0, 64)

func pngB64(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func solid(t *testing.T, side int, c color.RGBA) image.Image {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

var planStates = []string{"idle", "thinking", "working", "needs_you", "offline"}

func TestPlanUploadDefaultsAndMarks(t *testing.T) {
	img := pngB64(t, solid(t, 128, color.RGBA{40, 120, 200, 255}))
	in := NewUploadInput("  Mia  ", "sub", img, nil, map[string]StateInput{
		"idle":    NewStateInput(strPtr(img), nil, boolPtr(true), nil), // idle always unmarked
		"working": NewStateInput(strPtr(img), nil, boolPtr(false), nil),
	}, "")
	plan, err := PlanUpload(in, planStates)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name() != "Mia" || plan.ColorMode() != "auto" {
		t.Fatalf("name=%q color=%q", plan.Name(), plan.ColorMode())
	}
	if len(plan.MainFrames()) != 1 {
		t.Fatalf("main frames=%d", len(plan.MainFrames()))
	}
	idle := plan.OwnStates()["idle"]
	if idle.mark {
		t.Error("idle must be unmarked even when mark=true")
	}
	working := plan.OwnStates()["working"]
	if working.mark {
		t.Error("working mark=false must be false")
	}
}

func TestPlanUploadRejectsBadStateAndBudget(t *testing.T) {
	img := pngB64(t, solid(t, 128, color.RGBA{40, 120, 200, 255}))
	if _, err := PlanUpload(NewUploadInput("a", "", img, nil, map[string]StateInput{
		"dancing": NewStateInput(strPtr(img), nil, nil, nil),
	}, ""), planStates); AsRefusal(err) == nil || AsRefusal(err).Code() != "bad_state" {
		t.Fatalf("bad state: %v", err)
	}
	if _, err := PlanUpload(NewUploadInput("a", "", img, nil, map[string]StateInput{
		"working": NewStateInput(nil, nil, boolPtr(false), nil),
	}, ""), planStates); AsRefusal(err) == nil || AsRefusal(err).Code() != "mark_without_image" {
		t.Fatalf("mark without image: %v", err)
	}
	if _, err := PlanUpload(NewUploadInput("a", "", img, nil, map[string]StateInput{
		"working": NewStateInput(nil, nil, nil, boolPtr(true)),
	}, ""), planStates); AsRefusal(err) == nil || AsRefusal(err).Code() != "bad_fields" {
		t.Fatalf("auto on POST: %v", err)
	}
}

func TestPreparePatchClassifiesUpdates(t *testing.T) {
	img := pngB64(t, solid(t, 128, color.RGBA{40, 120, 200, 255}))
	plan, err := PreparePatch(NewPatchInput(nil, nil, nil, nil, map[string]StateInput{
		"working":  NewStateInput(nil, nil, boolPtr(true), nil),
		"idle":     NewStateInput(nil, nil, boolPtr(false), nil),
		"thinking": NewStateInput(nil, nil, nil, boolPtr(true)),
		"offline":  NewStateInput(strPtr(img), nil, nil, nil),
	}, nil), planStates)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.updates["working"].hasMark || !plan.updates["working"].mark {
		t.Error("working mark=true not recorded")
	}
	if plan.updates["idle"].mark {
		t.Error("idle mark must collapse to false")
	}
	if !plan.updates["thinking"].auto {
		t.Error("auto update not recorded")
	}
	if !plan.updates["offline"].hasImage {
		t.Error("image update not recorded")
	}
}

func TestPreparePatchCropWithoutOtherField(t *testing.T) {
	// A state carrying only a crop has no image to crop, no mark and no auto reset: bad_fields.
	if _, err := PreparePatch(NewPatchInput(nil, nil, nil, nil, map[string]StateInput{
		"working": NewStateInput(nil, &cropStub, nil, nil),
	}, nil), planStates); AsRefusal(err) == nil || AsRefusal(err).Code() != "bad_fields" {
		t.Fatalf("crop-only state: %v", err)
	}
}
