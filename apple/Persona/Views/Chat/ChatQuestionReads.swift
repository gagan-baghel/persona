import Foundation
import PersonaWire
#if os(iOS)
import SwiftUI
import UIKit
#endif

nonisolated struct ChatQuestionReadRoute: Equatable {
    let key: SessionKey
    let hub: UUID?
    let isActive: Bool
}

nonisolated struct ChatQuestionReadTarget: Hashable, Sendable {
    let id: QuestionReadID
    let answeredAt: Date?

    init?(inputID: String, answeredAt: Date?) {
        let entry = inputID.prefix { $0 != "#" }
        guard let id = QuestionReadID(String(entry)) else { return nil }
        self.id = id
        self.answeredAt = answeredAt
    }
}

#if os(iOS)
extension ChatLine {
    var questionReadPart: ChatQuestionReadLayout.Part? {
        guard let questionRead else { return nil }
        switch content {
        case .row(.assistant):
            return .init(target: questionRead, firstID: id, lastID: id)
        case .answerPart(let item, _, _, let count):
            return .init(target: questionRead, firstID: item.id, lastID: Self.answerPartID(item.id, index: count - 1))
        default:
            return nil
        }
    }
}
#endif

/// One reporter for a paired Hub group. A page's opening has its own token even when the session is reopened.
@MainActor final class ChatQuestionReads {
    typealias Conversation = QuestionReadsReporter.Conversation
    let id = UUID()
    private var api: (@MainActor @Sendable () -> APIClient?)?
    private var current: Conversation?
    private var active = false
    private var reported: Set<QuestionReadID> = []
    private var tail: Task<Void, Never>?

    private(set) lazy var reporter = QuestionReadsReporter(client: QuestionReadsClient { [weak self] request in
        guard let client = await self?.client() else { throw CancellationError() }
        do {
            return try await client.request(request.method.rawValue, request.percentEncodedPath, body: request.body)
        } catch let error as APIError {
            throw QuestionReadsClient.HTTPFailure(status: error.status)
        }
    })

    init(api: @escaping @MainActor @Sendable () -> APIClient?) {
        self.api = api
    }

    private var isPaired: Bool { api != nil }

    private func client() -> APIClient? {
        guard var client = api?() else { return nil }
        if let route = client.requestRoute {
            client.requestRoute = { [weak self] in
                // A route lookup started on the old pairing may finish after the hub has been replaced.
                let config = try await route()
                guard await self?.isPaired == true else { throw CancellationError() }
                return config
            }
        }
        return client
    }

    func open(_ key: SessionKey, isActive: Bool) -> Conversation {
        let conversation = Conversation(session: AgentRef(machine: MachineID(key.machineID), session: SessionID(key.sessionID)))
        if let current { close(current) }
        current = conversation
        active = isActive
        reported.removeAll(keepingCapacity: true)
        enqueue { await $0.open(conversation, isActive: isActive) }
        return conversation
    }

    func setConversationActive(_ active: Bool, for conversation: Conversation) {
        guard current == conversation, active != self.active else { return }
        self.active = active
        enqueue { await $0.setConversationActive(active, for: conversation) }
    }

    func close(_ conversation: Conversation) {
        guard current == conversation else { return }
        current = nil
        active = false
        enqueue { await $0.close(conversation) }
    }

    func retire() {
        api = nil
        if let current { close(current) }
    }

    func needsObservation(_ target: ChatQuestionReadTarget, in conversation: Conversation) -> Bool {
        current == conversation && active && !reported.contains(target.id)
    }

    func jump(_ target: ChatQuestionReadTarget, in conversation: Conversation) {
        guard needsObservation(target, in: conversation),
              QuestionReadVisibility.countsAsRead(.jump, isActive: active) else { return }
        mark([target], in: conversation)
    }

