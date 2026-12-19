import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct ChatCacheIsolationTests {
    private let session = SessionKey(machineID: "fixture", sessionID: UUID().uuidString)
    private var other: SessionKey { SessionKey(group: "other", machineID: session.machineID, sessionID: session.sessionID) }

    private func chat(_ key: SessionKey) -> ChatStore {
        let store = ChatStore(key: key)
        store.stopCaching()
        return store
    }

    private func exchange(_ words: String) -> [Item] {
        [RebuildTests.item(1, "user", .text, text: "Ask " + words),
         RebuildTests.item(2, "assistant", .text, text: "Answer " + words),
         RebuildTests.item(3, "user", .text, text: "Next")]
    }

    private func waitForBlocks(_ store: ChatStore) async throws {
        while store.isRebuilding { try await Task.sleep(for: .milliseconds(5)) }
    }

    private func lines(_ blocks: [ChatBlock]) -> [ChatLine] {
        ChatLines(openWork: []).build(blocks, live: nil)
    }

    @Test func normalAndFrozenProjectionsKeepTheirHubAndIgnoreAppendsPastTheCut() async throws {
        let scratch = ChatScratch()
        let a = chat(session), b = chat(other)
        a.merge(exchange("one"))
        b.merge(exchange("two"))
        try await waitForBlocks(a)
        try await waitForBlocks(b)
        #expect(ChatScratch.Transcript(a, frozenCut: nil) != ChatScratch.Transcript(b, frozenCut: nil))
        let frozen = ChatScratch.Transcript(a, frozenCut: 3)
        #expect(frozen != ChatScratch.Transcript(b, frozenCut: 3))
        #expect(scratch.frozenBlocks(in: a, cut: 3) == a.blocks)
        #expect(scratch.frozenBlocks(in: b, cut: 3) == b.blocks)
        #expect(a.blocks != b.blocks)
        scratch.finishPrewarm(.init(a), in: a)
        #expect(scratch.itemsToPrewarm(in: a).isEmpty)
        #expect(scratch.itemsToPrewarm(in: b) == b.items)

        let more = RebuildTests.item(4, "assistant", .text, text: "Behind the cut")
        a.merge([more])
        try await waitForBlocks(a)
        #expect(ChatScratch.Transcript(a, frozenCut: 3) == frozen)
        #expect(scratch.itemsToPrewarm(in: a) == [more])
    }

    @Test func sameIDReplacementWithdrawalAndResetInvalidateTheSettledPrefix() async throws {
        let store = chat(session), scratch = ChatScratch()
        let first = exchange("old")
        store.merge(first)
        try await waitForBlocks(store)
        let initialIDs = lines(store.blocks).map(\.id)
        let normal = ChatScratch.Transcript(store, frozenCut: nil)
        let frozen = ChatScratch.Transcript(store, frozenCut: 3)
        #expect(scratch.frozenBlocks(in: store, cut: 3) == store.blocks)
        scratch.finishPrewarm(.init(store), in: store)
        let replacement = exchange("new")[1]
        store.merge([replacement])
        #expect(scratch.itemsToPrewarm(in: store) == [replacement])
        #expect(frozen != ChatScratch.Transcript(store, frozenCut: 3))
        let changed = scratch.frozenBlocks(in: store, cut: 3)
        #expect(changed == ChatStore.rebuild([first[0], replacement, first[2]], settled: nil).blocks)
        try await waitForBlocks(store)
        #expect(normal != ChatScratch.Transcript(store, frozenCut: nil))
        #expect(changed == store.blocks)
        #expect(lines(changed).map(\.id) == initialIDs)

        var withdrawn = first[0]
        withdrawn.withdrawn = true
        scratch.finishPrewarm(.init(store), in: store)
        store.merge([withdrawn])
        #expect(scratch.itemsToPrewarm(in: store).isEmpty)
        try await waitForBlocks(store)
        #expect(!lines(store.blocks).contains { $0.id == withdrawn.id })
        #expect(scratch.frozenBlocks(in: store, cut: 3) == store.blocks)

        for history in ["branch-one", "branch-two"] {
            let page = exchange(history)
            store.replace(with: page, hasMore: false, span: .init(history: history, to: 3))
            try await waitForBlocks(store)
            #expect(store.blocks == ChatStore.rebuild(page, settled: nil).blocks)
            #expect(scratch.frozenBlocks(in: store, cut: 3) == store.blocks)
            #expect(scratch.itemsToPrewarm(in: store) == page)
            scratch.finishPrewarm(.init(store), in: store)
        }
    }

    @Test func clearingHistoryCannotReuseThePreviousFrozenRowsOrWarmCursor() async throws {
        let store = chat(session), scratch = ChatScratch()
        store.merge(exchange("before"))
        try await waitForBlocks(store)
        let pass = ChatScratch.WarmKey(store)
        scratch.finishPrewarm(pass, in: store)
        let old = scratch.frozenBlocks(in: store, cut: 3)
        let span = ItemSpan(history: "cleared", to: 3, clearFloorSeq: 0)
        #expect(store.adoptClearBoundary(span))
        #expect(store.blocks.isEmpty)
        #expect(scratch.frozenBlocks(in: store, cut: 0).isEmpty)
        let page = exchange("after")
        store.merge(page)
        try await waitForBlocks(store)
        scratch.finishPrewarm(pass, in: store)
        #expect(scratch.itemsToPrewarm(in: store) == page)
        #expect(store.blocks != old)
        #expect(scratch.frozenBlocks(in: store, cut: 3) == ChatStore.rebuild(page, settled: nil).blocks)
    }

    @Test func sameShapeHistoricalPayloadCanReplaceTheSameBranch() {
        let controller = ChatRewindEditController()
        let selection = BranchSelection(groupID: "versions", branchID: "archived")
        controller.useBranchSession(session)
        controller.selectedBranch = selection
        let scope = RowMemo.scope(session)
        var previous = controller.payloadRevision
        for words in ["past", "edit"] {
            let page = exchange(words)
            controller.branchPayloads[selection.branchID] = ConversationBranch(
                branchID: selection.branchID, groupID: selection.groupID, items: page)
            let projection = controller.projection(activeItems: exchange("live"), activeFeed: [], tailBranches: [], key: session)
            #expect(controller.payloadRevision != previous)
            previous = controller.payloadRevision
            #expect(projection.visibleItems == page)
            RowMemo.prewarm(page, scope: scope)
            let key = RowMemo.renderKey(scope, projection.visibleItems[1])
            #expect(RowMemo.assistant(key) { _ in AssistantRowText("miss") }.paths.source == "Answer " + words)
        }
        let unrelated = controller.projection(activeItems: exchange("live"), activeFeed: [], tailBranches: [], key: other)
        #expect(!unrelated.viewingHistory)
        #expect(unrelated.visibleItems == exchange("live"))
        controller.resetForSessionSwitch()
        #expect(controller.branchPayloads.isEmpty)
        #expect(!controller.viewingHistory)
    }

    @Test func userMarkdownPartsAndToolArgumentsFollowOnlyTheirOwnInput() throws {
        let scopes = [RowMemo.scope(session), RowMemo.scope(other)]
        var keys: [String] = []
        var lineIDs: [String] = []
        for (scope, word) in [(scopes[0], "alpha"), (scopes[1], "bravo"), (scopes[0], "gamma")] {
            let user = RebuildTests.item(1, "user", .text, text: word)
            let text = String(repeating: "**" + word + "** is the current answer.\n\n", count: 90)
            let reply = RebuildTests.item(2, "assistant", .text, text: text)
            var call = RebuildTests.item(3, "assistant", .toolUse, tool: "call")
            call.toolName = "example"
            call.toolInput = .object(["value": .string(word)])
            RowMemo.prewarm([user, reply, call], scope: scope)
            let key = RowMemo.renderKey(scope, reply)
            keys.append(key)
            #expect(RowMemo.user(RowMemo.renderKey(scope, user)) { _ in UserRowText("miss") }.shown == word)
            #expect(RowMemo.assistant(key) { _ in AssistantRowText("miss") }.paths.source.contains(word))
            #expect(ToolTextMemo.input(call, scope: scope).contains(word))
            #expect(ToolTextMemo.arguments(call, scope: scope).first?.value == word)
            let parts = ChatLines.splitAnswers([.row(.assistant(reply))])
            try #require(parts.count > 1)
            if lineIDs.isEmpty { lineIDs = parts.map(\.id) }
            #expect(parts.map(\.id) == lineIDs)
            for index in parts.indices {
                let partKey = AnswerPartMemo.key(key, index)
                #expect(RowMemo.assistant(partKey) { _ in AssistantRowText("miss") }.paths.source.contains(word))
            }
        }
        #expect(Set(keys).count == 3)
        #expect(RowMemo.assistant(keys[1]) { _ in AssistantRowText("miss") }.paths.source.contains("bravo"))
    }

    @Test func lateWarmCannotReplaceNewerOutputOrAdvanceItsCursor() async throws {
        let store = chat(session), scratch = ChatScratch()
        store.merge(exchange("old"))
        let old = ChatScratch.WarmKey(store)
        let pending = scratch.itemsToPrewarm(in: store)
        let scope = RowMemo.scope(session)
        let (gate, resume) = AsyncStream<Void>.makeStream()
        let late = Task.detached {
            for await _ in gate { RowMemo.prewarm(pending, scope: scope) }
        }
        store.merge(exchange("new"))
        try await waitForBlocks(store)
        RowMemo.prewarm(store.items, scope: scope)
        scratch.finishPrewarm(.init(store), in: store)
        resume.yield()
        resume.finish()
        await late.value
        scratch.finishPrewarm(old, in: store)
        #expect(scratch.itemsToPrewarm(in: store).isEmpty)
        let key = RowMemo.renderKey(scope, store.items[0])
        #expect(RowMemo.user(key) { _ in UserRowText("miss") }.shown == "Ask new")
        let answer = RowMemo.renderKey(scope, store.items[1])
        #expect(RowMemo.assistant(answer) { _ in AssistantRowText("miss") }.paths.source == "Answer new")
    }
}
