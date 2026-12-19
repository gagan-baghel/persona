package usagelimit

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestWaiting(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	for _, tc := range []struct {
		name string
		sess proto.Session
		want bool
	}{
		{name: "reset ahead", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorResetsAt: &reset}, want: true},
		{name: "inside resume grace", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit,
			TurnErrorResetsAt: func() *time.Time { at := now.Add(-ResumeGrace + time.Minute); return &at }()}, want: true},
		{name: "past resume grace", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit,
			TurnErrorResetsAt: func() *time.Time { at := now.Add(-ResumeGrace - time.Minute); return &at }()}},
		{name: "no reset", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit}},
		{name: "other error", sess: proto.Session{TurnError: "busy", TurnErrorKind: proto.TurnErrorTransient, TurnErrorResetsAt: &reset}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Waiting(tc.sess, now); got != tc.want {
				t.Fatalf("Waiting(%+v, %v) = %v, want %v", tc.sess, now, got, tc.want)
			}
		})
	}
}

func TestRefusedWithoutWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		sess proto.Session
		want bool
	}{
		{name: "immediate quota refusal", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit}, want: true},
		{name: "did work first", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorAfterWork: true}},
		{name: "runtime resumes", sess: proto.Session{TurnError: "limit", TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorResumes: true}},
		{name: "other failure", sess: proto.Session{TurnError: "busy", TurnErrorKind: proto.TurnErrorTransient}},
		{name: "no error evidence", sess: proto.Session{TurnErrorKind: proto.TurnErrorUsageLimit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RefusedWithoutWork(tc.sess); got != tc.want {
				t.Fatalf("RefusedWithoutWork(%+v) = %v, want %v", tc.sess, got, tc.want)
			}
		})
	}
}
