import Foundation
import Observation
import PersonaWire
import SwiftUI

/// How the native extension collaboration surface is currently presented.
nonisolated enum ExtensionConversationLayoutMode: String, Equatable, Sendable {
    case sidePanel
    case sheet
}

/// Pure layout decisions for native extension collaboration across iPhone, iPad, and wide windows.
nonisolated enum ExtensionConversationLayout {
    static let panelWidth = Theme.Size.extensionConversationPanel
    static let minSidePanelContainerWidth = Theme.Size.extensionConversationSplitMin

    /// Uses a side-by-side panel on wide regular-width windows and falls back to a native sheet when space is tight.
    static func mode(horizontalSizeClass: UserInterfaceSizeClass?, containerWidth: CGFloat) -> ExtensionConversationLayoutMode {
        guard horizontalSizeClass == .regular,
              containerWidth.isFinite,
              containerWidth >= minSidePanelContainerWidth else {
            return .sheet
        }
        return .sidePanel
    }

    /// The concrete wire presentation capability advertised to the hub for the current viewport.
    static func advertisedPresentation(horizontalSizeClass: UserInterfaceSizeClass?,
                                       containerWidth: CGFloat) -> ExtensionConversationPresentation {
        if containerWidth > 0 {
            return mode(horizontalSizeClass: horizontalSizeClass, containerWidth: containerWidth) == .sidePanel ? .panel : .sheet
        }
        return horizontalSizeClass == .regular ? .panel : .sheet
    }

    /// Computes a balanced side-panel width while keeping at least `Theme.Size.splitPageMin` for the extension page.
    static func resolvedPanelWidth(for containerWidth: CGFloat) -> CGFloat {
        guard containerWidth.isFinite, containerWidth > 0 else { return panelWidth }
        let available = max(Theme.Size.codeSideColumn, containerWidth - Theme.Size.splitPageMin)
        return min(panelWidth, available)
    }
}

/// Plain-language context summary describing what is shared with this discussion and what stays private.
nonisolated struct ExtensionConversationContextSummary: Equatable, Sendable {
    var title: String?
    var focus: String?
    var included: [String]
    var excluded: [String]

    init(title: String? = nil, focus: String? = nil, included: [String] = [], excluded: [String] = []) {
        self.title = title
        self.focus = focus
        self.included = included
        self.excluded = excluded
    }

    var trimmedTitle: String? {
        let value = title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return value.isEmpty ? nil : value
    }

    var trimmedFocus: String? {
        let value = focus?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return value.isEmpty ? nil : value
    }
}

/// Pure-value binding state for an extension collaboration visit.
nonisolated enum ExtensionConversationBinding: Equatable, Sendable {
    case active(machine: String, session: String, title: String? = nil)
    case unbound(suggestedPrompt: String? = nil)
    case archived(machine: String, session: String, title: String? = nil)
    case invalidated(reason: String? = nil)
    case unsupported(reason: String? = nil)

    /// Default safe local-draft state when no client binding RPC is connected.
    static let localDraft: Self = .unbound(suggestedPrompt: nil)

    struct BoundTarget: Equatable, Sendable {
        let machine: String
        let session: String
        let title: String?
    }

    var statusKey: String {
        switch self {
        case .active: "active"
        case .unbound: "unbound"
        case .archived: "archived"
        case .invalidated: "invalidated"
        case .unsupported: "unsupported"
        }
    }

    var boundTarget: BoundTarget? {
        switch self {
        case .active(let machine, let session, let title),
             .archived(let machine, let session, let title):
            guard !machine.isEmpty, !session.isEmpty else { return nil }
            return BoundTarget(machine: machine, session: session, title: title)
        case .unbound, .invalidated, .unsupported:
            return nil
        }
    }

    var suggestedPrompt: String? {
        guard case .unbound(let prompt) = self else { return nil }
        let trimmed = prompt?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? nil : trimmed
    }

    var reasonText: String? {
        switch self {
        case .invalidated(let reason), .unsupported(let reason):
            let trimmed = reason?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return trimmed.isEmpty ? nil : trimmed
        case .active, .unbound, .archived:
            return nil
        }
    }

    var isErrorVariant: Bool {
        if case .unsupported = self { return reasonText != nil }
        return false
    }

    var showsArchivedBanner: Bool {
        if case .archived = self { return true }
        return false
    }

    var showsDraftDock: Bool { boundTarget == nil }

    var showsSendAction: Bool {
        if case .unbound = self { return true }
        return false
    }

    var showsDraftPreservedNotice: Bool {
        switch self {
        case .invalidated, .unsupported: true
        case .active, .unbound, .archived: false
        }
    }
}

