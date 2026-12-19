/// The scope each Apple host uses when evaluating accepted placements.
public enum AppleUIPlacementScope: String, CaseIterable, Sendable {
    case iPhone = "ios:compact"
    case iPad = "ios:regular"
    case mac = "macos:regular"

    private var host: String {
        switch self {
        case .iPhone, .iPad: "ios"
        case .mac: "macos"
        }
    }

    fileprivate var layers: [UIPlacementScope] {
        [UIPlacementScope("global"), UIPlacementScope(self == .iPhone ? "compact" : "regular"), UIPlacementScope(rawValue)]
    }

    fileprivate func implements(_ entry: UIPlacementEntry) -> Bool {
        entry.binding?.hosts.contains(host) == true
    }

    fileprivate func buckets(_ sheet: [UIPlacementBucket], in region: UIPlacementRegionID) -> [UIPlacementBucket] {
        layers.compactMap { layer in sheet.first { $0.scope == layer && $0.regionId == region } }
    }
}

/// What the native host has registered for a region. Open IDs on the wire cannot create native controls.
public struct UIPlacementRegion: Sendable {
    public let id: UIPlacementRegionID
    public let entries: Set<UIPlacementID>
    public let variants: Set<UIPlacementVariantID>
    let entryVariants: [UIPlacementID: Set<UIPlacementEntryVariantID>]
    let defaultOrder: [UIPlacementID]
    let protectedEntries: Set<UIPlacementID>
    private let acceptsEntry: @Sendable (UIPlacementID) -> Bool

    public init(id: UIPlacementRegionID, entries: Set<UIPlacementID>, variants: Set<UIPlacementVariantID> = [],
                entryVariants: [UIPlacementID: Set<UIPlacementEntryVariantID>] = [:]) {
        self.id = id
        self.entries = entries
        self.variants = variants
        self.entryVariants = entryVariants
        defaultOrder = []
        protectedEntries = []
        acceptsEntry = { entries.contains($0) }
    }

    public init(id: UIPlacementRegionID, defaultOrder: [UIPlacementID], protectedEntries: Set<UIPlacementID>) {
        self.id = id
        self.defaultOrder = defaultOrder
        self.protectedEntries = protectedEntries
        let entries = Set(defaultOrder)
        self.entries = entries
        variants = []
        entryVariants = [:]
        acceptsEntry = { entries.contains($0) }
    }

    init(id: UIPlacementRegionID, acceptsEntry: @escaping @Sendable (UIPlacementID) -> Bool) {
        self.id = id
        entries = []
        variants = []
        entryVariants = [:]
        defaultOrder = []
        protectedEntries = []
        self.acceptsEntry = acceptsEntry
    }

    func contains(_ id: UIPlacementID) -> Bool { acceptsEntry(id) }
}

/// A host's projection of one region. The accepted sheets determine placement. The recommendation only
/// supplies current availability, so a new entry, host binding or default cannot change a frozen layout.
public struct UIPlacementProjection: Equatable, Sendable {
    public struct Entry: Equatable, Sendable {
        public let id: UIPlacementID
        public let visibility: UIPlacementVisibility
        public let group: String?
        public let slot: UIPlacementSlotID?
        public let variant: UIPlacementEntryVariantID?
        public let deviceVisibility: UIPlacementVisibility?
    }

    public let entries: [Entry]
    /// Exact-scope declarations also cover recommended entries awaiting adoption.
    public let entryChoices: [UIPlacementEntryChoices]
    public let pinnedDeviceEntries: [UIPlacementID]
    public let limit: Int?
    public let variant: UIPlacementVariantID?

    public func visibility(of id: UIPlacementID) -> UIPlacementVisibility? {
        entries.first { $0.id == id }?.visibility
    }

    /// The explicit visibility choice written for this device scope.
    public func deviceVisibility(of id: UIPlacementID) -> UIPlacementVisibility? {
        entries.first { $0.id == id }?.deviceVisibility
    }

