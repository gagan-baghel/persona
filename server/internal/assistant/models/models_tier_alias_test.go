package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSameTierAliasTargetsChecksSmallBehindHaiku(t *testing.T) {
	a := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{HaikuModel: "gw/haiku", SmallModel: "gw/fast"}}
	b := a
	b.SmallModel = "gw/other"
	if sameTierAliasTargets(a, b) {
		t.Fatal("small_model change hidden by a nonempty haiku_model")
	}
}
