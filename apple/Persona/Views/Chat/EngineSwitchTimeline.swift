import Foundation
import Observation
import PersonaWire
#if canImport(PersonaAgentSwitch)
import PersonaAgentSwitch
#endif

/// Notice kind for an earlier `engine_history` leg that is unavailable or failed to load.
nonisolated enum EngineHistoryNoticeKind: Equatable, Sendable {
    case unavailable(engine: AgentSwitchEngine)
    case failed(sessionID: String, windowIndex: Int, error: String?)
}

/// Pure helpers for extracting `EngineHandoff` blocks from parsed `<persona-context>` refs and building multi-leg chat lines.
nonisolated enum EngineHandoffExtract {
    #if canImport(PersonaAgentSwitch)
    /// Recognizes an engine-switch handoff block from an already-unescaped `ContextRef`.
    static func handoff(from ref: ContextRef) -> EngineHandoff? {
        EngineHandoff(kind: ref.kind, attributes: ref.extra ?? [:], text: ref.text)
    }

    /// Separates recognized engine-switch handoffs from ordinary context refs so recognized handoffs replace the
    /// generic context chip while pasted/malformed blocks stay ordinary context chips.
    static func split(_ refs: [ContextRef]) -> (handoff: EngineHandoff?, ordinary: [ContextRef]) {
        var found: EngineHandoff?
        var ordinary: [ContextRef] = []
        ordinary.reserveCapacity(refs.count)
        for ref in refs {
            if found == nil, let recognized = handoff(from: ref) {
                found = recognized
            } else {
                ordinary.append(ref)
            }
        }
        return (found, ordinary)
    }

    /// Extracts a recognized `EngineHandoff` directly from a transcript item's raw text.
    static func handoff(in rawText: String?) -> EngineHandoff? {
        guard let rawText, rawText.contains("engine-switch") else { return nil }
        let parsed = ContextRef.parse(rawText)
        return split(parsed.refs).handoff
    }

    /// Inserts an `.engineSwitch` divider row immediately above every user message carrying a recognized handoff block.
    @MainActor
    static func insertDividers(_ lines: [ChatLine], sourceSessionID: String, idPrefix: String = "") -> [ChatLine] {
        var out: [ChatLine] = []
        out.reserveCapacity(lines.count)
        for line in lines {
            if case .row(.user(let item)) = line.content, let handoff = handoff(in: item.text) {
                let dividerID = "\(idPrefix)es-\(sourceSessionID)-\(item.id)"
                out.append(.engineSwitch(id: dividerID, handoff: handoff, item: item, sourceSessionID: sourceSessionID))
            }
            out.append(line)
        }
        return out
    }
    #endif
}

#if canImport(PersonaAgentSwitch)
/// Lazy multi-leg history controller backed by `EngineTimeline.stitch`.
/// Trivial `init()` (P3): owns per-leg transcripts and pagination cursors without polling or GeometryReader.
@MainActor
@Observable
final class EngineHistoryController {
    struct LegSource {
        var items: [Item] = []
        var state: HistorySourceState = .unloaded
        var history: String? = nil
        var error: String? = nil
    }

    private(set) var version = 0
    @ObservationIgnored private var scope = ""
    @ObservationIgnored private var generation: UInt64 = 0
    @ObservationIgnored private var sources: [String: LegSource] = [:]
    @ObservationIgnored private var loadingSessions: Set<String> = []
    @ObservationIgnored private var unfoldingFolds: Set<String> = []
    @ObservationIgnored private var foldOwnerByID: [String: String] = [:]

    init() {}

    static func historySignature(_ history: [AgentEngineLegFields]?) -> String {
        guard let history, !history.isEmpty else { return "" }
        return history.map { "\($0.sessionId.rawValue)@\($0.until)" }.joined(separator: "|")
    }

    static func scopeKey(key: SessionKey, history: [AgentEngineLegFields]?) -> String {
        "\(key.path)|\(Self.historySignature(history))"
    }

    func matchesScope(key: SessionKey, history: [AgentEngineLegFields]?) -> Bool {
        scope == Self.scopeKey(key: key, history: history)
    }

