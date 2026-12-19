import Foundation
import Observation
import Testing
@testable import Persona
import PersonaWire

@MainActor
struct ChatStoreTests {
    private func item(_ seq: Int, _ kind: ItemKind, role: String = "assistant", text: String? = nil, tool: String? = nil, id: String? = nil) -> Item {
        Item(id: "\(seq)#0", seq: seq, ts: nil, role: role, kind: kind, text: text, toolUseID: id, toolName: tool, toolInput: nil, isError: nil, image: nil)
    }

    @Test func cachedTranscriptKeepsOnlyPublicExtensionViews() throws {
        let root = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let key = SessionKey(machineID: "fixture", sessionID: "cards")
        let copy = #"{"sections":[{"items":[{"type":"button","title":"Copy","action":{"id":"copy","copy":{"sensitive":true,"text":"private fixture"}}}]}]}"#
        let safe = ExtensionView(title: "Public view")
        var message = item(1, .text, text: "Before\n```persona-view\n" + copy + "\n```\nAfter")
        message.toolViews = [try JSONDecoder().decode(ExtensionView.self, from: Data(copy.utf8)), safe]
        ChatCache.save(key, items: [message], hasMore: false, in: root)
        let saved = try #require(ChatCache.load(key, in: root)?.items.first)
        #expect(saved.toolViews == [safe])
        #expect(saved.text?.hasPrefix("Before") == true && saved.text?.hasSuffix("After") == true)
        let file = root.appending(path: ChatCache.folder).appending(path: "fixture_cards.json")
        #expect(try !String(contentsOf: file, encoding: .utf8).contains("private fixture"))
    }

    @Test func liveTextPresenceDoesNotPublishEveryDelta() {
        let store = ChatStore(key: SessionKey(machineID: "test", sessionID: "reply-presence"))
        store.showLive("A")
        #expect(store.hasLiveText)
        nonisolated(unsafe) var changed = false
        withObservationTracking { _ = store.hasLiveText } onChange: { changed = true }
        store.showLive("A longer reply")
        #expect(!changed)
        store.showLive("")
        #expect(changed && !store.hasLiveText)
    }

