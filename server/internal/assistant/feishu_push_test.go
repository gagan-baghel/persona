//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"errors"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/channel"
)

// notify_user marks the conversation "pushed" only once the first Feishu card lands: never while it is in flight,
// never when it fails (#4448).
func TestFeishuPushMarksNotifiedOnlyAfterFirstCard(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	synctest.Test(t, func(t *testing.T) {
		s, entered, release := feishuPushHub(t, nil)
		s.channelsPushed("server", "s1", "Reminder", "Details")
		<-entered
		if s.pushedLately(channel.Feishu, "server", "s1") {
			t.Fatal("marked pushed before the first card landed")
		}
		close(release)
		synctest.Wait()
		if !s.pushedLately(channel.Feishu, "server", "s1") {
			t.Fatal("not marked pushed after the first card landed")
		}
	})
}

// A first card that fails leaves no "pushed" mark, so the turn-end mirror still delivers the turn (#4448). It drives
// the public channelsPushed path, so the old code that marked synchronously before sending fails this test too.
func TestFeishuPushFailureLeavesNotifiedUnmarked(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	synctest.Test(t, func(t *testing.T) {
		s, entered, release := feishuPushHub(t, errors.New("feishu down"))
		s.channelsPushed("server", "s2", "Reminder", "Details")
		<-entered // the first post is in flight and failing
		if s.pushedLately(channel.Feishu, "server", "s2") {
			t.Fatal("marked pushed although the first card has not landed")
		}
		close(release)
		synctest.Wait()
		if s.pushedLately(channel.Feishu, "server", "s2") {
			t.Fatal("marked pushed although the first card failed")
		}
	})
}
