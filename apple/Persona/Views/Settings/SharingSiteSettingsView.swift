import Foundation
import Observation
import SwiftUI

/// Controller for Settings › Hub › Sharing links (`GET`/`PUT /api/v1/sharing/site`).
@MainActor @Observable
final class SharingSiteSettingsModel {
    enum SavedNotice: Equatable, Sendable {
        case saved
        case reverted
    }

    var site: AgentSharingSite?
    var suggestedPublicOrigin: String?
    var draftOrigin = ""
    var loading = false
    var saving = false
    var olderHub = false
    var errorCode: String?
    var savedNotice: SavedNotice?

    @ObservationIgnored private var transport: (any AgentSharingSiteTransport)?

    /// Trivial initializer for `@State` (P3).
    init() {}

    func configure(transport: any AgentSharingSiteTransport, connectedHubURL: URL? = nil) {
        self.transport = transport
        self.suggestedPublicOrigin = AgentSharingSiteOrigin.publicOrigin(from: connectedHubURL)
    }

    #if DEBUG
    func setDebugSuggestedPublicOrigin(_ raw: String?) {
        suggestedPublicOrigin = AgentSharingSiteOrigin.publicOrigin(from: raw)
    }
    #endif

    var trimmedDraft: String {
        draftOrigin.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var isCustomOrigin: Bool {
        site?.source == .settings && site?.origin.isEmpty == false
    }

    var canSaveDraft: Bool {
        guard !loading, !saving, site?.canEdit == true else { return false }
        let trimmed = trimmedDraft
        guard !trimmed.isEmpty else { return false }
        if isCustomOrigin, trimmed == site?.origin { return false }
        return true
    }

    var canRevertToHubAddress: Bool {
        !loading && !saving && site?.canEdit == true && isCustomOrigin
    }

    func load() async {
        guard let transport, !loading else { return }
        loading = true
        olderHub = false
        errorCode = nil
        savedNotice = nil
        defer { loading = false }

        do {
            let loaded = try await transport.site()
            site = loaded
            syncDraft(from: loaded)
        } catch let error as AgentShareError where Self.isMissingEndpoint(error.code) {
            site = nil
            olderHub = true
        } catch let error as AgentShareError {
            errorCode = error.code
        } catch {
            errorCode = "unavailable"
        }
    }

    func saveDraft() async {
        guard canSaveDraft else { return }
        await save(origin: trimmedDraft)
    }

    func useSuggestedOrigin() async {
        guard let suggested = suggestedPublicOrigin, !saving, !loading, site?.canEdit == true else { return }
        await save(origin: suggested)
    }

    func useHubAddress() async {
        guard canRevertToHubAddress else { return }
        await save(origin: "")
    }

    func save(origin: String) async {
        guard let transport, !saving else { return }
        saving = true
        errorCode = nil
        savedNotice = nil
        defer { saving = false }

        let trimmed = origin.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            let updated = try await transport.setSite(origin: trimmed)
            site = updated
            syncDraft(from: updated)
            savedNotice = trimmed.isEmpty ? .reverted : .saved
        } catch let error as AgentShareError {
            errorCode = error.code
        } catch {
            errorCode = "unavailable"
        }
    }

    private func syncDraft(from loaded: AgentSharingSite) {
        draftOrigin = loaded.source == .settings ? loaded.origin : ""
    }

    private static func isMissingEndpoint(_ code: String) -> Bool {
        code == "route_not_found" || code == "method_not_allowed" || code == "not_implemented" || code == "hub_outdated"
    }
}

/// Settings › Hub › Sharing links: shows the current default sharing address, allows an optional separate address override,
/// explains private-network setups with a one-click "Use this address" shortcut, and reverts to the hub address in one tap.
struct SharingSiteSettingsView: View {
    @Environment(AppModel.self) private var appModel
    @State private var siteModel = SharingSiteSettingsModel()

