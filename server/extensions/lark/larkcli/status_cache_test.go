package larkcli

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestStatusInvalidationFencesPendingLoad(t *testing.T) {
	cache := NewStatusCache[string, string](time.Now)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	ctx := t.Context()
	go func() {
		_, err := ReadAuth(ctx, cache, "example", false, func(context.Context) ([]byte, error) {
			close(started)
			<-release
			return []byte(`"old"`), nil
		})
		done <- err
	}()
	<-started
	Invalidate(cache)
	read := func(profile, value string) {
		t.Helper()
		got, err := ReadAuth(ctx, cache, profile, false, func(context.Context) ([]byte, error) {
			return []byte(fmt.Sprintf("%q", value)), nil
		})
		if err != nil || string(got) != fmt.Sprintf("%q", profile) {
			t.Fatalf("profile %q got %s, %v", profile, got, err)
		}
	}
	read("example", "example")
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	read("example", "unexpected reload")
	read("other", "other")
}

func TestChatCacheIsolationAndEviction(t *testing.T) {
	now := time.Now()
	cache := NewStatusCache[string, string](func() time.Time { return now })
	read := func(profile, actor string, id string, value string) {
		t.Helper()
		key := ChatKey{profile, actor, id}
		want := profile + "/" + actor + "/" + id
		if value == "" {
			value = want
		}
		chat, err := ReadChat(t.Context(), cache, key, func() (string, error) { return value, nil }, func(error) bool { return false })
		if err != nil || chat != want {
			t.Fatalf("chat %q got %q, %v", want, chat, err)
		}
		members, err := ReadMembers(t.Context(), cache, key, func(context.Context) (string, error) { return value, nil })
		if err != nil || members != want {
			t.Fatalf("members %q got %q, %v", want, members, err)
		}
		now = now.Add(time.Millisecond)
	}
	read("a", "bot", "old", "")
	read("b", "bot", "old", "")
	read("a", "user", "old", "")
	read("a", "bot", "old", "unexpected reload")
	for i := range chatLimit {
		read("a", "bot", fmt.Sprint(i), "")
	}
	if len(cache.chats) != chatLimit || len(cache.members) != chatLimit {
		t.Fatalf("bounded caches: %d, %d", len(cache.chats), len(cache.members))
	}
	old := ChatKey{"a", "bot", "old"}
	if cache.chats[old].value != "" || cache.members[old].value != "" {
		t.Fatal("oldest entries retained")
	}
	Invalidate(cache)
	if len(cache.chats)+len(cache.members) != 0 {
		t.Fatal("roster survived invalidation")
	}
}

func TestVersionRetriesAfterFailureTTL(t *testing.T) {
	now := time.Now()
	cache := NewStatusCache[string, string](func() time.Time { return now })
	binary := func(context.Context) (string, error) { return os.Executable() }
	attempts := 0
	load := func(context.Context) ([]byte, error) {
		attempts++
		if attempts == 1 {
			return nil, context.DeadlineExceeded
		}
		return []byte("lark-cli version 1.2.3"), nil
	}
	for range 2 {
		if _, err := ReadVersion(t.Context(), cache, binary, load); err != context.DeadlineExceeded {
			t.Fatalf("cached failure = %v, want deadline exceeded", err)
		}
	}
	now = now.Add(failureTTL)
	for range 2 {
		if version, err := ReadVersion(t.Context(), cache, binary, load); err != nil || version != "1.2.3" {
			t.Fatalf("version after retry = %q, %v", version, err)
		}
	}
	if attempts != 2 {
		t.Fatalf("version probes = %d, want one failure and one success", attempts)
	}
}
