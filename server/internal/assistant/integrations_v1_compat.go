package assistant

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/integrationcatalog"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

type integrationsV1Compat struct{ s *Service }

func (integrationsV1Compat) Name() seam.ModuleName {
	return seam.NewModuleName("integrations-projection")
}

func (x integrationsV1Compat) Register(k seam.Kernel) {
	for _, route := range []struct {
		pattern string
		serve   http.HandlerFunc
	}{
		{assistantwire.IntegrationsCatalogRoute, x.catalog},
		{assistantwire.IntegrationsDetailRoute, x.detail},
	} {
		k.Route(seam.NewRoute(route.pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			// The underlying settings reads are for full-access clients. A composite read keeps that boundary.
			if !k.Full(r) {
				apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
				return
			}
			route.serve(w, withRequestLang(r))
		}))
	}
}

func (x integrationsV1Compat) catalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), integrationReadTimeout)
	defer cancel()
	reads := x.s.integrationReader(false)
	reads.load(ctx, integrationcatalog.CollectionReads|integrationcatalog.ReadServiceStatus)
	apierr.WriteJSON(w, integrationcatalog.NewBook(reads.manager, reads.input.snapshot()).LegacyCatalog())
}

func (x integrationsV1Compat) detail(w http.ResponseWriter, r *http.Request) {
	key := integrationcatalog.Resource(assistantwire.IntegrationKind(r.PathValue("kind")), assistantwire.IntegrationResourceID(r.PathValue("id")))
	if !key.Kind().Valid() {
		apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
		return
	}
	reads := x.s.integrationReader(false)
	ctx, cancel := context.WithTimeout(r.Context(), integrationReadTimeout)
	book, availability := reads.detail(ctx, key)
	cancel()
	if root, ok := book.Root(key); ok {
		groups, err := reads.configuration(r.Context(), root)
		apierr.WriteJSON(w, book.LegacyDetail(root, availability, groups, err))
		return
	}
	if book.Failed(key.Kind()) {
		apierr.WriteCode(w, http.StatusServiceUnavailable, "unavailable", errors.New(http.StatusText(http.StatusServiceUnavailable)))
		return
	}
	apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
}

func (r *integrationReader) detail(ctx context.Context, key integrationcatalog.Key) (*integrationcatalog.Book, uint8) {
	lookup := r.lookup(ctx, key)
	root, ok := lookup.Root(key)
	if !ok {
		return lookup, r.loaded
	}
	// An alias opens the same view as its owner. Read the sources that can contribute sections or alerts to that owner.
	switch root.Kind() {
	case assistantwire.IntegrationKindExtension:
		needed := integrationcatalog.CollectionReads | integrationcatalog.ReadServiceRegistrations
		r.load(ctx, needed)
		return integrationcatalog.NewBook(r.manager, r.input.snapshot()), needed
	case assistantwire.IntegrationKindService:
		return r.serviceDetail(ctx, root.ID())
	case assistantwire.IntegrationKindConnector:
		r.load(ctx, integrationcatalog.ReadSubscriptions)
		input := r.input
		input.connectors = integrationMatching(input.connectors, func(v assistantwire.IntegrationConnectorRead) bool { return v.ID == root.ID() })
		input.subscriptions = integrationMatching(input.subscriptions, func(v assistantwire.IntegrationSubscriptionRead) bool {
			return !v.Push && v.Connector == root.ID()
		})
		return integrationcatalog.NewBook(r.manager, input.snapshot()), r.loaded
	default:
		return lookup, r.loaded
	}
}

