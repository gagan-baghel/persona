//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/prompts"
)

// syncHostExt is what sourceSyncLoop asks of the extension host.
type syncHostExt interface {
	ExtensionTools
	sourceSyncQueue
	Started() <-chan struct{}
}

type abortingSyncHost struct {
	syncHostExt
	stopped chan struct{}
}

func (host abortingSyncHost) Stopped() <-chan struct{} { return host.stopped }

func TestSourceSyncLoopExitsBeforeHostReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := abortingSyncHost{new(extmgr.Manager), make(chan struct{})}
		service := &Service{hub: &BusHub{out: newOutbox(new(db.DB))}, ext: host}
		exited := false
		go func() { service.sourceSyncLoop(t.Context()); exited = true }()
		synctest.Wait()
		if exited {
			t.Fatal("did not wait for the host")
		}
		close(host.stopped)
		synctest.Wait()
		if !exited {
			t.Fatal("still waiting for an aborted host")
		}
	})
}

func TestSourceSyncSnapshotReadsCurrentOutage(t *testing.T) {
	ctx := t.Context()
	f := newFakeHub()
	f.settings = &Settings{Main: "main"}
	s := newStorelessService(t, f)
	s.live.snap = &prompts.Snapshot{Now: time.Now()}
	s.live.at = time.Now()
	start := time.Now().Add(-15 * time.Minute)
	health := connectorwire.SyncHealth{Subject: "private@example.com", Stage: connectorwire.SyncInboxAccount}
	fixture := &sourceSyncFixture{}
	s.SetExtensions(fixture)
	read := func(id string) string { return s.Context(ctx, ContextParams{SessionID: id}).Text }
	set := func(h connectorwire.SyncHealth) {
		fixture.health = []connectorwire.SyncIncident{{Category: connectorwire.SyncCategoryMail, Health: h}}
	}
	const repair = "/settings?tab=sources"
	health = health.Observe(start, 3*time.Minute, connectorwire.SyncReadFailed)
	set(health.Observe(start.Add(3*time.Minute), 3*time.Minute, connectorwire.SyncReadFailed))
	if got := read("main"); strings.Contains(got, repair) {
		t.Fatalf("brief failure entered the snapshot: %s", got)
	}
	health = health.Observe(start.Add(7*time.Minute), 3*time.Minute, connectorwire.SyncReadFailed)
	health = health.Observe(start.Add(10*time.Minute), 3*time.Minute, connectorwire.SyncReadFailed)
	set(health)
	if got := read("main"); !strings.Contains(got, repair) || strings.Contains(got, "private@example.com") {
		t.Errorf("sustained failure was missing or disclosed its subject: %s", got)
	}
	if got := read("other"); strings.Contains(got, repair) {
		t.Errorf("non-main context exposed the alert: %s", got)
	}
	set(health.Observe(start.Add(11*time.Minute), 3*time.Minute, ""))
	if got := read("main"); strings.Contains(got, repair) {
		t.Errorf("cached snapshot retained a recovered source: %s", got)
	}
}

func TestSourceSyncBriefFactsAgeAndRedaction(t *testing.T) {
	f := newFakeHub()
	s := newStorelessService(t, f)
	now := time.Now().UTC()
	fixture := &sourceSyncFixture{}
	s.SetExtensions(fixture)
	cases := []struct{ lang, heading, want string }{
		{"en", "Source sync", "Mail is behind."},
		{"zh-Hans", "来源同步", "邮件同步延迟。"},
		{"ja", "ソースの同期", "メールの同期が遅れています。"},
	}
	p := briefInboxPort{s: s}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			h := connectorwire.SyncHealth{State: connectorwire.SyncPartial, Subject: "private@example.com", Code: "provider-secret-detail", Sustained: true, FailureSince: now.Add(-59 * time.Minute)}
			fixture.health = []connectorwire.SyncIncident{{Source: "private-account", Category: connectorwire.SyncCategoryMail, Health: h}}
			if got := p.SourceSyncFacts(t.Context(), now, tc.lang); len(got) != 0 {
				t.Fatalf("early brief: %v", got)
			}
			got := p.SourceSyncFacts(t.Context(), now.Add(time.Minute), tc.lang)
			if len(got) != 1 || !strings.Contains(got[0], tc.want) || !strings.Contains(got[0], "/settings?tab=sources") || strings.Contains(got[0], "private") || strings.Contains(got[0], "provider-secret-detail") {
				t.Fatalf("localized facts: %v", got)
			}
			if text := prompts.RenderSnapshot(prompts.Snapshot{Now: now, SourceSyncHeading: tc.heading, SourceSync: got}); !strings.Contains(text, "- "+tc.heading+"\n  - "+got[0]) {
				t.Fatalf("fixed snapshot section missing: %s", text)
			}
			fixture.health[0].Health.State = connectorwire.SyncReconnect
			if got := p.SourceSyncFacts(t.Context(), now, tc.lang); len(got) != 1 || strings.Contains(got[0], "private") {
				t.Fatalf("immediate auth facts: %v", got)
			}
		})
	}
}
