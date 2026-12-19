package manager

import (
	"bytes"
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/terminalmaintenance"
	"github.com/nwverse/persona/server/internal/update"
)

func TestMaintenanceHelpRoutesWithoutManagerConfig(t *testing.T) {
	var out bytes.Buffer
	if err := Main(context.Background(), update.Build{}, []string{"maintenance", "--help"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != terminalmaintenance.Usage {
		t.Fatal(out.String())
	}
}
