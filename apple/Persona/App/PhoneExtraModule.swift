import PersonaModuleAPI
import SwiftUI

/// Whether this hub offers letting the assistant operate this iPhone through a computer (#13431): the hub's
/// `module.phone-extra` flag, read by the one rule every module follows (`HubModules.allows`). Off only when the hub
/// publishes module flags (`modules`) and not this one; an older hub and a hub never heard from offer it.
///
/// The hub's phone-extra module is what runs the `iphone` program on your computers. With it off no computer offers
/// the program, so the guided setup could never finish: its entry in Settings › Connectors › This iPhone goes, and a link
/// to its page (`persona://iphone/setup`, a saved place) shows the page's title and one line. Nothing the hub stored is
/// removed; with the module back on the setup shows where it was. The phone data switches on the same page are this
/// app's own (phone_* tools) and stay.
nonisolated enum IPhoneControlEntry: Hashable, Sendable {
    case offered
    case moduleOff

    /// The hub's answer as the entry.
    init(hub: HubModules) {
        self = hub.allows(PhoneExtraModule.descriptor) ? .offered : .moduleOff
    }

    var isOffered: Bool { self == .offered }
}

/// Phone control as the hub's module flags see it. It is not a packaged module on Apple (the guided setup is in
/// `apple/Persona/Views/Settings`), so it is not in `Modules.builtIn`; it has the module's id, and so its flag.
enum PhoneExtraModule {
    /// `phone-extra`, gated by `module.phone-extra`. It registers nothing, so it names no slot.
    nonisolated static let descriptor = ModuleDescriptor(id: "phone-extra", hubGated: true, slots: [])

    /// The entry of the hub the app follows. Observed through the module registry: a view that reads it draws again
    /// when a hello changes the hub's answer (at most once per hello; a set lookup, cheap in `body`:
    /// docs/apple/performance.md P4, P5).
    @MainActor static var controlEntry: IPhoneControlEntry { IPhoneControlEntry(hub: ModuleState.shared.registry.hub) }

    /// The one line the guided setup's page shows while the module is off.
    static var offLine: String {
        String(localized: "Phone control is turned off on the hub machine, so your computers can't operate this iPhone. Your phone data settings stay as they are.")
    }
}

/// The guided setup's page: itself while the hub offers phone control, else the one line. It reads the entry where it
/// draws, so the page behind it does not depend on the module registry.
struct IPhoneSetupGate<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        if PhoneExtraModule.controlEntry.isOffered {
            content()
        } else {
            ModuleOffPage(title: IPhoneSetupText.navTitle, line: PhoneExtraModule.offLine)
        }
    }
}
