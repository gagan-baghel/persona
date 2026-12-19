import SwiftUI
import WebKit

/// What the in-app page view opens: a pre-publish preview (`/p/<token>/`) or a live page (`/s/<token>/`), both on the
/// Hub's validated publishing origin.
struct WebPublishingPreviewTarget: Identifiable, Equatable {
    let id = UUID()
    let title: String
    /// The page's own address: the preview link, or a live page's public link. Reloading and sharing use only this.
    let publicURL: URL
    /// A live page's one-time owner sign-in link (#26631), loaded once when the page opens; nil for previews and for
    /// hubs without page sign-in. Never shared, copied or reloaded.
    let claimURL: URL?
    let isLivePage: Bool
    /// Signs a live page (and Safari) in as its owner again; nil for previews and hubs without page sign-in.
    let ownerSignIn: WebPublishingOwnerSignIn?

    static func preview(title: String, url: URL) -> Self {
        Self(title: title, publicURL: url, claimURL: nil, isLivePage: false, ownerSignIn: nil)
    }

    static func live(title: String, publicURL: URL, claimURL: URL?, ownerSignIn: WebPublishingOwnerSignIn?) -> Self {
        Self(title: title, publicURL: publicURL, claimURL: claimURL, isLivePage: true, ownerSignIn: ownerSignIn)
    }

    static func == (lhs: Self, rhs: Self) -> Bool { lhs.id == rhs.id }

    /// What the view loads first.
    var initialURL: URL { claimURL ?? publicURL }

    /// What the share button hands out: a live page's public link only.
    var shareURL: URL? { isLivePage ? publicURL : nil }

    var dataStore: PublishingWebDataStore { isLivePage ? .live : .ephemeral }
}

/// Where an in-app page keeps cookies and browser storage. Live pages share one persistent store with a fixed identity,
/// so the owner's sign-in and the pages' own data survive relaunches; previews get a throwaway store each time.
enum PublishingWebDataStore: Equatable {
    case live
    case ephemeral

    @MainActor func make() -> WKWebsiteDataStore {
        switch self {
        case .live: WKWebsiteDataStore(forIdentifier: WebPublishing.liveWebDataStoreID)
        case .ephemeral: .nonPersistent()
        }
    }

    /// Clears the live pages' store: every cookie (the owner's sign-in among them) and all their browser storage.
    @MainActor static func clearLive() async {
        let store = WKWebsiteDataStore(forIdentifier: WebPublishing.liveWebDataStoreID)
        await store.removeData(ofTypes: WKWebsiteDataStore.allWebsiteDataTypes(), modifiedSince: .distantPast)
    }
}

/// A live page's owner sign-in from the in-app view: a fresh owner session by the page's ID (`returnTo` nil) or for the
/// path the page's own sign-in asked to come back to. Nil when it failed.
typealias WebPublishingOwnerSignIn = @MainActor (_ returnTo: String?) async -> WebPublishing.OwnerLaunch?

