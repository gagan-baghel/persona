import Foundation

/// navigation's `tabs` (#24479, docs/protocol/protocol.md "Navigation"): the pages pinned to a phone's tab bar, in order.
/// One list for all the user's devices. Each device shows, from the front, the pages it has, up to its own room, and
/// skips the others without dropping them: a page this app does not know (a newer version's, an extension switched off)
/// keeps its place in the list and comes back where it was.
public struct NavigationTabs: Equatable, Sendable, Codable {
    /// The most pages the hub keeps (`navprefs.TabsMost`).
    public static let most = 8
    /// Every pin taken off: stored, and empty (not the same as nothing stored, `NavigationTabsSnapshot.notStored`).
    public static let none = NavigationTabs([])

    public let pages: [NavigationPageID]

    /// The shape the hub takes: each page once, where it first comes, and no more than `most`.
    public init(_ pages: [NavigationPageID]) {
        var seen = Set<NavigationPageID>()
        self.pages = Array(pages.filter { seen.insert($0).inserted }.prefix(Self.most))
    }

    public init(from decoder: any Decoder) throws {
        self.init(try decoder.singleValueContainer().decode([NavigationPageID].self))
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(pages)
    }

    public func contains(_ page: NavigationPageID) -> Bool { pages.contains(page) }

    /// What a device with `room` places shows: the pages it `has`, from the front, skipping the others.
    public func shown(room: Int, where has: (NavigationPageID) -> Bool) -> [NavigationPageID] {
        Array(pages.filter(has).prefix(max(0, room)))
    }

    /// `page` pinned after the others; the same list when it is pinned already. Nil when the list holds `most` pages:
    /// pinning one more would drop a page, so the caller asks which pin it replaces (`replacing(_:with:)`).
    public func pinning(_ page: NavigationPageID) -> NavigationTabs? {
        if contains(page) { return self }
        guard pages.count < Self.most else { return nil }
        return NavigationTabs(pages + [page])
    }

    /// `page` taken off; every other page stays where it was.
    public func unpinning(_ page: NavigationPageID) -> NavigationTabs {
        NavigationTabs(pages.filter { $0 != page })
    }

    /// `new` in `old`'s place, every other page — the ones this device cannot show included — where it was. When `new`
    /// was pinned further along already, it moves rather than appearing twice.
    public func replacing(_ old: NavigationPageID, with new: NavigationPageID) -> NavigationTabs {
        guard old != new else { return self }
        guard pages.contains(old) else { return pinning(new) ?? self }
        var next = pages.filter { $0 != new }
        guard let index = next.firstIndex(of: old) else { return self }
        next[index] = new
        return NavigationTabs(next)
    }
}

/// What the hub answered about `tabs`.
public enum NavigationTabsSnapshot: Equatable, Sendable {
    /// What the hub keeps; `.none` is every pin taken off.
    case stored(NavigationTabs)
    /// The hub keeps pins but none have been stored. The one answer after which a device puts up pins it kept on its own
    /// while the hub had none (the protocol's "once"), so two devices never take turns overwriting each other.
    case notStored
    /// No navigation route (404 or 405), or a manager from before `tabs`, which leaves the field out of what it answers a
    /// write. The device keeps its pins to itself.
    case unavailable
}