    @Test func backgroundFlushAndLastUnsubscribeKeepTheNewestChatSnapshot() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        let key = SessionKey(machineID: "cache", sessionID: "flush")
        let store = model.chat(key)
        let owner = UUID(), another = UUID()
        model.subscribe(key, by: owner)
        model.subscribe(key, by: another)
        let first = item(1, .text, text: "First")
        store.apply([first], span: ItemSpan(history: "sample", from: 0, to: 1))
        model.flushChatCaches()
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder)?.items == [first])

        let second = item(2, .text, text: "Second")
        store.apply([second], span: ItemSpan(history: "sample", from: 1, to: 2))
        model.unsubscribe(key, by: owner)
        try await Task.sleep(for: .milliseconds(2200))
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder)?.covered == 1)
        store.apply([], span: ItemSpan(history: "sample", from: 2, to: 3)) // a line with no display item
        model.unsubscribe(key, by: another)
        await CacheWrites.drain()
        let reopened = ChatStore(key: key, cacheFolder: folder)
        #expect(reopened.items == [first, second])
        #expect(reopened.covered == 3)
    }

    @Test func queuedChatFlushesKeepTheirOrderAndSkipIdenticalBytes() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let key = SessionKey(machineID: "cache", sessionID: "order")
        let store = ChatStore(key: key, cacheFolder: folder)
        let first = item(1, .text, text: "First")
        let latest = item(2, .text, text: "Latest")
        store.apply([first], span: ItemSpan(history: "sample", from: 0, to: 1))
        store.flushCache()
        store.apply([latest], span: ItemSpan(history: "sample", from: 1, to: 2))
        store.flushCache()
        await CacheWrites.drain()
        let cached = try #require(ChatCache.load(key, in: folder))
        #expect(cached.items == [first, latest] && cached.covered == 2)

        let file = folder.appending(path: ChatCache.folder).appending(path: "cache_order.json")
        let attrs = try FileManager.default.attributesOfItem(atPath: file.path)
        let inode = try #require(attrs[.systemFileNumber] as? NSNumber)
        ChatCache.save(key, items: cached.items, hasMore: cached.hasMore, history: cached.history, covered: cached.covered, in: folder)
        #expect(try FileManager.default.attributesOfItem(atPath: file.path)[.systemFileNumber] as? NSNumber == inode)
    }

    @Test func reopeningAnEvictedChatReadsItsQueuedSnapshotAndKeepsLaterItems() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        let key = SessionKey(machineID: "cache", sessionID: "reopen")
        let first = item(1, .text, text: "First")
        let second = item(2, .text, text: "Second")
        let third = item(3, .text, text: "Third")
        ChatCache.save(key, items: [first], hasMore: false, history: "sample", covered: 1, in: folder)
        let file = folder.appending(path: ChatCache.folder).appending(path: "cache_reopen.json")
        let originalBytes = try Data(contentsOf: file)
        let store = model.chat(key)
        let writerGate = DispatchSemaphore(value: 0)
        CacheWrites.enqueue { _ = writerGate.wait(timeout: .now() + 5) }
        defer { writerGate.signal() }

        store.apply([second], span: ItemSpan(history: "sample", from: 1, to: 2), backlog: true, hasMore: true)
        for index in 0..<AppModel.keptChats {
            _ = model.chat(SessionKey(machineID: "cache", sessionID: "other-\(index)"))
        }
        #expect(model.existingChat(key) == nil)
        #expect(try Data(contentsOf: file) == originalBytes, "eviction has submitted the write, but disk still has the older file")
        let reopened = model.chat(key)
        #expect(reopened !== store)
        #expect(reopened.items == [first, second])
        #expect(reopened.history == "sample" && reopened.covered == 2 && reopened.hasMore)

        reopened.apply([third], span: ItemSpan(history: "sample", from: 2, to: 3))
        reopened.flushCache()
        writerGate.signal()
        await CacheWrites.drain()
        let persisted = try #require(ChatCache.load(key, in: folder))
        #expect(persisted.items == [first, second, third])
        #expect(persisted.covered == 3)
    }

    @Test(arguments: [false, true])
    func replacingHistoryKeepsTheLastValidCacheUntilTheReplacementPageArrives(pendingOldSnapshot: Bool) async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let key = SessionKey(machineID: "cache", sessionID: "replacement")
        let first = item(1, .text, text: "Old first item")
        let second = item(2, .text, text: "Old second item")
        ChatCache.save(key, items: [first], hasMore: false, history: "old", covered: 1, in: folder)
        let store = ChatStore(key: key, cacheFolder: folder)
        if pendingOldSnapshot {
            // Leave a scheduled write that will read the store's state when it runs.
            store.apply([second], span: ItemSpan(history: "old", from: 1, to: 2))
        }

        let partial = item(4, .text, text: "Partial replacement")
        #expect(store.apply([partial], span: ItemSpan(history: "new", from: 3, to: 4)) == .reload)
        #expect(store.items.isEmpty)
        store.flushCache()
        await CacheWrites.drain()
        let firstReopen = ChatStore(key: key, cacheFolder: folder)
        let oldItems = pendingOldSnapshot ? [first, second] : [first]
        #expect(firstReopen.items == oldItems)
        #expect(firstReopen.history == "old" && firstReopen.covered == oldItems.count)

        // Another continuation arrived during the reload. It still cannot supply the missing baseline.
        store.apply([partial], span: ItemSpan(history: "new", from: 3, to: 4))
        store.flushCache()
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder)?.items == oldItems)

        let replacement = item(5, .text, text: "Replacement page")
        store.replace(with: [replacement], hasMore: false, span: ItemSpan(history: "new", from: nil, to: 5))
        store.flushCache()
        await CacheWrites.drain()
        let secondReopen = ChatStore(key: key, cacheFolder: folder)
        #expect(secondReopen.items == [replacement])
        #expect(secondReopen.history == "new" && secondReopen.covered == 5)

        store.replace(with: [], hasMore: false, span: ItemSpan(history: "empty", from: nil, to: 0))
        store.flushCache()
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder) == nil, "a confirmed empty page invalidates the old disk cache")
    }

    @Test func aQueuedChatRemovalHidesOldBytesAndFollowsOlderWrites() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let key = SessionKey(group: "test-group", machineID: "cache", sessionID: "remove")
        let old = item(1, .text, text: "First")
        ChatCache.save(key, items: [old], hasMore: false, in: folder)
        let store = ChatStore(key: key, cacheFolder: folder)
        let waitForRemoval = DispatchSemaphore(value: 0)
        CacheWrites.enqueue { _ = waitForRemoval.wait(timeout: .now() + 5) }
        store.apply([item(2, .text, text: "Second")], span: ItemSpan(history: "old", from: 1, to: 2))
        store.flushCache()
        ChatCache.queueRemoval(group: key.group, in: folder)
        #expect(ChatStore(key: key, cacheFolder: folder).items.isEmpty)
        waitForRemoval.signal()
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder) == nil)
    }

    @Test func groupsToolRunsAndAttachesResults() {
        let items = [
            item(1, .text, role: "user", text: "hi"),
            item(2, .thinking, text: "plan"),
            item(3, .toolUse, tool: "Bash", id: "a"),
            item(4, .toolResult, role: "user", text: "ok", id: "a"),
            item(5, .thinking, text: "next"),
            item(6, .toolUse, tool: "Read", id: "b"),
            item(7, .text, text: "done"),
        ]
        let rows = ChatStore.buildRows(items)
        #expect(rows.count == 4)
        guard case .tools(let steps) = rows[2] else { Issue.record("expected tools"); return }
        #expect(steps.count == 3)
        if case .call(let c) = steps[0] { #expect(c.result?.text == "ok") } else { Issue.record("expected call") }
    }

    /// `backlogBuilt` turns true only once the first backlog is in `blocks` (#597): a cold start with the chat cached looked
    /// for the saved reading place in the cache's lines, the page already merged, and gave up on it.
    @Test func backlogBuiltWaitsForTheBacklogsLines() async throws {
        let s = ChatStore(key: SessionKey(machineID: "test", sessionID: UUID().uuidString)) // nothing on disk
        s.merge([item(9, .text, role: "user", text: "最后一问"), item(10, .text, text: "最后一答")]) // the cache's tail
        try await Task.sleep(for: .milliseconds(200))
        #expect(!s.loadedOnce && !s.backlogBuilt)

        let page = (1...10).map { item($0, .text, role: $0 % 2 == 1 ? "user" : "assistant", text: "第 \($0) 条") }
        s.merge(page, backlog: true, hasMore: false)
        #expect(s.loadedOnce)
        #expect(!s.backlogBuilt && s.isRebuilding) // merged, its lines not built yet
        for _ in 0..<50 where !s.backlogBuilt { try await Task.sleep(for: .milliseconds(20)) }
        #expect(s.backlogBuilt && !s.isRebuilding)
        #expect(s.rows.count == 10) // built from the whole page
    }

    @Test func aBacklogWithNothingNewIsBuiltAtOnce() async throws {
        let s = ChatStore(key: SessionKey(machineID: "test", sessionID: UUID().uuidString))
        let items = [item(1, .text, role: "user", text: "问"), item(2, .text, text: "答")]
        s.merge(items)
        for _ in 0..<50 where s.rows.count < 2 { try await Task.sleep(for: .milliseconds(20)) }
        s.merge(items, backlog: true, hasMore: false) // the hub's page holds what the cache had: no rebuild comes
        #expect(s.backlogBuilt)
    }

    @Test func everyOlderCacheFolderIsRemovedNotOnlyThePreviousOne() throws {
        let base = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        defer { try? FileManager.default.removeItem(at: base) }
        let older = ["chats", "chats-v2", "chats-v11", "chats-v16"]
        let others = [ChatCache.folder, "chat-images", "chats-vX", "state"]
        for name in older + others {
            try FileManager.default.createDirectory(at: base.appending(path: name), withIntermediateDirectories: true)
        }
        ChatCache.removeOlderFolders(in: base)
        let left = try FileManager.default.contentsOfDirectory(atPath: base.path)
        #expect(Set(left) == Set(others))
    }

    @Test func duplicateCachedIDsDoNotCrashWhenBacklogRepeatsThem() throws {
        let key = SessionKey(machineID: "test", sessionID: UUID().uuidString)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let cached = item(1, .text, text: "cached")
        ChatCache.save(key, items: [cached, cached], hasMore: false, in: folder)
        let s = ChatStore(key: key, cacheFolder: folder)
        var fresh = cached
        fresh.text = "fresh"
        #expect(s.apply([fresh], span: ItemSpan(history: "h", from: nil, to: 1), backlog: true, hasMore: false) == .none)
        #expect(s.items.count == 1)
        #expect(s.items.first?.text == "fresh")
    }

    @Test func duplicateIDsInOneBacklogKeepTheNewestCopy() {
        let s = ChatStore(key: SessionKey(machineID: "test", sessionID: UUID().uuidString))
        let old = item(1, .text, text: "old")
        var newest = old
        newest.text = "newest"
        s.merge([old, newest], backlog: true, hasMore: false)
        #expect(s.items.count == 1)
        #expect(s.items.first?.text == "newest")
    }

    @Test func duplicateCachedIDsKeepTheNewestCopyBeforeAnEmptyMerge() throws {
        let key = SessionKey(machineID: "test", sessionID: UUID().uuidString)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        var old = item(1, .text, text: "old")
        old.supervisionUser = true
        var newest = old
        newest.text = "newest"
        newest.supervisionUser = nil
        ChatCache.save(key, items: [old, newest], hasMore: false, in: folder)
        let s = ChatStore(key: key, cacheFolder: folder)
        s.merge([])
        #expect(s.items.count == 1)
        #expect(s.items.first?.text == "newest")
        #expect(s.items.first?.supervisionUser == true)
    }

    @Test func interleavedDuplicateCacheRestoresTranscriptOrder() async throws {
        let key = SessionKey(machineID: "test", sessionID: UUID().uuidString)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let old = item(1, .text, role: "user", text: "old")
        let answer = item(2, .text, text: "answer")
        var newest = old
        newest.text = "newest"
        ChatCache.save(key, items: [old, answer, newest], hasMore: false, in: folder)
        let s = ChatStore(key: key, cacheFolder: folder)
        s.merge([])
        #expect(s.items.map(\.id) == ["1#0", "2#0"])
        for _ in 0..<50 where s.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(!s.isRebuilding)
        #expect(s.rows.count == 2)
        guard s.rows.count == 2, case .user(let question) = s.rows[0], case .assistant(let builtAnswer) = s.rows[1] else {
            Issue.record("expected the question before its answer")
            return
        }
        #expect(question.text == "newest")
        #expect(builtAnswer.text == "answer")
    }

    @Test func reconnectReplayKeepsToolResultsAndImagesUnique() async throws {
        let key = SessionKey(machineID: "test", sessionID: UUID().uuidString)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let call = item(1, .toolUse, tool: "Read", id: "tool")
        let result = item(2, .toolResult, role: "user", text: "ok", id: "tool")
        var picture = item(3, .image, role: "user", id: "tool")
        picture.image = ImagePayload(mime: "image/png", data: "")
        picture.image?.lazy = true
        let answer = item(4, .text, text: "done")
        let replay = [call, result, picture, answer]
        ChatCache.save(key, items: replay + replay, hasMore: false, in: folder)
        let s = ChatStore(key: key, cacheFolder: folder)
        let span = ItemSpan(history: "h", from: nil, to: 4)
        #expect(s.apply(replay, span: span, backlog: true, hasMore: false) == .none)
        #expect(s.apply(replay, span: span, backlog: true, hasMore: false) == .none)
        for _ in 0..<50 where s.isRebuilding || !s.backlogBuilt { try await Task.sleep(for: .milliseconds(20)) }
        #expect(s.backlogBuilt && !s.isRebuilding)
        #expect(s.items.map(\.id) == ["1#0", "2#0", "3#0", "4#0"])
        #expect(s.images.count == 1)
        #expect(s.images.first?.ref == ImageRef.make(key, item: picture.id))
        #expect(s.rows.count == 2)
        guard let firstRow = s.rows.first, case .tools(let steps) = firstRow else { Issue.record("expected tools"); return }
        #expect(steps.count == 1)
        guard let firstStep = steps.first, case .call(let built) = firstStep else { Issue.record("expected call"); return }
        #expect(built.result?.text == "ok")
        #expect(built.images.count == 1)
    }

    @Test func parsesSpinnerAndOptions() {
        let screen = """
        ⏺ Working on it
        ✻ Cogitating… (12s · ↓ 3.2k tokens · esc to interrupt)
        ──────────────────────────────────────────
        ❯ 1. Yes
          2. No, exit
        """
        #expect(ScreenParser.spinner(screen) == "Cogitating… (12s · ↓ 3.2k tokens)")
        let opts = ScreenParser.options(screen)
        #expect(opts.map(\.key) == ["1", "2"])
        #expect(opts.first?.selected == true)
    }

    @Test func pairURL() {
        let c = ServerConfig(pairURL: "persona://pair?url=http%3A%2F%2Fhost%3A18660&token=abc")
        #expect(c?.url.absoluteString == "http://host:18660")
        #expect(c?.token == "abc")
    }

    @Test func goDates() {
        #expect(JSON.parseDate("2026-10-24T11:15:05.251344371Z") != nil)
        #expect(JSON.parseDate("2026-10-24T11:15:05Z") != nil)
        #expect(JSON.parseDate("0001-01-01T00:00:00Z")?.isMeaningful == false)
    }
}

struct FilePathTests {
    @Test func keepsTildeAndFindsPaths() {
        let text = "cat > ~/.config/systemd/user/personad.service 并读 /tmp/persona-tasks/05-image-viewer.md 和 ios/Persona/Foo.swift，网址 https://example.com/a/b 不算"
        let paths = FilePaths.find(in: text)
        #expect(paths == ["~/.config/systemd/user/personad.service", "/tmp/persona-tasks/05-image-viewer.md", "ios/Persona/Foo.swift"])
        #expect(FilePaths.find(in: "模型 deepseek/v4.1-flash-chain 和 model_hub/es1_orange_o50").isEmpty)
    }
}

@MainActor
struct TurnTests {
    private func item(_ seq: Int, _ kind: ItemKind, role: String = "assistant", text: String? = nil, tool: String? = nil, id: String? = nil, queued: Bool? = nil) -> Item {
        Item(id: "\(seq)#0", seq: seq, ts: nil, role: role, kind: kind, text: text, toolUseID: id, toolName: tool, toolInput: nil, isError: nil, image: nil, queued: queued)
    }

