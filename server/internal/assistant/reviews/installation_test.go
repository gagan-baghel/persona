package reviews

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

type missingInstallation struct {
	ready   bool
	lookups []string
}

func (host *missingInstallation) Available() bool { return host.ready }

func (host *missingInstallation) BuiltinInstallation(_ context.Context, id string) (extmgr.Installation, error) {
	host.lookups = append(host.lookups, id)
	return extmgr.Installation{}, storage.ErrUnavailable
}

func (*missingInstallation) CapabilityExtensions(context.Context) ([]assistantwire.IntegrationExtensionRead, error) {
	return nil, nil
}

func TestWeeklyCompatMissingInstallation(test *testing.T) {
	ctx := test.Context()
	host := new(missingInstallation)
	bridge := NewWeeklyCompat(host)
	if bridge.Enabled(ctx) || len(host.lookups) != 0 {
		test.Fatal("checking availability must not wait for startup")
	}
	host.ready = true
	if bridge.Enabled(ctx) || len(host.lookups) != 1 || host.lookups[0] != WeeklyID {
		test.Fatalf("missing installation: %v", host.lookups)
	}
	if _, err := bridge.Project(ctx, &assistantwire.ModuleSwitchView{}, nil); !errors.Is(err, extension.ErrIdentity) {
		test.Fatalf("missing alias: %v", err)
	}
	if err := bridge.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: "other", State: "enabled"}, "phone"); !errors.Is(err, extension.ErrIdentity) || len(host.lookups) != 1 {
		test.Fatalf("foreign switch: %v, lookups: %v", err, host.lookups)
	}
	if _, err := bridge.PrepareSetting(ctx, nil); !errors.Is(err, storage.ErrUnavailable) {
		test.Fatalf("preview without an installation: %v", err)
	}
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, collection, nil)
	request.Header.Set(assistantwire.RoleHeader, "full")
	if err := bridge.forward(httptest.NewRecorder(), request, assistantwire.WeeklyReviewsRoute); !errors.Is(err, storage.ErrUnavailable) {
		test.Fatalf("missing installation must not fall back to archive: %v", err)
	}
}
