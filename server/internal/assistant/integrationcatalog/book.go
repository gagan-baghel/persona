// Package integrationcatalog projects one manager's settings into catalog items and details.
//
//persona:layer library
package integrationcatalog

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

var ErrRead = errors.New("integration settings unavailable")

// Source captures a collection read, including whether it was unavailable.
type Source[T any] struct {
	values []T
	err    error
}

func Read[T any](values []T, err error) Source[T] { return Source[T]{values: values, err: err} }

// Input contains the independent settings reads for one manager.
type Input struct {
	extensions    Source[assistantwire.IntegrationExtensionRead]
	channels      Source[channel.View]
	connectors    Source[assistantwire.IntegrationConnectorRead]
	subscriptions Source[assistantwire.IntegrationSubscriptionRead]
	services      []assistantwire.IntegrationServiceRead
}

func NewInput(
	extensions Source[assistantwire.IntegrationExtensionRead],
	channels Source[channel.View],
	connectors Source[assistantwire.IntegrationConnectorRead],
	subscriptions Source[assistantwire.IntegrationSubscriptionRead],
	services []assistantwire.IntegrationServiceRead,
) Input {
	return Input{extensions: extensions, channels: channels, connectors: connectors, subscriptions: subscriptions, services: services}
}

type Key struct {
	kind assistantwire.IntegrationKind
	id   assistantwire.IntegrationResourceID
}

func Resource(kind assistantwire.IntegrationKind, id assistantwire.IntegrationResourceID) Key {
	return Key{kind: kind, id: id}
}

func (k Key) Kind() assistantwire.IntegrationKind     { return k.kind }
func (k Key) ID() assistantwire.IntegrationResourceID { return k.id }

type integrationNode struct {
	key                 Key
	item                assistantwire.IntegrationCatalogItem
	children            []*integrationNode
	readOnly            bool
	credentialsReadOnly bool
	externalSources     bool
	storesData          bool
	serviceHasChannel   bool
	module              assistantwire.CapabilityModuleID
	officialProvider    bool
	blocker             assistantwire.CapabilityReasonCode
	catalogOnly         bool
}

// All keys in the book belong to one assistant. Producer ids have meaning only with their resource kind.
type Book struct {
	manager                assistantwire.IntegrationManagerID
	nodes                  map[Key]*integrationNode
	owners                 map[Key]Key
	declared               map[Key][]Key
	declaresKind           map[Key]map[assistantwire.IntegrationKind]bool
	serviceConnector       map[Key]Key
	availability           []assistantwire.IntegrationSourceAvailability
	readFailed             map[assistantwire.IntegrationSource]bool
	strictOwnership        bool // the capability catalog requires recorded ownership
	usesExtensionOwnership bool // a projected attachment depends on the extension snapshot
}

func NewBook(manager assistantwire.IntegrationManagerID, input Input) *Book {
	return newBook(manager, input, false)
}

func newBook(manager assistantwire.IntegrationManagerID, input Input, strictOwnership bool) *Book {
	b := &Book{
		manager: manager, strictOwnership: strictOwnership, nodes: make(map[Key]*integrationNode), owners: make(map[Key]Key),
		declared: make(map[Key][]Key), declaresKind: make(map[Key]map[assistantwire.IntegrationKind]bool),
		serviceConnector: make(map[Key]Key), readFailed: make(map[assistantwire.IntegrationSource]bool),
	}
	b.recordRead(assistantwire.IntegrationSourceExtensions, input.extensions.err)
	b.recordRead(assistantwire.IntegrationSourceChannels, input.channels.err)
	b.recordRead(assistantwire.IntegrationSourceConnectors, input.connectors.err)
	b.recordRead(assistantwire.IntegrationSourceSubscriptions, input.subscriptions.err)
	for _, v := range input.services {
		b.addService(v)
	}
	if input.extensions.err == nil {
		for _, v := range input.extensions.values {
			b.addExtension(v)
		}
	}
	if input.channels.err == nil {
		b.addChannels(input.channels.values)
	}
	if input.connectors.err == nil {
		for _, v := range input.connectors.values {
			b.addConnector(v)
		}
	}
	if input.subscriptions.err == nil {
		for _, v := range input.subscriptions.values {
			b.addSubscription(v)
		}
	}
	return b
}

func (b *Book) recordRead(source assistantwire.IntegrationSource, err error) {
	state := integrationAvailable()
	if err != nil {
		b.readFailed[source] = true
		state = integrationUnavailable(assistantwire.IntegrationReasonReadFailed)
	}
	b.availability = append(b.availability, assistantwire.IntegrationSourceAvailability{Source: source, Availability: state})
}

