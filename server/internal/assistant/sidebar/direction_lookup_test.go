package sidebar_test

import (
	"crypto/sha256"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/sidebar"
)

func TestDirectionTreeDigestIncludesLegacyOrder(t *testing.T) {
	modern := []byte(`{"directions":[],"conversations":[{"id":"gardening"},{"id":"painting"}]}`)
	before := []byte(`{"directions":[{"secretary":true,"tasks":["gardening","painting"]}]}`)
	after := []byte(`{"directions":[{"secretary":true,"tasks":["painting","gardening"]}]}`)
	if sidebar.DirectionTreeDigest(modern, before) == sidebar.DirectionTreeDigest(modern, after) {
		t.Fatal("a change confined to the classic order must notify classic readers")
	}
	if got, want := sidebar.DirectionTreeDigest(before, before), sha256.Sum256(before); got != want {
		t.Fatalf("identical wire layouts should retain their digest: %x, want %x", got, want)
	}
}