    var body: some View {
        SettingsForm {
            if siteModel.loading, siteModel.site == nil {
                Section {
                    HStack(spacing: Theme.Space.s) {
                        ProgressView()
                        Text("Loading… [Agent Sharing]")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                    }
                    .accessibilityIdentifier("sharingSite.loading")
                }
            } else if siteModel.olderHub {
                Section {
                    Text("Update Persona on this hub to manage sharing links here. [Sharing Site]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("sharingSite.olderHub")
                }
            } else if let site = siteModel.site {
                currentAddressSection(site)

                if site.canEdit {
                    if site.origin.isEmpty, let suggested = siteModel.suggestedPublicOrigin {
                        quickAddressSection(suggested)
                    }
                    overrideSection(site)
                } else {
                    readOnlySection(site)
                }
            } else if let errorCode = siteModel.errorCode {
                Section {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        Text(AgentSharingGuidance.siteErrorResource(for: errorCode))
                            .font(Theme.Font.secondary)
                            .foregroundStyle(Theme.danger)
                        Button {
                            Task { await siteModel.load() }
                        } label: {
                            Label { Text("Check again [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.retry) }
                        }
                        .themedButton()
                        .accessibilityIdentifier("sharingSite.retry")
                    }
                }
            }
        }
        .themedGroupedPage()
        .detailTitle(String(localized: "Sharing links [Sharing Site]"))
        .task(id: appModel.hub?.id) {
            await configureAndLoad()
        }
        .accessibilityIdentifier("sharingSite.page")
    }

    @ViewBuilder
    private func currentAddressSection(_ site: AgentSharingSite) -> some View {
        Section {
            if !site.origin.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text("Current sharing address [Sharing Site]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    addressRow(site.origin)
                        .accessibilityIdentifier("sharingSite.currentOrigin")

                    if let description = sourceDescription(site.source) {
                        Text(description)
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .accessibilityIdentifier("sharingSite.sourceDescription")
                    }
                }

                if !site.ready {
                    Text(AgentSharingGuidance.siteUnready)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                } else if site.http {
                    Text("This address uses HTTP, so shared links and messages travel without encryption. [Sharing Site]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.caution)
                        .accessibilityIdentifier("sharingSite.httpNote")
                }
            } else if site.privateNetwork == true {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    HStack(spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.info)
                            .foregroundStyle(Theme.caution)
                            .accessibilityHidden(true)
                        Text("Hub uses a private network address [Sharing Site]")
                            .font(Theme.Font.bodyStrong)
                            .foregroundStyle(.primary)
                    }
                    Text("People outside your network won't be able to open shared links until you set a public internet address that reaches this hub. [Sharing Site]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
                .accessibilityIdentifier("sharingSite.privateNetwork")
            } else {
                Text("No sharing address is set yet. [Sharing Site]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityIdentifier("sharingSite.notConfigured")
            }

            if let defaultOrigin = site.defaultOrigin, !defaultOrigin.isEmpty, defaultOrigin != site.origin {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text("Default address [Sharing Site]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    addressRow(defaultOrigin)
                        .accessibilityIdentifier("sharingSite.defaultOrigin")
                }
            }

            if let notice = siteModel.savedNotice {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.successFilled)
                        .foregroundStyle(Theme.positive)
                        .accessibilityHidden(true)
                    Text(notice == .reverted
                         ? String(localized: "Separate sharing address cleared. [Sharing Site]")
                         : String(localized: "Sharing address saved. [Sharing Site]"))
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.positive)
                }
                .accessibilityIdentifier("sharingSite.savedNotice")
            }
        } footer: {
            Text("Shared conversation links open on this address. By default, Persona uses your hub's address. [Sharing Site]")
        }
    }

