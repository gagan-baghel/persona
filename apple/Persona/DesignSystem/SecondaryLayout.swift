import PersonaModuleAPI
import PersonaWire
import SwiftUI

/// A surface reads only its own region from the paired Hub that provides its content.
struct SecondaryLayout<Action: SecondaryPlacementAction> {
    private let projection: UIPlacementProjection?

    init(_ link: HubLink?) {
        projection = link?.uiPlacementProjection(in: Action.region.id)
    }

    func choice(_ action: Action) -> UIPlacementVisibility? {
        projection?.deviceVisibility(of: action.id)
    }

    var hasPinned: Bool { projection?.pinnedDeviceEntries.isEmpty == false }

    func shows(_ action: Action, at location: UIPlacementVisibility = .pinned,
               native: UIPlacementVisibility = .pinned) -> Bool {
        action.visibility(in: projection, native: native) == location
    }
}

struct LayoutMore<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        Menu(content: content) {
            ThemedIcon(Theme.Icon.moreMenu)
        }
        .accessibilityLabel(Text("More Actions"))
    }
}

extension EnvironmentValues {
    @Entry var inboxQuotePlacement: UIPlacementVisibility? = nil
}
