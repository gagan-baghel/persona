import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct OutboundSendersClientTests {
    private func makeLarkItem(id: String = "lark:item_1", done: Bool = false) throws -> InboxItem {
        let json = """
        {
          "id": "\(id)",
          "source": "lark",
          "kind": "group",
          "account": "sample",
          "account_name": "Sample Account",
          "title": "Sample Group",
          "preview": "Hello",
          "count": 1,
          "done_at": \(done ? "\"2026-12-01T00:00:00Z\"" : "null"),
          "lark": { "feed_id": "oc_sample_feed", "is_group": true }
        }
        """
        return try JSON.decoder.decode(InboxItem.self, from: Data(json.utf8))
    }

    private func makeLarkCLIItem(id: String = "larkcli:item_2", canReply: Bool = true) throws -> InboxItem {
        let json = """
        {
          "id": "\(id)",
          "source": "larkcli",
          "kind": "group",
          "account": "sample",
          "account_name": "Sample Account",
          "title": "Sample CLI Chat",
          "preview": "Ping",
          "count": 1,
          "connector": { "thread": "oc_sample_cli", "can_reply": \(canReply ? "true" : "false") }
        }
        """
        return try JSON.decoder.decode(InboxItem.self, from: Data(json.utf8))
    }

    @Test func inboxEligibilityAndAlternateMessagingSenderRulesMatchWeb() throws {
        let open = try makeLarkItem()
        let done = try makeLarkItem(done: true)
        let replyable = try makeLarkCLIItem(canReply: true)
        let readOnly = try makeLarkCLIItem(canReply: false)
        #expect(OutboundSenderRules.isEligibleInboxItem(open))
        #expect(!OutboundSenderRules.isEligibleInboxItem(done))
        #expect(OutboundSenderRules.isEligibleInboxItem(replyable))
        #expect(!OutboundSenderRules.isEligibleInboxItem(readOnly))

        let bot = SenderOption(key: "larkcli:bot", label: "Alpha Bot", connector: "larkcli", identity: "bot")
        let cliUser = SenderOption(key: "larkcli:user", label: "CLI User", connector: "larkcli", identity: "user")
        let nativeUser1 = SenderOption(key: "lark:user:1", label: "Personal 1", connector: "lark", identity: "user")
        let nativeUser2 = SenderOption(key: "lark:user:2", label: "Personal 2", connector: "lark", identity: "user")

        // No options or no selection -> false.
        let empty = OutboundSenderSelectionState(scopeKey: "s0", options: [], defaultSender: nil)
        #expect(!OutboundSenderRules.isAlternateMessagingSender(empty, currentSource: "lark"))
        let unpicked = OutboundSenderSelectionState(scopeKey: "s1", options: [nativeUser1, bot], defaultSender: nil)
        #expect(!OutboundSenderRules.isAlternateMessagingSender(unpicked, currentSource: "lark"))

        // Explicit pick with empty default -> always alternate (/outbound).
        var pickedNoDefault = unpicked
        pickedNoDefault.select("lark:user:1")
        #expect(OutboundSenderRules.isAlternateMessagingSender(pickedNoDefault, currentSource: "lark"))

        // Native default on matching connector with single identity -> false; switching to another personal account on same connector -> true!
        var multiAccount = OutboundSenderSelectionState(scopeKey: "s2", options: [nativeUser1, nativeUser2], defaultSender: "lark:user:1")
        #expect(!OutboundSenderRules.isAlternateMessagingSender(multiAccount, currentSource: "lark"))
        multiAccount.select("lark:user:2")
        #expect(OutboundSenderRules.isAlternateMessagingSender(multiAccount, currentSource: "lark"))

        // Same connector exposing multiple distinct identities (e.g. larkcli:bot + larkcli:user) -> true even on default!
        let sameConnectorMultiIdentity = OutboundSenderSelectionState(scopeKey: "s3", options: [bot, cliUser], defaultSender: "larkcli:user")
        #expect(OutboundSenderRules.isAlternateMessagingSender(sameConnectorMultiIdentity, currentSource: "larkcli"))

        // Different connector -> true.
        var crossConnector = OutboundSenderSelectionState(scopeKey: "s4", options: [nativeUser1, bot], defaultSender: "lark:user:1")
        #expect(!OutboundSenderRules.isAlternateMessagingSender(crossConnector, currentSource: "lark"))
        crossConnector.select("larkcli:bot")
        #expect(OutboundSenderRules.isAlternateMessagingSender(crossConnector, currentSource: "lark"))
    }

    @Test func inboxSendersReplyAndSuggestionCarrySelectedSenderAndInvalidateOn400() async throws {
        defer { OutboundSendersCache.shared.reset() }
        let hub = FakeHub()
        hub.on("GET", "/api/v1/inbox/lark:item_1/senders", json: """
        {
          "default_sender": "larkcli:bot",
          "options": [
            {"key":"larkcli:bot","label":"Alpha Bot","connector":"larkcli","identity":"bot","chat_scope":"group"},
            {"key":"lark:user","label":"Personal","connector":"lark","identity":"user","chat_scope":"owner_dm"}
          ]
        }
        """)
        let senders = try await hub.client.inboxSenders("lark:item_1", version: 3)
        #expect(senders.defaultSender == "larkcli:bot")
        #expect(senders.options.map(\.key) == ["larkcli:bot", "lark:user"])
        let senderReq = try #require(hub.sent("GET", "/api/v1/inbox/lark:item_1/senders").first)
        #expect(senderReq.query["version"] == "3")

        hub.on("POST", "/api/v1/inbox/lark:item_1/reply", json: #"{"ok":true}"#)
        try await hub.client.inboxReply("lark:item_1", text: "On it", selectedSender: "larkcli:bot")
        let replyBody = try #require(hub.sent("POST", "/api/v1/inbox/lark:item_1/reply").first?.body)
        let replyJSON = try #require(try JSONSerialization.jsonObject(with: replyBody) as? [String: Any])
        #expect(replyJSON["selected_sender"] as? String == "larkcli:bot")

        // Suggestion model sends selected_sender on confirm and invalidates cache on 400 sender error.
        let scope = hub.client.outboundSenderScope
        let key = OutboundSendersCache.inboxKey(scope: scope, itemID: "lark:item_1", version: 3)
        _ = try await OutboundSendersCache.shared.load(key: key) { senders }
        #expect(OutboundSendersCache.shared.cached(for: key) != nil)
        let revisionBefore = OutboundSendersCache.shared.revision

        var sentBodies: [InboxSuggestionBody] = []
        let suggestionModel = InboxSuggestionModel(
            itemID: "lark:item_1",
            senderScope: { scope },
            send: { _, body in
                sentBodies.append(body)
                throw APIError(status: 400, message: "selected_sender invalid", fields: ["code": "outbound_sender_changed"])
            },
            apply: { _ in }
        )
        let s = InboxItem.Suggestion(version: 3, kind: "reply", text: "Sounds good")
        let outcome = await suggestionModel.confirm(s, selectedSender: "larkcli:bot")
        #expect(sentBodies.first?.selectedSender == "larkcli:bot")
        #expect(OutboundSendersCache.shared.cached(for: key) == nil)
        #expect(OutboundSendersCache.shared.revision != revisionBefore)
        if case .failed(let msg, _)? = outcome {
            #expect(msg == String(localized: "Available senders changed. Choose an available sender and try again."))
        } else {
            Issue.record("Expected localized failed outcome on outbound_sender_changed")
        }
    }

    @Test func sendersCacheRespectsTTLAndDeduplicatesAndInvalidatesByPrefix() async throws {
        var clock = Date(timeIntervalSince1970: 1_000)
        let cache = OutboundSendersCache(now: { clock })
        let key = OutboundSendersCache.inboxKey(scope: "hub#m#", itemID: "item_a", version: 1)
        var calls = 0
        let sample = OutboundSendersResponse(
            options: [SenderOption(key: "larkcli:bot", label: "Alpha Bot", connector: "larkcli", identity: "bot")],
            defaultSender: "larkcli:bot"
        )
        let first = try await cache.load(key: key) {
            calls += 1
            return sample
        }
        #expect(first == sample && calls == 1)

        // Second call within TTL hits cache without re-fetching.
        let second = try await cache.load(key: key) {
            calls += 1
            return OutboundSendersResponse()
        }
        #expect(second == sample && calls == 1)

        // Advancing past 30s TTL triggers a fresh fetch.
        clock = clock.addingTimeInterval(OutboundSendersCache.ttl + 1)
        _ = try await cache.load(key: key) {
            calls += 1
            return sample
        }
        #expect(calls == 2)

        // Invalidation clears matching prefix and increments revision.
        let rev = cache.revision
        cache.invalidateInbox(scope: "hub#m#", itemID: "item_a")
        #expect(cache.cached(for: key) == nil)
        #expect(cache.revision == rev &+ 1)

        // Concurrent in-flight deduplication: two simultaneous loads for the same key execute fetch only once.
        let dedupeKey = OutboundSendersCache.inboxKey(scope: "hub#m#", itemID: "item_dedupe", version: 2)
        var dedupeCalls = 0
        var resumeFetch: CheckedContinuation<OutboundSendersResponse, Error>?
        let taskA = Task { @MainActor in
            try await cache.load(key: dedupeKey) {
                dedupeCalls += 1
                return try await withCheckedThrowingContinuation { resumeFetch = $0 }
            }
        }
        let taskB = Task { @MainActor in
            try await cache.load(key: dedupeKey) {
                dedupeCalls += 1
                return OutboundSendersResponse()
            }
        }
        for _ in 0..<200 where resumeFetch == nil {
            await Task.yield()
            if resumeFetch == nil { try? await Task.sleep(for: .milliseconds(5)) }
        }
        await Task.yield()
        let continuation = try #require(resumeFetch)
        continuation.resume(returning: sample)
        let (resA, resB) = try await (taskA.value, taskB.value)
        #expect(dedupeCalls == 1 && resA == sample && resB == sample)

        // Capacity bound (maxEntries == 100) evicts oldest cached key on 101st insert.
        let boundedCache = OutboundSendersCache(now: { clock })
        let oldestKey = OutboundSendersCache.inboxKey(scope: "cap", itemID: "item_0", version: nil)
        for i in 0...OutboundSendersCache.maxEntries {
            clock = clock.addingTimeInterval(0.01)
            let itemKey = OutboundSendersCache.inboxKey(scope: "cap", itemID: "item_\(i)", version: nil)
            _ = try await boundedCache.load(key: itemKey) { sample }
        }
        #expect(boundedCache.cached(for: oldestKey) == nil)
        let newestKey = OutboundSendersCache.inboxKey(scope: "cap", itemID: "item_\(OutboundSendersCache.maxEntries)", version: nil)
        #expect(boundedCache.cached(for: newestKey) == sample)
    }

    @Test func messagingSendersAndOutboundEndpointSanitizeThreadAndMentions() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/messaging/lark/conversations/oc_123/senders", json: """
        {
          "default_sender": "lark:user",
          "options": [
            {"key":"lark:user","label":"Personal","connector":"lark","identity":"user"},
            {"key":"larkcli:bot","label":"Alpha Bot","connector":"larkcli","identity":"bot"}
          ]
        }
        """)
        hub.on("POST", "/api/v1/messaging/lark/conversations/oc_123/outbound", json: #"{"message_ref":"om_out_1","outcome":"sent"}"#)

        var client = hub.client.messaging("lark")
        client.larkAccount = 2
        let senders = try await client.messagingSenders("lark", "oc_123", replyTo: "om_root", thread: true)
        #expect(senders.options.count == 2)
        let getReq = try #require(hub.sent("GET", "/api/v1/messaging/lark/conversations/oc_123/senders").first)
        #expect(getReq.query["account"] == "2")
        #expect(getReq.query["reply_to"] == "om_root")
        #expect(getReq.query["thread"] == "1")

        // When replyTo is nil or whitespace-only, neither reply_to nor thread may be sent (and cache keys normalize thread=false).
        _ = try await client.messagingSenders("lark", "oc_123", replyTo: "   ", thread: true)
        let noReplyReq = try #require(hub.sent("GET", "/api/v1/messaging/lark/conversations/oc_123/senders").last)
        #expect(noReplyReq.query["reply_to"] == nil)
        #expect(noReplyReq.query["thread"] == nil)
        #expect(
            OutboundSendersCache.messagingKey(scope: "s", source: "lark", conversationID: "oc_1", account: nil, replyTo: nil, thread: true)
                == OutboundSendersCache.messagingKey(scope: "s", source: "lark", conversationID: "oc_1", account: nil, replyTo: "  ", thread: false)
        )

        var outgoing = LarkOutgoing(
            text: "@Teammate hello",
            replyTo: LarkReplyTo(id: "om_root", senderName: "Teammate", text: "Hi"),
            thread: true,
            mentions: [
                LarkMention(userID: " ou_1 ", name: " Teammate "),
                LarkMention(userID: "bad ref", name: "Ignored Space Ref"),
                LarkMention(userID: "ou_2", name: "   "),
                LarkMention(userID: "ou_3", name: "Bad@Name"),
                LarkMention(userID: "ALL", name: "Everyone"),
                LarkMention(userID: "all", name: "Duplicate All"),
                LarkMention(userID: "ou_4", name: "Teammate"),
            ]
        )
        outgoing.selectedSender = "larkcli:bot"
        outgoing.usesOutboundEndpoint = true

        let receipt = try await LarkOutbox.deliver(outgoing, feed: "oc_123", api: client)
        #expect(receipt.messageID == "om_out_1")
        let postReq = try #require(hub.sent("POST", "/api/v1/messaging/lark/conversations/oc_123/outbound").first)
        let body = try #require(postReq.body)
        let payload = try #require(try JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(payload["selected_sender"] as? String == "larkcli:bot")
        #expect(payload["text"] as? String == "@Teammate hello")
        #expect(payload["client_id"] as? String == outgoing.clientID)
        #expect(payload["account"] as? String == "2")
        #expect(payload["reply_to"] as? String == "om_root")
        #expect(payload["thread"] as? Bool == true)
        let mentions = try #require(payload["mentions"] as? [[String: Any]])
        #expect(mentions.count == 2)
        #expect(mentions[0]["ref"] as? String == "ou_1" && mentions[0]["name"] as? String == "Teammate")
        #expect(mentions[1]["ref"] as? String == "ALL" && mentions[1]["name"] as? String == "Everyone")

        // Outbound without replyTo omits both reply_to and thread even if thread == true.
        _ = try await client.messagingOutbound("lark", "oc_123", selectedSender: "larkcli:bot", text: "Plain", clientID: "cid-2", replyTo: " ", thread: true)
        let plainBody = try #require(hub.sent("POST", "/api/v1/messaging/lark/conversations/oc_123/outbound").last?.body)
        let plainPayload = try #require(try JSONSerialization.jsonObject(with: plainBody) as? [String: Any])
        #expect(plainPayload["reply_to"] == nil && plainPayload["thread"] == nil)
    }
}
