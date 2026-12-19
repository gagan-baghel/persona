import SwiftUI

/// Native conversation sharing sheet aligned with `web/src/sharing/SharingDialog.tsx`,
/// shared across Agent sessions (`/api/v1/agent-shares`) and Persona assistant conversations (`/api/v1/assistant-shares`).
struct AgentSharingSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var appModel

    let session: Session?
    let sessionKey: SessionKey
    let targetKind: AgentShareTargetKind
    let itemManager: String?

    @State private var model = AgentSharingModel()
    @State private var scopeSnapshot: AgentSharingScopeSnapshot?
    @State private var authorityGate: AgentSharingAuthorityGate?
    @State private var previewOpen = false
    @State private var stopCandidate: AgentShareMetadata?
    #if DEBUG
    @State private var debugScrollAnchor: String?
    #endif

    private var computerName: String {
        if let title = appModel.machinesNow.first(where: { $0.id == sessionKey.machineID && $0.group == sessionKey.group })?.title,
           !title.isEmpty {
            return title
        }
        return String(localized: "that computer [Agent Sharing]")
    }

    private var showsFormFooterBar: Bool {
        switch model.stage {
        case .list:
            model.showsCreateFormOnHome
        case .create:
            model.catalog?.canShare == true && !model.isClaimingCandidate && model.missingPrerequisites.isEmpty
        case .edit:
            true
        case .created:
            false
        }
    }

    init(session: Session, targetKind: AgentShareTargetKind = .agent) {
        self.session = session
        self.sessionKey = session.key
        self.targetKind = targetKind
        self.itemManager = nil
    }

    init(assistantKey: SessionKey, session: Session?, itemManager: String? = nil) {
        self.session = session
        self.sessionKey = assistantKey
        self.targetKind = .assistant
        self.itemManager = itemManager
    }

    var body: some View {
        NavigationStack {
            ScrollViewReader { scrollProxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: Theme.Space.block) {
                        Text("Anyone with the link can read the messages you choose. This doesn't give access to your account. [Agent Sharing]")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)

                        if let errorCode = model.nonPrerequisiteErrorCode {
                            errorSection(errorCode)
                        }

                        if !model.hasOpened, model.busy {
                            HStack(spacing: Theme.Space.s) {
                                ProgressView()
                                Text("Checking what sharing needs… [Agent Sharing]")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(.secondary)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .accessibilityIdentifier("agentSharing.busy")
                        } else if model.busy {
                            HStack(spacing: Theme.Space.s) {
                                ProgressView()
                                Text("Loading… [Agent Sharing]")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(.secondary)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .accessibilityIdentifier("agentSharing.busy")
                        }

                        if !model.missingPrerequisites.isEmpty, model.stage != .edit {
                            AgentSharingPrerequisitesCard(model: model, computerName: computerName)
                        }

                        switch model.stage {
                        case .list:
                            if !model.shares.isEmpty {
                                AgentSharingListView(
                                    model: model,
                                    onStop: { stopCandidate = $0 },
                                    onEdit: { share in Task { await model.edit(shareID: share.shareID) } }
                                )
                            }

                            if model.showsCreateFormOnHome {
                                if !model.activeShares.isEmpty {
                                    Text("New link [Agent Sharing]")
                                        .font(Theme.Font.heading)
                                        .foregroundStyle(.primary)
                                }
                                AgentSharingFormView(
                                    model: model,
                                    onRequestRevokeConfirmation: {
                                        if let target = model.target { stopCandidate = target }
                                    }
                                )
                            } else if model.hasOpened, model.shares.isEmpty, model.missingPrerequisites.isEmpty, !model.busy {
                                Text("No sharing links yet. [Agent Sharing]")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(.secondary)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .padding(Theme.Space.l)
                                    .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
                                    .accessibilityIdentifier("agentSharing.list.empty")
                            }

                        case .create, .edit:
                            AgentSharingFormView(
                                model: model,
                                onRequestRevokeConfirmation: {
                                    if let target = model.target { stopCandidate = target }
                                }
                            )

                        case .created:
                            AgentSharingCreatedView(
                                model: model,
                                onStop: { stopCandidate = $0 }
                            )
                        }
                    }
                    .padding(.horizontal, Theme.Space.page)
                    .padding(.vertical, Theme.Space.l)
                }
                #if DEBUG
                .onChange(of: debugScrollAnchor) { _, anchor in
                    guard let anchor else { return }
                    var tx = Transaction()
                    tx.disablesAnimations = true
                    withTransaction(tx) {
                        scrollProxy.scrollTo(anchor, anchor: .bottom)
                    }
                }
                #endif
            }
            .safeAreaInset(edge: .bottom) {
                if showsFormFooterBar {
                    formFooterBar
                }
            }
            .themedGroupedPage()
            .navigationTitle(
                targetKind == .assistant
                    ? Text("Share conversation [Assistant Sharing]")
                    : Text("Share conversation [Agent Sharing]")
            )
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "agentSharing.close", disabled: model.busy) {
                    closeSheet()
                }
            }
            .sheet(isPresented: $previewOpen) {
                AgentSharingPreviewSheet(model: model) {
                    previewOpen = false
                    Task { await model.submitWithImplicitHTTPAck() }
                }
                .presentationDetents([.large])
            }
            .onChange(of: model.stage) { _, stage in
                if stage != .create && stage != .edit && !model.showsCreateFormOnHome {
                    previewOpen = false
                }
            }
            .accessibleConfirmationDialog(
                String(localized: "Stop sharing this link? [Agent Sharing]"),
                isPresented: Binding(
                    get: { stopCandidate != nil },
                    set: { if !$0 { stopCandidate = nil } }
                ),
                titleVisibility: .visible,
                hasCancel: true
            ) {
                Button(String(localized: "Stop sharing [Agent Sharing]"), role: .destructive) {
                    guard let share = stopCandidate else { return }
                    stopCandidate = nil
                    Task {
                        await model.revoke(share)
                        if model.errorCode == nil {
                            appModel.toast = Toast(
                                String(localized: "Sharing stopped. The link no longer opens. [Agent Sharing]"),
                                style: .success
                            )
                        }
                    }
                }
                .disabled(model.busy)
                Button(String(localized: "Cancel [Agent Sharing]"), role: .cancel) {
                    stopCandidate = nil
                }
            } message: {
                Text("The link stops working immediately. Already downloaded content can't be recalled. This can't be undone. [Agent Sharing]")
            }
        }
        .interactiveDismissDisabled(model.busy)
        .background {
            AgentSharingScopeWatcher(sessionKey: sessionKey, itemManager: itemManager, snapshot: scopeSnapshot) {
                authorityGate?.invalidate()
                model.dispose()
                dismiss()
            }
        }
        .task(id: sessionKey) {
            await startSession()
        }
        .task(id: model.nextExpiryDeadline) {
            guard let deadline = model.nextExpiryDeadline else { return }
            let remaining = deadline.timeIntervalSinceNow
            guard remaining > 0 else {
                model.markExpiryTick()
                return
            }
            try? await Task.sleep(for: .seconds(min(remaining + 1, 86_400)))
            if !Task.isCancelled { model.markExpiryTick() }
        }
        .onDisappear {
            model.dispose()
        }
        .accessibilityIdentifier("agentSharing.sheet")
    }

    private var formFooterBar: some View {
        let isEditing = model.stage == .edit
        let showsCancel = isEditing || (model.showsCreateFormOnHome && !model.activeShares.isEmpty)

        return VStack(spacing: Theme.Space.flush) {
            Divider()
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if let blocker = model.saveBlocker {
                    Text(AgentSharingGuidance.blockerResource(for: blocker))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("agentSharing.saveBlocker")
                } else if model.requiresTransportAck {
                    Text(verbatim: AgentSharingGuidance.transportWarning(model.effectiveTransportWarning))
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.caution)
                        .accessibilityIdentifier("agentSharing.httpWarning")
                }

                HStack(spacing: Theme.Space.s) {
                    if showsCancel {
                        Button {
                            if isEditing {
                                model.closeEdit()
                            } else {
                                model.cancelNewLinkForm()
                            }
                        } label: {
                            Text("Cancel [Agent Sharing]").lineLimit(1)
                        }
                        .themedButton()
                        .disabled(model.busy)
                        .accessibilityIdentifier("agentSharing.cancelButton")
                    }

                    Button {
                        previewOpen = true
                        Task { await model.loadPreview() }
                    } label: {
                        Label { Text("Preview [Agent Sharing]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.view) }
                            .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(!model.canRequestPreview)
                    .accessibilityIdentifier("agentSharing.previewButton")

                    Button {
                        Task { await model.submitWithImplicitHTTPAck() }
                    } label: {
                        Text(isEditing
                             ? String(localized: "Save changes [Agent Sharing]")
                             : String(localized: "Create link [Agent Sharing]"))
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                    }
                    .themedButton(prominent: true)
                    .disabled(!model.canSubmit)
                    .accessibilityIdentifier(isEditing ? "agentSharing.saveButton" : "agentSharing.createButton")
                }
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.vertical, Theme.Space.m)
            .background(Theme.groupedPage)
        }
    }

    @ViewBuilder private func errorSection(_ code: String) -> some View {
        if let guidance = AgentSharingGuidance.forCode(code) {
            AgentSharingOwnershipGuidanceCard(
                guidance: guidance,
                isAlert: true,
                extensionSlot: .none,
                busy: model.busy
            ) {
                retryCurrentStage()
            }
        } else {
            NoticeBanner(
                text: AgentSharingGuidance.errorText(for: code),
                tone: .danger,
                lineLimit: nil
            ) {
                Button("Check again [Agent Sharing]") {
                    retryCurrentStage()
                }
                .disabled(model.busy)
            }
            .accessibilityIdentifier("agentSharing.errorBanner")
        }
    }

    private func startSession() async {
        let gate = AgentSharingAuthorityGate()
        let key = sessionKey
        let itemMgr = itemManager

        switch targetKind {
        case .agent:
            guard let session, !session.assistant else {
                model.setConfigurationError("source_unsupported")
                return
            }
            guard let captured = AgentSharingScopeSnapshot.capture(session: session, model: appModel) else {
                model.setConfigurationError("authority_unavailable")
                return
            }
            authorityGate = gate
            scopeSnapshot = captured.snapshot
            let snapshot = captured.snapshot
            let client = HTTPAgentSharingClient(
                api: captured.api,
                manager: captured.manager,
                machineID: session.machineID,
                sessionID: session.sessionID,
                isAssistant: session.assistant,
                scopeValid: { gate.isValid }
            )
            model.configure(
                transport: client,
                isAssistant: false,
                connectedHubURL: captured.api.config.url,
                mainActorScopeCheck: { [appModel] in
                    AgentSharingScopeSnapshot.isCurrent(snapshot, sessionKey: key, model: appModel)
                },
                onInvalidateAuthority: { gate.invalidate() }
            )

        case .assistant:
            if appModel.managerRosterUnsupported.contains(key.group) {
                model.setConfigurationError(AgentSharingGuidance.Code.hubOutdated.rawValue)
                return
            }
            if let hello = appModel.link(key.group)?.hello,
               hello != HubHello(),
               HubCompat.of(hello, appBuild: AppModel.appBuild) == .hubTooOld {
                model.setConfigurationError(AgentSharingGuidance.Code.hubOutdated.rawValue)
                return
            }
            guard let captured = AgentSharingScopeSnapshot.captureAssistant(
                key: key,
                session: session,
                itemManager: itemMgr,
                model: appModel
            ) else {
                model.setConfigurationError("authority_unavailable")
                return
            }
            authorityGate = gate
            scopeSnapshot = captured.snapshot
            let snapshot = captured.snapshot
            let client = HTTPAssistantSharingClient(
                api: captured.api,
                manager: captured.manager,
                machineID: key.machineID,
                sessionID: key.sessionID,
                scopeValid: { gate.isValid }
            )
            model.configure(
                transport: client,
                isAssistant: true,
                connectedHubURL: captured.api.config.url,
                mainActorScopeCheck: { [appModel] in
                    AgentSharingScopeSnapshot.isCurrent(snapshot, sessionKey: key, itemManager: itemMgr, model: appModel)
                },
                onInvalidateAuthority: { gate.invalidate() }
            )
        }

        #if DEBUG
        if let debugOrigin = UserDefaults.standard.string(forKey: "agentSharingDebugPublicOrigin"), !debugOrigin.isEmpty {
            model.setDebugSuggestedPublicOrigin(debugOrigin)
        }
        switch UserDefaults.standard.string(forKey: "agentSharingDebugStep") {
        case "create":
            await model.list()
            if !model.showsCreateFormOnHome, model.canCreate {
                model.openNewLinkForm()
            }
            return
        case "createOpenAt":
            await model.list()
            if !model.showsCreateFormOnHome, model.canCreate {
                model.openNewLinkForm()
            }
            model.setOpenAt(.latest)
            debugScrollAnchor = "agentSharing.lifetimeAnchor"
            return
        case "claim":
            await model.list()
            return
        case "preview":
            await model.list()
            if !model.showsCreateFormOnHome, model.canCreate {
                model.openNewLinkForm()
            }
            previewOpen = true
            await model.loadPreview()
            return
        case "created":
            await model.beginCreate()
            await model.submitWithImplicitHTTPAck()
            return
        case "edit":
            await model.list()
            if let shareID = model.shares.first?.shareID {
                await model.edit(shareID: shareID)
            }
            return
        case "editLegacy":
            await model.list()
            if let shareID = (model.shares.first(where: { $0.publicURL == nil }) ?? model.shares.first)?.shareID {
                await model.edit(shareID: shareID)
            }
            return
        default:
            break
        }
        #endif
        await model.list()
    }

    private func retryCurrentStage() {
        Task {
            guard model.hasTransport else {
                await startSession()
                return
            }
            switch model.stage {
            case .edit:
                if let shareID = model.target?.shareID {
                    await model.edit(shareID: shareID)
                } else {
                    await model.list()
                }
            case .create:
                await model.refreshCatalog()
            case .list, .created:
                await model.list()
            }
        }
    }

    private func closeSheet() {
        guard !model.busy else { return }
        previewOpen = false
        model.dispose()
        dismiss()
    }
}

/// Narrow observer that retires the sheet if hub credentials, roster, or session authority change (P5).
private struct AgentSharingScopeWatcher: View {
    @Environment(AppModel.self) private var appModel
    let sessionKey: SessionKey
    let itemManager: String?
    let snapshot: AgentSharingScopeSnapshot?
    let onRetire: () -> Void

    var body: some View {
        let token = scopeToken
        Color.clear
            .onChange(of: token) { _, _ in
                guard let snapshot else { return }
                if !AgentSharingScopeSnapshot.isCurrent(snapshot, sessionKey: sessionKey, itemManager: itemManager, model: appModel) {
                    onRetire()
                }
            }
    }

    private var scopeToken: String {
        let group = sessionKey.group
        let rosterDefault = appModel.managerRosters[group]?.defaultID ?? ""
        let kept = appModel.rostersKept.contains(group)
        let hubURL = appModel.link(group)?.config.url.absoluteString ?? ""
        let sessionMgr = appModel.session(sessionKey)?.manager ?? ""
        let assistantPick = snapshot?.targetKind == .assistant ? (appModel.assistantPicks[group] ?? "") : ""
        return "\(hubURL)|\(rosterDefault)|\(kept)|\(sessionMgr)|\(assistantPick)"
    }
}
