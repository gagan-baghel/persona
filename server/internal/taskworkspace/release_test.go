package taskworkspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func testWorkspaceRecord(state string, uses []string, launch *Launch) *Record {
	return &Record{
		SchemaVersion:   1,
		WorkspaceID:     "ws_example",
		OperationID:     "op_example",
		NodeOperationID: "op_example",
		InputDigest:     "digest_example",
		State:           state,
		Uses:            slices.Clone(uses),
		Launch:          launch,
		Plan: workspacenaming.Plan{
			RootPath: "/home/example/workspace/task-example",
		},
	}
}

func TestReleaseStoppedUsesRecoveryAndFailClosed(t *testing.T) {
	ctx := t.Context()
	formatOwner := func(use, launchID string, err error) error {
		owner := use
		if launchID != "" {
			owner = launchID
		}
		return fmt.Errorf("%w: owner=%s", err, owner)
	}

	t.Run("stale launch use with nil node launch releases when no start in flight", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"launch_stale"}, nil)
		obs := testWorkspaceRecord("ready", nil, nil)
		var released []string
		err := ReleaseStoppedUses(ctx, r, "", true,
			func(context.Context) (*Record, error) { return obs, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(released, []string{"launch_stale"}) {
			t.Fatalf("released = %v, want [launch_stale]", released)
		}
	})

	t.Run("nil node launch stays fail-closed while concurrent start is in flight", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"launch_inflight"}, nil)
		obs := testWorkspaceRecord("ready", []string{"launch_inflight"}, nil)
		var released []string
		err := ReleaseStoppedUses(ctx, r, "", false,
			func(context.Context) (*Record, error) { return obs, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		p, ok := errors.AsType[*Problem](err)
		if !ok || p.Code != "worktree_in_use" {
			t.Fatalf("err = %v, want worktree_in_use", err)
		}
		if len(released) != 0 {
			t.Fatalf("released during in-flight start: %v", released)
		}
	})

	t.Run("disconnected node stays fail-closed with operation_unknown", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"launch_offline"}, nil)
		var released []string
		err := ReleaseStoppedUses(ctx, r, "", true,
			func(context.Context) (*Record, error) { return nil, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		p, ok := errors.AsType[*Problem](err)
		if !ok || p.Code != "operation_unknown" {
			t.Fatalf("err = %v, want operation_unknown", err)
		}
		if len(released) != 0 {
			t.Fatalf("released while disconnected: %v", released)
		}
	})

	t.Run("unconfirmed launch without session id stays fail-closed", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"launch_unconfirmed"}, nil)
		obs := testWorkspaceRecord("ready", []string{"launch_unconfirmed"}, &Launch{UseID: "launch_unconfirmed"})
		var released []string
		err := ReleaseStoppedUses(ctx, r, "", true,
			func(context.Context) (*Record, error) { return obs, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		p, ok := errors.AsType[*Problem](err)
		if !ok || p.Code != "worktree_in_use" {
			t.Fatalf("err = %v, want worktree_in_use", err)
		}
		if len(released) != 0 {
			t.Fatalf("released unconfirmed launch: %v", released)
		}
	})

	t.Run("mixed active and stale uses cleans only stale regardless of order", func(t *testing.T) {
		for _, order := range [][]string{
			{"launch_active", "launch_stale"},
			{"launch_stale", "launch_active"},
		} {
			t.Run(strings.Join(order, "_then_"), func(t *testing.T) {
				r := testWorkspaceRecord("ready", order, nil)
				obs := testWorkspaceRecord("ready", order, &Launch{UseID: "launch_active", SessionID: "agy-live-01"})
				var released []string
				err := ReleaseStoppedUses(ctx, r, "", true,
					func(context.Context) (*Record, error) { return obs, nil },
					func(_ context.Context, use string) error {
						if use == "launch_active" {
							return Failure("worktree_in_use", "release", r.OperationID, "", r.Plan.RootPath)
						}
						released = append(released, use)
						obs.Uses = slices.DeleteFunc(obs.Uses, func(id string) bool { return id == use })
						return nil
					},
					formatOwner,
				)
				p, ok := errors.AsType[*Problem](err)
				if !ok || p.Code != "worktree_in_use" || !strings.Contains(err.Error(), "agy-live-01") {
					t.Fatalf("err = %v, want worktree_in_use naming agy-live-01", err)
				}
				if !slices.Equal(released, []string{"launch_stale"}) {
					t.Fatalf("released = %v, want only [launch_stale]", released)
				}
				if !slices.Equal(obs.Uses, []string{"launch_active"}) || obs.Launch == nil || obs.Launch.UseID != "launch_active" {
					t.Fatalf("active lease damaged: uses=%v launch=%+v", obs.Uses, obs.Launch)
				}
			})
		}
	})

	t.Run("non-launch uses and kept use are never touched", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"session_manual", "launch_keep", "launch_old"}, nil)
		obs := testWorkspaceRecord("ready", r.Uses, nil)
		var released []string
		err := ReleaseStoppedUses(ctx, r, "launch_keep", true,
			func(context.Context) (*Record, error) { return obs, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(released, []string{"launch_old"}) {
			t.Fatalf("released = %v, want [launch_old]", released)
		}
	})

	t.Run("workspace drift still allows releasing confirmed stopped launch", func(t *testing.T) {
		r := testWorkspaceRecord("ready", []string{"launch_drifted"}, nil)
		obs := testWorkspaceRecord("ready", []string{"launch_drifted"}, &Launch{UseID: "launch_drifted", SessionID: "sess-old"})
		obs.Error = Failure("workspace_drift", "inspect", r.OperationID, "", r.Plan.RootPath)
		var released []string
		err := ReleaseStoppedUses(ctx, r, "", true,
			func(context.Context) (*Record, error) { return obs, nil },
			func(_ context.Context, use string) error {
				released = append(released, use)
				return nil
			},
			formatOwner,
		)
		if err != nil || !slices.Equal(released, []string{"launch_drifted"}) {
			t.Fatalf("drift release = %v, err=%v", released, err)
		}
	})
}

func TestCanReplaceCleanContinuation(t *testing.T) {
	old := testWorkspaceRecord("ready", []string{"launch_stale"}, nil)
	obs := testWorkspaceRecord("ready", nil, nil)
	obs.Repositories = []Instance{{RepoID: "repo", State: "ready"}}

	if !CanReplaceCleanContinuation(old, obs) {
		t.Fatal("stale launch_* with nil node launch should allow clean continuation")
	}

	// Non-launch use must stay pinned when node launch is nil.
	oldManual := testWorkspaceRecord("ready", []string{"session_manual"}, nil)
	if CanReplaceCleanContinuation(oldManual, obs) {
		t.Fatal("non-launch use must block clean continuation when node launch is nil")
	}

	// Dirty checkout must block clean continuation.
	obsDirty := testWorkspaceRecord("ready", nil, nil)
	obsDirty.Repositories = []Instance{{RepoID: "repo", State: "ready", Dirty: true}}
	if CanReplaceCleanContinuation(old, obsDirty) {
		t.Fatal("dirty checkout must block clean continuation")
	}
}
