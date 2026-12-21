import WebKit

/// Only the network policy and ephemeral configuration are shared. Each kind
/// of document owns its navigation delegate, message handlers and scripts.
@MainActor enum OfflineHTMLSandbox {
    case card, bundle
    static let scheme = "persona-sealed"
    private static var compiled: [Self: WKContentRuleList] = [:]

    func rules() async throws -> WKContentRuleList {
        if let rules = Self.compiled[self] { return rules }
        let schemes = self == .card ? ["about", "data", "blob"] : [Self.scheme, "data", "blob"]
        let source = "[" + (
            [#"{"trigger":{"url-filter":".*"},"action":{"type":"block"}}"#] +
            schemes.map { #"{"trigger":{"url-filter":"^\#($0):"},"action":{"type":"ignore-previous-rules"}}"# }
        ).joined(separator: ",") + "]"
        let id = self == .card ? "persona-html-card-sandbox" : "persona-sealed-bundle"
        guard let rules = try await WKContentRuleListStore.default().compileContentRuleList(
            forIdentifier: id, encodedContentRuleList: source) else { throw CocoaError(.featureUnsupported) }
        Self.compiled[self] = rules
        return rules
    }

    static func configuration() -> WKWebViewConfiguration {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = true
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.preferences.isFraudulentWebsiteWarningEnabled = false // no lookup leaves the device
        config.mediaTypesRequiringUserActionForPlayback = .all
        config.dataDetectorTypes = []
        config.allowsPictureInPictureMediaPlayback = false
        config.allowsAirPlayForMediaPlayback = false
        config.allowsInlineMediaPlayback = true
        return config
    }
}
