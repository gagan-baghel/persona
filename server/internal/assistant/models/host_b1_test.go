package models

import (
	"context"
	"strings"
	"testing"
)

// What the root package's fake hub (fake_test.go) answers that the tests moved here from the root for #7891 read, for
// the component on serviceHost. Each says what of the root's it is.

// eventTypesB1 is the root fake hub's eventTypes: the types of the events told to the apps so far, in order. The
// component tells its events through Host.Event, which the root's Service broadcasts as they are (Service.event, for
// anything but a conversation's content) and the fake hub records by type; here they are the FakeBase's Events.
func eventTypesB1(f *serviceHost) string {
	var types []string
	for _, ev := range f.Events() {
		kind, _ := ev["type"].(string)
		types = append(types, kind)
	}
	return strings.Join(types, " ")
}

// storedChannelNamedB1 is the root's storedChannelNamed (execution_channel_credentials_test.go): the channel called
// name as the component stores it.
func storedChannelNamedB1(t *testing.T, s *Component, name string) StoredChannel {
	t.Helper()
	list, err := s.ReadChannelCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no channel %s in %+v", name, list)
	return StoredChannel{}
}
