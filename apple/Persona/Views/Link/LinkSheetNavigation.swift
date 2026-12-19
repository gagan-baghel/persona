import Foundation
import WebKit

nonisolated enum LinkSheetNavigation {
    /// A refused scheme stays with WebKit and is ineligible for app handoff.
    enum LinkKind: Equatable {
        case page, app, refused
    }

    enum AppHandoff: Equatable {
        case ignore, open, confirm
    }

    static func kind(for url: URL) -> LinkKind {
        kind(forScheme: url.scheme)
    }

    static func kind(forScheme scheme: String?) -> LinkKind {
        guard let scheme, scheme.wholeMatch(of: /[A-Za-z][A-Za-z0-9+.-]*/) != nil,
              !HubNaming.accepts(scheme: scheme) else { return .refused }
        switch scheme.lowercased() {
        case "http", "https": return .page
        case "file", "javascript", "data", "about", "blob", "vbscript": return .refused
        default: return .app
        }
    }

    static func defaultPolicy(canHandleScheme: Bool, shouldPerformDownload: Bool) -> WKNavigationActionPolicy {
        if shouldPerformDownload { return .download }
        return canHandleScheme ? .allow : .cancel
    }

    static func appHandoff(isPresented: Bool, isMainFrame: Bool, isLinkActivated: Bool) -> AppHandoff {
        guard isPresented else { return .ignore }
        if isLinkActivated { return .open }
        return isMainFrame ? .confirm : .ignore
    }
}
