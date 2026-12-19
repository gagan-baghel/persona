import Foundation
import Security
import Testing
@testable import Persona

/// The live screen's sign-in kept on this device. The app draws the live screen itself and never opens the hub's /screen
/// page; no address carries this device's token.
struct ScreenViewerTests {
    /// The Mac's Screen Sharing sign-in, kept on this device (#1322): by machine, readable only while it is unlocked,
    /// never synced; forgotten for good.
    @Test func theSignInStaysOnThisDevice() throws {
        let ref = MachineRef(group: "", id: "unit-test-mac")
        ScreenCredentials.forget(ref)
        #expect(ScreenCredentials.load(ref) == nil)
        #expect(ScreenCredentials.save(.init(account: "me", password: "p+w/ord"), for: ref))
        #expect(ScreenCredentials.load(ref) == .init(account: "me", password: "p+w/ord"))
        #expect(ScreenCredentials.load(MachineRef(group: "other", id: "unit-test-mac")) == nil, "another hub's Mac is another")

        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: ScreenCredentials.service,
                                kSecAttrAccount as String: ScreenCredentials.key(ref), kSecReturnAttributes as String: true,
                                kSecMatchLimit as String: kSecMatchLimitOne]
        var out: AnyObject?
        #expect(SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess)
        let attributes = try #require(out as? [String: Any])
        #expect(attributes[kSecAttrAccessible as String] as? String == kSecAttrAccessibleWhenUnlockedThisDeviceOnly as String)
        #expect((attributes[kSecAttrSynchronizable as String] as? Bool ?? false) == false)

        // One-Tap Unlock is this device's, per Mac, and only with the sign-in kept (#1507 a-2).
        ScreenUnlock.set(true, for: ref)
        #expect(ScreenUnlock.isOn(ref) && !ScreenUnlock.isOn(MachineRef(group: "", id: "another-mac")))
        ScreenUnlock.set(false, for: ref)
        #expect(!ScreenUnlock.isOn(ref))
        ScreenUnlock.set(true, for: ref)

        #expect(!ScreenCredentials.save(.init(account: "me", password: ""), for: ref), "nothing to keep")
        ScreenCredentials.forget(ref)
        #expect(ScreenCredentials.load(ref) == nil)
        #expect(!ScreenUnlock.isOn(ref), "nothing kept: nothing to type")
        ScreenUnlock.set(false, for: ref)
    }
}