func (b *Book) Failed(kind assistantwire.IntegrationKind) bool {
	switch kind {
	case assistantwire.IntegrationKindExtension:
		return b.readFailed[assistantwire.IntegrationSourceExtensions]
	case assistantwire.IntegrationKindChannel:
		return b.readFailed[assistantwire.IntegrationSourceChannels]
	case assistantwire.IntegrationKindConnector:
		return b.readFailed[assistantwire.IntegrationSourceConnectors]
	case assistantwire.IntegrationKindPushSource, assistantwire.IntegrationKindSubscription:
		return b.readFailed[assistantwire.IntegrationSourceSubscriptions]
	default:
		return false
	}
}

func (b *Book) add(key Key, name string, origin assistantwire.IntegrationOrigin, availability assistantwire.IntegrationAvailability, caps ...assistantwire.IntegrationFilterCapability) *integrationNode {
	if name == "" {
		name = string(key.id)
	}
	ref := assistantwire.IntegrationRef{Manager: b.manager, Kind: key.kind, ID: key.id}
	n := &integrationNode{key: key, item: assistantwire.IntegrationCatalogItem{Ref: ref, Name: name, Origin: origin, Availability: availability}}
	n.addCapabilities(caps...)
	b.nodes[key] = n
	return n
}

func (n *integrationNode) addCapabilities(caps ...assistantwire.IntegrationFilterCapability) {
	for _, cap := range caps {
		if !slices.Contains(n.item.Capabilities, cap) {
			n.item.Capabilities = append(n.item.Capabilities, cap)
		}
	}
}

// Root returns the canonical address for a resource present in the book.
func (b *Book) Root(key Key) (Key, bool) {
	root := b.canonical(key)
	return root, b.nodes[root] != nil
}

// UsesExtensionOwnership reports whether the request's projected relationships consulted the extension snapshot.
func (b *Book) UsesExtensionOwnership() bool { return b.usesExtensionOwnership }

func (b *Book) canonical(key Key) Key {
	if owner, ok := b.owners[key]; ok {
		return owner
	}
	return key
}

func (b *Book) attach(n *integrationNode, owner Key) {
	owner = b.canonical(owner)
	root := b.nodes[owner]
	if root == nil || root == n {
		return
	}
	b.owners[n.key] = owner
	root.children = append(root.children, n)
	root.addCapabilities(n.item.Capabilities...)
	root.addSubscriptionAlert(n.item.SubscriptionAlert)
}

func (n *integrationNode) addSubscriptionAlert(alert *assistantwire.IntegrationSubscriptionAlert) {
	if alert == nil {
		return
	}
	current := n.item.SubscriptionAlert
	if current == nil {
		summary := *alert
		n.item.SubscriptionAlert = &summary
		return
	}
	count := current.Count + alert.Count
	// Keep the first subscription in list order for ties.
	severity := assistantwire.IntegrationSubscriptionAlertStates
	if slices.Index(severity, alert.State) < slices.Index(severity, current.State) {
		*current = *alert
	}
	current.Count = count
}

func (b *Book) addService(v assistantwire.IntegrationServiceRead) {
	key := Resource(assistantwire.IntegrationKindService, v.ID)
	n := b.add(key, v.Name, assistantwire.IntegrationOriginBuiltinService, v.Availability, v.Capability)
	n.credentialsReadOnly = v.CredentialsReadOnly
	n.module = assistantwire.CapabilityModuleID(strings.TrimPrefix(v.ModuleFeature, "module."))
	n.storesData, n.externalSources = v.InboxAndSync, v.ExternalSources
	b.availability = append(b.availability, assistantwire.IntegrationSourceAvailability{
		Source: assistantwire.IntegrationSourceService, Ref: &n.item.Ref, ModuleFeature: v.ModuleFeature, Availability: v.Availability,
	})
	if v.Connector != "" {
		connectorKey := Resource(assistantwire.IntegrationKindConnector, v.Connector)
		b.serviceConnector[connectorKey] = key
		if v.LegacyConnectorAlias {
			alias := b.add(connectorKey, v.Name, assistantwire.IntegrationOriginBuiltinService, v.Availability, v.Capability)
			b.attach(alias, key)
		}
	}
	if v.Channel != "" && v.Availability.State != assistantwire.IntegrationStateModuleOff {
		n.serviceHasChannel = true
		channelKey := Resource(assistantwire.IntegrationKindChannel, v.Channel)
		child := b.add(channelKey, v.Name, assistantwire.IntegrationOriginBuiltinService, v.Availability, assistantwire.IntegrationFilterCapabilityChannels)
		child.externalSources = true
		b.attach(child, key)
	}
}

