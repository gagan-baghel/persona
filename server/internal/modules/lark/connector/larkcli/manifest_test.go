package larkcli

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

func TestManifestHandlePrefixes(t *testing.T) {
	c := &Connector{}
	m := c.Manifest()
	if err := connectorwire.CheckHandlePrefixes(m.HandlePrefixes); err != nil {
		t.Fatalf("CheckHandlePrefixes(%v): %v", m.HandlePrefixes, err)
	}
	for _, want := range []string{"oc_", "ou_", "om_"} {
		if !slices.Contains(m.HandlePrefixes, want) {
			t.Errorf("larkcli manifest HandlePrefixes missing %q: %v", want, m.HandlePrefixes)
		}
	}
}
