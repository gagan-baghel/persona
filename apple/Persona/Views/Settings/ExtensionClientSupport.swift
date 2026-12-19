import Foundation
import SwiftUI
import PersonaWire

/// Presentation state for an extension's declared client platforms (`manifest.clients`).
/// Undeclared (`nil` or empty) extensions support every client and show neither badge nor notice.
nonisolated struct ExtensionClientSupportPresentation: Equatable, Hashable, Sendable {
    /// Known declared platforms in canonical `ExtensionPlatform.all` order (`ios`, `mac`, `android`, `web`).
    let platforms: [String]
    /// Whether the current client platform is supported by the declaration (always `true` when undeclared).
    let isSupported: Bool
    /// Localized badge text (`"<Platform> only"` when a single known platform is declared, or a locale-formatted list).
    let badgeText: String?
    /// Localized guidance shown in detail views when the extension declares platforms that exclude the current client.
    let unsupportedNotice: String?

    var hasContent: Bool { badgeText != nil || unsupportedNotice != nil }

    init(
        clients: [String]?,
        currentPlatform: String = Self.currentPlatform,
        locale: Locale? = nil
    ) {
        let declared = Self.normalizeDeclared(clients)
        guard !declared.isEmpty else {
            self.platforms = []
            self.isSupported = true
            self.badgeText = nil
            self.unsupportedNotice = nil
            return
        }

        let canonical = ExtensionPlatform.all.filter { declared.contains($0) }
        let names = canonical.compactMap(Self.platformName)
        let normalizedCurrent = currentPlatform.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let supported = declared.contains(normalizedCurrent)

        self.platforms = canonical
        self.isSupported = supported
        if names.count == 1 && declared.count == 1 {
            let platform = names[0]
            self.badgeText = String(localized: "\(platform) only")
        } else if !names.isEmpty {
            if let locale {
                self.badgeText = names.formatted(.list(type: .and, width: .narrow).locale(locale))
            } else {
                self.badgeText = names.formatted(.list(type: .and, width: .narrow))
            }
        } else {
            self.badgeText = nil
        }
        self.unsupportedNotice = supported
            ? nil
            : String(localized: "Open the extension’s pages on a supported device. You can still manage it here.")
    }

    /// Current client platform: `ExtensionUIContext.platform`.
    static var currentPlatform: String {
        ExtensionUIContext.platform
    }

    /// Canonical known platforms in `ExtensionPlatform.all` order, omitting unknown and empty entries.
    static func canonicalPlatforms(_ clients: [String]?) -> [String] {
        let declared = normalizeDeclared(clients)
        guard !declared.isEmpty else { return [] }
        return ExtensionPlatform.all.filter { declared.contains($0) }
    }

    /// Localized display name for a canonical `ExtensionPlatform` identifier.
    static func platformName(_ platform: String) -> String? {
        switch platform {
        case ExtensionPlatform.ios:
            String(localized: "iPhone and iPad")
        case ExtensionPlatform.mac:
            String(localized: "Mac")
        case ExtensionPlatform.android:
            String(localized: "Android")
        case ExtensionPlatform.web:
            String(localized: "Web")
        default:
            nil
        }
    }

    private static func normalizeDeclared(_ clients: [String]?) -> Set<String> {
        guard let clients else { return [] }
        var out = Set<String>()
        out.reserveCapacity(clients.count)
        for raw in clients {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if !trimmed.isEmpty {
                out.insert(trimmed)
            }
        }
        return out
    }
}

/// Reusable badge and unsupported-device note for an extension's declared client platforms.
/// Matches `web/src/views/settings/ExtensionClientSupport.tsx`.
struct ExtensionClientSupportView: View {
    let presentation: ExtensionClientSupportPresentation
    var compact = false

    init(clients: [String]?, compact: Bool = false, currentPlatform: String = ExtensionClientSupportPresentation.currentPlatform) {
        self.presentation = ExtensionClientSupportPresentation(clients: clients, currentPlatform: currentPlatform)
        self.compact = compact
    }

    init(presentation: ExtensionClientSupportPresentation, compact: Bool = false) {
        self.presentation = presentation
        self.compact = compact
    }

    var body: some View {
        if compact {
            if let badge = presentation.badgeText {
                Chip(text: badge, look: .neutral, shrinks: true)
                    .accessibilityIdentifier("extension-client-support-badge")
            }
        } else if presentation.hasContent {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                if let badge = presentation.badgeText {
                    Chip(text: badge, look: .neutral, shrinks: true)
                        .accessibilityIdentifier("extension-client-support-badge")
                }
                if let notice = presentation.unsupportedNotice {
                    Text(notice)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("extension-client-support-notice")
                }
            }
        }
    }
}