    /// Resets cached earlier legs when switching chats, hub groups, or when the session's `engine_history` changes.
    func syncScope(key: SessionKey, history: [AgentEngineLegFields]?) {
        let next = Self.scopeKey(key: key, history: history)
        guard next != scope else { return }
        scope = next
        generation &+= 1
        sources.removeAll()
        loadingSessions.removeAll()
        unfoldingFolds.removeAll()
        foldOwnerByID.removeAll()
        version &+= 1
    }

    func errorMessage(for sessionID: String) -> String? {
        sources[sessionID]?.error
    }

    func isFailed(_ sessionID: String) -> Bool {
        if case .failed = sources[sessionID]?.state { return true }
        return false
    }

    func sourceSessionID(forFold fold: Item) -> String? {
        foldOwnerByID[fold.id]
    }

    /// Stitches visible `engine_history` legs with the live session transcript into one flat `[ChatLine]` list,
    /// preserving the single `ForEach(stackRows)` layout and unique per-section row identities.
    func stitchedLines(
        session: Session,
        currentItems: [Item],
        currentState: HistorySourceState,
        liveLines: [ChatLine],
        builder: ChatLines,
        liveID: String?,
        streaming: Bool,
        splitAnswers: Bool
    ) -> (lines: [ChatLine], nextWindow: HistoryWindow?) {
        let timeline = stitch(session: session, currentItems: currentItems, currentState: currentState)
        let currentOccurrences = timeline.sections.count { $0.window.session.sessionID.rawValue == session.sessionID }
        var combined: [ChatLine] = []
        for section in timeline.visibleSections {
            let sid = section.window.session.sessionID.rawValue
            if section.window.isCurrent {
                let currentSectionLines: [ChatLine]
                if currentOccurrences <= 1 {
                    currentSectionLines = liveLines
                } else {
                    let blocks = ChatStore.rebuild(section.items, settled: nil).blocks
                    var built = ModelChanges.mark(builder.build(blocks, live: liveID, streaming: streaming))
                    if splitAnswers { built = ChatLines.splitAnswers(built) }
                    currentSectionLines = built
                }
                combined += EngineHandoffExtract.insertDividers(currentSectionLines, sourceSessionID: sid)
            } else {
                let prefix = "eh-\(section.window.index)-\(sid)/"
                if section.state == .unavailable, section.items.isEmpty {
                    combined.append(.engineHistoryNotice(id: "\(prefix)unavailable", kind: .unavailable(engine: section.window.engine)))
                } else if section.state == .failed {
                    combined.append(.engineHistoryNotice(
                        id: "\(prefix)failed",
                        kind: .failed(sessionID: sid, windowIndex: section.window.index, error: errorMessage(for: sid))
                    ))
                }
                if !section.items.isEmpty {
                    var legBuilder = builder
                    legBuilder.includeTurnChanges = false
                    legBuilder.childPlaces = []
                    legBuilder.childSessions = [:]
                    let blocks = ChatStore.rebuild(section.items, settled: nil).blocks
                    var legLines = ModelChanges.mark(legBuilder.build(blocks, live: nil, streaming: false))
                    if splitAnswers { legLines = ChatLines.splitAnswers(legLines) }
                    legLines = EngineHandoffExtract.insertDividers(legLines, sourceSessionID: sid, idPrefix: prefix)
                    combined += legLines.map { line in
                        line.id.hasPrefix(prefix) ? line : line.prefixed(by: prefix)
                    }
                }
            }
        }
        return (combined, timeline.next)
    }

    func stitch(
        session: Session,
        currentItems: [Item],
        currentState: HistorySourceState
    ) -> EngineTimeline<Item> {
        let switchSession = AgentSwitchAdapter.session(session)
        var map: [SessionID: HistorySource<Item>] = [
            SessionID(session.sessionID): HistorySource(items: currentItems, state: currentState),
        ]
        if scope == Self.scopeKey(key: session.key, history: session.engineHistory) {
            for (sid, leg) in sources where sid != session.sessionID {
                map[SessionID(sid)] = HistorySource(items: leg.items, state: leg.state)
            }
        }
        return EngineTimeline<Item>.stitch(
            current: switchSession,
            sources: map,
            id: \.id,
            timestamp: \.ts
        )
    }

