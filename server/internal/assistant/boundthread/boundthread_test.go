package boundthread_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/boundthread"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

func TestBindingKey(t *testing.T) {
	namespace := domaintest.Ok(t, boundthread.ParseNamespace("owner", "manager", "install"))
	object := domaintest.Ok(t, boundthread.ParseObject("example", "list", "obj_f00d"))
	key := domaintest.Ok(t, boundthread.NewKey(namespace, object))
	other := domaintest.Ok(t, boundthread.ParseNamespace("owner", "manager", "reinstalled"))
	if key == domaintest.Ok(t, boundthread.NewKey(other, object)) {
		t.Fatal("reinstallation inherited an object")
	}
	var missingNamespace boundthread.Namespace
	var missingObject boundthread.Object
	if boundthread.NewKey(namespace, missingObject).IsOk() || boundthread.NewKey(missingNamespace, object).IsOk() {
		t.Fatal("incomplete key")
	}
	for _, parts := range [][3]string{{"", "b", "c"}, {"a", " ", "c"}, {"a", "b", ""}} {
		if boundthread.ParseNamespace(parts[0], parts[1], parts[2]).IsOk() || boundthread.ParseObject(parts[0], parts[1], parts[2]).IsOk() {
			t.Fatal("empty key part")
		}
	}
}

func TestBindingLifecycle(t *testing.T) {
	active, archived := boundthread.StatusActive(), boundthread.StatusArchived()
	unbound, replaced, invalidated := boundthread.StatusUnbound(), boundthread.StatusReplaced(), boundthread.StatusInvalidated()
	for _, from := range []boundthread.Status{active, archived, unbound, replaced, invalidated} {
		for _, to := range []boundthread.Status{active, archived, unbound, replaced, invalidated} {
			if from.CanEndAs(to) != (from == active && !to.HasConversation()) {
				t.Fatalf("unexpected transition %v -> %v", from, to)
			}
		}
	}
	if boundthread.ParseStatus("archived").IsOk() || boundthread.ParseStatus("future").IsOk() {
		t.Fatal("accepted a non-persistent state")
	}
	for _, test := range []struct {
		stored                       string
		available, archived, missing boundthread.Status
	}{
		{"active", active, archived, invalidated},
		{"unbound", unbound, unbound, unbound},
		{"replaced", unbound, unbound, unbound},
		{"invalidated", invalidated, invalidated, invalidated},
	} {
		status := domaintest.Ok(t, boundthread.ParseStatus(test.stored))
		if status.Resolve(boundthread.ConversationAvailable()) != test.available ||
			status.Resolve(boundthread.ConversationArchived()) != test.archived ||
			status.Resolve(boundthread.ConversationMissing()) != test.missing {
			t.Errorf("incorrect resolution of %s", test.stored)
		}
	}
}
