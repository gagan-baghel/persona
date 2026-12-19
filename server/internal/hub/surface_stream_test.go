package hub

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestSurfaceRelayReadOnlyLockUntilVerifiedCommitAndRegistration(t *testing.T) {
	sr := newSurfaceRelay()
	ctx := context.Background()
	conv := "conv_1"

	// 1. surface_begin must stamp readonly=true.
	env, err := sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"s1","seq":1,"ui_version":14,
		"fallback":"Summary fallback","model":{"batch":32}
	}`), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if !env.Readonly || sr.CanExecutePersistentAction(conv, "s1") {
		t.Fatal("surface must remain readonly after surface_begin")
	}

	// 2. patch_item keeps readonly=true.
	env, err = sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"patch_item","protocol":2,"surface_id":"s1","seq":2,"section_key":"main","item_key":"b1",
		"item":{"type":"button","key":"b1","title":"Go","action":{"id":"go","reply":"Run batch"}}
	}`), nil)
	if err != nil {
		t.Fatalf("patch_item: %v", err)
	}
	if !env.Readonly || sr.CanExecutePersistentAction(conv, "s1") {
		t.Fatal("surface must remain readonly after patch_item")
	}

	// 3. Duplicate/out-of-order seq is rejected.
	if _, err := sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"patch_model","protocol":2,"surface_id":"s1","seq":2,"patch":{"batch":64}
	}`), nil); err == nil {
		t.Fatal("expected non-monotonic seq to fail")
	}

	// 4. surface_commit passes CheckAssistantView + register() -> lifts readonly lock and stamps view_key/version.
	registeredCalls := 0
	env, err = sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"s1","seq":3
	}`), func(_ context.Context, c, sid string, v *wire.View) (string, int64, error) {
		registeredCalls++
		if c != conv || sid != "s1" || v == nil {
			t.Fatalf("unexpected register args: %q %q %v", c, sid, v)
		}
		return "view_s1", 1, nil
	})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if registeredCalls != 1 || env.Readonly || !env.Frame.Registered || env.Frame.ViewKey != "view_s1" || env.Frame.Version != 1 {
		t.Fatalf("unexpected commit envelope: %+v frame=%+v", env, env.Frame)
	}
	if !sr.CanExecutePersistentAction(conv, "s1") {
		t.Fatal("persistent actions should be unlocked after verified commit + registration")
	}
}

func TestSurfaceRelayConvertsFailedCommitOrRegistrationToAbort(t *testing.T) {
	sr := newSurfaceRelay()
	ctx := context.Background()
	conv := "conv_2"

	// Case A: registration error turns commit into surface_abort and keeps readonly=true.
	if _, err := sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"surface_begin","protocol":2,"surface_id":"s2","seq":1,"ui_version":14,"fallback":"Fallback A"
	}`), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"patch_item","protocol":2,"surface_id":"s2","seq":2,"section_key":"m","item_key":"t",
		"item":{"type":"text","key":"t","text":"Hello"}
	}`), nil); err != nil {
		t.Fatal(err)
	}
	// Producer tries to spoof registered:true, but registration fails.
	env, err := sr.ProcessFrame(ctx, conv, []byte(`{
		"op":"surface_commit","protocol":2,"surface_id":"s2","seq":3,"registered":true
	}`), func(context.Context, string, string, *wire.View) (string, int64, error) {
		return "", 0, errors.New("db unavailable")
	})
	if err == nil {
		t.Fatal("expected registration error")
	}
	if !env.Readonly || env.Frame == nil || env.Frame.Op != wire.SurfaceStreamFrameSurfaceAbort || env.Frame.Fallback != "Fallback A" {
		t.Fatalf("expected readonly surface_abort with fallback, got %+v frame=%+v", env, env.Frame)
	}
	if sr.CanExecutePersistentAction(conv, "s2") {
		t.Fatal("failed registration must never unlock persistent actions")
	}
}