func (b *Book) addExtension(v assistantwire.IntegrationExtensionRead) {
	key := Resource(assistantwire.IntegrationKindExtension, v.ID)
	n := b.add(key, v.Name, v.Origin, v.Availability)
	n.readOnly = v.ReadOnly
	n.module, n.catalogOnly = v.Provider.Module, v.Dormant
	n.officialProvider, n.blocker = v.Provider.Official, v.Blocker
	if v.ReadOnly && n.item.Availability.State == assistantwire.IntegrationStateAvailable {
		n.item.Availability = integrationReadOnly()
	}
	b.declaresKind[key] = make(map[assistantwire.IntegrationKind]bool)
	for point, ids := range v.Contributions {
		if len(ids) == 0 {
			continue
		}
		switch point {
		case "channel", "channels":
			b.declare(key, assistantwire.IntegrationKindChannel, ids)
			n.addCapabilities(assistantwire.IntegrationFilterCapabilityChannels)
		case "voice":
			n.addCapabilities(assistantwire.IntegrationFilterCapabilityChannels)
		case "connector", "connectors":
			b.declare(key, assistantwire.IntegrationKindConnector, ids)
			n.addCapabilities(assistantwire.IntegrationFilterCapabilityData)
		case "messaging", "inbox", "knowledge", "sources", "sync":
			n.addCapabilities(assistantwire.IntegrationFilterCapabilityData)
		default:
			n.addCapabilities(assistantwire.IntegrationFilterCapabilityTools)
		}
	}
	b.declare(key, assistantwire.IntegrationKindConnector, v.ChannelConnectors)
	if len(n.item.Capabilities) == 0 {
		n.addCapabilities(assistantwire.IntegrationFilterCapabilityTools)
	}
}

func (b *Book) declare(owner Key, kind assistantwire.IntegrationKind, ids []string) {
	for _, id := range ids {
		if id == "" {
			continue
		}
		b.declaresKind[owner][kind] = true
		key := Resource(kind, assistantwire.IntegrationResourceID(id))
		if !slices.Contains(b.declared[key], owner) {
			b.declared[key] = append(b.declared[key], owner)
		}
	}
}

func (b *Book) addChannels(list []channel.View) {
	occurrences := make(map[string]int)
	for _, v := range list {
		if v.Source != channel.SourceMarket {
			occurrences[v.ID]++
		}
	}
	for _, v := range list {
		key := Resource(assistantwire.IntegrationKindChannel, assistantwire.IntegrationResourceID(v.ID))
		if v.ID == "" || v.Source == channel.SourceMarket || b.nodes[key] != nil {
			continue
		}
		origin := assistantwire.IntegrationOriginStandaloneChannel
		if v.Source == channel.SourceBuiltin {
			origin = assistantwire.IntegrationOriginBuiltinService
		}
		n := b.add(key, v.Name, origin, channelIntegrationState(v))
		n.readOnly = v.ReadOnly
		n.externalSources = v.Kind == channel.KindIM || v.Kind == channel.KindMention
		n.addCapabilities(assistantwire.IntegrationFilterCapabilityChannels)
		switch {
		case occurrences[v.ID] > 1:
			n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueAmbiguousOwner
			n.readOnly = true
		case v.Source == channel.SourcePlugin:
			b.attachExtension(n, key, assistantwire.IntegrationResourceID(v.Plugin))
		}
	}
}

func (b *Book) addConnector(v assistantwire.IntegrationConnectorRead) {
	key := Resource(assistantwire.IntegrationKindConnector, v.ID)
	if b.nodes[key] != nil { // A registered service owns this legacy connector address.
		return
	}
	service, serviceOwned := b.serviceConnector[key]
	serviceOwned = serviceOwned && v.Builtin && v.OwnerExtension == ""
	if serviceOwned && b.strictOwnership {
		serviceOwned = v.Module != "" && b.nodes[service].module == v.Module
	}
	if serviceOwned && b.nodes[service].item.Availability.State == assistantwire.IntegrationStateModuleOff {
		return
	}
	origin := assistantwire.IntegrationOriginStandaloneConnector
	if v.Builtin && v.OwnerExtension == "" {
		origin = assistantwire.IntegrationOriginBuiltinService
	}
	capability := assistantwire.IntegrationFilterCapabilityChannels
	if v.StoresData {
		capability = assistantwire.IntegrationFilterCapabilityData
	}
	n := b.add(key, v.Name, origin, v.Availability, capability)
	n.storesData, n.module = v.StoresData, v.Module
	n.blocker = v.Blocker
	n.externalSources = true
	if v.OwnerExtension != "" || !v.Builtin {
		b.attachExtension(n, key, v.OwnerExtension)
	} else if serviceOwned {
		n.externalSources = false // the service decides which external source settings to offer
		b.attach(n, service)
	}
}

