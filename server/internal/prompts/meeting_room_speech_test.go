package prompts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A continuous meeting call's question for the room (#30001): the block that says anyone in the meeting may have said
// it, then the question word for word; IsMeetingRoomSpeech finds only that leading block.
func TestMeetingRoomSpeech(t *testing.T) {
	got := RenderMeetingRoomSpeech(MeetingRoomSpeech{Question: "Persona, who owns the <export> cap?"})
	path := filepath.Join("testdata", "meeting_room_speech.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run UPDATE_GOLDEN=1)", path, err)
	}
	if got != string(want) {
		t.Fatalf("golden mismatch %s:\ngot:\n%s\nwant:\n%s", path, got, want)
	}
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"rendered", got, true},
		{"bare question", "Persona, who owns the export cap?", false},
		{"block quoted after the question", "Look at this: " + got, false},
		{"another context block", `<persona-context kind="context" title="x" url="">meeting-speech</persona-context>` + "\nQ", false},
		{"a message source", MessageSourceText("Q", &proto.MessageSource{Kind: proto.SourceMeeting}), false},
	} {
		if IsMeetingRoomSpeech(tc.text) != tc.want {
			t.Errorf("%s: IsMeetingRoomSpeech = %v, want %v", tc.name, !tc.want, tc.want)
		}
	}
}
