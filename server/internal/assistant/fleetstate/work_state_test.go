package fleetstate

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestWorkStateRule(t *testing.T) {
	done := &proto.WorkState{Phase: proto.WorkDone}
	wake := time.Now()
	ext := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, Wait: "部署", WakeAt: wake}
	unwoken := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, Wait: "部署"}
	background := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, Line: "后台 1 个任务在跑"}
	user := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser}
	for _, c := range []struct {
		state string
		w     *proto.WorkState
		want  string
	}{
		{proto.StateUnread, done, proto.StateIdle}, {proto.StateUnread, ext, proto.StateIdle},
		{proto.StateUnread, user, proto.StateUnread}, {proto.StateUnread, unwoken, proto.StateUnread},
		{proto.StateUnread, background, proto.StateIdle}, {proto.StateUnread, nil, proto.StateUnread},
		{proto.StateNeedsYou, done, proto.StateNeedsYou}, {proto.StateWorking, done, proto.StateWorking},
	} {
		if got := WorkState(c.state, c.w); got != c.want {
			t.Errorf("WorkState(%s, %+v) = %s, want %s", c.state, c.w, got, c.want)
		}
	}
}