    @Test func finishedTurnGathersQueuedMessagesAndKeepsTheLastAnswer() {
        let items = [
            item(1, .text, role: "user", text: "do it"),
            item(2, .text, text: "你好，我先看看"),
            item(3, .toolUse, tool: "Bash", id: "a"),
            item(4, .toolResult, role: "user", text: "ok", id: "a"),
            item(5, .text, role: "user", text: "also this", queued: true),
            item(6, .thinking, text: "hmm"),
            item(7, .toolUse, tool: "Read", id: "b"),
            item(8, .text, text: "done: here is the result"),
            item(9, .recap, role: "system", text: "recap"),
            item(10, .text, role: "user", text: "next"),
            item(11, .text, text: "sure"),
        ]
        let blocks = ChatBlock.build(ChatStore.buildRows(items))
        #expect(blocks.count == 3)
        guard case .turn(let t) = blocks[0] else { Issue.record("turn expected"); return }
        #expect(t.users.count == 2)
        #expect(t.toolCount == 2)
        #expect(t.interimCount == 1)
        if case .assistant(let a) = t.answer { #expect(a.text == "done: here is the result") } else { Issue.record("answer") }
        if case .row(.recap) = blocks[1] {} else { Issue.record("recap stays standalone") }
    }

    @Test func compactionMidTurnDoesNotSplitIt() {
        let items = [
            item(1, .text, role: "user", text: "do it"),
            item(2, .toolUse, tool: "Bash", id: "a"),
            item(3, .notice, role: "system", text: "上下文已压缩"),
            item(4, .toolUse, tool: "Read", id: "b"),
            item(5, .text, text: "done"),
        ]
        let blocks = ChatBlock.build(ChatStore.buildRows(items))
        #expect(blocks.count == 1)
        guard case .turn(let t) = blocks[0] else { Issue.record("turn expected"); return }
        #expect(t.users.count == 1)
        #expect(t.toolCount == 2)
    }

    @Test func bubbleHidesTheImageNote() {
        #expect(UserBubble.display("看这个\n\n相关图片：/a/1.jpg、/a/2.jpg") == "看这个")
        #expect(UserBubble.display("看这个\n\n（我从手机发来了图片，请用 Read 查看：/a/1.jpg）") == "看这个")
        #expect(UserBubble.display("相关图片：/a/1.jpg").isEmpty) // only photos: thumbnails, no bubble
        #expect(UserBubble.imagePaths("看这个\n\n相关图片：/a/1.jpg、/a/2.jpg") == ["/a/1.jpg", "/a/2.jpg"])
        #expect(UserBubble.imagePaths("看\n\n（我从手机发来了图片，请用 Read 查看：/a/1.jpg）") == ["/a/1.jpg"])
        #expect(UserBubble.imagePaths("没有图片").isEmpty)
        let tagged = "看这个\n\n<attached_images>\n/a/1.jpg\n/a/2.jpg\n</attached_images>"
        #expect(UserBubble.display(tagged) == "看这个")
        #expect(UserBubble.imagePaths(tagged) == ["/a/1.jpg", "/a/2.jpg"])
        // typed mid-sentence, not the note
        #expect(UserBubble.display("改成，相关图片：xx 就行") == "改成，相关图片：xx 就行")
    }

    @Test func cacheKeepsTheLastTwoExchanges() {
        let items = [
            item(1, .text, role: "user", text: "one"), item(2, .text, text: "a1"),
            item(3, .text, role: "user", text: "two"), item(4, .text, role: "user", text: "two more", queued: true),
            item(5, .text, text: "a2"),
            item(6, .text, role: "user", text: "three"), item(7, .text, text: "a3"),
        ]
        #expect(ChatCache.tail(items, turns: 2).map(\.seq) == [3, 4, 5, 6, 7])
    }

    /// Whether a subagent runs goes by its Agent call's result in the chat (#5602), not only by the hub's list: done once
    /// the result is in, whatever the list says; one sent to the background, once it reported back.
    @Test func aSubagentRunsUntilItsCallsResultIsIn() {
        let agent = Subagent(id: "x", sessionID: "s@x", toolUseID: "a", running: true)
        let asked = [item(1, .text, role: "user", text: "go"), item(2, .toolUse, tool: "Agent", id: "a")]
        #expect(agent.running(in: TaskIndex.build(asked)))
        let answered = asked + [item(3, .toolResult, role: "user", text: "found it", id: "a")]
        #expect(!agent.running(in: TaskIndex.build(answered))) // the list still says running: the result wins
        var stale = agent
        stale.running = false
        #expect(!stale.running(in: TaskIndex.build(asked))) // no result yet, its session not at work: the list's word
        #expect(stale.running(in: TaskIndex.build(asked), sessionWorks: true)) // …at work: it runs
        #expect(Subagent(id: "y", sessionID: "s@y", running: true).running(in: TaskIndex.build(answered))) // no call to go by

        // In the background: its receipt is a result, but it runs until its notice.
        let launched = asked + [item(3, .toolResult, role: "user", text: "Async agent launched successfully. agentId: x1", id: "a")]
        #expect(agent.running(in: TaskIndex.build(launched)))
        var done = item(4, .notice, role: "system", text: "Agent \"Explore\" completed")
        done.task = TaskNote(kind: "agent", status: "completed", title: "Explore", toolUseID: "a")
        #expect(!agent.running(in: TaskIndex.build(launched + [done])))
    }

    @Test func agentOverridesItsMutedSpace() {
        var p = Pins()
        p.spaces = ["server/app"]
        #expect(p.mutes(session: "server/a", space: "server/app"))         // muted by its space
        p = p.togglingMute(session: "server/a", space: "server/app")       // Unmute
        #expect(!p.mutes(session: "server/a", space: "server/app") && p.allowed == ["server/a"])
        #expect(p.mutes(session: "server/b", space: "server/app"))         // the others stay muted
        p = p.togglingMute(session: "server/a", space: "server/app")       // Mute again
        #expect(p.mutes(session: "server/a", space: "server/app") && p.sessions == ["server/a"] && p.allowed.isEmpty)
        p.spaces = []                                                       // space unmuted: own mute still holds
        #expect(p.mutes(session: "server/a", space: "server/app"))
        p = p.togglingMute(session: "server/a", space: "server/app")
        #expect(!p.mutes(session: "server/a", space: "server/app") && p.sessions.isEmpty && p.allowed.isEmpty)
    }

    @Test func noticeAfterARecapJoinsTheWork() {
        let items = [
            item(1, .text, role: "user", text: "go"), item(2, .text, text: "done"),
            item(3, .recap, role: "system", text: "recap"),
            item(4, .notice, role: "system", text: "Background command \"x\" completed (exit code 0)"),
            item(5, .text, text: "the command finished"),
        ]
        let blocks = ChatBlock.build(ChatStore.buildRows(items))
        #expect(blocks.count == 3) // turn, recap, a turn holding the notice in its work
        guard case .turn(let t) = blocks[2] else { Issue.record("turn expected"); return }
        #expect(t.users.isEmpty && t.process.count == 1)
        if case .assistant(let a) = t.answer { #expect(a.text == "the command finished") } else { Issue.record("answer") }
    }

    /// #9140: a background task that wakes the idle agent starts an exchange of its own. The turn before it had ended,
    /// so its last words stay its answer; the chat still ends on the newest words (#3783), now the woken exchange's.
    @Test func aBackgroundWakeOpensItsOwnExchange() {
        var wake = item(4, .notice, role: "system", text: "Background command \"Release\" completed (exit code 0)")
        wake.wake = true
        let summary = "All four are done and pushed; here is what changed and how to try each of them on the phone."

        // A full summary, then a short follow-up once the build is up: each is the answer of its own exchange.
        var items = [
            item(1, .text, role: "user", text: "go"), item(2, .toolUse, tool: "Bash", id: "a"),
            item(3, .text, text: summary),
            wake, item(5, .toolUse, tool: "Bash", id: "b"), item(6, .text, text: "build 42 is up"),
        ]
        var blocks = ChatBlock.build(ChatStore.buildRows(items))
        guard blocks.count == 2, case .turn(let a) = blocks[0], case .turn(let woken) = blocks[1] else { Issue.record("two turns \(blocks)"); return }
        if case .assistant(let i) = a.answer { #expect(i.text == summary) } else { Issue.record("answer") }
        #expect(a.wakes.isEmpty && a.ordered.map(\.id) == ["1#0", "tools-2#0", "3#0"])
        #expect(woken.users.isEmpty && woken.wakes.map(\.id) == [wake.id])
        if case .assistant(let i) = woken.answer { #expect(i.text == "build 42 is up") } else { Issue.record("answer") }
        #expect(woken.ordered.first?.id == wake.id && woken.ordered.last?.id == "6#0")
        #expect(!woken.process.contains { $0.id == "3#0" }) // the summary is no step of the woken work
        // Woken, at work, no new words yet: the answer before the wake is untouched, the new work is the woken exchange's.
        blocks = ChatBlock.build(ChatStore.buildRows(Array(items.prefix(5))))
        guard blocks.count == 2, case .turn(let before) = blocks[0], case .turn(let w) = blocks[1] else { Issue.record("two turns"); return }
        if case .assistant(let i) = before.answer { #expect(i.text == summary) } else { Issue.record("answer") }
        #expect(w.answer == nil && w.process.count == 2) // the wake, its tool

        // "Waiting for it", then the summary after the wake: the same split whichever words are longer.
        items = [
            item(1, .text, role: "user", text: "go"), item(2, .toolUse, tool: "Bash", id: "a"),
            item(3, .text, text: "waiting for the build"),
            wake, item(5, .toolUse, tool: "Bash", id: "b"), item(6, .text, text: summary),
        ]
        blocks = ChatBlock.build(ChatStore.buildRows(items))
        guard blocks.count == 2, case .turn(let b0) = blocks[0], case .turn(let b1) = blocks[1] else { Issue.record("two turns"); return }
        if case .assistant(let i) = b0.answer { #expect(i.text == "waiting for the build") } else { Issue.record("answer") }
        if case .assistant(let i) = b1.answer { #expect(i.text == summary) } else { Issue.record("answer") }
        #expect(b0.process.count == 1 && b1.process.count == 2) // its tool; the wake and its tool

        // Absorbed mid-turn (no wake): an ordinary turn, the last words are the answer.
        wake.wake = nil
        blocks = ChatBlock.build(ChatStore.buildRows(items.map { $0.seq == 4 ? wake : $0 }))
        guard blocks.count == 1, case .turn(let c) = blocks[0] else { Issue.record("one turn"); return }
        #expect(c.wakes.isEmpty)
        if case .assistant(let i) = c.answer { #expect(i.text == summary) } else { Issue.record("answer") }
    }

    /// The issue's timeline (#9140): a background check for A is still running when B is asked and answered in full;
    /// then its notifications wake the agent three times. Four final texts lie between the two messages, and each is
    /// the answer of its own exchange.
    @Test func theAnswerToANewerQuestionSurvivesLaterWakes() {
        func wake(_ seq: Int) -> Item {
            var n = item(seq, .notice, role: "system", text: "Background command \"Timetable check\" completed (exit code 0)")
            n.wake = true
            return n
        }
        let packing = "Pack a rain jacket, two shirts and walking shoes."
        let items = [
            item(1, .text, role: "user", text: "Check which trains run on Saturday."), item(2, .toolUse, tool: "Bash", id: "a"),
            item(3, .text, text: "The timetable check is running in the background."),
            item(4, .text, role: "user", text: "What should I pack for two days?"), item(5, .text, text: packing),
            wake(6), item(7, .toolUse, tool: "Bash", id: "b"), item(8, .text, text: "First result: the 08:10 runs on Saturday."),
            wake(9), item(10, .text, text: "Second result: the 10:40 runs too."),
            wake(11), item(12, .toolUse, tool: "Bash", id: "c"), item(13, .text, text: "All done: three trains run on Saturday."),
            item(14, .text, role: "user", text: "Thanks. Book the 08:10."),
        ]
        let turns = ChatBlock.build(ChatStore.buildRows(items)).compactMap { if case .turn(let t) = $0 { t } else { nil } }
        #expect(turns.map(\.id) == ["1#0", "4#0", "6#0", "9#0", "11#0", "14#0"])
        #expect(turns.map { $0.answer?.id } == ["3#0", "5#0", "8#0", "10#0", "13#0", nil])
        #expect(turns[1].process.isEmpty, "the answer to B is no step of any exchange's work")
        // The lines: B's answer is a reply row of its own, each woken exchange opens with its notice.
        let lines = ChatLines(openWork: []).build(ChatBlock.build(ChatStore.buildRows(items)), live: nil)
        let drawn = lines.map { line -> String in
            switch line.content {
            case .row(.user): "user"
            case .row(.assistant(let i)): "reply:" + i.id
            case .row(.notice(let i)): "notice:" + i.id
            case .work(let id, _, _, _, _): id
            default: "other"
            }
        }
        #expect(drawn == ["user", "w-1#0", "reply:3#0", "user", "reply:5#0", "notice:6#0", "w-6#0", "reply:8#0",
                          "notice:9#0", "reply:10#0", "notice:11#0", "w-11#0", "reply:13#0", "user"])
        for case .work(_, let steps, _, _, _) in lines.map(\.content) {
            #expect(!steps.contains { if case .text(let i) = $0 { i.id == "5#0" } else { false } })
        }
    }

    @Test func aWakeAfterARecapOpensItsExchangeAfterTheRecap() {
        var wake = item(4, .notice, role: "system", text: "Background command \"Release\" completed (exit code 0)")
        wake.wake = true
        let summary = "Agent tags and XML handling are done and pushed; the build is still packaging."
        let items = [
            item(1, .text, role: "user", text: "go"), item(2, .text, text: summary),
            item(3, .recap, role: "system", text: "recap"),
            wake, item(5, .toolUse, tool: "Bash", id: "b"), item(6, .text, text: "build 42 is up"),
        ]
        let blocks = ChatBlock.build(ChatStore.buildRows(items))
        // the exchange with its answer, the recap card where it was, then the woken exchange
        guard blocks.count == 3, case .turn(let t) = blocks[0], case .row(.recap) = blocks[1], case .turn(let woken) = blocks[2] else {
            Issue.record("shape \(blocks)"); return
        }
        if case .assistant(let a) = t.answer { #expect(a.text == summary) } else { Issue.record("answer") }
        if case .assistant(let a) = woken.answer { #expect(a.text == "build 42 is up") } else { Issue.record("answer") }
        #expect(t.wakes.isEmpty && woken.wakes.count == 1)
    }

    @Test func catchUpNeverEndsTheHistory() {
        let store = ChatStore(key: SessionKey(machineID: "test", sessionID: UUID().uuidString))
        store.merge((100...110).map { item($0, .text, text: "m\($0)") }, backlog: true, hasMore: true)
        #expect(store.hasMore)
        // A catch-up after since_seq (only newer items) saying "nothing older": not about our start, ignored.
        store.merge((111...112).map { item($0, .text, text: "m\($0)") }, backlog: true, hasMore: false)
        #expect(store.hasMore)
        // No answer at all (newer hubs omit it on catch-ups): unchanged.
        store.merge([item(113, .text, text: "m")], backlog: true, hasMore: Bool?.none)
        #expect(store.hasMore)
    }

    private func store() -> ChatStore { ChatStore(key: SessionKey(machineID: "test", sessionID: UUID().uuidString)) }
    private func texts(_ seqs: ClosedRange<Int>) -> [Item] { seqs.map { item($0, .text, text: "m\($0)") } }

    @Test func aBatchThatDoesNotContinueRevealsAHole() {
        let s = store()
        #expect(s.apply(texts(1...10), span: ItemSpan(history: "h", from: nil, to: 12), backlog: true, hasMore: false) == .none)
        #expect(s.covered == 12) // lines 11-12 had no items, still covered
        // Continues from 12: fine, and covered moves to its end.
        #expect(s.apply(texts(13...14), span: ItemSpan(history: "h", from: 12, to: 15)) == .none)
        #expect(s.covered == 15)
        // Starts after 20: lines 16-20 never came. Kept, but covered stays and the hole is to be fetched.
        #expect(s.apply(texts(21...22), span: ItemSpan(history: "h", from: 20, to: 22)) == .fill)
        #expect(s.covered == 15 && s.lastSeq == 22)
        // The fill: everything after 15, through 22.
        #expect(s.apply(texts(16...22), span: ItemSpan(history: "h", from: 15, to: 22)) == .none)
        #expect(s.covered == 22 && s.items.map(\.seq) == Array(1...10) + [13, 14] + Array(16...22)) // 11, 12, 15: no items
    }

    @Test func emptyBatchesMoveCoveredForward() {
        let s = store()
        s.apply(texts(1...3), span: ItemSpan(history: "h", from: nil, to: 3), backlog: true, hasMore: false)
        #expect(s.apply([], span: ItemSpan(history: "h", from: 3, to: 5)) == .none) // a title line, a mode line
        #expect(s.apply(texts(6...6), span: ItemSpan(history: "h", from: 5, to: 6)) == .none)
        #expect(s.covered == 6)
    }

    @Test func aCappedCatchUpAsksForTheRest() {
        let s = store()
        s.apply(texts(1...3), span: ItemSpan(history: "h", from: nil, to: 3), backlog: true, hasMore: false)
        #expect(s.apply(texts(4...9), span: ItemSpan(history: "h", from: 3, to: 9), backlog: true, moreAfter: true) == .fill)
        #expect(s.covered == 9)
    }

    @Test func anotherHistoryStartsOver() {
        let s = store()
        s.apply(texts(1...30), span: ItemSpan(history: "old", from: nil, to: 30), backlog: true, hasMore: false)
        // A page from the end of the replaced file: it is all there is.
        #expect(s.apply(texts(1...4), span: ItemSpan(history: "new", from: nil, to: 4), backlog: true, hasMore: false) == .none)
        #expect(s.items.map(\.seq) == Array(1...4) && s.covered == 4 && s.history == "new")
        // A continuing batch from yet another file: nothing here fits it, start from the latest page.
        #expect(s.apply(texts(9...9), span: ItemSpan(history: "newer", from: 8, to: 9)) == .reload)
        #expect(s.covered == 0)
    }

    @Test func aLatestPageThatDoesNotReachTheCacheReplacesIt() {
        let s = store()
        s.apply(texts(1...10), span: ItemSpan(history: "h", from: nil, to: 10), backlog: true, hasMore: true) // the old cache
        // Opened cold after several more exchanges: the latest page starts at 40, nothing in between is here.
        s.apply(texts(40...45), span: ItemSpan(history: "h", from: nil, to: 46), backlog: true, hasMore: true)
        #expect(s.items.map(\.seq) == Array(40...45))
        #expect(s.covered == 46 && s.hasMore)
        // One that overlaps is merged.
        s.apply(texts(44...48), span: ItemSpan(history: "h", from: nil, to: 48), backlog: true, hasMore: true)
        #expect(s.items.map(\.seq) == Array(40...48))
    }

    @Test func noFillBeforeABaseline() {
        let s = store()
        // A live push overtakes the subscribe backlog of an empty chat: no hole to fill from 0.
        #expect(s.apply(texts(50...51), span: ItemSpan(history: "h", from: 49, to: 51)) == .none)
        #expect(s.covered == 0)
        s.apply(texts(45...51), span: ItemSpan(history: "h", from: nil, to: 51), backlog: true, hasMore: true)
        #expect(s.covered == 51 && s.items.map(\.seq) == Array(45...51))
    }

    @Test func olderHubsWithoutSpansWorkAsBefore() {
        let s = store()
        #expect(s.apply(texts(1...3), span: ItemSpan(), backlog: true, hasMore: false) == .none)
        #expect(s.apply(texts(7...8), span: ItemSpan()) == .none)
        #expect(s.covered == 8)
        #expect(s.apply(texts(9...9), span: ItemSpan(), moreAfter: true) == .reload)
    }

    @Test func blocksOfALineSortNumerically() {
        let a = Item(id: "u#10", seq: 5, ts: nil, role: "user", kind: .image, text: nil, toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        let b = Item(id: "u#2", seq: 5, ts: nil, role: "user", kind: .text, text: "x", toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        #expect(ChatStore.ordered([a, b]).map(\.id) == ["u#2", "u#10"])
    }

    @Test func cacheTailKeepsWholeLines() {
        func it(_ id: String, _ seq: Int, _ role: String, _ kind: ItemKind) -> Item {
            Item(id: id, seq: seq, ts: nil, role: role, kind: kind, text: "t", toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        }
        // Line 3 is an image and then the user's words: the tail starts at the image, not halfway through the line.
        let items = [it("a#0", 1, "user", .text), it("b#0", 2, "assistant", .text), it("c#0", 3, "user", .image), it("c#1", 3, "user", .text),
                     it("d#0", 4, "assistant", .text)]
        #expect(ChatCache.tail(items, turns: 1).map(\.id) == ["c#0", "c#1", "d#0"])
    }

    @Test func shortPendingMessagesNeedTheirOwnCopy() {
        #expect(PendingMessage.same("好", "好"))
        #expect(!PendingMessage.same("好", "好的，我先看看日志再说"))
        #expect(PendingMessage.same("帮我看一下这个构建为什么失败", "帮我看一下这个构建为什么失败 [Image #1]"))
    }

    @Test func wakeSummaryReadsInChinese() {
        #expect(NoticeRow.wakeSummary("Background command \"Release master\" completed (exit code 0)") == ("后台命令完成 · Release master", false))
        #expect(NoticeRow.wakeSummary("Background command \"Build\" failed with exit code 65").failed)
        #expect(NoticeRow.wakeSummary("Agent \"Explore\" completed").text == "子 Agent 完成 · Explore")
        #expect(NoticeRow.wakeSummary("后台任务有更新").text == "后台任务有更新")
    }

    @Test func pendingMatchesTheTranscriptCopy() {
        #expect(PendingMessage.same("[Image #21]1 多了一个空格色块\n2 有的 agent", "1 多了一个空格色块 2 有的 agent"))
        #expect(PendingMessage.same("看这个", "看这个\n\n<attached_images>\n/a/1.jpg\n</attached_images>"))
        #expect(!PendingMessage.same("别的话", "看这个"))
        #expect(UserBubble.display("[Image #21]1 多了一个色块") == "1 多了一个色块")
    }

    @Test func cutOutputsKnowTheirWholeSize() throws {
        let json = #"{"id":"u1#0","seq":3,"role":"user","kind":"tool_result","text":"a\nb\n…（已截断，点开看全文，共 4874 字节）","full_size":4874}"#
        let it = try JSON.decoder.decode(Item.self, from: Data(json.utf8))
        #expect(it.fullSize == 4874 && it.cutText == "a\nb")
        let whole = try JSON.decoder.decode(Item.self, from: Data(#"{"id":"u1#0","seq":3,"role":"user","kind":"tool_result","text":"a\nb"}"#.utf8))
        #expect(whole.fullSize == nil && whole.cutText == "a\nb")
    }

    @Test func watchShowsMessagesWithoutMarkup() {
        let ref = ContextRef(kind: "context", title: "设计稿 \"v2\"", url: "https://example.com/d", text: "选中的文字")
        #expect(WatchText.shown(ref.xml + "\n\n看看这个") == "〔设计稿 \"v2\"〕\n看看这个")
        #expect(WatchText.shown("[Image #1] [Image #2] 这个按钮歪了\n\n<attached_images>\n/tmp/a.jpg\n</attached_images>") == "〔图片〕 这个按钮歪了\n〔图片〕")
        #expect(WatchText.shown("<pasted_content id=\"x\">长文本</pasted_content>") == "长文本")
        #expect(WatchText.shown("普通的话") == "普通的话")
        // Markdown's marks go; the words stay.
        #expect(WatchText.shown("## 支持 HEIC\n\n1. 用 `sips` 把 HEIC 转成 JPEG") == "支持 HEIC\n\n1. 用 sips 把 HEIC 转成 JPEG")
        #expect(WatchText.shown("**粗体**和*斜体*，看[文档](https://example.com/d)") == "粗体和斜体，看文档")
        #expect(WatchText.shown("- 一\n  - 二\n> 引用\n---\n```swift\nlet a = 1\n```") == "• 一\n  • 二\n引用\n\nlet a = 1")
        #expect(WatchText.shown("2 * 3 = 6，snake_case_name") == "2 * 3 = 6，snake_case_name")
    }

    @Test func timeoutsAreNotShown() {
        #expect(URLError(.timedOut).shown == nil)
        #expect(URLError(.cancelled).shown == nil)
        #expect(APIError(status: 504, message: "gateway timeout").shown == nil)
        #expect(APIError(status: 502, message: "node call: context deadline exceeded").shown == nil)
        #expect(APIError(status: 502, message: "machine offline").shown == "machine offline")
        #expect(URLError(.notConnectedToInternet).shown == nil)
        #expect(URLError(.cannotConnectToHost).isOffline)
        #expect(!URLError(.timedOut).isOffline)
        #expect(URLError(.badServerResponse).shown != nil)
    }

    @Test func subagentItemsComeFromTheSubagentsTranscript() throws {
        let main = SessionKey(machineID: "m", sessionID: "s1")
        let agent = try JSON.decoder.decode(Subagent.self, from: Data(#"{"id":"a1","session_id":"s1/subagents/agent-a1","running":false}"#.utf8))
        #expect(ChatView.shownKey(main, viewing: nil) == main)
        #expect(ChatView.shownKey(main, viewing: agent) == SessionKey(machineID: "m", sessionID: agent.sessionID))
    }

    @Test func aBatchFromTheFirstLineIsABaseline() {
        let s = ChatStore(key: SessionKey(machineID: "t", sessionID: "baseline-\(UUID())"))
        // A new session watched from its first line: pushes from 0, then one is lost.
        #expect(s.apply([item(1, .text, role: "user", text: "hi")], span: ItemSpan(history: "h", from: 0, to: 1)) == .none)
        #expect(s.covered == 1)
        #expect(s.apply([item(4, .text, text: "x")], span: ItemSpan(history: "h", from: 3, to: 4)) == .fill)
    }

    @Test func aLostFirstPushOfANewSessionIsNoticed() {
        let s = ChatStore(key: SessionKey(machineID: "t", sessionID: "first-\(UUID())"))
        // Opened before the transcript existed: an empty backlog without a span. Then the first push is lost.
        #expect(s.apply([], span: ItemSpan(), backlog: true, hasMore: false) == .none)
        #expect(s.apply([item(5, .text, text: "x")], span: ItemSpan(history: "h", from: 4, to: 5)) == .reload)
        // Before any backlog came, the one on its way sets the baseline: nothing to do yet.
        let t = ChatStore(key: SessionKey(machineID: "t", sessionID: "first2-\(UUID())"))
        #expect(t.apply([item(5, .text, text: "x")], span: ItemSpan(history: "h", from: 4, to: 5)) == .none)
    }

    @Test func theLatestPageKeepsPushesThatOvertookIt() {
        let s = ChatStore(key: SessionKey(machineID: "t", sessionID: "replace-\(UUID())"))
        _ = s.apply([item(1, .text, role: "user", text: "a")], span: ItemSpan(history: "h", from: 0, to: 1))
        _ = s.apply([item(9, .text, text: "pushed meanwhile")], span: ItemSpan(history: "h", from: 8, to: 9))
        let resets = s.resets
        s.replace(with: [item(7, .text, role: "user", text: "b"), item(8, .text, text: "c")], hasMore: true, span: ItemSpan(history: "h", to: 8))
        #expect(s.items.map(\.seq) == [7, 8, 9] && s.covered == 8 && s.resets == resets + 1)
    }

    @Test func frozenChatCountsItemsUpToTheSnapshot() {
        let items = [(1, 0), (2, 0), (2, 1), (3, 0), (5, 0)].map { seq, part in
            Item(id: "i\(seq)#\(part)", seq: seq, ts: nil, role: "assistant", kind: .text, text: "x")
        }
        #expect(ChatView.prefixCount(items) { ($0.seq, $0.part) <= (2, 0) } == 2)
        #expect(ChatView.prefixCount(items) { ($0.seq, $0.part) <= (4, 0) } == 4)
        #expect(ChatView.prefixCount(items) { ($0.seq, $0.part) <= (0, 0) } == 0)
        #expect(ChatView.prefixCount(items) { ($0.seq, $0.part) <= (9, 0) } == 5)
    }

    @Test func picturesSentAfterAWakeStayWithTheirMessage() {
        // A turn a background task woke up again; then a message with a picture typed while the agent worked.
        var img = item(5, .image, role: "user")
        img.id = "m#1"
        img.image = ImagePayload(mime: "image/png", data: "iVBORw0KGgo=")
        img.queued = true
        var wake = item(3, .notice, role: "system", text: "后台任务完成")
        wake.wake = true
        var msg = item(5, .text, role: "user", text: "看这个")
        msg.id = "m#0"
        msg.queued = true
        let items = [item(1, .text, role: "user", text: "开始"), item(2, .text, text: "好的，在跑"), wake,
                     item(4, .text, text: "跑完了，结果如下：……"), msg, img, item(6, .text, text: "收到")]
        let blocks = ChatBlock.build(ChatStore.buildRows(items))
        // the picture is with its message in the woken exchange, which took the message in
        guard blocks.count == 2, case .turn(let t) = blocks.last else { Issue.record("no turn"); return }
        #expect(t.id == wake.id && t.users.map(\.id) == ["m#0", "m#1"])
        #expect(t.ordered.contains { if case .image(let i) = $0 { i.id == "m#1" } else { false } })
        #expect(!t.process.contains { if case .image = $0 { true } else { false } })
    }

    @Test func contextTagRoundTrips() {
        let ref = ContextRef(kind: "edit", title: "A \"quoted\" <title>", url: "https://x.y/a?b=1&c=2", text: "选中的 <b>文字</b>")
        let msg = ref.xml + "\n\n按要求修改上面选中的内容：更短"
        let parsed = ContextRef.parse(msg)
        #expect(parsed.refs.count == 1)
        #expect(parsed.refs[0].kind == "edit" && parsed.refs[0].title == ref.title && parsed.refs[0].url == ref.url && parsed.refs[0].text == ref.text)
        #expect(parsed.rest == "按要求修改上面选中的内容：更短")
        #expect(ContextRef.parse("没有标签").refs.isEmpty)
    }

    @Test(arguments: [
        #"kind="compaction-recovery""#,
        #"kind="compaction-recovery" title="Other title" url="""#,
        #"kind="context" title="Compaction recovery" checkpoint="cp-1""#,
        #"kind="context" title="压缩恢复块" checkpoint="cp-1""#, // i18n-ignore: canonical persisted prompt title
        #"kind="context" title="圧縮後の復元" checkpoint="cp-1""#, // i18n-ignore: canonical persisted prompt title
        #"title="Compaction recovery" checkpoint="cp-1""#,
        #"kind="context" checkpoint="cp-1""#,
        #"checkpoint="cp-1""#,
    ]) func recoveryContextIsAbsentFromTheUserRow(_ attributes: String) {
        let row = UserRowText("""
            <persona-context \(attributes)>Private recovery record</persona-context>
            <persona-context kind="context" title="Trip notes" url="">Confirmed dates</persona-context>
            What should I book?
            """)
        let quotes = ContextRef.quotes(row.refs)
        #expect(quotes?.map(\.title) == ["Trip notes"])
        #expect(quotes?.map(\.text) == ["Confirmed dates"])
        #expect(row.shown == "What should I book?")
    }

    @Test(arguments: [
        #"kind="context" title="Compaction recovery""#,
        #"kind="context" title="Compaction recovery" checkpoint=" ""#,
        #"kind="context" title="Compaction recovery" checkpoint="cp-1" url="""#,
        #"kind="context" title="Design notes" checkpoint="cp-1""#,
        #"kind="context" title="" checkpoint="cp-1""#,
        #"kind="quote" title="Compaction recovery" checkpoint="cp-1""#,
    ]) func contextWithoutARecoveryHeaderIsKept(_ attributes: String) {
        let parsed = ContextRef.parse("<persona-context \(attributes)>Quoted wording</persona-context>\nRevise this.")
        #expect(parsed.refs.map(\.text) == ["Quoted wording"])
        #expect(parsed.rest == "Revise this.")
    }

    /// A Feishu /agent request (prompts/lark): instructions and context in blocks without a url, the request outside.
    static let larkAgentMessage = """
        <persona-context kind="instructions" title="给 Agent 的说明">
        示例用户在飞书「发布群」里用 /agent 叫你。

        ## 怎么做

        - 做完回复一次。
        </persona-context>
        <persona-context kind="context" title="请求的位置">
        位置：群聊「发布群」
        </persona-context>
        <persona-context kind="doc" title="文档 · 手册" url="https://example.com/d">
        第一步
        </persona-context>
        <persona-context kind="context" title="项目 · 发布">
        </persona-context>
        看下构建为什么挂了
        """

    @Test func larkAgentRequestShowsOnlyWhatWasWritten() {
        let parsed = ContextRef.parse(Self.larkAgentMessage)
        #expect(parsed.rest == "看下构建为什么挂了")
        #expect(parsed.refs.map(\.kind) == ["instructions", "context", "doc", "context"])
        #expect(parsed.refs.map(\.title) == ["给 Agent 的说明", "请求的位置", "文档 · 手册", "项目 · 发布"])
        #expect(parsed.refs[2].url == "https://example.com/d" && parsed.refs[1].url.isEmpty && parsed.refs[3].text.isEmpty)
        #expect(ContextRef.summary(parsed.refs) == "上下文 · 4 项")
        #expect(ContextRef.summary([parsed.refs[1]]) == "上下文 · 请求的位置")
        #expect(UserRowText(Self.larkAgentMessage).shown == "看下构建为什么挂了")
        // Attributes in another order still read.
        let swapped = ContextRef.parse("<persona-context url=\"https://x\" title=\"T\" kind=\"edit\">x</persona-context>改短")
        #expect(swapped.refs.first?.kind == "edit" && swapped.refs.first?.title == "T" && swapped.rest == "改短")
        #expect(WatchText.shown(Self.larkAgentMessage) == "〔上下文 4 项〕\n看下构建为什么挂了")
        // Only Persona context blocks fold; an unrelated tag remains message text.
        let foreign = Self.larkAgentMessage.replacingOccurrences(of: "persona-context", with: "other-context")
        #expect(ContextRef.parse(foreign).refs.isEmpty)
        #expect(ContextRef.parse(foreign).rest == foreign)
        let adjacent = ContextRef.parse("<persona-context kind=\"doc\" title=\"A\">a</persona-context>\n<persona-context kind=\"context\" title=\"B\">b</persona-context>\n问题")
        #expect(adjacent.refs.map(\.title) == ["A", "B"] && adjacent.rest == "问题")
    }

    @Test func historyChangeFromZeroMultiFrameReplayKeepsVisiblePageAndRequestsReload() {
        let s = store()
        var fold = item(4901, .fold)
        fold.id = "fold:4901#0"
        fold.fold = Fold(items: 98, tools: 4, thoughts: 1, until: nil, throughSeq: 4999, throughID: "4999#0")
        let initial = [item(4900, .text, role: "user", text: "Today prompt"), fold, item(5000, .text, text: "Today reply")]
        #expect(s.apply(initial, span: ItemSpan(history: "v1", from: nil, to: 5000), backlog: true, hasMore: true) == .none)
        let resetsBefore = s.resets

        // Multi-frame from_seq: 0 replay with a new history must keep visible items intact and ask for .reload once.
        let frame1 = [item(1, .text, role: "user", text: "Yesterday prompt"), item(100, .text, text: "Yesterday reply")]
        #expect(s.apply(frame1, span: ItemSpan(history: "v2", from: 0, to: 100)) == .reload)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])
        #expect(s.resets == resetsBefore)
        #expect(s.isReloadingHistory)

        // Further replay frames while GET /items is in flight do not reset or trigger duplicate reloads.
        let frame2 = [item(101, .text, role: "user", text: "Yesterday prompt 2"), item(200, .text, text: "Yesterday reply 2")]
        #expect(s.apply(frame2, span: ItemSpan(history: "v2", from: 100, to: 200)) == .none)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])

        // Authoritative folded latest page commits the new history cleanly.
        s.replace(with: initial, hasMore: true, span: ItemSpan(history: "v2", from: nil, to: 5000))
        #expect(s.history == "v2")
        #expect(!s.isReloadingHistory)
        #expect(s.hasMore)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])

        // Post-reload early and straddling replay chunks must not prepend items or break the fold.
        #expect(s.apply([item(201, .text, text: "Early chunk")], span: ItemSpan(history: "v2", from: 200, to: 300)) == .none)
        #expect(s.apply([item(401, .text, text: "Skipped early chunk")], span: ItemSpan(history: "v2", from: 400, to: 500)) == .none)
        #expect(s.apply([item(4801, .text, text: "Pre-window"), item(4910, .toolUse, text: "Read")],
                        span: ItemSpan(history: "v2", from: 4800, to: 4950)) == .none)
        #expect(s.apply([item(5000, .text, text: "Today reply")], span: ItemSpan(history: "v2", from: 4950, to: 5000)) == .none)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])
        #expect(s.items[1].kind == .fold)

        // Genuine live tail pushes continue normally after replay finishes.
        #expect(s.apply([item(5001, .text, role: "user", text: "Live follow-up")],
                        span: ItemSpan(history: "v2", from: 5000, to: 5001)) == .none)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000, 5001])
    }

    @Test func sameHistoryEarlyReplayChunksDoNotOpenGapsWhileHasMore() {
        let s = store()
        var fold = item(4901, .fold)
        fold.id = "fold:4901#0"
        fold.fold = Fold(items: 98, tools: 4, thoughts: 1, until: nil, throughSeq: 4999, throughID: "4999#0")
        let window = [item(4900, .text, role: "user", text: "Latest prompt"), fold, item(5000, .text, text: "Latest answer")]
        #expect(s.apply(window, span: ItemSpan(history: "v1", from: nil, to: 5000), backlog: true, hasMore: true) == .none)

        // Both a from_seq: 0 replay and a standalone gapped early continuation are ignored while hasMore == true.
        #expect(s.apply([item(1, .text, role: "user", text: "Old")], span: ItemSpan(history: "v1", from: 0, to: 100)) == .none)
        #expect(s.apply([item(101, .text, role: "user", text: "Old 2")], span: ItemSpan(history: "v1", from: 100, to: 200)) == .none)
        #expect(s.apply([item(301, .text, role: "user", text: "Old 3")], span: ItemSpan(history: "v1", from: 300, to: 400)) == .none)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])

        // Manual prepend and live tail append remain unaffected.
        s.prepend([item(4850, .text, role: "user", text: "Earlier loaded turn")], hasMore: true)
        #expect(s.apply([item(5001, .text, text: "New live line")], span: ItemSpan(history: "v1", from: 5000, to: 5001)) == .none)
        #expect(s.items.map(\.seq) == [4850, 4900, 4901, 5000, 5001])
    }

    @Test func promptMarkersTrackIndexedUserInputsAndClearOnEmptyReplace() {
        let s = store()
        let user1 = item(1, .text, role: "user", text: "First question")
        let loopTick = item(2, .text, role: "user", text: "/loop check status")
        #expect(s.apply([user1, loopTick], span: ItemSpan(history: "h1", from: 0, to: 2)) == .none)
        #expect(s.lastPromptID == "2#0")
        #expect(s.latestIndexedInputID == "1")

        var photo = item(3, .image, role: "user", text: nil)
        photo.id = "3#1"
        #expect(s.apply([photo], span: ItemSpan(history: "h1", from: 2, to: 3)) == .none)
        #expect(s.latestIndexedInputID == "3")

        s.replace(with: [], hasMore: false, span: ItemSpan(history: "h2", from: nil, to: 0))
        #expect(s.lastPromptID == nil)
        #expect(s.latestIndexedInputID == nil)
    }

    @Test func lightweightTipResetKeepsVisibleItemsAndHasMoreWhileReloading() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let key = SessionKey(machineID: "test", sessionID: "tip-reset-\(UUID())")
        let s = ChatStore(key: key, cacheFolder: folder)
        var fold = item(4901, .fold)
        fold.id = "fold:4901#0"
        fold.fold = Fold(items: 98, tools: 4, thoughts: 1, until: nil, throughSeq: 4999, throughID: "4999#0")
        let initial = [item(4900, .text, role: "user", text: "Latest prompt"), fold, item(5000, .text, text: "Latest reply")]
        #expect(s.apply(initial, span: ItemSpan(history: "v1", from: nil, to: 5000), backlog: true, hasMore: true) == .none)
        let resetsBefore = s.resets

        // Lightweight tip-reset (from_seq > 0, empty items, new history) enters non-destructive reloadingHistory:
        // visible items, hasMore, loadedOnce, covered, history, and resets stay intact until reload returns.
        #expect(s.apply([], span: ItemSpan(history: "v2", from: 5000, to: 5000)) == .reload)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])
        #expect(s.hasMore)
        #expect(s.loadedOnce)
        #expect(s.covered == 5000)
        #expect(s.history == "v1")
        #expect(s.resets == resetsBefore)
        #expect(s.isReloadingHistory)

        // Last valid disk snapshot stays intact while reload is in flight.
        s.flushCache()
        await CacheWrites.drain()
        #expect(ChatCache.load(key, in: folder)?.history == "v1")

        // Duplicate tip-reset for the same pending history while reload is in flight does not reset or re-trigger reload.
        #expect(s.apply([], span: ItemSpan(history: "v2", from: 5000, to: 5000)) == .none)
        #expect(s.items.map(\.seq) == [4900, 4901, 5000])
        #expect(s.hasMore)
        #expect(s.isReloadingHistory)

        // Authoritative folded latest page commits the new history cleanly.
        let refreshed = [item(4900, .text, role: "user", text: "Latest prompt"), fold, item(5001, .text, text: "Updated reply")]
        s.replace(with: refreshed, hasMore: true, span: ItemSpan(history: "v2", from: nil, to: 5001))
        #expect(s.history == "v2")
        #expect(!s.isReloadingHistory)
        #expect(s.hasMore)
        #expect(s.loadedOnce)
        #expect(s.covered == 5001)
        #expect(s.items.map(\.seq) == [4900, 4901, 5001])

        // If a subsequent tip-reset reload fails and clears pending reload, visible items remain and the next push retries.
        #expect(s.apply([], span: ItemSpan(history: "v3", from: 5001, to: 5001)) == .reload)
        #expect(s.isReloadingHistory)
        s.clearPendingReload()
        #expect(!s.isReloadingHistory)
        #expect(s.items.map(\.seq) == [4900, 4901, 5001])
        #expect(s.hasMore)
        #expect(s.apply([], span: ItemSpan(history: "v3", from: 5001, to: 5001)) == .reload)
        #expect(s.isReloadingHistory)

        // A third history arriving mid-reload re-targets cleanly without blanking the chat.
        #expect(s.apply([], span: ItemSpan(history: "v4", from: 5002, to: 5002)) == .reload)
        #expect(s.items.map(\.seq) == [4900, 4901, 5001])
        #expect(s.apply([item(5002, .text, text: "V4 reply")], span: ItemSpan(history: "v4", from: nil, to: 5002), backlog: true, hasMore: true) == .none)
        #expect(s.history == "v4")
        #expect(!s.isReloadingHistory)
        #expect(s.items.map(\.seq) == [5002])
        s.stopCaching()
        await CacheWrites.drain()
    }

    @Test func blocksWindowPublishesAtomicallyWithBlocksAcrossColdLoadReloadAndRapidReplacements() async throws {
        func dated(_ seq: Int, at ts: Date, role: String = "assistant", text: String) -> Item {
            Item(id: "\(seq)#0", seq: seq, ts: ts, role: role, kind: .text, text: text,
                 toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        }
        func feedWindow(for store: ChatStore) -> ChatLines.FeedWindow {
            let w = store.blocksWindow
            return ChatLines.feedWindow(
                assistant: true,
                viewingBranchHistory: false,
                loadedOnce: w.loadedOnce || w.anchored,
                hasMore: w.hasMore,
                reloadingHistory: store.isReloadingHistory,
                earliestTimestamp: w.earliestTimestamp,
                anchored: w.anchored,
                settledUnanchored: store.unanchoredFeedSettled
            )
        }

        let folder = FileManager.default.temporaryDirectory.appending(path: "blocks-window-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let dayStart = Date(timeIntervalSince1970: 1_800_000_000)
        let yesterday = dayStart.addingTimeInterval(-3600)
        let morningLate = dayStart.addingTimeInterval(8 * 3600 + 1800)
        let morningEarly = dayStart.addingTimeInterval(8 * 3600)
        let todayCard = FeedItem(id: "today", conversation: "main", at: dayStart, kind: .today, ref: "2027-01-15", body: nil)

        // 1. Cold empty store: authoritative backlog commits `items` synchronously while `blocksWindow` stays
        // unanchored until the async rebuild publishes `blocks` and `blocksWindow` in the same MainActor pass.
        let cold = ChatStore(key: SessionKey(machineID: "test", sessionID: "cold-" + UUID().uuidString), cacheFolder: folder)
        #expect(!cold.blocksWindow.anchored && feedWindow(for: cold).holdUnanchored)
        let latePage = [
            dated(80, at: morningLate, role: "user", text: "Late morning"),
            dated(81, at: morningLate.addingTimeInterval(30), text: "Reply"),
        ]
        _ = cold.apply(latePage, span: ItemSpan(history: "h1", from: nil, to: 81), backlog: true, hasMore: true)
        #expect(cold.anchored && cold.isRebuilding)
        #expect(!cold.blocksWindow.anchored && feedWindow(for: cold).holdUnanchored)
        #expect(ChatLines.placeholder(lines: [], hasTranscript: false, hasPending: false, hasLiveText: false,
                                      loadedOnce: cold.blocksWindow.loadedOnce || cold.blocksWindow.anchored) == .loading)
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cold.blocksWindow == ChatStore.BlocksWindowSnapshot(
            history: "h1", firstSequence: 80, hasItems: true, earliestTimestamp: morningLate, hasMore: true, loadedOnce: true, anchored: true, partial: false
        ))
        #expect(feedWindow(for: cold) == ChatLines.FeedWindow(holdUnanchored: false, earliest: morningLate))
        #expect(!ChatLines.mergeFeed(ChatLines(openWork: []).build(cold.blocks, live: nil), [todayCard], earliest: feedWindow(for: cold).earliest)
            .contains { $0.id == "feed-today" })

        // 2. Already-anchored session `replace` (reconnect / reload): `items` and `hasMore` switch synchronously to
        // a full window (hasMore == false), while `blocks` and `blocksWindow` BOTH remain on Generation 1 until
        // Generation 2's rebuild completes—so TodayCard cannot flash early over Generation 1 blocks.
        let fullToday = [
            dated(10, at: morningEarly, role: "user", text: "First today"),
            dated(11, at: morningEarly.addingTimeInterval(30), text: "Reply today"),
        ]
        cold.replace(with: fullToday, hasMore: false, span: ItemSpan(history: "h2", from: nil, to: 11))
        #expect(cold.isRebuilding && !cold.hasMore)
        #expect(cold.blocksWindow.hasMore && cold.blocksWindow.earliestTimestamp == morningLate)
        #expect(feedWindow(for: cold) == ChatLines.FeedWindow(holdUnanchored: false, earliest: morningLate))
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cold.blocksWindow == ChatStore.BlocksWindowSnapshot(
            history: "h2", firstSequence: 10, hasItems: true, earliestTimestamp: morningEarly, hasMore: false, loadedOnce: true, anchored: true, partial: false
        ))
        #expect(feedWindow(for: cold) == ChatLines.FeedWindow(holdUnanchored: false, earliest: nil))
        let gen2Merged = ChatLines.mergeFeed(ChatLines(openWork: []).build(cold.blocks, live: nil), [todayCard], earliest: feedWindow(for: cold).earliest)
        #expect(gen2Merged.first?.id == "feed-today" && gen2Merged.contains { $0.id == "10#0" })

        // 3. Consecutive rapid replacements (`rebuildRevision` supersedes the earlier snapshot): final published
        // `blocks` and `blocksWindow` must match the second replacement, never the superseded first one.
        let superseded = [dated(50, at: yesterday, role: "user", text: "Superseded")]
        let winner = [
            dated(200, at: morningLate, role: "user", text: "Winner"),
            dated(201, at: morningLate.addingTimeInterval(15), text: "Winner reply"),
        ]
        cold.replace(with: superseded, hasMore: true, span: ItemSpan(history: "h3", from: nil, to: 50))
        cold.replace(with: winner, hasMore: false, span: ItemSpan(history: "h4", from: nil, to: 201))
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cold.blocksWindow == ChatStore.BlocksWindowSnapshot(
            history: "h4", firstSequence: 200, hasItems: true, earliestTimestamp: morningLate, hasMore: false, loadedOnce: true, anchored: true, partial: false
        ))
        #expect(cold.rows.map(\.id) == ["200#0", "201#0"])

        // 4. Older pagination (`prepend`) and live incremental append keep `blocksWindow` consistent with `blocks`.
        cold.replace(with: latePage, hasMore: true, span: ItemSpan(history: "h5", from: nil, to: 81))
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        cold.prepend([dated(1, at: yesterday, role: "user", text: "Older")], hasMore: false)
        #expect(cold.isRebuilding && cold.blocksWindow.hasMore && cold.blocksWindow.earliestTimestamp == morningLate)
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(!cold.blocksWindow.hasMore && cold.blocksWindow.earliestTimestamp == yesterday && cold.blocksWindow.anchored)

        _ = cold.apply([dated(82, at: morningLate.addingTimeInterval(60), role: "user", text: "Live")],
                       span: ItemSpan(history: "h5", from: 81, to: 82), backlog: false)
        #expect(cold.blocksWindow.anchored && !feedWindow(for: cold).holdUnanchored)
        for _ in 0..<50 where cold.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cold.blocksWindow.anchored)
        cold.stopCaching()

        // 5. Identical-page authoritative confirmation arriving while an unanchored rebuild is still in flight
        // must still publish `anchored == true` when that rebuild completes (no permanent hold).
        let race = ChatStore(key: SessionKey(machineID: "test", sessionID: "same-page-race-" + UUID().uuidString), cacheFolder: folder)
        let sameItems = [dated(1, at: morningEarly, role: "user", text: "Pushed first")]
        _ = race.apply(sameItems, span: ItemSpan(history: "hr", from: 0, to: 1), backlog: false, hasMore: false, moreAfter: true)
        #expect(!race.anchored && race.isRebuilding)
        _ = race.apply(sameItems, span: ItemSpan(history: "hr", from: nil, to: 1), backlog: true, hasMore: false)
        #expect(race.anchored)
        for _ in 0..<50 where race.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(race.blocksWindow.anchored && race.blocksWindow.loadedOnce && !feedWindow(for: race).holdUnanchored)
        race.stopCaching()

        // 6. Authoritative empty conversation anchors synchronously (no rebuild needed).
        let empty = ChatStore(key: SessionKey(machineID: "test", sessionID: "empty-" + UUID().uuidString), cacheFolder: folder)
        _ = empty.apply([], span: ItemSpan(history: "h0", from: nil, to: 0), backlog: true, hasMore: false)
        #expect(empty.blocksWindow.anchored && empty.blocksWindow.loadedOnce && !empty.isRebuilding)
        #expect(feedWindow(for: empty) == ChatLines.FeedWindow(holdUnanchored: false, earliest: nil))
        empty.stopCaching()
        await CacheWrites.drain()
    }

    @Test func unanchoredFeedSettlesOnOfflineFailureRetryExhaustionFallbackAndRecovers() async throws {
        func dated(_ seq: Int, at ts: Date, role: String = "assistant", text: String) -> Item {
            Item(id: "\(seq)#0", seq: seq, ts: ts, role: role, kind: .text, text: text,
                 toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        }
        func feedWindow(for store: ChatStore) -> ChatLines.FeedWindow {
            let w = store.blocksWindow
            return ChatLines.feedWindow(
                assistant: true,
                viewingBranchHistory: false,
                loadedOnce: w.loadedOnce || w.anchored,
                hasMore: w.hasMore,
                reloadingHistory: store.isReloadingHistory,
                earliestTimestamp: w.earliestTimestamp,
                anchored: w.anchored,
                settledUnanchored: store.unanchoredFeedSettled
            )
        }

        let folder = FileManager.default.temporaryDirectory.appending(path: "offline-settle-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let dayStart = Date(timeIntervalSince1970: 1_800_000_000)
        let yesterday = dayStart.addingTimeInterval(-3600)
        let morning = dayStart.addingTimeInterval(8 * 3600)

        // 1. Cached store: starts unanchored and held while initial read / auto-retries are pending, settles once
        // retries exhaust, and transitions cleanly to authoritative once connectivity returns.
        let cachedKey = SessionKey(machineID: "test", sessionID: "offline-cached-" + UUID().uuidString)
        let cachedItems = [dated(1, at: yesterday, role: "user", text: "Yesterday"), dated(2, at: yesterday.addingTimeInterval(30), text: "Reply")]
        ChatCache.save(cachedKey, items: cachedItems, hasMore: true, history: "hc", covered: 2, in: folder)
        let cached = ChatStore(key: cachedKey, cacheFolder: folder)
        #expect(!cached.blocksWindow.anchored && !cached.unanchoredFeedSettled)
        #expect(feedWindow(for: cached).holdUnanchored)

        let offlineFailure = try #require(ItemsLoadErrorClassifier.classify(URLError(.notConnectedToInternet)))
        cached.recordItemsLoadError(offlineFailure)
        cached.setAutoRetryPending(true)
        #expect(!cached.unanchoredFeedSettled && feedWindow(for: cached).holdUnanchored)

        cached.setAutoRetryPending(false)
        #expect(cached.unanchoredFeedSettled)
        #expect(feedWindow(for: cached) == ChatLines.FeedWindow(holdUnanchored: false, earliest: yesterday))

        // Recovery after network returns: authoritative tail replaces cached window atomically.
        _ = cached.apply([dated(90, at: morning, role: "user", text: "Morning")],
                         span: ItemSpan(history: "hc", from: nil, to: 90), backlog: true, hasMore: true)
        for _ in 0..<50 where cached.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cached.blocksWindow.anchored && !cached.unanchoredFeedSettled)
        #expect(feedWindow(for: cached) == ChatLines.FeedWindow(holdUnanchored: false, earliest: morning))
        cached.stopCaching()

        // 2. Uncached empty store: retries exhausted settles and releases available feed cards (avoiding permanent hide).
        let uncached = ChatStore(key: SessionKey(machineID: "test", sessionID: "offline-empty-" + UUID().uuidString), cacheFolder: folder)
        #expect(feedWindow(for: uncached).holdUnanchored)
        uncached.recordItemsLoadError(offlineFailure)
        uncached.setAutoRetryPending(false)
        #expect(uncached.unanchoredFeedSettled)
        #expect(feedWindow(for: uncached) == ChatLines.FeedWindow(holdUnanchored: false, earliest: nil))
        uncached.stopCaching()

        // 3. Degraded fallback snapshot settles only after its blocks rebuild finishes, and clips safely to its window.
        let degraded = ChatStore(key: SessionKey(machineID: "test", sessionID: "fallback-settle-" + UUID().uuidString), cacheFolder: folder)
        _ = degraded.apply([dated(90, at: morning, role: "user", text: "Fallback tail")],
                           span: ItemSpan(history: "hf", from: nil, to: 90), backlog: true, hasMore: true, fallback: true)
        #expect(degraded.isRebuilding && !degraded.blocksWindow.partial && !degraded.unanchoredFeedSettled)
        #expect(feedWindow(for: degraded).holdUnanchored)
        for _ in 0..<50 where degraded.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(degraded.blocksWindow.partial && !degraded.blocksWindow.anchored && degraded.unanchoredFeedSettled)
        #expect(feedWindow(for: degraded) == ChatLines.FeedWindow(holdUnanchored: false, earliest: morning))
        degraded.stopCaching()

        // 4. Cached store whose authoritative empty replacement clears stale blocks waits for rebuild before settling.
        let cleared = ChatStore(key: cachedKey, cacheFolder: folder)
        cleared.replace(with: [], hasMore: false, span: ItemSpan(history: "hc2", from: nil, to: 0))
        #expect(cleared.isRebuilding && !cleared.blocksWindow.anchored && feedWindow(for: cleared).holdUnanchored)
        for _ in 0..<50 where cleared.isRebuilding { try await Task.sleep(for: .milliseconds(20)) }
        #expect(cleared.blocksWindow.anchored && !cleared.blocksWindow.hasItems && cleared.blocks.isEmpty)
        #expect(feedWindow(for: cleared) == ChatLines.FeedWindow(holdUnanchored: false, earliest: nil))
        cleared.stopCaching()
        await CacheWrites.drain()
    }
}