    public init(layout: UIPlacementLayout, recommendation: UIPlacementRecommendation,
                scope: AppleUIPlacementScope, region: UIPlacementRegion, entryPresentation: Bool = true) {
        entryChoices = entryPresentation ? (recommendation.entryChoices ?? []).filter {
            $0.scope.rawValue == scope.rawValue && $0.regionId == region.id
        } : []
        let overrides = scope.buckets(layout.overrides, in: region.id)
        let accepted = scope.buckets(layout.baseline, in: region.id) + overrides
        let local = Self.combine(overrides.filter { $0.scope.rawValue == scope.rawValue })
        let available = Set(Self.combine(scope.buckets(recommendation.baseline, in: region.id)).filter(scope.implements).map(\.id))
        entries = Self.combine(accepted).compactMap { entry in
            guard region.contains(entry.id), available.contains(entry.id), scope.implements(entry),
                  let visibility = entry.visibility else { return nil }
            if case .unknown = visibility { return nil }
            let deviceVisibility = local.first { $0.id == entry.id }?.visibility
            return Entry(id: entry.id, visibility: region.protectedEntries.contains(entry.id) ? .pinned : visibility,
                         group: entry.binding?.group, slot: entryPresentation ? entry.slot : nil,
                         variant: entryPresentation ? entry.variant : nil, deviceVisibility: deviceVisibility)
        }
        pinnedDeviceEntries = entries.compactMap { $0.deviceVisibility == .pinned ? $0.id : nil }
        limit = accepted.reversed().lazy.compactMap(\.limit).first
        variant = accepted.reversed().lazy.compactMap(\.variant).first(where: region.variants.contains)
    }

    struct EditEntry: Equatable, Sendable {
        let requiresAdoption: Bool
        let requiresOrderAdoption: Bool
        let hasOverride: Bool
        let hasOrderOverride: Bool
        let visibilities: [UIPlacementVisibility]
        let variants: [UIPlacementEntryVariantID]
        let hasVariantOverride: Bool
    }

    func editEntries(layout: UIPlacementLayout, recommendation: UIPlacementRecommendation,
                     scope: AppleUIPlacementScope, region: UIPlacementRegion) -> [UIPlacementID: EditEntry] {
        let overrides = scope.buckets(layout.overrides, in: region.id)
        let effective = Self.combine(scope.buckets(layout.baseline, in: region.id) + overrides)
        let accepted = Set(effective.filter(scope.implements).map(\.id))
        let named = Set(effective.map(\.id))
        let local = overrides.first { $0.scope.rawValue == scope.rawValue }
        let available = Self.combine(scope.buckets(recommendation.baseline, in: region.id))
        var entries: [UIPlacementID: EditEntry] = [:]
        for entry in available where region.contains(entry.id) && scope.implements(entry) {
            let device = local?.entries?.first { $0.id == entry.id }
            if case .unknown? = device?.visibility { continue }
            let requiresAdoption = !accepted.contains(entry.id)
            if requiresAdoption && recommendation.digest.isEmpty { continue }
            let supported = region.entryVariants[entry.id] ?? []
            let choices = entryChoices.first { $0.id == entry.id }
            let variants = choices?.variants?.filter(supported.contains) ?? []
            let visibilities = choices?.visibilities?.filter(UIPlacementVisibility.all.contains) ?? UIPlacementVisibility.all
            entries[entry.id] = EditEntry(requiresAdoption: requiresAdoption,
                                         requiresOrderAdoption: !named.contains(entry.id),
                                         hasOverride: device?.visibility != nil,
                                         hasOrderOverride: !region.defaultOrder.isEmpty && local?.order?.contains(entry.id) == true,
                                         visibilities: visibilities, variants: variants, hasVariantOverride: device?.variant.map(variants.contains) == true)
        }
        return entries
    }

    /// Match the shared placement spec: merge leaves, then permute only positions occupied by each order's IDs.
    /// Order-only members can be named before the narrower layer that supplies their binding.
    private static func combine(_ layers: [UIPlacementBucket]) -> [UIPlacementEntry] {
        var byID: [UIPlacementID: UIPlacementEntry] = [:]
        var order: [UIPlacementID] = []
        for layer in layers {
            for entry in layer.entries ?? [] {
                if byID[entry.id] == nil { order.append(entry.id) }
                var value = byID[entry.id] ?? UIPlacementEntry(id: entry.id)
                if let binding = entry.binding { value.binding = binding }
                if let visibility = entry.visibility { value.visibility = visibility }
                if let slot = entry.slot { value.slot = slot }
                if let variant = entry.variant { value.variant = variant }
                byID[entry.id] = value
            }
        }
        for layer in layers {
            for id in layer.order ?? [] where byID[id] == nil {
                order.append(id)
                byID[id] = UIPlacementEntry(id: id)
            }
        }
        for layer in layers {
            guard let ranked = layer.order, !ranked.isEmpty else { continue }
            var members = Set<UIPlacementID>()
            var reordered = ranked.filter { members.insert($0).inserted }.makeIterator()
            for i in order.indices where members.contains(order[i]) {
                if let id = reordered.next() { order[i] = id }
            }
        }
        return order.compactMap { byID[$0] }
    }
}
