package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/agentexec"
)

type launcherPurposeKey struct{}

// withLauncherPurpose attaches a recognized launchers.check / launchers.models
// purpose to ctx as the unified agentexec.LaunchPurpose. An unknown wire token
// leaves ctx unchanged, so the caller's default route applies.
func withLauncherPurpose(ctx context.Context, purpose string) context.Context {
	p, ok := agentexec.ParsePurposeWire(purpose)
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, launcherPurposeKey{}, p)
}

func launcherPurpose(ctx context.Context) agentexec.LaunchPurpose {
	purpose, _ := ctx.Value(launcherPurposeKey{}).(agentexec.LaunchPurpose)
	return purpose
}

func assistantLauncherPurpose(ctx context.Context) bool {
	return launcherPurpose(ctx) == agentexec.HostedAssistant
}

func modelRunLauncherPurpose(ctx context.Context) bool {
	return launcherPurpose(ctx) == agentexec.ModelInvocation
}
