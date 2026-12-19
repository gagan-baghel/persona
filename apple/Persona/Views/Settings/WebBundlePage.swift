#if os(iOS)
import BeautifulUI
import SwiftUI
import WebKit

/// Trusted controls stay outside the guest's bounds, including during consent.
struct WebBundlePage<Standard: View>: View {
    let client: WebBundleClient
    let socket: LiveConnection?
    let title: String
    @ViewBuilder let standard: (String) -> Standard
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.colorScheme) private var scheme
    @Environment(AppModel.self) private var app
    @State private var session: WebBundleSession?
    @State private var revoking = false

    var body: some View {
        // The system biometric prompt can temporarily make this scene inactive.
        if scenePhase != .background {
            destination
                .onTabVisibility(appear: start, disappear: stop)
                .onChange(of: scheme) { _, new in session?.syncTheme(.current(for: new)) }
                .onChange(of: app.look) { _, _ in session?.syncTheme(.current(for: scheme)) }
        }
    }

    @ViewBuilder private var destination: some View {
        if let session, case .standard(let id) = session.phase {
            standard(id)
        } else {
            VStack(spacing: Theme.Space.flush) {
                if let session {
                    header(session)
                    Divider()
                    if let failure = session.verificationError {
                        Text(verbatim: failure.message)
                            .font(Theme.Font.body).foregroundStyle(Theme.danger)
                            .padding(Theme.Space.s)
                            .accessibilityIdentifier("web-bundle-verification-error")
                    }
                    content(session)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .clipped()
                } else {
                    ProgressView()
                }
            }
            .themedPage()
            .detailTitle(title)
            .navigationBarTitleDisplayMode(.inline)
        }
    }

    private func stop() {
        revoking = false
        session?.close()
    }

    private func start() {
        if let session, case .standard = session.phase { return }
        let page = WebBundleSession(client: client, theme: .current(for: scheme), socket: socket)
        session = page
        page.open()
    }

    private func header(_ page: WebBundleSession) -> some View {
        HStack(spacing: Theme.Space.s) {
            Group {
                if let status = page.status {
                    WebBundleSource(status: status)
                } else {
                    Text(verbatim: client.route.owner).font(Theme.Font.labelStrong).lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: Theme.Space.s) {
                if client.route.fallback != nil {
                    Button { page.standardView() } label: {
                        Text("Standard view").lineLimit(2).minimumScaleFactor(0.75)
                    }
                    .themedButton()
                    .accessibilityIdentifier("web-bundle-standard")
                }
                if page.phase == .running {
                    Menu {
                        Button("Revoke access", role: .destructive) { revoking = true }
                    } label: {
                        ThemedIcon(Theme.Icon.moreMenu).tapTargetFrame(alignment: .trailing)
                    }
                    .accessibilityLabel("Page options")
                    .alert("Revoke access to this page?", isPresented: $revoking) {
                        Button("Revoke access", role: .destructive) { page.open(.revoke) }
                        Button("Cancel", role: .cancel) {}
                    }
                }
            }
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
    }

    @ViewBuilder private func content(_ page: WebBundleSession) -> some View {
        switch page.phase {
        case .loading: ProgressView()
        case .consent:
            if let status = page.status {
                WebBundleConsent(status: status) { page.open(.authorize) }
            }
        case .running:
            if let web = page.web {
                WebBundleSurface(web: web)
                    .id(ObjectIdentifier(web))
                    .overlay { if page.rendering { ProgressView() } }
                    .alert("Allow this action?", isPresented: Binding(get: { page.confirmation != nil }, set: { _ in }),
                           presenting: page.confirmation) { prompt in
                        Button(role: prompt.destructive ? .destructive : nil) {
                            page.answer(prompt, allow: true)
                        } label: { Text("Confirm").lineLimit(1) }
                        .accessibilityIdentifier("web-bundle-confirm")
                        Button("Cancel", role: .cancel) { page.answer(prompt, allow: false) }
                            .accessibilityIdentifier("web-bundle-cancel")
                    } message: { prompt in
                        Text("\(client.route.owner) wants to run “\(prompt.name)”.")
                    }
            }
        case .failed:
            EmptyStateView(symbol: Theme.Icon.error, title: String(localized: "Couldn't Load This Page"),
                           message: String(localized: "Check your connection and page access, then try again."),
                           action: (String(localized: "Retry [Components b8784c]"), { page.open() }))
        case .standard: EmptyView()
        }
    }
}

private struct WebBundleSource: View {
    let status: WebBundleStatus

    private var source: String {
        switch status.provenance {
        case .official: String(localized: "Official · Signed")
        case .thirdParty: String(localized: "Third party · Signed")
        case .unsigned: String(localized: "Unsigned")
        }
    }

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            ThemedIcon(status.provenance == .unsigned ? Theme.Icon.error : Theme.Icon.privacy)
                .foregroundStyle(status.provenance == .unsigned ? Theme.caution : Theme.positive)
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(source).font(Theme.Font.labelStrong)
                Text(verbatim: status.provenance == .unsigned ? status.identity.extensionId : status.publisher)
                    .font(Theme.Font.caption).foregroundStyle(.secondary)
            }
            .lineLimit(2)
            .minimumScaleFactor(0.8)
        }
        .accessibilityElement(children: .combine)
    }
}

private struct WebBundleConsent: View {
    let status: WebBundleStatus
    let allow: () -> Void

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Theme.Space.l) {
                Text("Allow this extension page?").font(Theme.Font.title)
                Text(verbatim: status.identity.extensionId).font(Theme.Font.bodyStrong)
                if status.tier == .static {
                    Text("This page runs offline and can’t access extension data.")
                } else {
                    Text("Review what this page can read and do before you allow access.")
                    if let queries = status.allowedQueries, !queries.isEmpty {
                        Text("Can read").font(Theme.Font.heading)
                        ForEach(queries, id: \.self) { name in Text(verbatim: name) }
                    }
                    if let actions = status.actionContract, !actions.allowed.isEmpty {
                        Text("Can perform").font(Theme.Font.heading)
                        ForEach(actions.allowed, id: \.self) { name in
                            let verification = actions.verification(for: name)
                            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                                Text(verbatim: name)
                                Group {
                                    switch verification {
                                    case .biometric:
                                        Text("Requires Face ID or Touch ID")
                                    case .biometricOrConfirm:
                                        Text("Face ID or Touch ID, otherwise confirm")
                                    default: EmptyView()
                                    }
                                    if actions.destructive.contains(name) {
                                        Text("Destructive · Asks first").foregroundStyle(Theme.danger)
                                    } else if actions.confirm.contains(name), verification == nil {
                                        Text("Asks first")
                                    }
                                }
                                .font(Theme.Font.caption)
                            }
                            .accessibilityElement(children: .combine)
                        }
                    }
                }
                Button(action: allow) {
                    Text("Allow access").lineLimit(1).frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .accessibilityIdentifier("web-bundle-allow")
            }
            .font(Theme.Font.body)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Theme.Space.l)
            .surface(in: .rect(cornerRadius: Theme.Radius.card))
            .padding(Theme.Space.page)
        }
    }
}

private struct WebBundleSurface: UIViewRepresentable {
    let web: WKWebView
    func makeUIView(context: Context) -> WKWebView { web }
    func updateUIView(_ uiView: WKWebView, context: Context) {}
}
#endif
