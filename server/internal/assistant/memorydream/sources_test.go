package memorydream

import (
	"errors"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/deeplink"
)

func TestMemoryDreamSourceProjectionVerifiesConversationAndAnchor(t *testing.T) {
	const manager, machine, conversation = "assistant", "computer", "personal"
	base := deeplink.ConversationOf(conversation, machine, manager)
	public := assistantwire.MemoryDreamSource{Href: deeplink.At(base, "visible"), Kind: assistantwire.MemoryDreamSourceKindMessage}
	sources := []assistantwire.MemoryDreamSource{
		public,
		{Href: deeplink.At(base, "restricted"), Kind: assistantwire.MemoryDreamSourceKindMessage},
		{Href: deeplink.ConversationOf(conversation, machine, "other"), Kind: assistantwire.MemoryDreamSourceKindConversation},
		{Href: deeplink.ConversationOf("private", machine, manager), Kind: assistantwire.MemoryDreamSourceKindConversation},
		{Href: base + "&extra=1", Kind: assistantwire.MemoryDreamSourceKindConversation},
	}
	status := assistantwire.MemoryDreamStatus{History: []assistantwire.MemoryDreamRun{{
		Kind: assistantwire.MemoryDreamKindPreferences, State: assistantwire.MemoryDreamStateChanged,
		Change: &assistantwire.MemoryDreamChange{Before: "Before", After: "After", Sources: sources},
	}}}
	reads := map[string]int{}
	FilterSources(&status, manager, func(_ assistantwire.MemoryDreamKind, machineID, id string) bool {
		reads[id]++
		return machineID == machine && id == conversation
	}, func(machineID, id, item string) bool {
		return machineID == machine && id == conversation && item == "visible"
	})
	if got := status.Last.Change.Sources; len(got) != 1 || got[0] != public {
		t.Fatalf("projected sources = %+v", got)
	}
	if status.Last.Change.After != "After" || reads[conversation] != 1 || reads["private"] != 1 {
		t.Fatalf("change = %+v, visibility lookups = %v", status.Last.Change, reads)
	}
	if sources[1].Href != deeplink.At(base, "restricted") {
		t.Fatalf("projection altered saved references: %+v", sources)
	}
}

func TestMemoryDreamSourceProjectionWithholdsTextAndPreservesOtherLinks(t *testing.T) {
	const manager, machine = "assistant", "computer"
	visible := assistantwire.MemoryDreamSource{Href: deeplink.ConversationOf("visible", machine, manager), Kind: assistantwire.MemoryDreamSourceKindConversation}
	justDeleted := assistantwire.MemoryDreamSource{Href: deeplink.ConversationOf("just-deleted", machine, manager), Kind: assistantwire.MemoryDreamSourceKindConversation}
	previouslyDeleted := assistantwire.MemoryDreamSource{Href: deeplink.ConversationOf("previously-deleted", machine, manager), Kind: assistantwire.MemoryDreamSourceKindConversation}
	status := assistantwire.MemoryDreamStatus{History: []assistantwire.MemoryDreamRun{{
		Change: &assistantwire.MemoryDreamChange{
			Before: "Before", After: "After", Summary: "Summary", Undo: assistantwire.MemoryDreamUndoAvailable,
			Sources: []assistantwire.MemoryDreamSource{visible, justDeleted, previouslyDeleted, previouslyDeleted},
		},
	}}}
	references := FilterSources(&status, manager, func(_ assistantwire.MemoryDreamKind, _, id string) bool {
		return id != "previously-deleted"
	}, nil)
	if got := status.Last.Change.Sources; len(got) != 2 {
		t.Fatalf("links before the final deletion check = %v", got)
	}
	lookupErr := errors.New("deletion lookup unavailable")
	if err := ProtectDeletedSources(&status, manager, references, func(string) (bool, error) { return false, lookupErr }); !errors.Is(err, lookupErr) {
		t.Fatalf("deletion lookup error = %v", err)
	}
	reads := map[string]int{}
	err := ProtectDeletedSources(&status, manager, references, func(id string) (bool, error) {
		reads[id]++
		return id != "visible", nil
	})
	want := &assistantwire.MemoryDreamChange{
		SourceDeleted: true, Sources: []assistantwire.MemoryDreamSource{visible}, Undo: assistantwire.MemoryDreamUndoAvailable,
	}
	if err != nil || !reflect.DeepEqual(status.History[0].Change, want) || !reflect.DeepEqual(status.Last.Change, want) || reads["previously-deleted"] != 1 {
		t.Fatalf("projected status = %+v, lookups = %v, error = %v", status.Last.Change, reads, err)
	}
}
