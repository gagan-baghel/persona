import Foundation
import PersonaWire

@MainActor enum ChatUserNavigation {
    /// The initial navigator shows the latest 50 genuine inputs, not 50 transcript items or model turns.
    static let initialCount = 50

    /// Grow only when earlier history is read. The index, not a loaded page or a grouped bubble, owns the ordinal.
    static func marks(index: ChatUserInputIndex?, lines: [ChatLine], history: String?, revealingOlder: Bool) -> [EdgeMark] {
        let loaded = EdgeScrubState.marks(lines)
        guard let index, index.isValid, history == nil || index.history == history else { return loaded }
        let loadedBySequence = Dictionary(loaded.compactMap { mark in mark.seq.map { ($0, mark) } }, uniquingKeysWith: { first, _ in first })
        var first = max(0, index.total - initialCount)
        if revealingOlder, let older = index.inputs.firstIndex(where: { loadedBySequence[$0.seq] != nil }) {
            first = min(first, older)
        }
        return index.inputs.enumerated().dropFirst(first).map { offset, input in
            let loaded = loadedBySequence[input.seq]
            return EdgeMark(id: loaded?.id ?? input.id, text: loaded?.text ?? "", seq: input.seq, ordinal: offset + 1)
        }
    }

    /// Image-only inputs use an image-group line id rather than the hub's item id.
    static func lineID(for mark: EdgeMark, lines: [ChatLine]) -> String? {
        line(for: mark, lines: lines)?.id
    }

    static func line(for mark: EdgeMark, lines: [ChatLine]) -> ChatLine? {
        lines.first { line in
            if line.id == mark.id || line.holds(mark.id) { return true }
            if case .userImages(_, let images) = line.content {
                return images.contains { $0.seq == mark.seq }
            }
            return false
        }
    }
}

/// Coalesces and gates `GET /items?user_inputs=1&meta_only=1` refreshes for one open chat so multi-frame transcript
/// replays or rapid prompt bursts never cancel and restart in-flight HTTP requests (eliminating HTTP 499 storms),
/// and tab returns skip redundant refetches when the settled index already covers the current state (P9).
@MainActor final class ChatUserInputIndexLoader {
    nonisolated struct Trigger: Equatable, Sendable {
        var key: SessionKey
        var enabled: Bool
        var resets: Int
        var latestInputID: String?
        var history: String?
        var reloading: Bool
        var config: ServerConfig?
        var includeBeforeClear = false
    }

    nonisolated struct Result: Equatable, Sendable {
        var key: SessionKey
        var index: ChatUserInputIndex
    }

    private let settleDelay: Duration
    private let retryDelay: Duration
    private let maxAttempts: Int
    private let sleepFn: @MainActor (Duration) async throws -> Void

    private var latestTrigger: Trigger?
    private var triggerVersion = 0
    private var settledTrigger: Trigger?
    private var settledResult: Result?
    private var waiters: [UUID: CheckedContinuation<Void, Never>] = [:]

    init(
        settleDelay: Duration = .milliseconds(350),
        retryDelay: Duration = .seconds(3),
        maxAttempts: Int = 4,
        sleep: @escaping @MainActor (Duration) async throws -> Void = { try await Task.sleep(for: $0) }
    ) {
        self.settleDelay = settleDelay
        self.retryDelay = retryDelay
        self.maxAttempts = maxAttempts
        self.sleepFn = sleep
    }

    func note(_ trigger: Trigger) {
        guard latestTrigger != trigger else { return }
        latestTrigger = trigger
        triggerVersion &+= 1
        let pending = waiters
        waiters.removeAll()
        for continuation in pending.values {
            continuation.resume()
        }
    }