    func mark(_ targets: [ChatQuestionReadTarget], in conversation: Conversation) {
        guard current == conversation, active else { return }
        let new = targets.filter { reported.insert($0.id).inserted }
        guard !new.isEmpty else { return }
        enqueue { reporter in
            let snapshot = await reporter.snapshot(for: conversation.session)
            let ids = new.compactMap { target -> QuestionReadID? in
                if let answeredAt = target.answeredAt, let since = snapshot?.since, answeredAt < since { return nil }
                return target.id
            }
            await reporter.markRead(ids, in: conversation)
        }
    }

    // Capture both the actor and opening in event order, even when SwiftUI calls back several times in one turn.
    private func enqueue(_ work: @escaping @Sendable (QuestionReadsReporter) async -> Void) {
        let previous = tail, reporter = reporter
        tail = Task {
            await previous?.value
            await work(reporter)
        }
    }

    func drain() async { await tail?.value }
}

/// Non-observable state of the transcript's page. Tab visibility and scene activity have separate lifetimes.
@MainActor final class ChatQuestionReadDisplay {
    typealias Opening = (ChatQuestionReads, ChatQuestionReads.Conversation)

    private var shown = false
    private var hub: ChatQuestionReads?
    private var key: SessionKey?
    private var conversation: ChatQuestionReads.Conversation?

    func update(shown: Bool? = nil, key: SessionKey, hub: ChatQuestionReads?, isActive: Bool) {
        if let shown { self.shown = shown }
        let hub = self.shown ? hub : nil
        if self.hub !== hub || self.key != key {
            if let conversation { self.hub?.close(conversation) }
            self.hub = hub
            self.key = key
            conversation = hub?.open(key, isActive: isActive)
        } else if let conversation {
            hub?.setConversationActive(isActive, for: conversation)
        }
    }

    func opening(for key: SessionKey) -> Opening? {
        guard self.key == key, let hub, let conversation else { return nil }
        return (hub, conversation)
    }
}

/// Reads already laid-out bounds for drawn targets and the two ends of their answers.
@MainActor final class ChatQuestionReadLayout {
    nonisolated struct Part: Hashable, Sendable {
        let target: ChatQuestionReadTarget
        let firstID: String
        let lastID: String
    }

    nonisolated struct Placement {
        let top: CGFloat
        let bottom: CGFloat
        let part: Part

        init?(_ frame: CGRect, part: Part) {
            // Ignore the <= 1 pt spans that signal a collapsed lazy row (#22618).
            guard frame.height > 1 else { return nil }
            top = frame.minY
            bottom = frame.maxY
            self.part = part
        }
    }

    #if os(iOS)
    private struct Mounted {
        weak var view: ChatQuestionReadBounds.Marker?
    }

    private var mounted: [String: Mounted] = [:]
    private var scheduled: ChatQuestionReads.Conversation?
    private let boundsChanged: (ChatQuestionReadLayout) -> Void

    init(boundsChanged: @escaping (ChatQuestionReadLayout) -> Void = { _ in }) {
        self.boundsChanged = boundsChanged
    }

    func attach(_ view: ChatQuestionReadBounds.Marker, at id: String) {
        mounted[id] = Mounted(view: view)
        boundsChanged(self)
    }

    func detach(_ view: ChatQuestionReadBounds.Marker, at id: String) {
        if mounted[id]?.view === view { mounted[id] = nil }
    }

    func resized(_ view: ChatQuestionReadBounds.Marker, at id: String) {
        if mounted[id]?.view === view { boundsChanged(self) }
    }

    private func placement(_ id: String) -> Placement? {
        guard let view = mounted[id]?.view, let window = view.window, let part = view.part else { return nil }
        return Placement(view.convert(view.bounds, to: window), part: part)
    }

