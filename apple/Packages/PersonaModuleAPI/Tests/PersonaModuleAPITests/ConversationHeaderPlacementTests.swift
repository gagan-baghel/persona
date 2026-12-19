import PersonaModuleAPI
import PersonaWire
import Testing

struct ConversationHeaderPlacementTests {
    @Test func anUnacceptedLayoutUsesTheExistingNativePlacement() {
        let terminal = ConversationHeaderPlacement.terminal
        #expect(terminal.visibility(in: nil, on: .iPhone) == .more)
        #expect(terminal.visibility(in: nil, on: .iPad) == .more)
        #expect(terminal.visibility(in: nil, on: .mac) == .pinned)
    }

    @Test func onlyAcceptedVisibilityCanHideTheRegisteredTerminal() throws {
        let action = ConversationHeaderPlacement.terminal
        let region = ConversationHeaderPlacement.region
        let id = UIPlacementID(action.rawValue)
        let binding = UIPlacementBinding(hosts: ["ios", "macos"])
        let recommended = UIPlacementBucket(scope: UIPlacementScope("global"), regionId: region.id,
                                           entries: [UIPlacementEntry(id: id, binding: binding, visibility: .more)])
        let recommendation = UIPlacementRecommendation(baseline: [recommended])
        let hidden = UIPlacementBucket(scope: UIPlacementScope("ios:regular"), regionId: region.id,
                                      entries: [UIPlacementEntry(id: id, visibility: .hidden)])
        func shows(_ layout: UIPlacementLayout, _ scope: AppleUIPlacementScope) -> Bool {
            let projection = UIPlacementProjection(layout: layout, recommendation: recommendation, scope: scope, region: region)
            return action.visibility(in: projection, on: scope) != .hidden
        }

        for scope in AppleUIPlacementScope.allCases {
            #expect(shows(UIPlacementLayout(), scope))
            #expect(shows(UIPlacementLayout(baseline: [recommended]), scope))
        }
        let changed = UIPlacementLayout(baseline: [recommended], overrides: [hidden])
        #expect(shows(changed, .iPhone))
        #expect(!shows(changed, .iPad))
        #expect(shows(changed, .mac))
    }

    @Test func phaseThreeCatalogMatchesTheAppleHostBindingsAndDefaults() {
        typealias Action = ConversationHeaderPlacement
        let small: [Action: UIPlacementVisibility] = [
            .overview: .pinned, .files: .more, .share: .more, .newChat: .pinned,
            .knowledge: .more, .rename: .more, .terminal: .more,
        ]
        var wide = small
        wide[.newChat] = nil
        let expected: [AppleUIPlacementScope: [Action: UIPlacementVisibility]] = [
            .iPhone: small, .iPad: wide, .mac: [.terminal: .pinned],
        ]
        for (scope, defaults) in expected {
            #expect(Set(Action.actions(on: scope)) == Set(defaults.keys))
            for (action, visibility) in defaults {
                #expect(action.defaultVisibility(on: scope) == visibility)
            }
        }
    }
}
