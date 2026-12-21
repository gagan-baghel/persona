package writers

import (
	"testing"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The room's ids show only once it started, never with none or deleted; its problem only while unavailable.
func TestRoomView(t *testing.T) {
	for _, c := range []struct {
		room MeetingRoom
		want RoomView
	}{
		{MeetingRoom{}, RoomView{State: RoomNone}},
		{MeetingRoom{State: recordingwire.RoomStarting, MachineID: "m", SessionID: "s", Pending: true}, RoomView{State: recordingwire.RoomStarting}},
		{MeetingRoom{State: recordingwire.RoomReady, MachineID: "m", SessionID: "s", Started: true}, RoomView{State: recordingwire.RoomReady, MachineID: "m", SessionID: "s"}},
		{MeetingRoom{State: recordingwire.RoomUnavailable, Problem: RoomNodeTooOld}, RoomView{State: recordingwire.RoomUnavailable, Problem: RoomNodeTooOld}},
		{MeetingRoom{State: recordingwire.RoomUnavailable, Problem: RoomStartFailed, MachineID: "m", SessionID: "s"}, RoomView{State: recordingwire.RoomUnavailable, Problem: RoomStartFailed}},
		{MeetingRoom{State: recordingwire.RoomEnded, Problem: RoomStartFailed, MachineID: "m", SessionID: "s", Started: true}, RoomView{State: recordingwire.RoomEnded, MachineID: "m", SessionID: "s"}},
		{MeetingRoom{State: recordingwire.RoomDeleted, MachineID: "m", SessionID: "s", Started: true}, RoomView{State: recordingwire.RoomDeleted}},
	} {
		room := c.room
		if got := (Meeting{Room: &room}).RoomView(); *got != c.want {
			t.Errorf("%+v: %+v, want %+v", c.room, *got, c.want)
		}
	}
	if (Meeting{}).RoomView() != nil || (Meeting{Followup: &MeetingFollowup{SessionID: "f", Pending: true}}).FollowupView() != nil {
		t.Error("views of what is not there")
	}
}
