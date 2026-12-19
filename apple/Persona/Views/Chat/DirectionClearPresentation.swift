#if os(iOS)
import SwiftUI
import PersonaWire

struct DirectionClearMenu: View {
    let action: DirectionClearAction

    var body: some View {
        if action.offered {
            Button(role: .destructive) { action.start() } label: {
                Label("Start Fresh (/clear)", systemImage: Theme.Icon.clearContext)
            }
            .disabled(action.isBusy || action.canRetry || action.confirmation != nil)
            .accessibilityIdentifier("direction.clear.start")
        }
    }
}

struct DirectionClearPresentation: ViewModifier {
    let key: SessionKey
    let manager: String?
    let model: AppModel
    func body(content: Content) -> some View {
        content.background {
            if model.assistantLeaders.contains(key.sessionID), model.features(key.group).contains(DirectionClearAction.feature),
               let store = model.existingChat(key) {
                Color.clear.modifier(DirectionClearControls(action: store.directionClear, key: key, manager: manager, model: model))
            }
        }
    }
}

private struct DirectionClearControls: ViewModifier {
    let action: DirectionClearAction
    let key: SessionKey
    let manager: String?
    let model: AppModel

    private var api: APIClient? { model.api(key.group)?.manager(manager) }
    private var features: Set<String> { model.features(key.group) }
    private var isLeader: Bool {
        model.assistantLeaders.contains(key.sessionID) && model.session(key)?.assistant == true
    }

    private var availability: Availability {
        Availability(config: api?.config, manager: manager, isLeader: isLeader,
                     announced: features.contains(DirectionClearAction.feature), hello: model.hubHellos)
    }

    nonisolated private struct Availability: Hashable, Sendable {
        let config: ServerConfig?
        let manager: String?
        let isLeader: Bool
        let announced: Bool
        let hello: Int
    }

    private var confirmationPresented: Binding<Bool> {
        Binding(get: { action.confirmation != nil }, set: { presented in
            if !presented {
                // System dialogs may write the binding in the same turn as the button action.
                let dismissed = action.confirmation
                Task { @MainActor in
                    await Task.yield()
                    if action.confirmation == dismissed { action.cancelConfirmation() }
                }
            }
        })
    }

    func body(content: Content) -> some View {
        content
            .tabActiveTask(id: availability) {
                await action.refresh(key: key, api: api, features: features, isLeader: isLeader)
            }
            .tabActiveTask(id: action.requestVersion) {
                guard let api else { return }
                await action.run(key: key, api: api, features: features, isLeader: isLeader) { receipt in
                    guard api.sameSettingsScope(as: self.api) else { return }
                    await model.applyDirectionClear(receipt, to: key)
                    model.toast = Toast(String(localized: "Started fresh. Earlier history is still here."), style: .success)
                } refreshConversation: {
                    guard api.sameSettingsScope(as: self.api) else { return }
                    await model.refreshSessionDetail(key, force: true)
                    await model.loadInitial(key)
                }
            }
            .tabActiveTask(id: action.confirmation?.expiresAt) {
                guard let confirmation = action.confirmation else { return }
                try? await Task.sleep(for: .seconds(max(0, confirmation.expiresAt.timeIntervalSinceNow)))
                if !Task.isCancelled { action.expire(confirmation) }
            }
            .onTabVisibility(appear: {}, disappear: { action.cancelConfirmation() })
            .accessibleConfirmationDialog(Text("Interrupt this turn?", comment: "Title for clearing a pinned direction during a turn"),
                                          isPresented: confirmationPresented,
                                          titleVisibility: .visible, hasCancel: true, requiresVisibleCancel: true,
                                          presenting: action.confirmation) { confirmation in
                Button("Interrupt and Start Fresh", role: .destructive) { action.confirm(confirmation) }
                    .accessibilityIdentifier("direction.clear.confirm")
                Button("Cancel", role: .cancel) { action.cancelConfirmation() }
                    .accessibilityIdentifier("direction.clear.cancel")
            } message: { confirmation in
                let reference = String(confirmation.turnID.suffix(12))
                Text("Only the current turn (\(reference)) will stop. Earlier messages and cards stay here under Earlier History.")
            }
            #if DEBUG
            .task(id: action.offered) {
                if action.offered, api?.config.url.host == "127.0.0.1", features.contains("mock_direction_clear_dialog"),
                   UserDefaults.standard.bool(forKey: "showDirectionClearConfirm") {
                    action.start()
                }
            }
            #endif
    }
}

struct DirectionClearStatus: View {
    let action: DirectionClearAction

    private var expired: Bool { action.expiredLocally || action.refusal?.code == .confirmationExpired }

    private var message: String? {
        if expired { return String(localized: "Confirmation expired. Check the latest activity before trying again.") }
        if let refused = action.refusal {
            switch refused.code {
            case .turnChanged: return String(localized: "The turn changed. Check the latest activity before trying again.")
            case .interactionPending: return String(localized: "Answer the waiting question or approval before starting fresh.")
            default: return refused.message.isEmpty ? String(localized: "Couldn't start fresh. Try again.") : refused.message
            }
        }
        if action.canRetry { return String(localized: "Still checking whether the chat started fresh.") }
        if action.failed { return String(localized: "Couldn't start fresh. Try again.") }
        return nil
    }

    @ViewBuilder var body: some View {
        if action.isBusy {
            ProgressView { Text("Starting fresh…") }
                .font(Theme.Font.caption)
                .accessibilityIdentifier("direction.clear.progress")
                .padding(.vertical, Theme.Space.s)
        } else if let message {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(message)
                    .font(Theme.Font.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("direction.clear.notice")
                if action.canRetry {
                    Button { action.retry() } label: { Text("Check Again").lineLimit(1).tapTargetHeight() }
                        .accessibilityIdentifier("direction.clear.retry")
                } else {
                    Button { action.dismissNotice() } label: { Text("Dismiss [Direction Clear]").lineLimit(1).tapTargetHeight() }
                        .accessibilityIdentifier("direction.clear.dismiss")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .surface(in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .padding(.bottom, Theme.Space.s)
            .onChange(of: message, initial: true) { _, current in
                AccessibilityNotification.Announcement(current).post()
            }
        }
    }
}
#endif