    func observe(
        _ drawn: [String], hub: ChatQuestionReads, in conversation: ChatQuestionReads.Conversation,
        latest: @escaping @MainActor () -> (drawn: [String], viewport: CGRect)?
    ) {
        guard scheduled != conversation, drawn.contains(where: { id in
            guard let part = mounted[id]?.view?.part else { return false }
            return hub.needsObservation(part.target, in: conversation)
        }) else { return }
        scheduled = conversation
        Task { [weak self] in
            guard let self, scheduled == conversation else { return }
            scheduled = nil
            guard let (drawn, viewport) = latest() else { return }
            let targets = Self.qualified(drawn, viewport: viewport, placement: placement) {
                hub.needsObservation($0, in: conversation)
            }
            hub.mark(targets, in: conversation)
        }
    }
    #endif

    static func qualified(
        _ drawn: [String], viewport: CGRect, placement: (String) -> Placement?,
        including: (ChatQuestionReadTarget) -> Bool = { _ in true }
    ) -> [ChatQuestionReadTarget] {
        guard viewport.height > 0 else { return [] }
        var spans: [Part: (top: CGFloat, bottom: CGFloat)] = [:]
        for id in drawn {
            guard let frame = placement(id), including(frame.part.target) else { continue }
            let part = frame.part
            let prior = spans[part]
            spans[part] = (min(prior?.top ?? frame.top, frame.top),
                           max(prior?.bottom ?? frame.bottom, frame.bottom))
        }
        let visible = QuestionReadVisibility.Bounds(top: viewport.minY, bottom: viewport.maxY)
        return spans.compactMap { part, drawnSpan in
            let first = placement(part.firstID).flatMap { $0.part == part ? $0 : nil }
            let last = part.firstID == part.lastID ? first : placement(part.lastID).flatMap { $0.part == part ? $0 : nil }
            if first == nil || last == nil {
                // A lazy endpoint need not exist yet. The measured span can only prove a read once it covers
                // half the viewport, the strictest threshold that the full answer could have.
                let shown = min(drawnSpan.bottom, viewport.maxY) - max(drawnSpan.top, viewport.minY)
                guard shown >= viewport.height * 0.5 else { return nil }
            }
            let answer = QuestionReadVisibility.Bounds(top: min(first?.top ?? drawnSpan.top, last?.top ?? drawnSpan.top, drawnSpan.top),
                                                       bottom: max(first?.bottom ?? drawnSpan.bottom, last?.bottom ?? drawnSpan.bottom, drawnSpan.bottom))
            return QuestionReadVisibility.countsAsRead(.visible(answer: answer, viewport: visible), isActive: true) ? part.target : nil
        }
    }
}

#if os(iOS)
/// A non-interactive background of a lazily mounted answer part. Scroll observations read its native frame on demand.
struct ChatQuestionReadBounds: UIViewRepresentable {
    let layout: ChatQuestionReadLayout
    let id: String
    let part: ChatQuestionReadLayout.Part

    func makeUIView(context: Context) -> Marker {
        let view = Marker()
        view.isUserInteractionEnabled = false
        return view
    }

    func updateUIView(_ view: Marker, context: Context) { view.bind(layout, id: id, part: part) }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: Marker, context: Context) -> CGSize? {
        guard let width = proposal.width, let height = proposal.height else { return nil }
        return CGSize(width: width, height: height)
    }

    static func dismantleUIView(_ view: Marker, coordinator: ()) { view.unbind() }

    final class Marker: UIView {
        private weak var layout: ChatQuestionReadLayout?
        private var id = ""
        private(set) var part: ChatQuestionReadLayout.Part?
        private var lastSize = CGSize.zero

        func bind(_ layout: ChatQuestionReadLayout, id: String, part: ChatQuestionReadLayout.Part) {
            guard self.layout !== layout || self.id != id || self.part != part else { return }
            unbind()
            self.layout = layout
            self.id = id
            self.part = part
            if window != nil { layout.attach(self, at: id) }
        }

        func unbind() {
            layout?.detach(self, at: id)
            layout = nil
            part = nil
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if window != nil {
                layout?.attach(self, at: id)
            } else {
                layout?.detach(self, at: id)
            }
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            guard bounds.size != lastSize else { return }
            lastSize = bounds.size
            layout?.resized(self, at: id)
        }
    }
}
#endif
