//go:build !windows

package node

import (
	"context"
	"github.com/nwverse/persona/server/internal/herdrcore"

	"github.com/nwverse/persona/server/internal/host"
)

func (n *Node) prepareHerdrCoreProgram(ctx context.Context, _ host.Launcher, _, _ string) (context.Context, error) {
	return ctx, nil
}

func herdrCoreNativeExecutable(name string) string { return "" }

func nativeHerdrCoreHost(string) bool { return false }

func herdrCoreClaudeVersion(context.Context) string { return "" }

func herdrCoreSendKeys(ctx context.Context, c *herdrcore.Client, pane string, keys ...string) error {
	return c.Keys(ctx, pane, keys...)
}

func herdrCoreFallbackArgv(_ string, argv []string) ([]string, error) { return argv, nil }
