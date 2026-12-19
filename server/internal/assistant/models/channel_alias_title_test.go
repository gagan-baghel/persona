package models

import (
	"testing"
)

func TestChannelAliasTitleFallsBackToTheChannelName(t *testing.T) {
	l := StoredLauncher{ChannelAlias: "gw"}
	l.Name, l.Agent = "gw-codex", "codex"
	if got := ChannelAliasTitle(l); got != "Codex · gw" {
		t.Fatalf("no display name: %q", got)
	}
	l.Agent = "newcli"
	if got := ChannelAliasTitle(l); got != "newcli · gw" {
		t.Fatalf("unknown runtime: %q", got)
	}
	l.Kind, l.DisplayName = "api", "Team Gateway"
	if got := ChannelAliasTitle(l); got != "Team Gateway" {
		t.Fatalf("direct API: %q", got)
	}
}