    func run(
        for key: SessionKey,
        fetch: @escaping @MainActor (SessionKey) async throws -> ChatUserInputIndex,
        reload: @escaping @MainActor (SessionKey) async -> Void,
        currentHistory: @escaping @MainActor () -> String?,
        apply: @escaping @MainActor (Result) -> Void
    ) async {
        while !Task.isCancelled {
            guard let initial = latestTrigger,
                  initial.key == key,
                  initial.enabled,
                  !initial.reloading,
                  initial.config != nil,
                  !isSettled(for: initial) else {
                await waitForUpdate()
                continue
            }

            // Wait for rapid replay/streaming bursts to settle before issuing a network request.
            var observedVersion = triggerVersion
            while !Task.isCancelled {
                if settleDelay > .zero {
                    try? await sleepFn(settleDelay)
                }
                guard !Task.isCancelled else { return }
                if triggerVersion == observedVersion { break }
                observedVersion = triggerVersion
                guard let next = latestTrigger,
                      next.key == key,
                      next.enabled,
                      !next.reloading,
                      next.config != nil,
                      !isSettled(for: next) else {
                    break
                }
            }

            guard !Task.isCancelled,
                  let active = latestTrigger,
                  active.key == key,
                  active.enabled,
                  !active.reloading,
                  active.config != nil,
                  !isSettled(for: active) else {
                continue
            }

            var requestTrigger = active
            var succeeded = false
            for attempt in 0..<maxAttempts {
                guard !Task.isCancelled else { return }
                do {
                    let index = try await fetch(key)
                    guard !Task.isCancelled else { return }
                    guard latestTrigger?.key == key, latestTrigger?.config == requestTrigger.config else { return }
                    guard latestTrigger?.includeBeforeClear == requestTrigger.includeBeforeClear,
                          latestTrigger?.resets == requestTrigger.resets else { break }
                    let liveHistory = currentHistory()
                    if let liveHistory, index.history != liveHistory {
                        await reload(key)
                        guard !Task.isCancelled else { return }
                        if let updated = latestTrigger, updated.key == key {
                            requestTrigger = updated
                        }
                        if requestTrigger.reloading { break }
                        continue
                    }
                    let result = Result(key: key, index: index)
                    settledResult = result
                    var settled = requestTrigger
                    settled.history = liveHistory ?? index.history
                    if let current = latestTrigger,
                       current.key == key,
                       current.config == requestTrigger.config,
                       current.resets == requestTrigger.resets,
                       current.history == nil || current.history == index.history,
                       let latestID = current.latestInputID,
                       Self.indexContains(index, entryID: latestID) {
                        settled.latestInputID = latestID
                    }
                    settledTrigger = settled
                    apply(result)
                    succeeded = true
                    break
                } catch {
                    guard !Task.isCancelled,
                          latestTrigger?.key == key,
                          latestTrigger?.config == requestTrigger.config,
                          attempt + 1 < maxAttempts else {
                        break
                    }
                    if retryDelay > .zero {
                        try? await sleepFn(retryDelay)
                    }
                }
            }

            if !succeeded {
                // A clear or history disclosure may have superseded the request while it was in flight.
                if latestTrigger?.resets != requestTrigger.resets || latestTrigger?.includeBeforeClear != requestTrigger.includeBeforeClear { continue }
                // Older/offline hubs retain the loaded-only navigator; wait until the trigger changes again.
                let failedVersion = triggerVersion
                while !Task.isCancelled && triggerVersion == failedVersion {
                    await waitForUpdate()
                }
            }
        }
    }

    private func isSettled(for trigger: Trigger) -> Bool {
        guard let settled = settledTrigger,
              let result = settledResult,
              settled.key == trigger.key,
              settled.config == trigger.config,
              settled.resets == trigger.resets,
              settled.includeBeforeClear == trigger.includeBeforeClear,
              result.key == trigger.key else {
            return false
        }
        if let history = trigger.history, result.index.history != history {
            return false
        }
        if settled.latestInputID == trigger.latestInputID {
            return true
        }
        guard let inputID = trigger.latestInputID else {
            return true
        }
        return Self.indexContains(result.index, entryID: inputID)
    }

    private static func indexContains(_ index: ChatUserInputIndex, entryID: String) -> Bool {
        index.inputs.contains { String($0.id.prefix { $0 != "#" }) == entryID }
    }

    private func waitForUpdate() async {
        guard !Task.isCancelled else { return }
        let id = UUID()
        await withTaskCancellationHandler {
            await withCheckedContinuation { continuation in
                if Task.isCancelled {
                    continuation.resume()
                } else {
                    waiters[id] = continuation
                }
            }
        } onCancel: { [weak self] in
            Task { @MainActor [weak self] in
                self?.cancelWaiter(id)
            }
        }
    }

    private func cancelWaiter(_ id: UUID) {
        waiters.removeValue(forKey: id)?.resume()
    }
}