/// In-app view of a page on the Hub's configured publishing origin. It never navigates the main frame anywhere else, so
/// page content never reaches Persona's own origin. Previews use a throwaway data store; live pages use the persistent
/// one (`PublishingWebDataStore.live`) and open through the one-time claim link, so the page recognizes the owner.
struct WebPublishingPreviewSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    let target: WebPublishingPreviewTarget
    @State private var loadURL: URL
    @State private var reloadToken = 0
    @State private var isLoading = true
    @State private var loadError: String?

    init(target: WebPublishingPreviewTarget) {
        self.target = target
        _loadURL = State(initialValue: target.initialURL)
    }

    private var ownerSignIn: WebPublishingOwnerSignIn? {
        target.isLivePage ? target.ownerSignIn : nil
    }

    private var originHost: String {
        target.publicURL.host(percentEncoded: false) ?? target.publicURL.absoluteString
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: Theme.Space.flush) {
                isolatedBanner
                Divider()
                ZStack {
                    IsolatedPublishingWebView(
                        url: loadURL,
                        dataStore: target.dataStore,
                        interceptsOwnerSignIn: target.isLivePage && ownerSignIn != nil,
                        reloadToken: reloadToken,
                        isLoading: $isLoading,
                        loadError: $loadError,
                        onOwnerSignIn: signInAgain
                    )
                    if isLoading {
                        ProgressView()
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .background(Theme.pageBackground.opacity(0.6))
                    } else if let loadError {
                        // Blocked or unreachable in the app, a page may still open in the browser (#26812): offer both.
                        EmptyStateView(
                            symbol: Theme.Icon.error,
                            title: String(localized: "Couldn't Load Preview [Web Publishing]"),
                            message: loadError,
                            action: (String(localized: "Try Again [Web Publishing]"), { reload() }),
                            secondaryAction: (externalActionTitle, {
                                Haptics.tap()
                                openInSafari()
                            })
                        )
                        .padding(Theme.Space.l)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(Theme.pageBackground)
                    }
                }
            }
            .background(Theme.pageBackground)
            .navigationTitle(target.title.isEmpty ? String(localized: "Untitled Page [Web Publishing]") : target.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "web-publishing-preview-close") { dismiss() }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button {
                        Haptics.tap()
                        reload()
                    } label: {
                        ToolbarIcon(Theme.Icon.reload)
                    }
                    .tint(.primary)
                    .accessibilityLabel(String(localized: "Refresh [Web Publishing]"))
                    .accessibilityIdentifier("web-publishing-preview-reload")

                    if let shareURL = target.shareURL {
                        ShareLink(item: shareURL) {
                            ThemedIcon(Theme.Icon.share)
                        }
                        .accessibilityLabel(String(localized: "Share Link [Web Publishing]"))
                        .accessibilityIdentifier("web-publishing-preview-share")
                    }

                    Button {
                        Haptics.tap()
                        openInSafari()
                    } label: {
                        ThemedIcon(Theme.Icon.safari)
                    }
                    .accessibilityLabel(externalActionTitle)
                    .accessibilityIdentifier("web-publishing-preview-external")
                }
            }
        }
        .accessibilityIdentifier("web-publishing-preview-sheet")
    }

    private var externalActionTitle: String {
        target.isLivePage && ownerSignIn != nil
            ? String(localized: "Open in Safari as Owner [Web Publishing]")
            : String(localized: "Open in Browser [Web Publishing]")
    }

    /// Reloads the page itself: a claim link works once, so a live page reloads its public link (the sign-in it set
    /// stays in the persistent store).
    private func reload() {
        loadURL = target.publicURL
        reloadToken += 1
    }

    /// The page's own sign-in asked for the owner: answer it with a fresh owner session instead of the web app.
    private func signInAgain(returnTo: String?) {
        guard let ownerSignIn else { return }
        Task {
            if let launch = await ownerSignIn(returnTo) {
                loadURL = launch.claimURL
                reloadToken += 1
            } else {
                Haptics.error()
                isLoading = false
                loadError = String(localized: "Couldn't sign you in to this page. Try again. [Web Publishing]")
            }
        }
    }

    /// Safari gets a fresh claim link of its own for a live page, so it opens as the owner too; otherwise the page itself.
    private func openInSafari() {
        guard target.isLivePage, let ownerSignIn else {
            openURL(target.publicURL)
            return
        }
        Task {
            let launch = await ownerSignIn(nil)
            openURL(launch?.claimURL ?? target.publicURL)
        }
    }

    private var isolatedBanner: some View {
        HStack(spacing: Theme.Space.xs) {
            ThemedIcon(Theme.Icon.protection)
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
            Text(target.isLivePage
                 ? String(localized: "Published on \(originHost) [Web Publishing]")
                 : String(localized: "Isolated preview on \(originHost) [Web Publishing]"))
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Spacer(minLength: Theme.Space.xs)
        }
        .padding(.horizontal, Theme.Space.l)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.Fill.well)
    }
}

/// Pure navigation policy helper so main-frame origin isolation is directly unit-testable without WebKit.
nonisolated enum PublishingWebNavigationGuard {
    /// Allows initial and same-origin navigations on the validated publishing origin only.
    static func allowsMainFrameNavigation(to candidate: URL?, allowedOriginOf initialURL: URL) -> Bool {
        guard let candidate,
              let scheme = candidate.scheme?.lowercased(), scheme == "https" || scheme == "http",
              let initialScheme = initialURL.scheme?.lowercased(), scheme == initialScheme,
              let host = candidate.host(percentEncoded: true)?.lowercased(),
              let initialHost = initialURL.host(percentEncoded: true)?.lowercased(),
              host == initialHost
        else { return false }

        let candidatePort = candidate.port ?? (scheme == "https" ? 443 : 80)
        let initialPort = initialURL.port ?? (initialScheme == "https" ? 443 : 80)
        return candidatePort == initialPort
    }

    /// The page's own document came back as an error (an expired preview link's 404, a proxy's 502): the view says it
    /// could not load and offers the browser, instead of drawing the error page as if it were the preview.
    static func isFailedDocument(statusCode: Int) -> Bool {
        statusCode >= 400
    }
}

