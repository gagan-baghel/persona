import PersonaWire

public struct NavigationPageID: RawRepresentable, Hashable, Sendable, Codable {
    public let rawValue: String

    public init(rawValue: String) { self.rawValue = rawValue }
}

public struct NavigationArrangement: Equatable, Sendable, Codable {
    public struct Group: Equatable, Sendable, Codable {
        public let id: String
        public let title: String?

        private var extra: [String: JSONValue] = [:]

        public init(id: String, title: String? = nil) {
            self.id = id
            self.title = title
        }

        private enum CodingKeys: String, CodingKey { case id, title }

        public init(from decoder: any Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            id = try fields.decode(String.self, forKey: .id)
            title = try fields.decodeIfPresent(String.self, forKey: .title)
            extra = try decoder.otherFields(excluding: CodingKeys.self)
        }

        public func encode(to encoder: any Encoder) throws {
            try extra.encode(to: encoder)
            var fields = encoder.container(keyedBy: CodingKeys.self)
            try fields.encode(id, forKey: .id)
            try fields.encodeIfPresent(title, forKey: .title)
        }
    }

    public enum Visibility: Sendable, Equatable {
        case automatic, shown, hidden
    }

    public private(set) var order: [NavigationPageID]
    public private(set) var shown: [NavigationPageID]
    public private(set) var hidden: [NavigationPageID]
    public let more: Bool?
    public let groups: [Group]?
    public let assign: [String: String]?
    public let removed: [String]?
    private var extra: [String: JSONValue] = [:]

    public init(
        order: [NavigationPageID] = [],
        shown: [NavigationPageID] = [],
        hidden: [NavigationPageID] = [],
        more: Bool? = nil,
        groups: [Group]? = nil,
        assign: [String: String]? = nil,
        removed: [String]? = nil
    ) {
        self.order = order
        self.shown = shown
        self.hidden = hidden
        self.more = more
        self.groups = groups
        self.assign = assign
        self.removed = removed
    }

    enum CodingKeys: String, CodingKey {
        case order, shown, hidden, more, groups, assign, removed
    }

    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        // Go encodes nil lists as null, including when it reads a record saved by an older manager.
        order = try fields.decodeIfPresent([NavigationPageID].self, forKey: .order) ?? []
        shown = try fields.decodeIfPresent([NavigationPageID].self, forKey: .shown) ?? []
        hidden = try fields.decodeIfPresent([NavigationPageID].self, forKey: .hidden) ?? []
        more = try fields.decodeIfPresent(Bool.self, forKey: .more)
        groups = try fields.decodeIfPresent([Group].self, forKey: .groups)
        assign = try fields.decodeIfPresent([String: String].self, forKey: .assign)
        removed = try fields.decodeIfPresent([String].self, forKey: .removed)
        extra = try decoder.otherFields(excluding: CodingKeys.self)
    }

    public func encode(to encoder: any Encoder) throws {
        try extra.encode(to: encoder)
        var fields = encoder.container(keyedBy: CodingKeys.self)
        try fields.encode(order, forKey: .order)
        try fields.encode(shown, forKey: .shown)
        try fields.encode(hidden, forKey: .hidden)
        try fields.encodeIfPresent(more, forKey: .more)
        try fields.encodeIfPresent(groups, forKey: .groups)
        try fields.encodeIfPresent(assign, forKey: .assign)
        try fields.encodeIfPresent(removed, forKey: .removed)
    }

    /// Whether nothing is arranged: the defaults every app draws (the web's Reset writes this).
    public var isDefault: Bool {
        order.isEmpty && shown.isEmpty && hidden.isEmpty && more == nil
            && (groups ?? []).isEmpty && (assign ?? [:]).isEmpty && (removed ?? []).isEmpty
    }

    public func visibility(of id: NavigationPageID) -> Visibility {
        if hidden.contains(id) { return .hidden }
        return shown.contains(id) ? .shown : .automatic
    }

    /// Places newly available pages before their next saved neighbor in default order, as Web does.
    public func orderedPages(_ defaultOrder: [NavigationPageID]) -> [NavigationPageID] {
        let available = Set(defaultOrder)
        var seen = Set<NavigationPageID>()
        var result = order.filter { available.contains($0) && seen.insert($0).inserted }
        for (index, page) in defaultOrder.enumerated() where !seen.contains(page) {
            let next = defaultOrder.dropFirst(index + 1).first(where: seen.contains)
            let insertion = next.flatMap { result.firstIndex(of: $0) } ?? result.endIndex
            result.insert(page, at: insertion)
            seen.insert(page)
        }
        return result
    }

    public func applying(_ edit: NavigationEdit) -> Self {
        var result = self
        switch edit {
        case .reorder(let pages):
            var editable = Set<NavigationPageID>()
            let unique = pages.filter { editable.insert($0).inserted }
            var remaining = unique.makeIterator()
            result.order = order.compactMap { editable.contains($0) ? remaining.next() : $0 }
            result.order.append(contentsOf: IteratorSequence(remaining))
        case .reset:
            result = NavigationArrangement()
            result.extra = extra
        case .setVisibility(let page, let visibility):
            result.shown.removeAll { $0 == page }
            result.hidden.removeAll { $0 == page }
            switch visibility {
            case .automatic: break
            case .shown: result.shown.append(page)
            case .hidden: result.hidden.append(page)
            }
        }
        return result
    }
}

public enum NavigationEdit: Sendable, Equatable {
    /// The complete new order of the editable catalog. Saved pages outside that catalog retain their slots.
    case reorder([NavigationPageID])
    case setVisibility(NavigationPageID, NavigationArrangement.Visibility)
    /// Back to the defaults: order, visibility and groups forgotten, as the web's Reset does.
    case reset
}
