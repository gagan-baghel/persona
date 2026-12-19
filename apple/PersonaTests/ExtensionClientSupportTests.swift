import Foundation
import Testing
@testable import Persona
import PersonaWire

@MainActor
struct ExtensionClientSupportTests {
    // MARK: - Model Decoding

    @Test func catalogItemDecodesClientsWhenPresentEmptyOmittedOrUnknown() throws {
        let json = #"""
        {
          "markets": [],
          "extensions": [
            {"market": "official", "id": "web-only", "name": "Web Calendar", "version": "1.0.0", "clients": ["web"]},
            {"market": "official", "id": "empty-clients", "name": "Empty", "version": "1.0.0", "clients": []},
            {"market": "official", "id": "undeclared", "name": "Classic Notes", "version": "1.0.0"},
            {"market": "official", "id": "mixed-unknown", "name": "Mixed", "version": "1.0.0", "clients": ["web", "", "future-os", "ios"]}
          ]
        }
        """#
        let catalog = try JSON.decoder.decode(ExtensionCatalog.self, from: Data(json.utf8))
        let byID = Dictionary(uniqueKeysWithValues: catalog.plugins.map { ($0.pluginID, $0) })

        let webOnly = try #require(byID["web-only"])
        #expect(webOnly.clients == ["web"])
        // Unsupported client platforms still keep install actions available.
        #expect(ExtensionMarketText.step(webOnly) == .install)

        #expect(byID["empty-clients"]?.clients == [])
        #expect(byID["undeclared"]?.clients == nil)
        #expect(byID["mixed-unknown"]?.clients == ["web", "", "future-os", "ios"])
    }

    @Test func previewManifestDecodesOptionalClients() throws {
        let withClients = #"""
        {
          "preview_id": "pv-1",
          "manifest": {"id": "example-web", "name": "Web Tool", "version": "2.0.0", "clients": ["web", "android"]},
          "permissions": [],
          "permissions_digest": "sha256:abc"
        }
        """#
        let preview = try JSON.decoder.decode(ExtensionPreview.self, from: Data(withClients.utf8))
        #expect(preview.manifest.clients == ["web", "android"])

        let withoutClients = #"""
        {
          "preview_id": "pv-2",
          "manifest": {"id": "example-all", "name": "Classic", "version": "1.0.0"},
          "permissions": [],
          "permissions_digest": "sha256:def"
        }
        """#
        let legacy = try JSON.decoder.decode(ExtensionPreview.self, from: Data(withoutClients.utf8))
        #expect(legacy.manifest.clients == nil)
    }

    @Test func installedExtensionAndDetailDecodeOptionalClients() throws {
        let listJSON = #"""
        {
          "extensions": [
            {"id": "android-ext", "name": "Android Ext", "kind": "ui", "status": "running", "clients": ["android"]},
            {"id": "classic-ext", "name": "Classic Ext", "kind": "ui", "status": "running"}
          ],
          "can_install": true,
          "markets": true
        }
        """#
        let list = try JSON.decoder.decode(HubExtensionList.self, from: Data(listJSON.utf8))
        let byID = Dictionary(uniqueKeysWithValues: list.plugins.map { ($0.id, $0) })
        #expect(byID["android-ext"]?.clients == ["android"])
        #expect(byID["classic-ext"]?.clients == nil)

        let detailJSON = #"""
        {
          "id": "multi-ext",
          "name": "Multi",
          "kind": "ui",
          "status": "running",
          "clients": ["web", "ios", "mac"],
          "permissions": []
        }
        """#
        let detail = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(detailJSON.utf8))
        #expect(detail.plugin.clients == ["web", "ios", "mac"])
    }

    // MARK: - Canonical Ordering & Normalization

    @Test func canonicalOrderingFollowsExtensionPlatformAllAndOmitsUnknownOrEmpty() {
        #expect(ExtensionPlatform.all == ["ios", "mac", "android", "web"])

        let ordered = ExtensionClientSupportPresentation.canonicalPlatforms([
            "web", "", "  ", "unknown", "android", "MAC", "ios", "web", " ios "
        ])
        #expect(ordered == [ExtensionPlatform.ios, ExtensionPlatform.mac, ExtensionPlatform.android, ExtensionPlatform.web])

        #expect(ExtensionClientSupportPresentation.canonicalPlatforms(nil).isEmpty)
        #expect(ExtensionClientSupportPresentation.canonicalPlatforms([]).isEmpty)
        #expect(ExtensionClientSupportPresentation.canonicalPlatforms(["", "   ", "future"]).isEmpty)
    }

    // MARK: - Presentation Formatting & Support Detection

    @Test func undeclaredAndEmptyClientsShowNoBadgeOrNotice() {
        for raw in [nil, [], ["", "   "]] as [[String]?] {
            let presentation = ExtensionClientSupportPresentation(clients: raw, currentPlatform: ExtensionPlatform.ios)
            #expect(presentation.platforms.isEmpty)
            #expect(presentation.isSupported)
            #expect(presentation.badgeText == nil)
            #expect(presentation.unsupportedNotice == nil)
            #expect(!presentation.hasContent)
        }
    }

    @Test func singleKnownPlatformUsesLocalizedOnlyLabel() throws {
        let webName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.web))
        let expectedWebOnly = String(localized: "\(webName) only")
        let expectedNotice = String(localized: "Open the extension’s pages on a supported device. You can still manage it here.")

        let webOnlyOnIOS = ExtensionClientSupportPresentation(clients: ["web"], currentPlatform: ExtensionPlatform.ios)
        #expect(webOnlyOnIOS.platforms == [ExtensionPlatform.web])
        #expect(!webOnlyOnIOS.isSupported)
        #expect(webOnlyOnIOS.badgeText == expectedWebOnly)
        #expect(webOnlyOnIOS.unsupportedNotice == expectedNotice)
        #expect(webOnlyOnIOS.hasContent)

        let iosName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.ios))
        let expectedIOSOnly = String(localized: "\(iosName) only")

        let iosOnlyOnIOS = ExtensionClientSupportPresentation(clients: ["ios"], currentPlatform: ExtensionPlatform.ios)
        #expect(iosOnlyOnIOS.platforms == [ExtensionPlatform.ios])
        #expect(iosOnlyOnIOS.isSupported)
        #expect(iosOnlyOnIOS.badgeText == expectedIOSOnly)
        #expect(iosOnlyOnIOS.unsupportedNotice == nil)
        #expect(iosOnlyOnIOS.hasContent)
    }

    @Test func singleKnownWithUnknownPlatformDoesNotClaimOnly() throws {
        let iosName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.ios))
        let locale = Locale(identifier: "en_US")
        let presentation = ExtensionClientSupportPresentation(
            clients: ["ios", "future_device"],
            currentPlatform: ExtensionPlatform.ios,
            locale: locale
        )
        #expect(presentation.platforms == [ExtensionPlatform.ios])
        #expect(presentation.isSupported)
        #expect(presentation.badgeText == [iosName].formatted(.list(type: .and, width: .narrow).locale(locale)))
        #expect(presentation.badgeText != String(localized: "\(iosName) only"))
        #expect(presentation.unsupportedNotice == nil)
    }

    @Test func multiplePlatformsFormatInCanonicalOrderWithLocaleListFormatting() throws {
        let iosName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.ios))
        let macName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.mac))
        let androidName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.android))
        let webName = try #require(ExtensionClientSupportPresentation.platformName(ExtensionPlatform.web))

        let enLocale = Locale(identifier: "en_US")
        let supported = ExtensionClientSupportPresentation(
            clients: ["web", "ios"],
            currentPlatform: ExtensionPlatform.ios,
            locale: enLocale
        )
        #expect(supported.platforms == [ExtensionPlatform.ios, ExtensionPlatform.web])
        #expect(supported.isSupported)
        #expect(supported.badgeText == [iosName, webName].formatted(.list(type: .and, width: .narrow).locale(enLocale)))
        #expect(supported.unsupportedNotice == nil)

        let unsupported = ExtensionClientSupportPresentation(
            clients: ["web", "android", "mac"],
            currentPlatform: ExtensionPlatform.ios,
            locale: enLocale
        )
        #expect(unsupported.platforms == [ExtensionPlatform.mac, ExtensionPlatform.android, ExtensionPlatform.web])
        #expect(!unsupported.isSupported)
        #expect(unsupported.badgeText == [macName, androidName, webName].formatted(.list(type: .and, width: .narrow).locale(enLocale)))
        #expect(unsupported.unsupportedNotice == String(localized: "Open the extension’s pages on a supported device. You can still manage it here."))

        // Same declaration is supported when evaluated on macOS.
        let onMac = ExtensionClientSupportPresentation(
            clients: ["web", "android", "mac"],
            currentPlatform: ExtensionPlatform.mac,
            locale: enLocale
        )
        #expect(onMac.isSupported)
        #expect(onMac.unsupportedNotice == nil)
    }

    @Test func unknownOnlyPlatformHidesBadgeAndShowsUnsupportedNotice() {
        let presentation = ExtensionClientSupportPresentation(
            clients: ["future_os"],
            currentPlatform: ExtensionPlatform.ios
        )
        #expect(presentation.platforms.isEmpty)
        #expect(!presentation.isSupported)
        #expect(presentation.badgeText == nil)
        #expect(presentation.unsupportedNotice == String(localized: "Open the extension’s pages on a supported device. You can still manage it here."))
        #expect(presentation.hasContent)
    }
}
