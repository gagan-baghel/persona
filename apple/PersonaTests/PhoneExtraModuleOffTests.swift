import Foundation
import PersonaModuleAPI
import Testing
@testable import Persona

/// The iPhone follows the hub's `module.phone-extra` flag for the guided setup of phone control (#13431; the owner's
/// rule, #13430): with the module off no computer runs the `iphone` program, so the setup's entry is not offered and a
/// link to its page shows one line. With the module on, or a hub that publishes no module flags, nothing changes.
@MainActor struct PhoneExtraModuleOffTests {
    /// The one rule (`HubModules.allows`), for the phone-extra flag: off only with `modules` and without
    /// `module.phone-extra`.
    @Test func theEntryFollowsTheModuleFlag() {
        // Old hub: nothing heard yet, or a hello without the `modules` marker.
        #expect(IPhoneControlEntry(hub: .everyOn) == .offered, "nothing heard")
        #expect(IPhoneControlEntry(hub: HubModules(hello: ["file_upload", "connectors"])) == .offered, "no marker: an older hub")
        #expect(IPhoneControlEntry(hub: HubModules(stored: nil)) == .offered)
        // On.
        #expect(IPhoneControlEntry(hub: HubModules(hello: ["modules", "module.phone-extra"])) == .offered)
        #expect(IPhoneControlEntry(hub: HubModules(hello: ["modules", "module.phone-extra", "module.voice"])) == .offered)
        // Off.
        #expect(IPhoneControlEntry(hub: HubModules(hello: ["modules"])) == .moduleOff)
        #expect(IPhoneControlEntry(hub: HubModules(hello: ["modules", "module.voice", "module.mail"])) == .moduleOff)
        #expect(IPhoneControlEntry(hub: HubModules(stored: ["module.voice"])) == .moduleOff, "the remembered answer, before this launch's hello")
        #expect(IPhoneControlEntry.offered.isOffered && !IPhoneControlEntry.moduleOff.isOffered)
        #expect(PhoneExtraModule.descriptor.id == "phone-extra" && PhoneExtraModule.descriptor.feature == "module.phone-extra")
    }

    private static var root: URL {
        URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
    }

    /// The entry in Settings › Connectors › This iPhone and the setup's page both ask the entry; the phone data switches
    /// beside it do not.
    @Test func theSetupsEntryAndPageAreGated() throws {
        let text = try String(contentsOf: Self.root.appendingPathComponent("Persona/Views/Settings/SettingsView.swift"), encoding: .utf8)
        #expect(text.contains("if PhoneExtraModule.controlEntry.isOffered { IPhoneSetupEntry() }"))
        #expect(text.contains("IPhoneSetupGate { IPhoneSetupView() }"))
        #expect(!text.contains("            IPhoneSetupEntry()\n"), "no ungated entry left")
    }

    /// One place reads the module's flag: everything else takes `IPhoneControlEntry`.
    @Test func onlyPhoneExtraModuleNamesTheFlag() throws {
        var offenders: [String] = []
        for dir in ["Persona", "Shared"] {
            let files = FileManager.default.enumerator(at: Self.root.appendingPathComponent(dir), includingPropertiesForKeys: nil)
            while let url = files?.nextObject() as? URL {
                guard url.pathExtension == "swift", url.lastPathComponent != "PhoneExtraModule.swift" else { continue }
                let text = try String(contentsOf: url, encoding: .utf8)
                if text.contains("PhoneExtraModule.descriptor") || text.contains("\"module.phone-extra\"") { offenders.append(url.lastPathComponent) }
            }
        }
        #expect(offenders.isEmpty)
    }
}
