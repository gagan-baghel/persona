package kbhistory

import (
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func mustRegenerate(t *testing.T, p Plan, chats []history.HistoryChat, now time.Time) {
	t.Helper()
	if err := p.Regenerate(chats, now); err != nil {
		t.Fatal(err)
	}
}
