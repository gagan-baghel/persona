package proto

import "testing"

// The hub announces a desktop report when its video channel changes: a helper that appears or goes, or changes what
// it can encode or whether capture is granted.
func TestScreenVideoEqual(t *testing.T) {
	video := func(version int, codecs []string, permission string, asked bool) *ScreenVideo {
		return &ScreenVideo{Version: version, Codecs: codecs, Permission: permission, Asked: asked}
	}
	base := video(1, []string{"h264"}, "granted", false)

	var none *ScreenVideo
	if !none.Equal(nil) || !base.Equal(video(1, []string{"h264"}, "granted", false)) {
		t.Fatal("the same descriptor is equal")
	}
	if base.Equal(nil) || none.Equal(base) {
		t.Fatal("a channel that appears or goes is a change")
	}
	for name, other := range map[string]*ScreenVideo{
		"version":    video(2, []string{"h264"}, "granted", false),
		"codecs":     video(1, []string{"hevc", "h264"}, "granted", false),
		"order":      video(1, []string{"hevc"}, "granted", false),
		"permission": video(1, []string{"h264"}, "missing", false),
		"asked":      video(1, []string{"h264"}, "granted", true),
		"x264":       {Version: 1, Codecs: []string{"h264"}, Permission: "granted", X264: "ffmpeg 9.0.2"},
	} {
		if base.Equal(other) {
			t.Fatalf("a change of %s is a change", name)
		}
	}
}