    private func addressRow(_ origin: String) -> some View {
        HStack(spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.link)
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(verbatim: origin)
                .font(Theme.Font.code)
                .foregroundStyle(.primary)
                .lineLimit(1)
                .truncationMode(.middle)
                .textSelection(.enabled)
        }
    }

    private func quickAddressSection(_ suggested: String) -> some View {
        Section {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                Text(verbatim: suggested)
                    .font(Theme.Font.code)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.vertical, Theme.Space.s)
                    .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
                    .accessibilityIdentifier("sharingSite.suggestedOrigin")

                Button {
                    Task { await siteModel.useSuggestedOrigin() }
                } label: {
                    HStack(spacing: Theme.Space.xs) {
                        if siteModel.saving { ProgressView() }
                        Text("Use this address [Agent Sharing]").lineLimit(1)
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(siteModel.saving || siteModel.loading)
                .accessibilityIdentifier("sharingSite.useThisAddress")
            }
        } header: {
            Text("Public address detected [Sharing Site]")
        } footer: {
            Text("You are connected through this public address. Use it so shared links open from anywhere. [Sharing Site]")
        }
    }

    private func overrideSection(_ site: AgentSharingSite) -> some View {
        Section {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                TextField(
                    String(localized: "https://share.example.com [Sharing Site]"),
                    text: Bindable(siteModel).draftOrigin
                )
                .font(Theme.Font.code)
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
                #endif
                .autocorrectionDisabled()
                .disabled(siteModel.saving || siteModel.loading)
                .accessibilityIdentifier("sharingSite.originInput")

                Button {
                    Task { await siteModel.saveDraft() }
                } label: {
                    HStack(spacing: Theme.Space.xs) {
                        if siteModel.saving { ProgressView() }
                        Text("Save address [Agent Sharing]").lineLimit(1)
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: !site.ready && siteModel.suggestedPublicOrigin == nil)
                .disabled(!siteModel.canSaveDraft)
                .accessibilityIdentifier("sharingSite.save")

                if siteModel.trimmedDraft.isEmpty, !siteModel.saving {
                    Text(site.ready
                         ? String(localized: "Optional. Leave empty to use your hub's address, or enter a separate web address such as https://share.example.com. [Sharing Site]")
                         : String(localized: "Enter a public web address such as https://persona.example.com to save. [Sharing Site]"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("sharingSite.saveHint")
                }

                if let errorCode = siteModel.errorCode {
                    Text(AgentSharingGuidance.siteErrorResource(for: errorCode))
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.danger)
                        .accessibilityIdentifier("sharingSite.error")
                }
            }

            if siteModel.isCustomOrigin {
                Button {
                    Task { await siteModel.useHubAddress() }
                } label: {
                    Label {
                        Text(site.defaultOrigin?.isEmpty == false
                             ? String(localized: "Use hub address [Sharing Site]")
                             : String(localized: "Clear"))
                            .lineLimit(1)
                    } icon: {
                        ThemedIcon(Theme.Icon.resetDefaults)
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(!siteModel.canRevertToHubAddress)
                .accessibilityIdentifier("sharingSite.useHubAddress")
            }
        } header: {
            Text(site.ready
                 ? String(localized: "Separate sharing address (optional) [Sharing Site]")
                 : String(localized: "Sharing address [Sharing Site]"))
        } footer: {
            if siteModel.isCustomOrigin {
                Text("Changing the sharing address may affect links you already shared. [Sharing Site]")
            } else {
                Text("Use a separate address only if you want shared pages on a different domain from your hub. [Sharing Site]")
            }
        }
    }

    private func readOnlySection(_ site: AgentSharingSite) -> some View {
        Section {
            Text(AgentSharingGuidance.siteReadOnlyResource(for: site.reason))
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("sharingSite.readOnly")
        }
    }

    private func sourceDescription(_ source: AgentSharingSite.Source) -> LocalizedStringResource? {
        switch source {
        case .hubDefault:
            "Using your hub's address by default. [Sharing Site]"
        case .settings:
            "Using a separate sharing address. [Sharing Site]"
        case .config:
            "Set in the hub's configuration file. [Sharing Site]"
        case .unset, .unknown:
            nil
        }
    }

    private func configureAndLoad() async {
        guard let api = appModel.api else {
            siteModel.errorCode = "unavailable"
            return
        }
        let client = HTTPSharingSiteClient(api: api)
        siteModel.configure(transport: client, connectedHubURL: api.config.url)
        #if DEBUG
        if let debugOrigin = UserDefaults.standard.string(forKey: "agentSharingDebugPublicOrigin"), !debugOrigin.isEmpty {
            siteModel.setDebugSuggestedPublicOrigin(debugOrigin)
        }
        #endif
        await siteModel.load()
    }
}