private struct IsolatedPublishingWebView: UIViewRepresentable {
    let url: URL
    let dataStore: PublishingWebDataStore
    let interceptsOwnerSignIn: Bool
    let reloadToken: Int
    @Binding var isLoading: Bool
    @Binding var loadError: String?
    let onOwnerSignIn: (String?) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(initialURL: url, interceptsOwnerSignIn: interceptsOwnerSignIn, isLoading: $isLoading,
                    loadError: $loadError, onOwnerSignIn: onOwnerSignIn)
    }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = dataStore.make()
        config.allowsInlineMediaPlayback = true
        let webView = WKWebView(frame: .zero, configuration: config)
        webView.navigationDelegate = context.coordinator
        webView.allowsBackForwardNavigationGestures = false
        context.coordinator.lastReloadToken = reloadToken
        context.coordinator.lastURL = url
        var request = URLRequest(url: url)
        request.cachePolicy = .reloadIgnoringLocalCacheData
        webView.load(request)
        return webView
    }

    func updateUIView(_ webView: WKWebView, context: Context) {
        if context.coordinator.lastURL != url || context.coordinator.lastReloadToken != reloadToken {
            context.coordinator.initialURL = url
            context.coordinator.lastURL = url
            context.coordinator.lastReloadToken = reloadToken
            var request = URLRequest(url: url)
            request.cachePolicy = .reloadIgnoringLocalCacheData
            webView.load(request)
        }
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var initialURL: URL
        var lastURL: URL?
        var lastReloadToken = 0
        let interceptsOwnerSignIn: Bool
        /// The page's sign-in was caught and a claim link is on its way.
        private var signingIn = false
        @Binding var isLoading: Bool
        @Binding var loadError: String?
        let onOwnerSignIn: (String?) -> Void

        init(initialURL: URL, interceptsOwnerSignIn: Bool, isLoading: Binding<Bool>, loadError: Binding<String?>,
             onOwnerSignIn: @escaping (String?) -> Void) {
            self.initialURL = initialURL
            self.interceptsOwnerSignIn = interceptsOwnerSignIn
            self._isLoading = isLoading
            self._loadError = loadError
            self.onOwnerSignIn = onOwnerSignIn
        }

        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction) async -> WKNavigationActionPolicy {
            if navigationAction.targetFrame?.isMainFrame != false {
                if interceptsOwnerSignIn,
                   case .signIn(let returnTo) = WebPublishing.OwnerSignInRequest(navigationAction.request.url, publishingOrigin: initialURL) {
                    signingIn = true
                    onOwnerSignIn(returnTo)
                    return .cancel
                }
                let allowed = PublishingWebNavigationGuard.allowsMainFrameNavigation(
                    to: navigationAction.request.url,
                    allowedOriginOf: initialURL
                )
                return allowed ? .allow : .cancel
            }
            return .allow
        }

        func webView(_ webView: WKWebView, decidePolicyFor navigationResponse: WKNavigationResponse) async -> WKNavigationResponsePolicy {
            if navigationResponse.isForMainFrame, let http = navigationResponse.response as? HTTPURLResponse,
               PublishingWebNavigationGuard.isFailedDocument(statusCode: http.statusCode) {
                // Shown once the error page finishes loading under it (didStartProvisionalNavigation cleared it before).
                loadError = String(localized: "The page didn't load. Try again, or open it in your browser. [Web Publishing]")
            }
            return .allow
        }

        func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
            signingIn = false
            isLoading = true
            loadError = nil
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            isLoading = false
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            if (error as NSError).code == NSURLErrorCancelled || (signingIn && Self.isRefusedHere(error)) { return }
            isLoading = false
            loadError = error.localizedDescription
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            if (error as NSError).code == NSURLErrorCancelled || (signingIn && Self.isRefusedHere(error)) { return }
            isLoading = false
            loadError = error.localizedDescription
        }

        /// A redirect this view refused reports "frame load interrupted"; while it answers the page's sign-in itself that
        /// is no failure, the claim link it loads next replaces it.
        private static func isRefusedHere(_ error: Error) -> Bool {
            let error = error as NSError
            return error.domain == "WebKitErrorDomain" && error.code == 102
        }
    }
}
