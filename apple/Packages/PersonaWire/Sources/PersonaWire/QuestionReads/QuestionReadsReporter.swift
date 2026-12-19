import Foundation

/// Keeps optimistic read marks and serializes their sync per session. Own one reporter per paired Hub and chat lifecycle owner.
public actor QuestionReadsReporter {
    /// Create one per opening so callbacks from an earlier visit cannot mark the current conversation.
    public nonisolated struct Conversation: Equatable, Sendable {
        public let session: AgentRef
        private let opening = UUID()

        public init(session: AgentRef) {
            self.session = session
        }
    }

    public nonisolated struct Snapshot: Equatable, Sendable {
        /// When read tracking began on the Hub, or the first local open for a Hub without the route.
        public let since: Date?
        public let ids: Set<QuestionReadID>
        public let isLocalOnly: Bool
    }

    private final class Book {
        let openedAt: Date
        var since: Date?
        var read: Set<QuestionReadID> = []
        var pending: Set<QuestionReadID> = []
        var isLocalOnly = false
        var needsLoad = true
        var workRequested = false
        var worker: Task<Void, Never>?

        init(openedAt: Date) {
            self.openedAt = openedAt
        }
    }

    private let client: QuestionReadsClient
    private var books: [AgentRef: Book] = [:]
    private var current: Conversation?
    private var isActive = false

    public init(client: QuestionReadsClient) {
        self.client = client
    }

    /// A new opening refreshes the Hub's marks before posting any locally pending IDs.
    public func open(_ conversation: Conversation, isActive: Bool, at time: Date = .now) {
        if current == conversation {
            setConversationActive(isActive, for: conversation)
            return
        }
        current = conversation
        self.isActive = isActive
        let book = books[conversation.session] ?? Book(openedAt: time)
        books[conversation.session] = book
        book.needsLoad = true
        scheduleSync(conversation.session, book)
    }

    public func setConversationActive(_ active: Bool, for conversation: Conversation) {
        guard current == conversation, isActive != active, let book = books[conversation.session] else { return }
        isActive = active
        scheduleSync(conversation.session, book)
    }

    public func close(_ conversation: Conversation) {
        guard current == conversation else { return }
        current = nil
        isActive = false
    }

    /// Retains new IDs before returning. A later mark, including a repeated one, can retry a failed send.
    public func markRead(_ ids: [QuestionReadID], in conversation: Conversation) {
        guard current == conversation, isActive, !ids.isEmpty, let book = books[conversation.session] else { return }
        for id in ids {
            if book.read.insert(id).inserted && !book.isLocalOnly {
                book.pending.insert(id)
            }
        }
        scheduleSync(conversation.session, book)
    }

    public func snapshot(for session: AgentRef) -> Snapshot? {
        guard let book = books[session] else { return nil }
        return Snapshot(since: book.since, ids: book.read, isLocalOnly: book.isLocalOnly)
    }

    private func scheduleSync(_ session: AgentRef, _ book: Book) {
        guard isActive, !book.isLocalOnly, book.needsLoad || !book.pending.isEmpty else { return }
        book.workRequested = true
        guard book.worker == nil else { return }
        book.worker = Task { await sync(session) }
    }

    private func sync(_ session: AgentRef) async {
        guard let book = books[session] else { return }
        defer { book.worker = nil }

        // A request already on the wire can finish after a switch. Its result belongs to this book alone.
        while current?.session == session, isActive {
            book.workRequested = false
            do {
                if book.needsLoad {
                    book.needsLoad = false
                    do {
                        let loaded = try await client.load(session)
                        let ids = loaded.ids.compactMap(QuestionReadID.init)
                        book.since = loaded.since
                        book.read.formUnion(ids)
                        book.pending.subtract(ids)
                    } catch {
                        book.needsLoad = true
                        throw error
                    }
                } else {
                    let batch = Array(book.pending.prefix(QuestionReadsClient.batchLimit))
                    guard !batch.isEmpty else { return }
                    try await client.post(batch, in: session)
                    book.pending.subtract(batch)
                }
            } catch let failure as QuestionReadsClient.HTTPFailure where failure.isUnsupported {
                // A 404 can also mean an unknown machine. Keep this decision scoped to the session.
                book.isLocalOnly = true
                book.since = book.since ?? book.openedAt
                book.pending.removeAll()
                return
            } catch {
                // A mark or reopen may have arrived during the failed request. Otherwise wait for the next event.
                guard book.workRequested else { return }
            }
        }
    }

    // Deterministic completion for package tests of the background worker.
    func waitForIdle(_ session: AgentRef) async {
        await books[session]?.worker?.value
    }
}
