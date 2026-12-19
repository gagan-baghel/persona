import SwiftUI
import PersonaWire

// A personal Agent conversation's long-press menu and settings (#23197): what other chats already have, for a session
// from an extension's `agent_sources` (Claude Duet, Gemini, Muse, ChatGPT, Grok Bot through Ensemble…).
//
// - Long press on a message: Copy, Forward… (the chats' Forward To, `ForwardSheet`, carrying who wrote it, the
//   conversation and the time), Share.
// - Conversation Settings at the top right: pin (the list prefs the Agents page and the Messages shelf share), the
//   service, account and model, the source extension's own account page (its assistant control, default model,
//   Inbox switch), Open in Browser (the web's `/a/<id>`), Remove from List.
// What a source cannot do yet (mark unread, mute one conversation, switch a conversation's model) is not offered.

/// The words and addresses, kept apart from the views to test (on the main actor, as `ConnectDeviceText` it reads).
enum PersonalAgentConversation {
    /// The extension page that holds an account's settings, by convention the `accounts` UI (Ensemble's).
    static let accountsUI = "accounts"

    /// The account page's state: Ensemble's `pageState` for one account (`{"p":"account","a":<accountId>}`).
    static func accountState(_ accountID: String) -> String {
        let state = ["p": "account", "a": accountID]
        guard let data = try? JSONEncoder.sorted.encode(state), let text = String(data: data, encoding: .utf8) else { return "" }
        return text
    }

    /// The conversation's id as it goes in a path: every character but the unreserved ones escaped, as the hub's
    /// routes and the web's `encodeURIComponent` read it back (keys hold "/" and ":").
    static func escaped(_ id: String) -> String {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        return id.addingPercentEncoding(withAllowedCharacters: allowed) ?? id
    }

    /// The conversation in Persona's web (`/a/<id>`, web/src/lib/router.ts) at the hub's address; nil when the hub's
    /// address is not a web address.
    static func webURL(hub: URL, id: String) -> URL? {
        ConnectDeviceText.webBase(hub).flatMap { URL(string: $0 + "a/" + escaped(id)) }
    }

    /// What a forward names as the original: the conversation, not an Agent's session (a tap on the sent card shows
    /// the whole text, as for a chat this app does not have).
    static func link(_ id: String) -> String { "persona://agents/" + escaped(id) }

    /// The forward's source for `message` of `session`: the user's own message is "Me", a reply is the service's (the
    /// conversation's title says which one).
    static func source(_ message: PersonalAgentMessage, in session: PersonalAgentSession, group: String) -> ForwardMessage.Source {
        let mine = message.role == "user"
        let time = message.createTimeMs.map { Date(timeIntervalSince1970: Double($0) / 1000) }
        return ForwardMessage.Source(key: SessionKey(group: group, machineID: "agents", sessionID: session.id), item: message.id,
                                     role: mine ? .user : .other, author: PersonalAgentArrange.providerLabel(session.provider),
                                     chat: session.title.isEmpty ? session.sessionKey : session.title, time: time,
                                     link: link(session.id))
    }

    /// The account the conversation is in, as its source lists it.
    static func account(of session: PersonalAgentSession, in sources: [PersonalAgentSourceStatus]) -> PersonalAgentAccount? {
        guard let id = session.accountId, !id.isEmpty else { return nil }
        return sources.first { $0.source == session.source }?.accounts?.first { $0.accountId == id }
    }

    /// The extension that contributes the conversation's source, when the hub names it.
    static func extensionID(of session: PersonalAgentSession, in sources: [PersonalAgentSourceStatus]) -> String? {
        sources.first { $0.source == session.source }?.extension.flatMap { $0.isEmpty ? nil : $0 }
    }
}

private extension JSONEncoder {
    nonisolated static var sorted: JSONEncoder {
        let e = JSONEncoder()
        e.outputFormatting = [.sortedKeys]
        return e
    }
}

/// A message's long-press menu: Copy, Forward…, Share. Nil `forward`: where forwarding is not offered (not an iPhone).
struct PersonalAgentMessageMenu: View {
    let text: String
    var forward: (() -> Void)?

    var body: some View {
        Button {
            UIPasteboard.general.string = text
            Haptics.success()
        } label: { Label("Copy", systemImage: Theme.Icon.copy) }
            .accessibilityIdentifier("personalAgent.message.copy")
        if let forward {
            Button(action: forward) { Label("Forward [Message Menu]", systemImage: Theme.Icon.forwardMessage) }
                .accessibilityIdentifier("personalAgent.message.forward")
        }
        ShareLink(item: text) { Label("Share", systemImage: Theme.Icon.share) }
    }
}