nonisolated enum ExtensionConversationActionKind: String, Equatable, Sendable {
    case sendDraft
    case startNew
    case reconnect
    case retry
    case openFull
}

nonisolated struct ExtensionConversationFeedback: Equatable, Sendable {
    enum Tone: Equatable, Sendable {
        case info
        case error
    }

    let tone: Tone
    let message: String
}

/// Optional host-supplied callbacks for binding resolution and user-initiated actions.
/// Leaving callbacks nil keeps the UI in a safe local-draft state without faking success.
struct ExtensionConversationActions {
    var resolve: (@MainActor (ExtensionConversation) async throws -> ExtensionConversationBinding)?
    var sendDraft: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)?
    var startNew: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)?
    var reconnect: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)?
    var retry: (@MainActor (ExtensionConversation) async throws -> ExtensionConversationBinding?)?
    var verifyBoundSession: (@MainActor (ExtensionConversation, String, String) async -> SessionKey?)?

    init(resolve: (@MainActor (ExtensionConversation) async throws -> ExtensionConversationBinding)? = nil,
         sendDraft: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)? = nil,
         startNew: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)? = nil,
         reconnect: (@MainActor (String, ExtensionConversation) async throws -> ExtensionConversationBinding?)? = nil,
         retry: (@MainActor (ExtensionConversation) async throws -> ExtensionConversationBinding?)? = nil,
         verifyBoundSession: (@MainActor (ExtensionConversation, String, String) async -> SessionKey?)? = nil) {
        self.resolve = resolve
        self.sendDraft = sendDraft
        self.startNew = startNew
        self.reconnect = reconnect
        self.retry = retry
        self.verifyBoundSession = verifyBoundSession
    }
}