    /// Loads the next older page for an earlier engine leg (`window.session.sessionID != currentSessionID`).
    @discardableResult
    func loadNext(window: HistoryWindow, machineRef: MachineRef, api: APIClient?) async -> Bool {
        await loadSession(sessionID: window.session.sessionID.rawValue, machineRef: machineRef, api: api)
    }

    /// Retries a failed earlier leg immediately.
    func retry(sessionID: String, machineRef: MachineRef, api: APIClient?) async {
        guard var leg = sources[sessionID], case .failed = leg.state else { return }
        leg.state = .unloaded
        leg.error = nil
        sources[sessionID] = leg
        version &+= 1
        _ = await loadSession(sessionID: sessionID, machineRef: machineRef, api: api)
    }

    @discardableResult
    private func loadSession(sessionID sid: String, machineRef: MachineRef, api: APIClient?) async -> Bool {
        guard let api, !loadingSessions.contains(sid) else { return false }
        let currentScope = scope
        let currentGen = generation
        var leg = sources[sid] ?? LegSource()
        if case .unavailable = leg.state { return false }
        if case .ready(hasMore: false) = leg.state { return false }
        let beforeSeq = leg.items.first?.seq
        loadingSessions.insert(sid)
        leg.state = .loading
        leg.error = nil
        sources[sid] = leg
        version &+= 1
        defer { loadingSessions.remove(sid) }

        let legKey = SessionKey(group: machineRef.group, machineID: machineRef.id, sessionID: sid)
        do {
            let page = try await api.items(legKey, beforeSeq: beforeSeq, turns: 2)
            guard !Task.isCancelled, scope == currentScope, generation == currentGen else { return false }
            var updated = sources[sid] ?? LegSource()
            if let existingHistory = updated.history, let pageHistory = page.history, existingHistory != pageHistory {
                return false
            }
            if updated.history == nil { updated.history = page.history }
            updated.items = Self.merge(existing: updated.items, incoming: page.items)
            for item in updated.items where item.fold != nil {
                foldOwnerByID[item.id] = sid
            }
            // Empty page ends pagination cleanly to avoid infinite retry loops.
            updated.state = .ready(hasMore: page.hasMore && !page.items.isEmpty)
            updated.error = nil
            sources[sid] = updated
            version &+= 1
            return true
        } catch {
            guard !Task.isCancelled, scope == currentScope, generation == currentGen else { return false }
            var updated = sources[sid] ?? LegSource()
            if error.isHistoryNotFound {
                updated.state = .unavailable
                updated.error = nil
            } else {
                updated.state = .failed
                updated.error = error.shown ?? error.localizedDescription
            }
            sources[sid] = updated
            version &+= 1
            return false
        }
    }

    /// Expands a folded work item belonging to an earlier leg using that leg's session ID.
    func expandFold(sessionID: String, fold: Item, machineRef: MachineRef, api: APIClient?) async throws {
        guard let api else { return }
        let foldKey = "\(sessionID)/\(fold.id)"
        guard !unfoldingFolds.contains(foldKey) else { return }
        let currentScope = scope
        let currentGen = generation
        unfoldingFolds.insert(foldKey)
        defer { unfoldingFolds.remove(foldKey) }

        let legKey = SessionKey(group: machineRef.group, machineID: machineRef.id, sessionID: sessionID)
        let unfolded = try await api.foldedWork(legKey, fold)
        guard !Task.isCancelled, scope == currentScope, generation == currentGen else { return }
        guard var leg = sources[sessionID] else { return }
        var merged = leg.items.filter { $0.id != fold.id }
        merged = Self.merge(existing: merged, incoming: unfolded)
        leg.items = merged
        sources[sessionID] = leg
        foldOwnerByID.removeValue(forKey: fold.id)
        version &+= 1
    }

    nonisolated static func merge(existing: [Item], incoming: [Item]) -> [Item] {
        var byID: [String: Item] = Dictionary(uniqueKeysWithValues: existing.map { ($0.id, $0) })
        for item in incoming {
            byID[item.id] = item
        }
        return byID.values.sorted { ($0.seq, $0.part) < ($1.seq, $1.part) }
    }
}
#endif