/// Conversation Settings: the sheet the top right's button opens.
struct PersonalAgentSettingsSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    let session: PersonalAgentSession
    /// Removed from the list: the conversation page goes too.
    var removed: () -> Void
    @State private var sources: [PersonalAgentSourceStatus] = []
    /// The source extension's account page, when it has one.
    @State private var accountsPage: (plugin: String, title: String)?
    @State private var removing = false
    private var store: PersonalAgentPrefsStore { .shared }

    private var account: PersonalAgentAccount? { PersonalAgentConversation.account(of: session, in: sources) }
    private var webURL: URL? { model.api.flatMap { PersonalAgentConversation.webURL(hub: $0.config.url, id: session.id) } }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack(spacing: Theme.Space.m) {
                        PersonalAgentAvatar(session: session, size: Theme.Size.avatar, showsCharge: true)
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(session.title.isEmpty ? session.sessionKey : session.title).font(Theme.Font.heading).lineLimit(2)
                            Text(PersonalAgentArrange.providerLabel(session.provider)).font(Theme.Font.label).foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }
                    Toggle(isOn: Binding(get: { store.prefs.isPinned(session.id) }, set: { _ in togglePin() })) {
                        Label(String(localized: "personalAgent.settings.pin", defaultValue: "Pin",
                                     comment: "Personal Agent conversation settings: keep this conversation at the top of the lists"),
                              systemImage: Theme.Icon.pin)
                    }
                    .accessibilityIdentifier("personalAgent.settings.pin")
                }
                Section {
                    LabeledContent("Service", value: PersonalAgentArrange.providerLabel(session.provider))
                    if let name = account?.displayName, !name.isEmpty {
                        LabeledContent(String(localized: "personalAgent.settings.account", defaultValue: "Account",
                                              comment: "Personal Agent conversation settings: the account the conversation is in"),
                                       value: name)
                    }
                    if let m = session.model, !m.isEmpty {
                        LabeledContent(String(localized: "personalAgent.settings.model", defaultValue: "Model",
                                              comment: "Personal Agent conversation settings: the model the conversation last used"),
                                       value: m)
                    }
                    if let page = accountsPage, let id = session.accountId {
                        NavigationLink {
                            ExtensionPageView(plugin: page.plugin, ui: PersonalAgentConversation.accountsUI, title: page.title,
                                              state: PersonalAgentConversation.accountState(id))
                        } label: {
                            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                                Text(String(localized: "personalAgent.settings.accountSettings", defaultValue: "Account Settings",
                                            comment: "Personal Agent conversation settings: opens the account's page in its extension"))
                                    .lineLimit(1)
                                Text(String(localized: "personalAgent.settings.accountSettingsDetail",
                                            defaultValue: "Assistant control, default model, Inbox",
                                            comment: "Personal Agent conversation settings: what the account page holds"))
                                    .font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                            }
                        }
                        .accessibilityIdentifier("personalAgent.settings.account")
                    }
                } footer: {
                    if let problem = account?.lastError, !problem.isEmpty { Text(problem) }
                }
                if let webURL {
                    Section {
                        Button { openURL(webURL) } label: { Label("Open in Browser", systemImage: Theme.Icon.openExternal).lineLimit(1) }
                            .accessibilityIdentifier("personalAgent.settings.web")
                    }
                }
                Section {
                    Button(role: .destructive) { remove() } label: { Label("Remove from List", systemImage: Theme.Icon.hide).lineLimit(1) }
                        .disabled(removing)
                        .accessibilityIdentifier("personalAgent.settings.remove")
                } footer: {
                    Text(String(localized: "personalAgent.settings.removeFooter",
                                defaultValue: "Only Persona's lists drop it; it comes back when it gets a new message.",
                                comment: "Personal Agent conversation settings: what Remove from List does"))
                }
            }
            .themedGroupedPage()
            .navigationTitle(String(localized: "personalAgent.settings.title", defaultValue: "Conversation Settings",
                                    comment: "Personal Agent conversation: the settings sheet's title"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose(id: "personalAgent.settings.close") { dismiss() } }
        }
        .task { await load() }
        .accessibilityIdentifier("personalAgent.settings")
    }

    private func togglePin() {
        store.update(model.api, { $0.togglePin(session.id) }) { message in
            model.toast = Toast(String(localized: "Couldn't save: \(message)"), style: .error)
        }
    }

    /// The account and the extension's account page, read as the sheet opens; nothing shows for what fails.
    private func load() async {
        guard let api = model.api else { return }
        guard let list = try? await api.personalAgentSources() else { return }
        sources = list
        guard let ext = PersonalAgentConversation.extensionID(of: session, in: list), session.accountId?.isEmpty == false,
              let places = try? await api.pluginUI(placement: nil),
              let page = places.first(where: { $0.owner == ext && $0.id == PersonalAgentConversation.accountsUI && $0.isExtensionPage })
        else { return }
        accountsPage = (ext, page.title)
    }

    private func remove() {
        guard let api = model.api else { return }
        removing = true
        let title = session.title.isEmpty ? session.sessionKey : session.title
        Task {
            do {
                try await api.hidePersonalAgent(session.id)
                model.toast = Toast(String(localized: "Removed “\(title)”. It comes back when it gets a new message."), style: .success)
                removed()
                dismiss()
            } catch {
                removing = false
                model.toast = Toast(String(localized: "Couldn't remove from the list: \(error.localizedDescription)"), style: .error)
            }
        }
    }
}