// lookup resolves the requested address before reading anything solely needed to render its owner.
func (r *integrationReader) lookup(ctx context.Context, key integrationcatalog.Key) *integrationcatalog.Book {
	switch key.Kind() {
	case assistantwire.IntegrationKindService, assistantwire.IntegrationKindChannel, assistantwire.IntegrationKindConnector:
		r.load(ctx, integrationcatalog.ReadServiceRegistrations)
		services := integrationcatalog.NewBook(r.manager, r.input.snapshot())
		if _, ok := services.Root(key); key.Kind() == assistantwire.IntegrationKindService || ok {
			return services
		}
	}
	var input integrationInput
	switch key.Kind() {
	case assistantwire.IntegrationKindExtension:
		r.load(ctx, integrationcatalog.ReadExtensions)
		input = r.input
		input.extensions = integrationMatching(input.extensions, func(v assistantwire.IntegrationExtensionRead) bool { return v.ID == key.ID() })
	case assistantwire.IntegrationKindChannel:
		r.load(ctx, integrationcatalog.ReadChannels)
		input = r.input
		input.channels = integrationMatching(input.channels, func(v channel.View) bool {
			return assistantwire.IntegrationResourceID(v.ID) == key.ID()
		})
	case assistantwire.IntegrationKindConnector:
		r.load(ctx, integrationcatalog.ReadConnectors)
		input = r.input
		input.connectors = integrationMatching(input.connectors, func(v assistantwire.IntegrationConnectorRead) bool { return v.ID == key.ID() })
	case assistantwire.IntegrationKindSubscription, assistantwire.IntegrationKindPushSource:
		r.load(ctx, integrationcatalog.ReadSubscriptions)
		push := key.Kind() == assistantwire.IntegrationKindPushSource
		subscriptions := integrationMatching(r.input.subscriptions, func(v assistantwire.IntegrationSubscriptionRead) bool {
			return v.ID == key.ID() && v.Push == push
		})
		if !push && r.input.subscriptionsErr == nil && len(subscriptions) != 0 {
			r.load(ctx, integrationcatalog.ReadConnectors|integrationcatalog.ReadServiceRegistrations)
		}
		input = r.input
		input.subscriptions = subscriptions
		input.connectors = integrationMatching(input.connectors, func(v assistantwire.IntegrationConnectorRead) bool {
			for _, subscription := range subscriptions {
				if v.ID == subscription.Connector {
					return true
				}
			}
			return false
		})
	}
	lookup := integrationcatalog.NewBook(r.manager, input.snapshot())
	if lookup.UsesExtensionOwnership() {
		r.load(ctx, integrationcatalog.ReadExtensions)
		input.extensions, input.extensionsErr = r.input.extensions, r.input.extensionsErr
		return integrationcatalog.NewBook(r.manager, input.snapshot())
	}
	return lookup
}

func (r *integrationReader) serviceDetail(ctx context.Context, id assistantwire.IntegrationResourceID) (*integrationcatalog.Book, uint8) {
	var needed uint8
	var connector assistantwire.IntegrationResourceID
	var probe sync.WaitGroup
	for i, service := range r.services {
		if service.ID != id {
			continue
		}
		connector = service.Connector
		if connector != "" {
			needed = integrationcatalog.ReadSubscriptions
			if !service.LegacyConnectorAlias {
				needed |= integrationcatalog.ReadConnectors
			}
		}
		probe.Go(func() { r.input.services[i] = service.Read(ctx) })
		break
	}
	r.load(ctx, needed)
	probe.Wait()
	input := integrationInput{services: r.input.services}
	if needed&integrationcatalog.ReadConnectors != 0 {
		input.connectorsErr = r.input.connectorsErr
		input.connectors = integrationMatching(r.input.connectors, func(v assistantwire.IntegrationConnectorRead) bool { return v.ID == connector })
	}
	if needed&integrationcatalog.ReadSubscriptions != 0 {
		input.subscriptionsErr = r.input.subscriptionsErr
		input.subscriptions = integrationMatching(r.input.subscriptions, func(v assistantwire.IntegrationSubscriptionRead) bool {
			return !v.Push && v.Connector == connector
		})
	}
	return integrationcatalog.NewBook(r.manager, input.snapshot()), needed | integrationcatalog.ReadServiceStatus
}

func integrationMatching[T any](values []T, match func(T) bool) []T {
	var out []T
	for _, value := range values {
		if match(value) {
			out = append(out, value)
		}
	}
	return out
}
