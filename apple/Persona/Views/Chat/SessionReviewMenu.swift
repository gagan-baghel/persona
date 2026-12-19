import PersonaWire
import SwiftUI

/// Holds explicit `#1808` independent session-review menu availability and submission state for one chat page.
/// Kept as a single reference on `ChatView` to preserve its stack budget (`MainPagesStackTests`).
@MainActor @Observable
final class SessionReviewMenuModel {
    private(set) var loadedKey: SessionKey?
    private(set) var state: SessionReviewStateResponse?
    private(set) var checking = false
    private(set) var error: String?
    private(set) var startingKeys: Set<SessionKey> = []

    @ObservationIgnored private var loadGeneration: UInt64 = 0

    func state(for key: SessionKey) -> SessionReviewStateResponse? {
        loadedKey == key ? state : nil
    }

    func refresh(session: Session, model: AppModel) async {
        guard !session.assistant,
              model.features(session.group).contains(CrossModelReviewWire.sessionReviewFeature),
              let api = model.api(session.group) else {
            reset()
            return
        }
        let key = session.key
        if loadedKey != key {
            state = nil
            loadedKey = key
        }
        error = nil
        loadGeneration &+= 1
        let gen = loadGeneration
        checking = true
        defer {
            if loadGeneration == gen { checking = false }
        }
        do {
            let next = try await api.sessionReviewState(machine: session.machineID, session: session.sessionID)
            guard !Task.isCancelled, loadGeneration == gen, loadedKey == key else { return }
            state = next
            error = nil
        } catch {
            guard !error.isCancellation, !Task.isCancelled, loadGeneration == gen, loadedKey == key else { return }
            self.error = error.localizedDescription
        }
    }

    func reset() {
        loadGeneration &+= 1
        loadedKey = nil
        state = nil
        checking = false
        error = nil
    }

    /// Reason why starting a review is currently disabled; `nil` means ready to start.
    func disabledReason(session: Session, interactions: [Interaction]) -> String? {
        let key = session.key
        let pendingReviews = interactions.filter(\.isSessionReview).count
        let sourceBusy = SessionReviewPresentation.isSourceBusy(
            starting: false,
            sessionStarting: session.starting == true,
            sessionStatusIsStarting: false,
            isWorking: session.state == .working || session.status == .working,
            isNeedsYou: session.state == .needsYou,
            totalInteractionsCount: interactions.count,
            pendingReviewInteractionsCount: pendingReviews,
            sessionPendingInteractions: session.pendingInteractions
        )
        if startingKeys.contains(key) { return String(localized: "Starting review…") }
        if sourceBusy { return String(localized: "The Agent is busy, starting, or waiting on another answer") }
        guard loadedKey == key else { return String(localized: "Checking review availability…") }
        if checking && state == nil { return String(localized: "Checking review availability…") }
        if let error, !error.isEmpty { return String(localized: "Couldn't start the review: \(error)") }
        guard let state else { return String(localized: "Checking review availability…") }
        if state.running { return String(localized: "A review is already running") }
        if !state.hasChanges { return String(localized: "There are no changes to review") }
        return nil
    }

    func start(session: Session, interactions: [Interaction], launcher: String?, model: AppModel) async {
        let key = session.key
        guard !startingKeys.contains(key), disabledReason(session: session, interactions: interactions) == nil else { return }
        guard let api = model.api(session.group) else { return }
        startingKeys.insert(key)
        model.toast = Toast(String(localized: "Starting review…"), style: .info)
        defer { startingKeys.remove(key) }
        do {
            _ = try await api.startSessionReview(
                machine: session.machineID,
                session: session.sessionID,
                request: SessionReviewRequest(launcher: launcher)
            )
            if loadedKey == key {
                if var current = state {
                    current.running = true
                    state = current
                } else {
                    state = SessionReviewStateResponse(running: true, hasChanges: true)
                }
                error = nil
            }
            Haptics.success()
            model.toast = Toast(String(localized: "Review requested"), style: .success)
        } catch {
            guard !error.isCancellation else { return }
            Haptics.error()
            model.toast = Toast(String(localized: "Couldn't start the review: \(error.localizedDescription)"), style: .error)
        }
    }
}

/// Keeps `SessionReviewMenuModel` in sync when a non-assistant dev chat opens, switches sessions, settles from working,
/// receives/resolves a review card, or reconnects to its hub.
struct SessionReviewMenuObserver: View {
    @Environment(AppModel.self) private var model
    var style: ChatStyle
    var session: Session?
    var reviewModel: SessionReviewMenuModel

    private func connectionToken(for group: String) -> String {
        switch model.link(group)?.live.state {
        case .connected: "connected"
        case .connecting: "connecting"
        case .idle: "idle"
        case .failed(let message): "failed:\(message)"
        case nil: "none"
        }
    }

    private var refreshToken: String {
        guard style == .dev, let session, !session.assistant,
              model.features(session.group).contains(CrossModelReviewWire.sessionReviewFeature) else {
            return ""
        }
        let reviewUIDs = model.interactions(for: session.key)
            .filter(\.isSessionReview)
            .map(\.uid)
            .sorted()
            .joined(separator: ",")
        let linkState = connectionToken(for: session.group)
        return "\(session.key.group)|\(session.key.machineID)|\(session.key.sessionID)|\(session.state.rawValue)|\(session.status.rawValue)|\(session.starting == true)|\(session.pendingInteractions)|\(reviewUIDs)|\(linkState)"
    }

    var body: some View {
        Color.clear
            .task(id: refreshToken) {
                guard !refreshToken.isEmpty, let session else {
                    reviewModel.reset()
                    return
                }
                await reviewModel.refresh(session: session, model: model)
            }
    }
}

/// Native SwiftUI menu items for `#1808` explicit session review + heterogeneous reviewer picker ("Review with…").
/// Mounted inside `ChatView`'s `⋯` menu when `session_review` is advertised and the session is not an assistant chat.
struct SessionReviewMenu: View {
    @Environment(AppModel.self) private var model
    var session: Session
    var interactions: [Interaction]
    var reviewModel: SessionReviewMenuModel

    var body: some View {
        let currentState = reviewModel.state(for: session.key)
        let detail = reviewModel.disabledReason(session: session, interactions: interactions)
        let disabled = detail != nil
        let showPicker = !disabled && SessionReviewPresentation.showReviewerPicker(state: currentState)
        let reviewers = currentState?.reviewers ?? []
        let defaultLauncher = currentState?.defaultLauncher

        Section {
            Button {
                Task { await reviewModel.start(session: session, interactions: interactions, launcher: nil, model: model) }
            } label: {
                Label("Review this work", systemImage: Theme.Icon.reviewChanges)
                if let detail {
                    Text(detail)
                }
            }
            .disabled(disabled)
            .accessibilityIdentifier("session-review.start")

            if showPicker {
                Menu {
                    ForEach(reviewers) { option in
                        Button {
                            Task { await reviewModel.start(session: session, interactions: interactions, launcher: option.launcher, model: model) }
                        } label: {
                            if option.launcher == defaultLauncher {
                                Label(String(localized: "\(option.label) (\(String(localized: "Default")))"), systemImage: Theme.Icon.done)
                            } else {
                                Text(option.label)
                            }
                        }
                        .accessibilityIdentifier("session-review.with.\(option.launcher)")
                    }
                } label: {
                    Label("Review with…", systemImage: Theme.Icon.reviewChanges)
                }
                .accessibilityIdentifier("session-review.picker")
            }
        }
    }
}
