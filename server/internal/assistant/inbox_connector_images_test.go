//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"fmt"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"testing"
	"time"
)

func TestConnectorSameMoveGainsPreviewImageWithoutRecount(t *testing.T) {
	h := newInboxHub(t)
	now := time.Now()
	h.Service.inbox.mu.Lock()
	defer h.Service.inbox.mu.Unlock()
	move := thing("image", now)
	h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
	item := openItems(h)[0]
	count := item.Count
	move.PreviewMedia = []connectorwire.ThreadMedia{{Kind: "image", Ref: "om_example/img_example"}}
	changed := h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
	if len(changed) != 1 || len(item.Connector.PreviewMedia) != 1 || item.Count != count {
		t.Fatalf("changed=%d item=%+v", len(changed), item)
	}
	if changed = h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now); len(changed) != 0 {
		t.Fatal("same media changed again")
	}
}

func TestCompletedConnectorMoveGainsPreviewWithoutReopening(t *testing.T) {
	h := newInboxHub(t)
	now := time.Now()
	h.Service.inbox.mu.Lock()
	defer h.Service.inbox.mu.Unlock()
	move := thing("om_example", now.Add(-time.Hour))
	h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
	item := openItems(h)[0]
	item.done(now, "user")
	beforeCount, beforeRead, beforeDone, beforeLast := item.Count, item.Read, *item.DoneAt, item.Last
	move.PreviewMedia = []connectorwire.ThreadMedia{{Kind: "image", Ref: "om_example/img_example"}}
	changed := h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
	if len(changed) != 1 || len(item.Connector.PreviewMedia) != 1 {
		t.Fatalf("completed row lost media: changed=%d media=%+v", len(changed), item.Connector.PreviewMedia)
	}
	if item.DoneAt == nil || !item.DoneAt.Equal(beforeDone) || item.Count != beforeCount || item.Read != beforeRead || item.Last != beforeLast || len(openItems(h)) != 0 {
		t.Fatal("enrichment changed completion, count, unread or identity")
	}
	if changed = h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now); len(changed) != 0 {
		t.Fatal("same completed media changed again")
	}
}

func TestConnectorImageDoneDelivery(t *testing.T) {
	for _, incomingDone := range []string{connectorwire.DoneRead, connectorwire.DoneReplied} {
		for _, alreadyDone := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/completed=%t", incomingDone, alreadyDone), func(t *testing.T) {
				h := newInboxHub(t)
				now := time.Now()
				h.Service.inbox.mu.Lock()
				defer h.Service.inbox.mu.Unlock()
				move := thing("om_example", now.Add(-time.Hour))
				h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
				item := openItems(h)[0]
				if alreadyDone {
					item.done(now.Add(-time.Minute), "user")
				}
				count, read, last := item.Count, item.Read, item.Last
				var doneAt time.Time
				if item.DoneAt != nil {
					doneAt = *item.DoneAt
				}
				move.Done = incomingDone
				move.PreviewMedia = []connectorwire.ThreadMedia{{Kind: "image", Ref: "om_example/img_example"}}
				changed := h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now)
				if len(changed) != 1 || changed[0] != item || len(item.Connector.PreviewMedia) != 1 {
					t.Fatalf("Done delivery lost media: changed=%d media=%+v", len(changed), item.Connector.PreviewMedia)
				}
				if item.DoneAt == nil || item.Count != count || item.Last != last || len(openItems(h)) != 0 {
					t.Fatal("completion or identity changed")
				}
				if alreadyDone && (!item.DoneAt.Equal(doneAt) || item.Read != read) {
					t.Fatal("completed receipt was changed")
				}
				if got := h.Service.inbox.applyConnector("example", "Example", []connectorwire.InboxThing{move}, now); len(got) != 0 {
					t.Fatal("same Done delivery changed again")
				}
			})
		}
	}
}