/// Pure-value snapshot of what the collaboration surface renders, separated from SwiftUI for deterministic testing.
nonisolated struct ExtensionConversationDisplayState: Equatable, Sendable {
    let layoutMode: ExtensionConversationLayoutMode
    let headerTitle: String
    let subtitle: String?
    let titleShownInHeader: Bool
    let binding: ExtensionConversationBinding
    let draft: String
    let canSendDraft: Bool
    let canSubmitDraft: Bool
    let canOpenFull: Bool
    let verifiedSessionKey: SessionKey?
    let verifyingSession: Bool
    let busyAction: ExtensionConversationActionKind?
    let feedback: ExtensionConversationFeedback?
    let showsEmbeddedChat: Bool

    static func resolveHeaderTitle(contextTitle: String?, boundTitle: String?, pageTitle: String?, fallback: String) -> String {
        for candidate in [contextTitle, boundTitle, pageTitle] {
            let trimmed = candidate?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !trimmed.isEmpty { return trimmed }
        }
        return fallback
    }

    static func appendSuggestion(_ suggestion: String, to existingDraft: String) -> String {
        let trimmedSuggestion = suggestion.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedSuggestion.isEmpty else { return existingDraft }
        let trimmedExisting = existingDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedExisting.isEmpty { return trimmedSuggestion }
        let withoutTrailing = existingDraft.replacingOccurrences(of: #"\s+$"#, with: "", options: .regularExpression)
        return withoutTrailing + "\n" + trimmedSuggestion
    }
}

/// Everyday-user copy keys for extension collaboration, kept free of internal engineering terms.
nonisolated enum ExtensionConversationCopy {
    static let allCatalogKeys: [String] = [
        "Discussion [Extension Collaboration]",
        "Open full conversation [Extension Collaboration]",
        "Discussion context [Extension Collaboration]",
        "Only accesses selected content [Extension Collaboration]",
        "Shared here [Extension Collaboration]",
        "Selected content from this page [Extension Collaboration]",
        "Not shared [Extension Collaboration]",
        "Other pages and unselected notes [Extension Collaboration]",
        "Closing this panel keeps your page unchanged and never sends anything automatically. [Extension Collaboration]",
        "Start a discussion about this content [Extension Collaboration]",
        "Write a question or describe what you'd like to refine. Nothing is sent until you choose to send it. [Extension Collaboration]",
        "Suggested starter [Extension Collaboration]",
        "Use in draft [Extension Collaboration]",
        "Message draft [Extension Collaboration]",
        "Write your question or notes… [Extension Collaboration]",
        "Draft stays saved while you remain on this page. [Extension Collaboration]",
        "Draft saved locally; sending isn't connected yet. [Extension Collaboration]",
        "Your draft is preserved below. [Extension Collaboration]",
        "Draft kept safely here. Sending from this panel isn't connected yet. [Extension Collaboration]",
        "This discussion is archived. You can continue reading its history. [Extension Collaboration]",
        "Start new discussion [Extension Collaboration]",
        "Discussion link needs an update [Extension Collaboration]",
        "This item changed or the previous link expired. Your draft is safely kept below. [Extension Collaboration]",
        "Reconnect [Extension Collaboration]",
        "Live discussion isn't available here yet [Extension Collaboration]",
        "Draft only. You can't send messages here yet. Leaving this page clears the draft. [Extension Collaboration]",
        "Couldn't load this discussion [Extension Collaboration]",
        "This action isn't connected in this view yet. Your draft remains saved. [Extension Collaboration]",
        "Couldn't complete that right now. Your draft is still saved—please try again. [Extension Collaboration]",
    ]
}

/// Page-scoped native presenter for extension conversations.
/// Trivial `init()` keeps `@State` construction cheap (P3).
@MainActor @Observable final class ExtensionConversationHostController: ExtensionConversationHost {
    private(set) var activeVisit: ExtensionConversation?
    private(set) var binding: ExtensionConversationBinding = .localDraft
    private(set) var contextSummary: ExtensionConversationContextSummary?
    private(set) var verifiedSessionKey: SessionKey?
    private(set) var verifyingSession = false
    private(set) var busyAction: ExtensionConversationActionKind?
    private(set) var feedback: ExtensionConversationFeedback?
    private(set) var layoutMode: ExtensionConversationLayoutMode = .sheet
    private(set) var containerWidth: CGFloat = 0
    private(set) var advertisedPresentation: ExtensionConversationPresentation? = .sheet
    /// The built-in host only keeps a local draft until binding RPCs are wired.
    var bindingRPCConnected = false
    @ObservationIgnored var defaultTitle: String?
    @ObservationIgnored var actions: ExtensionConversationActions?
    @ObservationIgnored private var latestSizeClass: UserInterfaceSizeClass?
    @ObservationIgnored private var operationGeneration = 0
    @ObservationIgnored private var resolveTask: Task<Void, Never>?
    @ObservationIgnored private var verificationTask: Task<Void, Never>?

    init() {}

    var isPresentingSidePanel: Bool {
        activeVisit?.isCurrent == true && layoutMode == .sidePanel
    }

    var isPresentingSheet: Bool {
        activeVisit?.isCurrent == true && layoutMode == .sheet
    }

    var canSendDraft: Bool { actions?.sendDraft != nil }

    var headerTitle: String {
        ExtensionConversationDisplayState.resolveHeaderTitle(
            contextTitle: contextSummary?.trimmedTitle,
            boundTitle: binding.boundTarget?.title,
            pageTitle: defaultTitle,
            fallback: String(localized: "Discussion [Extension Collaboration]")
        )
    }

    var displayState: ExtensionConversationDisplayState {
        let currentVisit = activeVisit?.isCurrent == true ? activeVisit : nil
        let draft = currentVisit?.draft ?? ""
        let trimmedDraft = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        let verified = currentVisit != nil ? verifiedSessionKey : nil
        return ExtensionConversationDisplayState(
            layoutMode: layoutMode,
            headerTitle: headerTitle,
            subtitle: contextSummary?.trimmedFocus,
            titleShownInHeader: contextSummary?.trimmedTitle != nil,
            binding: binding,
            draft: draft,
            canSendDraft: canSendDraft,
            canSubmitDraft: binding.showsSendAction && !trimmedDraft.isEmpty && busyAction == nil && currentVisit != nil,
            canOpenFull: verified != nil && busyAction == nil,
            verifiedSessionKey: verified,
            verifyingSession: verifyingSession,
            busyAction: busyAction,
            feedback: feedback,
            showsEmbeddedChat: verified != nil && binding.boundTarget != nil
        )
    }

    func presentation(for origin: ExtensionConversationOrigin) -> ExtensionConversationPresentation? {
        guard bindingRPCConnected else { return nil }
        return advertisedPresentation
    }

    func updateLayout(horizontalSizeClass: UserInterfaceSizeClass?, width: CGFloat) {
        let quantized = width.isFinite ? max(0, width.rounded()) : 0
        let widthChanged = abs(containerWidth - quantized) >= 1
        let sizeClassChanged = latestSizeClass != horizontalSizeClass
        guard widthChanged || sizeClassChanged else { return }

        latestSizeClass = horizontalSizeClass
        if widthChanged { containerWidth = quantized }

        let nextMode = ExtensionConversationLayout.mode(horizontalSizeClass: horizontalSizeClass, containerWidth: containerWidth)
        if layoutMode != nextMode { layoutMode = nextMode }

        // Keep the advertised capability stable while a visit is open so a window resize
        // smoothly adapts between side panel and sheet without discarding the user's draft.
        if activeVisit == nil {
            let nextAdvertised = ExtensionConversationLayout.advertisedPresentation(
                horizontalSizeClass: horizontalSizeClass,
                containerWidth: containerWidth
            )
            if advertisedPresentation != nextAdvertised { advertisedPresentation = nextAdvertised }
        }
    }

    func updateContext(_ summary: ExtensionConversationContextSummary?) {
        if contextSummary != summary { contextSummary = summary }
    }

    func open(_ visit: ExtensionConversation) -> Bool {
        guard bindingRPCConnected else { return false }
        cancelTasks()
        operationGeneration += 1
        let token = operationGeneration
        activeVisit = visit
        binding = .localDraft
        verifiedSessionKey = nil
        verifyingSession = false
        busyAction = nil
        feedback = nil

        if let resolve = actions?.resolve {
            resolveTask = Task { [weak self, weak visit] in
                guard let self, let visit else { return }
                do {
                    let resolved = try await resolve(visit)
                    guard !Task.isCancelled, self.operationGeneration == token,
                          self.activeVisit === visit, visit.isCurrent else { return }
                    self.applyBinding(resolved, for: visit)
                } catch {
                    guard !Task.isCancelled, self.operationGeneration == token,
                          self.activeVisit === visit, visit.isCurrent else { return }
                    self.applyBinding(.unsupported(reason: String(localized: "Couldn't load this discussion [Extension Collaboration]")), for: visit)
                }
            }
        }
        return true
    }

    func close(_ visit: ExtensionConversation) {
        guard activeVisit === visit else { return }
        resetState()
    }

    func dismiss() {
        guard let visit = activeVisit else { return }
        if visit.isCurrent {
            visit.close()
        } else {
            resetState()
        }
    }

    /// Handles user-initiated sheet dismissal without closing when widening transitions from sheet to side panel.
    func handleSheetDismiss() {
        guard layoutMode == .sheet, activeVisit != nil else { return }
        dismiss()
    }

    func setDraft(_ text: String) {
        guard let visit = activeVisit, visit.isCurrent else { return }
        if visit.draft != text { visit.draft = text }
    }

    func useSuggestedPrompt(_ prompt: String) {
        guard let visit = activeVisit, visit.isCurrent else { return }
        visit.draft = ExtensionConversationDisplayState.appendSuggestion(prompt, to: visit.draft)
    }

    func applyBinding(_ next: ExtensionConversationBinding, for visit: ExtensionConversation) {
        guard activeVisit === visit, visit.isCurrent else { return }
        verificationTask?.cancel()
        verificationTask = nil
        binding = next
        feedback = nil
        verifiedSessionKey = nil

        guard let target = next.boundTarget else {
            verifyingSession = false
            return
        }

        operationGeneration += 1
        let token = operationGeneration
        verifyingSession = true
        let verifier = actions?.verifyBoundSession
        verificationTask = Task { [weak self, weak visit] in
            guard let self, let visit else { return }
            let verified: SessionKey?
            if let verifier {
                verified = await verifier(visit, target.machine, target.session)
            } else {
                verified = await visit.verifyBoundSession(machine: target.machine, session: target.session)
            }
            guard !Task.isCancelled, self.operationGeneration == token,
                  self.activeVisit === visit, visit.isCurrent else { return }
            self.verifyingSession = false
            if let verified {
                self.verifiedSessionKey = verified
            } else {
                // Never mount an unverified, deleted, wrong-owner, or non-Assistant session.
                self.verifiedSessionKey = nil
                self.binding = .invalidated(reason: nil)
            }
        }
    }

    @discardableResult
    func sendDraft() async -> Bool {
        guard let visit = activeVisit, visit.isCurrent, busyAction == nil else { return false }
        let trimmed = visit.draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        guard let handler = actions?.sendDraft else {
            feedback = ExtensionConversationFeedback(
                tone: .info,
                message: String(localized: "Draft kept safely here. Sending from this panel isn't connected yet. [Extension Collaboration]")
            )
            return false
        }
        let sentDraft = visit.draft
        return await runAction(.sendDraft, visit: visit) {
            let next = try await handler(trimmed, visit)
            return (next, sentDraft)
        }
    }

    @discardableResult
    func startNew() async -> Bool {
        guard let visit = activeVisit, visit.isCurrent, busyAction == nil else { return false }
        guard let handler = actions?.startNew else {
            feedback = ExtensionConversationFeedback(
                tone: .info,
                message: String(localized: "This action isn't connected in this view yet. Your draft remains saved. [Extension Collaboration]")
            )
            return false
        }
        return await runAction(.startNew, visit: visit) { (try await handler(visit.draft, visit), nil) }
    }

    @discardableResult
    func reconnect() async -> Bool {
        guard let visit = activeVisit, visit.isCurrent, busyAction == nil else { return false }
        guard let handler = actions?.reconnect else {
            feedback = ExtensionConversationFeedback(
                tone: .info,
                message: String(localized: "This action isn't connected in this view yet. Your draft remains saved. [Extension Collaboration]")
            )
            return false
        }
        return await runAction(.reconnect, visit: visit) { (try await handler(visit.draft, visit), nil) }
    }

    @discardableResult
    func retry() async -> Bool {
        guard let visit = activeVisit, visit.isCurrent, busyAction == nil else { return false }
        if let handler = actions?.retry {
            return await runAction(.retry, visit: visit) { (try await handler(visit), nil) }
        }
        if let resolve = actions?.resolve {
            return await runAction(.retry, visit: visit) { (try await resolve(visit), nil) }
        }
        feedback = ExtensionConversationFeedback(
            tone: .info,
            message: String(localized: "This action isn't connected in this view yet. Your draft remains saved. [Extension Collaboration]")
        )
        return false
    }

    @discardableResult
    func openFullConversation() async -> Bool {
        guard let visit = activeVisit, visit.isCurrent, busyAction == nil,
              let target = binding.boundTarget, verifiedSessionKey != nil else { return false }
        operationGeneration += 1
        let token = operationGeneration
        busyAction = .openFull
        feedback = nil
        let opened = await visit.openBoundSession(machine: target.machine, session: target.session)
        guard operationGeneration == token else { return opened }
        busyAction = nil
        if !opened, activeVisit === visit, visit.isCurrent {
            feedback = ExtensionConversationFeedback(
                tone: .error,
                message: String(localized: "Couldn't complete that right now. Your draft is still saved—please try again. [Extension Collaboration]")
            )
        }
        return opened
    }

    private func runAction(
        _ kind: ExtensionConversationActionKind,
        visit: ExtensionConversation,
        work: () async throws -> (ExtensionConversationBinding?, String?)
    ) async -> Bool {
        operationGeneration += 1
        let token = operationGeneration
        busyAction = kind
        feedback = nil
        do {
            let (next, sentDraft) = try await work()
            guard !Task.isCancelled, operationGeneration == token,
                  activeVisit === visit, visit.isCurrent else {
                if busyAction == kind { busyAction = nil }
                return false
            }
            busyAction = nil
            if let next {
                applyBinding(next, for: visit)
                if kind == .sendDraft, case .active = next, let sentDraft, visit.draft == sentDraft {
                    visit.draft = ""
                }
            }
            return true
        } catch {
            guard !Task.isCancelled, operationGeneration == token,
                  activeVisit === visit, visit.isCurrent else {
                if busyAction == kind { busyAction = nil }
                return false
            }
            busyAction = nil
            feedback = ExtensionConversationFeedback(
                tone: .error,
                message: String(localized: "Couldn't complete that right now. Your draft is still saved—please try again. [Extension Collaboration]")
            )
            return false
        }
    }

    private func cancelTasks() {
        resolveTask?.cancel()
        resolveTask = nil
        verificationTask?.cancel()
        verificationTask = nil
    }

    private func resetState() {
        cancelTasks()
        operationGeneration += 1
        activeVisit = nil
        binding = .localDraft
        verifiedSessionKey = nil
        verifyingSession = false
        busyAction = nil
        feedback = nil
        let synced = ExtensionConversationLayout.advertisedPresentation(
            horizontalSizeClass: latestSizeClass,
            containerWidth: containerWidth
        )
        if advertisedPresentation != synced { advertisedPresentation = synced }
    }
}
