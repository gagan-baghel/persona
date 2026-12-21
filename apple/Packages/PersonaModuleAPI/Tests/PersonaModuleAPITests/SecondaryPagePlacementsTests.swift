import PersonaWire
import Testing
@testable import PersonaModuleAPI

struct SecondaryPagePlacementsTests {
    @Test func registersOnlyTheNativeControlsInEachRegion() throws {
        let compact = SecondaryPlacementRegion.registrations(on: .iPhone)
        let regular = SecondaryPlacementRegion.registrations(on: .iPad)
        #expect(compact.map(\.id) == regular.map(\.id))
        #expect(compact.map(\.entries) == regular.map(\.entries))
        #expect(compact.map { $0.entries.count } == [1, 6, 5, 2, 3, 9, 13, 8, 1, 8, 10, 6, 6, 2])
        #expect(Set(compact.flatMap(\.entries)).count == 80)

        let mac = SecondaryPlacementRegion.registrations(on: .mac)
        #expect(mac.map(\.id) == [SecondaryPlacementRegion.sidebarConversations.id,
                                    SecondaryPlacementRegion.inboxList.id, SecondaryPlacementRegion.agentDirectory.id])
        #expect(Set(mac.flatMap(\.entries)) == [SidebarConversationPlacement.directionBadge.id, InboxListPlacement.history.id,
                                                AgentDirectoryPlacement.search.id, AgentDirectoryPlacement.filters.id])
        #expect(AgentDirectoryPlacement.search.defaultVisibility(on: .mac) == .pinned)
        #expect(AgentDirectoryPlacement.search.defaultVisibility(on: .iPad) == .hidden)
    }

    @Test(arguments: AppleUIPlacementScope.allCases)
    func directionBadgeRequiresAnExplicitDeviceChoice(_ scope: AppleUIPlacementScope) throws {
        let badge = SidebarConversationPlacement.directionBadge
        let region = try #require(SecondaryPlacementRegion.registrations(on: scope).first { $0.id == SidebarConversationPlacement.region.id })
        let baseline = UIPlacementBucket(scope: .init("global"), regionId: region.id, entries: [
            UIPlacementEntry(id: badge.id, binding: .init(hosts: ["web", "ios", "macos"]), visibility: .hidden),
        ])
        func projection(_ accepted: [UIPlacementBucket], choice: UIPlacementVisibility? = nil) -> UIPlacementProjection {
            let overrides = choice.map {
                [UIPlacementBucket(scope: .init(scope.rawValue), regionId: region.id, entries: [.init(id: badge.id, visibility: $0)])]
            } ?? []
            return UIPlacementProjection(layout: .init(baseline: accepted, overrides: overrides),
                                         recommendation: .init(baseline: [baseline]), scope: scope, region: region)
        }
        #expect(badge.defaultVisibility(on: scope) == .hidden)
        #expect(!badge.shows(in: nil))
        #expect(!badge.shows(in: projection([])))
        let webOnly = UIPlacementBucket(scope: .init("global"), regionId: region.id, entries: [
            .init(id: badge.id, binding: .init(hosts: ["web"]), visibility: .pinned),
        ])
        #expect(!badge.shows(in: projection([webOnly])))
        #expect(!badge.shows(in: projection([baseline])))
        #expect(badge.shows(in: projection([baseline], choice: .pinned)))
        #expect(!badge.shows(in: projection([baseline], choice: .hidden)))
    }

    @Test func renderingUsesTheDeviceChoiceOnlyWhenTheRegionAndHostMatch() throws {
        let action = AgentDirectoryPlacement.search
        let region = try #require(SecondaryPlacementRegion.registrations(on: .iPhone).first { $0.id == AgentDirectoryPlacement.region.id })
        let recommendation = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: region.id, entries: [
            UIPlacementEntry(id: action.id, binding: .init(hosts: ["ios", "macos"]), visibility: .hidden),
        ])
        let override = UIPlacementBucket(scope: UIPlacementScope("ios:regular"), regionId: region.id, entries: [
            UIPlacementEntry(id: action.id, visibility: .more),
        ])
        let foreign = UIPlacementBucket(scope: UIPlacementScope("ios:compact"), regionId: SecondaryPlacementRegion.inboxList.id, entries: [
            UIPlacementEntry(id: action.id, visibility: .hidden),
        ])
        let layout = UIPlacementLayout(baseline: [recommendation], overrides: [override, foreign])
        for scope in AppleUIPlacementScope.allCases {
            let projection = UIPlacementProjection(layout: layout, recommendation: .init(baseline: [recommendation]),
                                                   scope: scope, region: region)
            #expect(action.visibility(in: projection, native: .pinned) == (scope == .iPad ? .more : .pinned))
        }
    }
}