func (b *Book) addSubscription(v assistantwire.IntegrationSubscriptionRead) {
	kind, origin := assistantwire.IntegrationKindSubscription, assistantwire.IntegrationOriginStandaloneSubscription
	if v.Push {
		kind, origin = assistantwire.IntegrationKindPushSource, assistantwire.IntegrationOriginStandalonePushSource
	}
	n := b.add(Resource(kind, v.ID), v.Name, origin, v.Availability, assistantwire.IntegrationFilterCapabilityData)
	if v.AlertState.Valid() {
		n.item.SubscriptionAlert = &assistantwire.IntegrationSubscriptionAlert{
			Count: 1, State: v.AlertState, Label: v.Name, Message: v.AlertMessage,
		}
	}
	if v.Push {
		return
	}
	connector := Resource(assistantwire.IntegrationKindConnector, v.Connector)
	if v.Extension != "" {
		owner := Resource(assistantwire.IntegrationKindExtension, v.Extension)
		bound := b.nodes[connector]
		if b.strictOwnership && bound != nil && bound.item.RelationshipIssue != "" {
			n.item.RelationshipIssue = bound.item.RelationshipIssue
			return
		}
		if registered := b.canonical(connector); registered != owner &&
			(registered.kind == assistantwire.IntegrationKindService || registered.kind == assistantwire.IntegrationKindExtension ||
				b.strictOwnership && bound != nil) {
			n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerConflict
			return
		}
		b.attachExtension(n, connector, v.Extension)
	} else if b.nodes[connector] != nil {
		b.attach(n, connector)
	} else if owner, ok := b.serviceConnector[connector]; ok {
		b.attach(n, owner)
	} else if b.Failed(assistantwire.IntegrationKindConnector) {
		n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerUnavailable
	} else if v.Connector != "" {
		b.attachExtension(n, connector, "")
	}
}

func (b *Book) attachExtension(n *integrationNode, resource Key, registered assistantwire.IntegrationResourceID) {
	b.usesExtensionOwnership = true
	if b.Failed(assistantwire.IntegrationKindExtension) {
		n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerUnavailable
		return
	}
	if registered != "" {
		owner := Resource(assistantwire.IntegrationKindExtension, registered)
		if b.nodes[owner] == nil {
			n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerMissing
			return
		}
		b.attach(n, owner)
		return
	}
	switch candidates := b.declared[resource]; len(candidates) {
	case 0:
		if b.strictOwnership {
			n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerMissing
			return
		}
		// Older producers used the extension id for a resource of the same type. Any declaration
		// for that type takes the producer out of the legacy fallback.
		legacy := Key{kind: assistantwire.IntegrationKindExtension, id: resource.id}
		if b.nodes[legacy] != nil && !b.declaresKind[legacy][resource.kind] {
			b.attach(n, legacy)
		}
	case 1:
		if b.strictOwnership {
			n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueOwnerMissing
			return
		}
		b.attach(n, candidates[0])
	default:
		n.item.RelationshipIssue = assistantwire.IntegrationRelationshipIssueAmbiguousOwner
	}
}

func (b *Book) LegacyCatalog() assistantwire.IntegrationCatalog {
	out := assistantwire.IntegrationCatalog{Items: []assistantwire.IntegrationCatalogItem{}, Availability: b.availability}
	for key, n := range b.nodes {
		if b.canonical(key) != key || n.item.Availability.State == assistantwire.IntegrationStateModuleOff {
			continue
		}
		item := b.displayItem(n)
		out.Items = append(out.Items, item)
		out.Counts.All++
		for _, capability := range item.Capabilities {
			switch capability {
			case assistantwire.IntegrationFilterCapabilityChannels:
				out.Counts.Channels++
			case assistantwire.IntegrationFilterCapabilityData:
				out.Counts.Data++
			case assistantwire.IntegrationFilterCapabilityTools:
				out.Counts.Tools++
			}
		}
	}
	slices.SortFunc(out.Items, func(a, b assistantwire.IntegrationCatalogItem) int {
		return cmp.Or(cmp.Compare(a.Ref.Kind, b.Ref.Kind), cmp.Compare(a.Ref.ID, b.Ref.ID))
	})
	return out
}

