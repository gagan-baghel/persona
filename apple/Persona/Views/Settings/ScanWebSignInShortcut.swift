import SwiftUI

/// The Settings-root shortcut to the browser sign-in QR scanner (#26595): one row that presents the same
/// `BrowserLoginSheet` the Devices page presents under Settings › Advanced › Devices & Pairing › Devices (#10293),
/// lifted to the top of Settings so the owner scans the web sign-in code in one tap. The row uses the root's
/// standard `SettingsRow` style and the same scan icon as the Devices entry; the Devices entry itself stays.
struct ScanWebSignInRow: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            SettingsRow(title: String(localized: "Scan to sign in on the web"),
                        symbol: Theme.Icon.scanCode, tint: Theme.accent)
        }
        .modifier(SettingsButtonLook())
        .accessibilityIdentifier("settings.scanWebSignIn")
    }
}

/// The shortcut as a Settings section: the row plus the scanner sheet it presents. Both Settings roots (the default
/// legacy list and the iOS Settings V2 home) use this one view, so the entry, its gate and its presentation cannot
/// drift between the two homes.
struct ScanWebSignInSection: View {
    @Environment(AppModel.self) private var model
    @State private var showing = false

    /// Same availability rule as the Devices page entry (shared `BrowserLoginEntry`). Reading `hubFeatures` in a
    /// computed property (rather than inline in the ViewBuilder condition) keeps the expression cheap for the
    /// type checker on the large AppModel type (Xcode 27 type-check warning, #26595 review nit).
    private var isAvailable: Bool {
        BrowserLoginEntry.isAvailable(features: model.hubFeatures)
    }

    var body: some View {
        if isAvailable {
            Section {
                ScanWebSignInRow { showing = true }
                    .bareListRow()
            }
            .sheet(isPresented: $showing) { BrowserLoginSheet() }
            #if DEBUG
            .task {
                // `-openScanWebSignIn YES`: open the sheet directly for screenshots. The Settings tab is still
                // opening on launch, so wait a beat — the same delay the Devices page uses for its sample sheet.
                guard UserDefaults.standard.bool(forKey: "openScanWebSignIn") else { return }
                try? await Task.sleep(for: .seconds(1))
                showing = true
            }
            #endif
        }
    }
}

/// Visibility of the browser sign-in scanner entry (the root shortcut and the Devices row share it): the hub matches
/// the two-digit number (`browser_qr_match`, #10293), so only a hub that supports browser QR approval offers it.
/// The feature set is read at the View call site (where the large AppModel type checks cheaply) and passed in.
/// DEBUG UI runs and screenshots force it with `-showBrowserLoginSample`, keeping simulator evidence reachable
/// without a current hub feature — the same override the Devices row used before the shortcut existed.
enum BrowserLoginEntry {
    @MainActor static func isAvailable(features: Set<String>) -> Bool {
        #if DEBUG
        if UserDefaults.standard.string(forKey: "showBrowserLoginSample") != nil { return true }
        #endif
        return features.contains(APIClient.browserQRMatchFeature)
    }
}
