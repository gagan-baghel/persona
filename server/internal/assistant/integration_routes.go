package assistant

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/integrationcatalog"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/extmgr"
)

// The projection reads the settings of the manager in this process. The request can select an owner at the hub,
// while every ref here is stamped with the identity this assistant was started with.
type integrationReads interface {
	CapabilityExtensions(context.Context) ([]assistantwire.IntegrationExtensionRead, error)
	CapabilityConnectors(context.Context) ([]assistantwire.IntegrationConnectorRead, error)
	IntegrationExtensions(context.Context) ([]assistantwire.IntegrationExtensionRead, error)
	IntegrationChannels(context.Context) ([]channel.View, error)
	IntegrationConnectors(context.Context) ([]assistantwire.IntegrationConnectorRead, error)
	IntegrationSubscriptions(context.Context) ([]assistantwire.IntegrationSubscriptionRead, error)
	IntegrationServices(context.Context) []assistantwire.IntegrationServiceRead
	IntegrationServiceRegistrations(context.Context) []assistantwire.IntegrationServiceRegistration
	IntegrationConfiguration(context.Context, string) ([]string, error)
}

var _ integrationReads = (*extmgr.Manager)(nil)

func (r *integrationReader) configuration(ctx context.Context, root integrationcatalog.Key) ([]string, error) {
	if root.Kind() != assistantwire.IntegrationKindExtension {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, integrationReadTimeout)
	defer cancel()
	return r.source.IntegrationConfiguration(ctx, string(root.ID()))
}

// Each source reads independently with a shorter deadline than the hub relay. The connector and channel readers
// pass the deadline to their status calls.
const integrationReadTimeout = 4 * time.Second

// integrationInput is the request reader's input before it passes the reads to the projector.
type integrationInput struct {
	extensions                                                  []assistantwire.IntegrationExtensionRead
	channels                                                    []channel.View
	connectors                                                  []assistantwire.IntegrationConnectorRead
	subscriptions                                               []assistantwire.IntegrationSubscriptionRead
	services                                                    []assistantwire.IntegrationServiceRead
	extensionsErr, channelsErr, connectorsErr, subscriptionsErr error
}

func (v integrationInput) snapshot() integrationcatalog.Input {
	return integrationcatalog.NewInput(integrationcatalog.Read(v.extensions, v.extensionsErr),
		integrationcatalog.Read(v.channels, v.channelsErr), integrationcatalog.Read(v.connectors, v.connectorsErr),
		integrationcatalog.Read(v.subscriptions, v.subscriptionsErr), v.services)
}

// integrationReader owns a request's inputs. A dependent read reuses the results of earlier reads in the same request.
type integrationReader struct {
	manager  assistantwire.IntegrationManagerID
	catalog  bool
	source   integrationReads
	loaded   uint8
	input    integrationInput
	services []assistantwire.IntegrationServiceRegistration
}

func (s *Service) integrationReader(catalog bool) integrationReader {
	id := s.managerIdentity()
	out := integrationReader{manager: assistantwire.IntegrationManagerID(id), source: s.integrationReads, catalog: catalog}
	if out.source == nil {
		out.input = integrationInput{extensionsErr: integrationcatalog.ErrRead, channelsErr: integrationcatalog.ErrRead,
			connectorsErr: integrationcatalog.ErrRead, subscriptionsErr: integrationcatalog.ErrRead}
	}
	return out
}

func (r *integrationReader) load(ctx context.Context, wanted uint8) {
	needed := wanted &^ r.loaded
	r.loaded |= needed
	if r.source == nil {
		return
	}
	var reads sync.WaitGroup
	if needed&integrationcatalog.ReadExtensions != 0 {
		read := r.source.IntegrationExtensions
		if r.catalog {
			read = r.source.CapabilityExtensions
		}
		reads.Go(func() { r.input.extensions, r.input.extensionsErr = read(ctx) })
	}
	if needed&integrationcatalog.ReadChannels != 0 {
		reads.Go(func() { r.input.channels, r.input.channelsErr = r.source.IntegrationChannels(ctx) })
	}
	if needed&integrationcatalog.ReadConnectors != 0 {
		read := r.source.IntegrationConnectors
		if r.catalog {
			read = r.source.CapabilityConnectors
		}
		reads.Go(func() { r.input.connectors, r.input.connectorsErr = read(ctx) })
	}
	if needed&integrationcatalog.ReadSubscriptions != 0 {
		reads.Go(func() { r.input.subscriptions, r.input.subscriptionsErr = r.source.IntegrationSubscriptions(ctx) })
	}
	if needed&integrationcatalog.ReadServiceStatus != 0 {
		reads.Go(func() { r.input.services = r.source.IntegrationServices(ctx) })
	} else if needed&integrationcatalog.ReadServiceRegistrations != 0 {
		reads.Go(func() {
			r.services = r.source.IntegrationServiceRegistrations(ctx)
			r.input.services = make([]assistantwire.IntegrationServiceRead, 0, len(r.services))
			for _, service := range r.services {
				r.input.services = append(r.input.services, service.IntegrationServiceRead)
			}
		})
	}
	reads.Wait()
}