func (b *Book) detailAvailability(node *integrationNode, sources uint8) []assistantwire.IntegrationSourceAvailability {
	out := []assistantwire.IntegrationSourceAvailability{}
	for _, entry := range b.availability {
		var source uint8
		switch entry.Source {
		case assistantwire.IntegrationSourceExtensions:
			source = ReadExtensions
		case assistantwire.IntegrationSourceChannels:
			source = ReadChannels
		case assistantwire.IntegrationSourceConnectors:
			source = ReadConnectors
		case assistantwire.IntegrationSourceSubscriptions:
			source = ReadSubscriptions
		case assistantwire.IntegrationSourceService:
			if entry.Ref != nil && *entry.Ref == node.item.Ref {
				source = ReadServiceStatus
			}
		}
		if sources&source != 0 {
			out = append(out, entry)
		}
	}
	return out
}

func (b *Book) displayItem(n *integrationNode) assistantwire.IntegrationCatalogItem {
	item := n.item
	item.Capabilities = slices.Clone(item.Capabilities)
	slices.Sort(item.Capabilities)
	related := make(map[assistantwire.IntegrationFilterCapability]assistantwire.IntegrationAvailability)
	record := func(cap assistantwire.IntegrationFilterCapability, status assistantwire.IntegrationAvailability) {
		current := related[cap]
		if cmp.Or(cmp.Compare(integrationAvailabilityRank(status), integrationAvailabilityRank(current)),
			cmp.Compare(status.Reason, current.Reason)) > 0 {
			related[cap] = status
		}
	}
	for _, child := range n.children {
		for _, cap := range child.item.Capabilities {
			record(cap, child.item.Availability)
		}
	}
	if b.declaresKind[n.key][assistantwire.IntegrationKindChannel] && b.Failed(assistantwire.IntegrationKindChannel) {
		record(assistantwire.IntegrationFilterCapabilityChannels, integrationUnavailable(assistantwire.IntegrationReasonReadFailed))
	}
	if b.declaresKind[n.key][assistantwire.IntegrationKindConnector] && b.Failed(assistantwire.IntegrationKindConnector) {
		record(assistantwire.IntegrationFilterCapabilityData, integrationUnavailable(assistantwire.IntegrationReasonReadFailed))
	}
	for _, cap := range item.Capabilities {
		if status := related[cap]; integrationAvailabilityRank(status) > 0 {
			item.CapabilityAvailability = append(item.CapabilityAvailability, assistantwire.IntegrationCapabilityAvailability{Capability: cap, Availability: status})
		}
	}
	return item
}

func integrationAvailabilityRank(status assistantwire.IntegrationAvailability) int {
	switch {
	case status.Reason == assistantwire.IntegrationReasonReadFailed:
		return 4
	case status.State == assistantwire.IntegrationStateUnavailable:
		return 3
	case status.State == assistantwire.IntegrationStateNeedsSetup:
		return 2
	case status.State == assistantwire.IntegrationStateDisabled:
		return 1
	default:
		return 0
	}
}

func integrationAvailable() assistantwire.IntegrationAvailability {
	return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateAvailable}
}

func integrationUnavailable(reason assistantwire.IntegrationReason) assistantwire.IntegrationAvailability {
	return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateUnavailable, Reason: reason}
}

func integrationReadOnly() assistantwire.IntegrationAvailability {
	return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateReadOnly, Reason: assistantwire.IntegrationReasonManagedElsewhere}
}

func channelIntegrationState(v channel.View) assistantwire.IntegrationAvailability {
	switch v.State {
	case channel.StateConnected:
		if v.ReadOnly {
			return integrationReadOnly()
		}
		return integrationAvailable()
	case channel.StateNotConnected:
		return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateNeedsSetup}
	case channel.StateDisabled:
		return assistantwire.IntegrationAvailability{State: assistantwire.IntegrationStateDisabled}
	default:
		return integrationUnavailable(assistantwire.IntegrationReasonRuntimeError)
	}
}

const (
	ReadExtensions uint8 = 1 << iota
	ReadChannels
	ReadConnectors
	ReadSubscriptions
	ReadServiceRegistrations
	ReadServiceStatus
	CollectionReads = ReadExtensions | ReadChannels | ReadConnectors | ReadSubscriptions
)
