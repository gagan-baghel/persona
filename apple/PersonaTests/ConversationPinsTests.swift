import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Ordinary conversation pins decoupled from direction supervision (#31269):
/// legacy Codable snapshot compatibility, capability gating without Labs switches,
/// per-manager routing and pending state, role mutual exclusion, single-navigation uniqueness,
/// stale direction-tree protection, order preservation, and Home widget priority.
@MainActor
struct ConversationPinsTests {
    private static func session(
        _ id: String,
        machine: String = "hub",
        title: String? = nil,
        state: String = "idle",
        updated: TimeInterval = 1_760_000_000,
        archived: Bool = false
    ) throws -> Session {
        let iso = ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: updated))
        let json = """
        {"machine_id":"\(machine)","session_id":"\(id)","title":"\(title ?? id)","status":"\(state)","state":"\(state)",
         "assistant":true,"archived":\(archived ? "true" : "false"),"updated_at":"\(iso)"}
        """
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    private static func makeModel(_ hub: FakeHub) throws -> AppModel {
        let folder = FileManager.default.temporaryDirectory.appending(path: "conversation-pins-" + UUID().uuidString)
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        model.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        model.connectOnly(.demo)
        model.countsHello(HubHello(), group: "")
        return model
    }

    // MARK: - Codable & Wire Compatibility

    @Test func legacySnapshotsAndNullFieldsDecodeCleanlyWithoutMigration() throws {
        // Pre-#31269 snapshot / legacy hub omits both fields.
        let legacyJSON = #"{"machine_id":"hub","launcher":"claude","cwd":"/work","conversations":[],"leaders":["dir-1"]}"#
        let legacy = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(legacyJSON.utf8))
        #expect(legacy.pinnedConversations == [])
        #expect(legacy.conversationPinsSupported == false)
        #expect(legacy.conversationPinsOrthogonal == false)
        #expect(legacy.leaders == ["dir-1"])

        // Explicit nulls also default cleanly.
        let nullJSON = #"{"machine_id":"hub","launcher":"claude","cwd":"/work","conversations":[],"pinned_conversations":null,"conversation_pins_supported":null,"conversation_pins_orthogonal":null}"#
        let nulled = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(nullJSON.utf8))
        #expect(nulled.pinnedConversations == [])
        #expect(nulled.conversationPinsSupported == false)
        #expect(nulled.conversationPinsOrthogonal == false)

        // Full supported + orthogonal payload decodes and round-trips via Codable.
        let supportedJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","conversations":[],
         "conversation_pins_supported":true,
         "conversation_pins_orthogonal":true,
         "pinned_conversations":[{"conversation_id":"c2","machine_id":"m2"},{"conversation_id":"c1","machine_id":"m1"}]}
        """
        let supported = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(supportedJSON.utf8))
        #expect(supported.conversationPinsSupported == true)
        #expect(supported.conversationPinsOrthogonal == true)
        #expect(supported.pinnedConversations == [
            .init(conversationId: "c2", machineId: "m2"),
            .init(conversationId: "c1", machineId: "m1"),
        ])

        let encoded = try JSON.encoder.encode(supported)
        let roundTripped = try JSON.decoder.decode(APIClient.AssistantState.self, from: encoded)
        #expect(roundTripped == supported)

        // General PUT/PATCH body never carries read-only pin fields.
        let bodyData = try JSONEncoder().encode(APIClient.AssistantConfigBody(timezone: "UTC"))
        let bodyObj = try #require(try JSONSerialization.jsonObject(with: bodyData) as? [String: Any])
        #expect(bodyObj["pinned_conversations"] == nil)
        #expect(bodyObj["conversation_pins_supported"] == nil)
        #expect(bodyObj["conversation_pins_orthogonal"] == nil)
    }

    @Test func pinRoutesCarrySelectedManagerAndNeverFallbackToLegacyEnd() async throws {
        #expect(APIClient.assistantRoute("/api/v1/assistant/conversations/c1/pin", query: [:]))
        #expect(APIClient.assistantRoute("/api/v1/assistant/directions/d1/end-and-pin", query: [:]))
        #expect(!APIClient.assistantRoute("/api/v1/assistant/conversations/c1/feed", query: [:]))

        let hub = FakeHub()
        hub.on("POST", "/api/v1/assistant/conversations/c1/pin", json: #"{"conversation_id":"c1","pinned":true,"changed":true}"#)
        hub.on("DELETE", "/api/v1/assistant/conversations/c1/pin", json: #"{"conversation_id":"c1","pinned":false,"changed":true}"#)
        hub.on("POST", "/api/v1/assistant/directions/d1/end-and-pin", json: #"{"conversation_id":"d1","ended":true,"pinned":true,"changed":true}"#)

        let scoped = hub.client.showing("work")
        let pinReceipt = try await scoped.pinConversation("c1")
        #expect(pinReceipt == .init(conversationId: "c1", pinned: true, changed: true))
        let unpinReceipt = try await scoped.unpinConversation("c1")
        #expect(unpinReceipt == .init(conversationId: "c1", pinned: false, changed: true))
        let convertReceipt = try await scoped.endDirectionAndPin("d1")
        #expect(convertReceipt == .init(conversationId: "d1", ended: true, pinned: true, changed: true))

        #expect(hub.sent("POST", "/api/v1/assistant/conversations/c1/pin").first?.headers[APIClient.managerHeader] == "work")
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/c1/pin").first?.body == nil)
        #expect(hub.sent("DELETE", "/api/v1/assistant/conversations/c1/pin").first?.headers[APIClient.managerHeader] == "work")
        #expect(hub.sent("POST", "/api/v1/assistant/directions/d1/end-and-pin").first?.headers[APIClient.managerHeader] == "work")

        // Stale / unsupported end-and-pin error must never call legacy `/directions/{id}/end`.
        hub.on("POST", "/api/v1/assistant/directions/d2/end-and-pin") { _ in
            throw APIError(status: 404, message: "not found")
        }
        await #expect(throws: APIError.self) {
            try await scoped.endDirectionAndPin("d2")
        }
        #expect(hub.sent("POST", "/api/v1/assistant/directions/d2/end").isEmpty)
    }

    @Test func contentFreeAssistantSettingsInvalidationDecodesWithoutSidebarField() throws {
        let named = try #require(ServerEvent.decode(Data(#"{"type":"assistant_settings","manager":"work"}"#.utf8)))
        if case .assistantSettings(let manager) = named {
            #expect(manager == "work")
        } else {
            Issue.record("expected .assistantSettings, got \(named)")
        }
        let defaultEvent = try #require(ServerEvent.decode(Data(#"{"type":"assistant_settings"}"#.utf8)))
        if case .assistantSettings(let manager) = defaultEvent {
            #expect(manager == nil)
        } else {
            Issue.record("expected .assistantSettings(nil), got \(defaultEvent)")
        }
    }

    // MARK: - Role Exclusivity, Capability Gating & Single-Navigation Uniqueness

    @Test func sidebarGroupsEnforceMutualExclusionAndSingleNavigationUniqueness() throws {
        let main = try Self.session("main", updated: 500)
        let bg = try Self.session("bg", updated: 490)
        let dir1 = try Self.session("dir-1", updated: 480)
        let pin1 = try Self.session("pin-1", state: "needs_you", updated: 100)
        let pin2 = try Self.session("pin-2", state: "idle", updated: 200)
        let wait1 = try Self.session("wait-1", state: "needs_you", updated: 300)
        let rec1 = try Self.session("rec-1", updated: 400)
        let all = [main, bg, dir1, pin1, pin2, wait1, rec1]

        // Conflicting raw pins (main, bg, dir-1) and duplicates are filtered out; server pin order [pin-2, pin-1] is kept.
        let pinned = AssistantSidebarGroups.pinned(
            all,
            pinnedIDs: ["main", "bg", "dir-1", "pin-2", "pin-1", "pin-2"],
            leaders: ["dir-1"],
            main: main.key,
            background: "bg"
        )
        #expect(pinned.map(\.sessionID) == ["pin-2", "pin-1"])

        let pinnedIDs = pinned.map(\.sessionID)
        let sections = AssistantSidebarGroups.sections(
            all,
            leaders: ["dir-1"],
            pinned: pinnedIDs,
            main: main.key,
            background: "bg"
        )
        // Waiting ordinary pin `pin-1` stays only in Pinned and does not duplicate into Waiting or Recent.
        #expect(sections.waiting.map(\.sessionID) == ["wait-1"])
        #expect(sections.recent.map(\.sessionID) == ["rec-1"])

        let directions = AssistantSidebarGroups.directions(all, leaders: ["dir-1"], main: main.key)
        let seenEverywhere = [main.sessionID] + directions.map(\.id) + pinnedIDs
            + sections.waiting.map(\.sessionID) + sections.recent.map(\.sessionID)
        #expect(Set(seenEverywhere).count == seenEverywhere.count, "every conversation appears at most once in navigation")
    }

    @Test func unsupportedCapabilityHidesPinsAndBlocksSpeculativeWrites() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let legacyState = try JSON.decoder.decode(
            APIClient.AssistantState.self,
            from: Data("""
            {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
             "pinned_conversations":[{"conversation_id":"c1","machine_id":"hub"}],
             "conversation_pins_supported":false,"conversations":[]}
            """.utf8)
        )
        model.assistantSettingsSaved(legacyState)

        #expect(model.conversationPinsSupported == false)
        #expect(model.pinnedConversations.isEmpty)
        #expect(model.assistantLeaders == ["dir-1"])

        await model.pinConversation("c2")
        await model.unpinConversation("c1")
        await model.endDirectionAndPin("dir-1")
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/c2/pin").isEmpty)
        #expect(hub.sent("DELETE", "/api/v1/assistant/conversations/c1/pin").isEmpty)
        #expect(hub.sent("POST", "/api/v1/assistant/directions/dir-1/end-and-pin").isEmpty)
        #expect(hub.sent("POST", "/api/v1/assistant/directions/dir-1/end").isEmpty)
    }

    // MARK: - Per-Manager Pending State, Optimistic Rollback & Stale Tree Protection

    @Test func pendingStateIsolatesManagersAndPreservesRoleExclusivity() {
        var pending = ConversationPinsPending()
        let pinC1 = APIClient.AssistantState.ConversationPin(conversationId: "c1", machineId: "m1")
        let pinD1 = APIClient.AssistantState.ConversationPin(conversationId: "d1", machineId: "m1")
        let existing = [APIClient.AssistantState.ConversationPin(conversationId: "c0", machineId: "m1")]

        let t1 = pending.begin(.pin(pinC1), id: "c1", in: "hub|work")
        let t2 = pending.begin(.endDirectionAndPin(pinD1), id: "d1", in: "hub|work")
        let t3 = pending.begin(.unpin, id: "c0", in: "hub|work")

        // Manager `work` sees optimistic additions and conversion immediately.
        #expect(pending.effectiveLeaders(["d1", "d2"], in: "hub|work") == ["d2"])
        #expect(pending.effectivePins(existing, in: "hub|work", excluding: ["main", "d2"]).map(\.conversationId) == ["d1", "c1"])

        // Default manager scope is completely unaffected.
        #expect(pending.effectiveLeaders(["d1", "d2"], in: "hub|") == ["d1", "d2"])
        #expect(pending.effectivePins(existing, in: "hub|", excluding: ["main", "d1", "d2"]).map(\.conversationId) == ["c0"])

        // Finishing mutations rolls back cleanly.
        pending.finish(id: "c1", token: t1, in: "hub|work")
        pending.finish(id: "d1", token: t2, in: "hub|work")
        pending.finish(id: "c0", token: t3, in: "hub|work")
        #expect(pending.effectiveLeaders(["d1", "d2"], in: "hub|work") == ["d1", "d2"])
        #expect(pending.effectivePins(existing, in: "hub|work", excluding: ["main", "d1", "d2"]).map(\.conversationId) == ["c0"])
    }

    @Test func failedPinAndConversionRollBackWithoutCallingLegacyEnd() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let stateJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
         "conversation_pins_supported":true,"pinned_conversations":[],"conversations":[]}
        """
        hub.on("GET", "/api/v1/assistant", json: stateJSON)
        hub.on("POST", "/api/v1/assistant/conversations/c1/pin") { _ in
            throw APIError(status: 409, message: "You can pin up to 50 chats.", fields: ["code": "conversation_pin_limit"])
        }
        hub.on("POST", "/api/v1/assistant/directions/dir-1/end-and-pin") { _ in
            throw APIError(status: 409, message: "This chat is no longer a direction.", fields: ["code": "not_a_direction"])
        }
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(stateJSON.utf8)))

        await model.pinConversation("c1", machineID: "hub")
        #expect(model.pinnedConversationIDs.isEmpty)
        #expect(!model.isConversationPinPending("c1"))

        await model.endDirectionAndPin("dir-1", machineID: "hub")
        #expect(model.assistantLeaders == ["dir-1"])
        #expect(model.pinnedConversationIDs.isEmpty)
        #expect(hub.sent("POST", "/api/v1/assistant/directions/dir-1/end").isEmpty)
    }

    @Test func staleDirectionTreeNeverOverwritesNewerFullProfileRoles() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let initialJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
         "conversation_pins_supported":true,"pinned_conversations":[],"conversations":[]}
        """
        let convertedJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":[],
         "conversation_pins_supported":true,
         "pinned_conversations":[{"conversation_id":"dir-1","machine_id":"hub"}],
         "conversations":[]}
        """
        let staleTreeJSON = """
        {"directions":[
            {"id":"main","secretary":true,"tasks":[]},
            {"id":"dir-1","name":"Product","tasks":[]}
        ]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(initialJSON.utf8)))

        var treeContinuation: CheckedContinuation<Data, Error>?
        hub.onAsync("GET", "/api/v1/assistant/directions/tree") { _ in
            try await withCheckedThrowingContinuation { continuation in
                treeContinuation = continuation
            }
        }
        hub.on("POST", "/api/v1/assistant/directions/dir-1/end-and-pin",
               json: #"{"conversation_id":"dir-1","ended":true,"pinned":true,"changed":true}"#)
        hub.on("GET", "/api/v1/assistant", json: convertedJSON)

        // Start a direction-tree read while `dir-1` is still a direction.
        let staleTreeTask = Task { await model.refreshDirectionTree(followLeaders: false) }
        for _ in 0..<200 where treeContinuation == nil { await Task.yield() }
        #expect(treeContinuation != nil)

        // Complete end-and-pin + full profile refresh before the stale tree returns.
        await model.endDirectionAndPin("dir-1", machineID: "hub")
        #expect(model.assistantLeaders.isEmpty)
        #expect(model.pinnedConversationIDs == ["dir-1"])

        // Deliver the stale tree response that still claims `dir-1` is a leader.
        treeContinuation?.resume(returning: Data(staleTreeJSON.utf8))
        await staleTreeTask.value

        // Authoritative newer profile snapshot must remain intact.
        #expect(model.assistantLeaders.isEmpty, "stale direction tree must not restore ended direction")
        #expect(model.pinnedConversationIDs == ["dir-1"], "ordinary pin must remain intact")
    }

    @Test func archivingClearsPinAndUnarchivingNeverRevivesIt() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let stateJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":[],
         "conversation_pins_supported":true,
         "pinned_conversations":[{"conversation_id":"c1","machine_id":"hub"}],
         "conversations":[]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(stateJSON.utf8)))
        hub.on("POST", "/api/v1/assistant/conversations/c1/archive", json: #"{"ok":true,"archived":true}"#)
        hub.on("POST", "/api/v1/assistant/conversations/c1/unarchive", json: #"{"ok":true,"archived":false}"#)

        let key = SessionKey(group: "", machineID: "hub", sessionID: "c1")
        #expect(model.pinnedConversationIDs == ["c1"])
        await model.archiveConversation(key, true)
        #expect(model.pinnedConversationIDs.isEmpty)
        await model.archiveConversation(key, false)
        #expect(model.pinnedConversationIDs.isEmpty, "restoring an archived chat must never revive its pin")
    }

    // MARK: - Order Preservation & Home Widget Priority

    @Test func reorderingRecentPreservesTemporarilyHiddenPinnedSlots() {
        let arranged = ["c1", "c2", "c3", "c4"]
        let shownRecent = ["c1", "c3", "c4"] // c2 is temporarily shown in Pinned
        let movedDown = ConversationArrange.orderAfterMove(
            arranged: arranged, shown: shownRecent, saved: arranged, pinnedHidden: ["c2"], from: "c1", to: "c3"
        )
        #expect(movedDown == ["c3", "c2", "c1", "c4"])

        let steppedUp = ConversationArrange.orderAfterStep(
            arranged: arranged, shown: shownRecent, saved: arranged, pinnedHidden: ["c2"], id: "c4", by: -1
        )
        #expect(steppedUp == ["c1", "c2", "c4", "c3"])

        // When c2 is visible (e.g. in All Chats), normal reordering applies without pinning its slot.
        let inAllChats = ConversationArrange.orderAfterMove(
            arranged: arranged, shown: arranged, saved: arranged, pinnedHidden: ["c2"], from: "c1", to: "c3"
        )
        #expect(inAllChats == ["c2", "c3", "c1", "c4"])
    }

    @Test func homeWidgetKeepsExistingRolesAndPrioritizesOrdinaryPinsAmongRecent() throws {
        let main = try Self.session("main", updated: 1000)
        let dir = try Self.session("dir-1", updated: 900)
        let pinOld = try Self.session("pin-old", title: "Trip plan", updated: 100)
        let recNew = try Self.session("rec-new", title: "Latest chat", updated: 800)
        let choices = HomeWidgetWriter.conversationChoices(
            main: main.key,
            mainTitle: "Persona",
            mainUpdatedAt: 1000,
            conversations: [main, dir, pinOld, recNew],
            leaders: ["dir-1"],
            pinnedIDs: ["pin-old", "dir-1", "main"],
            backgroundSupervisor: nil,
            directionNames: ["dir-1": "Roadmap"]
        )
        #expect(choices.map(\.id) == ["main", "dir-1", "pin-old", "rec-new"])
        #expect(choices.map(\.role) == [.main, .direction, .recent, .recent])
        #expect(choices[1].title == "Roadmap")
        #expect(choices[2].title == "Trip plan")
    }

    // MARK: - Orthogonal Pins Capability Gate (#32533)

    @Test func snapshotStripsReadOnlyPinCapabilitiesOnSaveAndRestore() throws {
        let stateJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[{"conversation_id":"dir-1","machine_id":"hub"}],"conversations":[]}
        """
        let state = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(stateJSON.utf8))
        #expect(state.conversationPinsSupported == true)
        #expect(state.conversationPinsOrthogonal == true)

        // Encoding DevSnapshot strips both read-only capability flags.
        let snapshot = AppModel.DevSnapshot(
            machines: [], sessions: [], interactions: [], assistant: state,
            managers: nil, defaultManager: nil, picked: state, pickedManager: "work"
        )
        let data = try JSON.encoder.encode(snapshot)
        let decoded = try JSON.decoder.decode(AppModel.DevSnapshot.self, from: data)
        #expect(decoded.assistant?.conversationPinsSupported == false)
        #expect(decoded.assistant?.conversationPinsOrthogonal == false)
        #expect(decoded.picked?.conversationPinsSupported == false)
        #expect(decoded.picked?.conversationPinsOrthogonal == false)

        // Even a pre-existing on-disk snapshot carrying true flags is stripped upon restore.
        let folder = FileManager.default.temporaryDirectory.appending(path: "orthogonal-snap-" + UUID().uuidString)
        let rawSnapJSON = """
        {"machines":[],"sessions":[],"interactions":[],
         "assistant":\(stateJSON)}
        """
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try Data(rawSnapJSON.utf8).write(to: folder.appending(path: AppModel.snapshotName("") + ".json"))
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        model.connectOnly(.demo)
        model.restoreSaved()
        #expect(model.conversationPinsSupported == false)
        #expect(model.conversationPinsOrthogonal == false)
        #expect(model.pinnedConversations.isEmpty)
    }

    @Test func orthogonalPinsAllowDirectionLeadsAndKeepMainAndBackgroundExcluded() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let initialJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","background_supervisor":"bg",
         "leaders":["dir-1","dir-2"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"main","machine_id":"hub"},
            {"conversation_id":"bg","machine_id":"hub"},
            {"conversation_id":"dir-1","machine_id":"hub"},
            {"conversation_id":"chat-1","machine_id":"hub"}
         ],"conversations":[]}
        """
        let afterPinJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","background_supervisor":"bg",
         "leaders":["dir-1","dir-2"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"dir-2","machine_id":"hub"},
            {"conversation_id":"dir-1","machine_id":"hub"},
            {"conversation_id":"chat-1","machine_id":"hub"}
         ],"conversations":[]}
        """
        let afterUnpinJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","background_supervisor":"bg",
         "leaders":["dir-1","dir-2"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"dir-2","machine_id":"hub"},
            {"conversation_id":"chat-1","machine_id":"hub"}
         ],"conversations":[]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(initialJSON.utf8)))
        #expect(model.conversationPinsOrthogonal == true)
        #expect(model.pinnedConversationIDs == ["dir-1", "chat-1"])

        // Main and background supervisor remain non-pinnable even in orthogonal mode.
        await model.pinConversation("main", machineID: "hub")
        await model.pinConversation("bg", machineID: "hub")
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/main/pin").isEmpty)
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/bg/pin").isEmpty)

        // Pinning an unpinned direction lead succeeds and leaves leaders intact.
        hub.on("POST", "/api/v1/assistant/conversations/dir-2/pin",
               json: #"{"conversation_id":"dir-2","pinned":true,"changed":true}"#)
        hub.on("GET", "/api/v1/assistant", json: afterPinJSON)
        await model.pinConversation("dir-2", machineID: "hub")
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/dir-2/pin").count == 1)
        #expect(model.pinnedConversationIDs == ["dir-2", "dir-1", "chat-1"])
        #expect(model.assistantLeaders == ["dir-1", "dir-2"])

        // Unpinning a pinned direction lead succeeds without ending supervision.
        hub.on("DELETE", "/api/v1/assistant/conversations/dir-1/pin",
               json: #"{"conversation_id":"dir-1","pinned":false,"changed":true}"#)
        hub.on("GET", "/api/v1/assistant", json: afterUnpinJSON)
        await model.unpinConversation("dir-1")
        #expect(hub.sent("DELETE", "/api/v1/assistant/conversations/dir-1/pin").count == 1)
        #expect(model.pinnedConversationIDs == ["dir-2", "chat-1"])
        #expect(model.assistantLeaders == ["dir-1", "dir-2"])
    }

    @Test func orthogonalMakeDirectionDefaultsToPinnedAndEndDirectionPreservesPinState() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let initialJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main",
         "leaders":["dir-pinned","dir-unpinned"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[{"conversation_id":"dir-pinned","machine_id":"hub"}],
         "conversations":[]}
        """
        let afterMakeJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main",
         "leaders":["dir-pinned","dir-unpinned","chat-promoted"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"chat-promoted","machine_id":"hub"},
            {"conversation_id":"dir-pinned","machine_id":"hub"}
         ],"conversations":[]}
        """
        let afterEndPinnedJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main",
         "leaders":["dir-unpinned","chat-promoted"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"chat-promoted","machine_id":"hub"},
            {"conversation_id":"dir-pinned","machine_id":"hub"}
         ],"conversations":[]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(initialJSON.utf8)))

        var makeContinuation: CheckedContinuation<Data, Error>?
        hub.onAsync("POST", "/api/v1/assistant/directions/chat-promoted/make") { _ in
            try await withCheckedThrowingContinuation { continuation in
                makeContinuation = continuation
            }
        }
        hub.on("GET", "/api/v1/assistant", json: afterMakeJSON)

        // Start promoting chat-promoted and verify optimistic default pin while in-flight.
        let makeTask = Task { await model.setDirectionLead("chat-promoted", true) }
        for _ in 0..<200 where makeContinuation == nil { await Task.yield() }
        #expect(model.isConversationPinned("chat-promoted"), "optimistic makeDirection should default to pinned")
        makeContinuation?.resume(returning: Data(#"{"ok":true}"#.utf8))
        await makeTask.value
        #expect(model.assistantLeaders.contains("chat-promoted"))
        #expect(model.isConversationPinned("chat-promoted"))

        // Ending a pinned direction keeps its pin intact.
        hub.on("POST", "/api/v1/assistant/directions/dir-pinned/end", json: #"{"ok":true}"#)
        hub.on("GET", "/api/v1/assistant", json: afterEndPinnedJSON)
        await model.setDirectionLead("dir-pinned", false)
        #expect(!model.assistantLeaders.contains("dir-pinned"))
        #expect(model.isConversationPinned("dir-pinned"), "ending a pinned direction must preserve its pin state")
    }

    @Test func orthogonalDirectionTreeRefreshAcceptsPinnedLeadersWithoutConflict() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let stateJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[{"conversation_id":"dir-1","machine_id":"hub"},{"conversation_id":"dir-2","machine_id":"hub"}],
         "conversations":[]}
        """
        let treeJSON = """
        {"directions":[
            {"id":"main","secretary":true,"tasks":[]},
            {"id":"dir-1","name":"Product","tasks":[]},
            {"id":"dir-2","name":"Infra","tasks":[]}
        ]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(stateJSON.utf8)))
        hub.on("GET", "/api/v1/assistant/directions/tree", json: treeJSON)
        await model.refreshDirectionTree(followLeaders: false)
        #expect(model.assistantLeaders == ["dir-1", "dir-2"])
        #expect(model.pinnedConversationIDs == ["dir-1", "dir-2"])
    }

    @Test func legacyHubOmittingOrthogonalFlagKeepsLeaderExclusion() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let legacyJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","leaders":["dir-1"],
         "conversation_pins_supported":true,
         "pinned_conversations":[{"conversation_id":"dir-1","machine_id":"hub"},{"conversation_id":"chat-1","machine_id":"hub"}],
         "conversations":[]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(legacyJSON.utf8)))
        #expect(model.conversationPinsSupported == true)
        #expect(model.conversationPinsOrthogonal == false)
        #expect(model.pinnedConversationIDs == ["chat-1"])

        await model.pinConversation("dir-1", machineID: "hub")
        #expect(hub.sent("POST", "/api/v1/assistant/conversations/dir-1/pin").isEmpty)
    }

    // MARK: - 2-Section Sidebar Projection, Direction Membership Logic & All Chats (#32533)

    @Test func orthogonalSidebarProjectionCollapsesToTwoSectionsAndSurfacesUnpinnedDirections() async throws {
        let hub = FakeHub()
        let model = try Self.makeModel(hub)
        let main = try Self.session("main", updated: 500)
        let bg = try Self.session("bg", updated: 490)
        let dirPin = try Self.session("dir-pin", title: "Roadmap raw", updated: 100)
        let chatPin = try Self.session("chat-pin", title: "Trip plan", updated: 150)
        let dirWaiting = try Self.session("dir-wait", title: "Release ops", updated: 120)
        let dirQuiet = try Self.session("dir-quiet", title: "Quiet dir", updated: 200)
        let rec1 = try Self.session("rec-1", title: "Recent chat", updated: 400)
        let all = [main, bg, dirPin, chatPin, dirWaiting, dirQuiet, rec1]

        let stateJSON = """
        {"machine_id":"hub","launcher":"claude","cwd":"/work","main":"main","background_supervisor":"bg",
         "leaders":["dir-pin","dir-wait","dir-quiet","outside-dir"],
         "conversation_pins_supported":true,"conversation_pins_orthogonal":true,
         "pinned_conversations":[
            {"conversation_id":"dir-pin","machine_id":"hub"},
            {"conversation_id":"chat-pin","machine_id":"hub"}
         ],"conversations":[]}
        """
        let treeJSON = """
        {"directions":[
            {"id":"main","secretary":true,"tasks":[]},
            {"id":"dir-pin","name":"Roadmap","counts":{"working":1,"needs_you":0},"running":true,"tasks":[]},
            {"id":"dir-wait","name":"Release ops","counts":{"working":0,"needs_you":2},"running":false,"tasks":[]},
            {"id":"dir-quiet","name":"Quiet dir","counts":{"working":0,"needs_you":0},"running":false,"tasks":[]},
            {"id":"outside-dir","name":"External","external":true,"machine_id":"box","session_id":"ext","tasks":[]}
        ]}
        """
        model.assistantSettingsSaved(try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(stateJSON.utf8)))
        hub.on("GET", "/api/v1/assistant/directions/tree", json: treeJSON)
        await model.refreshDirectionTree(followLeaders: false)

        let chats = AssistantSidebarGroups.chats(all, model: model, tasks: .none, open: false)
        // Standalone Directions section is omitted.
        #expect(chats.directions.isEmpty)
        // Pinned includes both pinned direction lead and pinned ordinary chat in server order.
        #expect(chats.pinned.map(\.sessionID) == ["dir-pin", "chat-pin"])
        // Outside direction stays accessible in Pinned.
        #expect(chats.pinnedOutside.map(\.id) == ["outside-dir"])
        // Unpinned direction with needs_you > 0 surfaces in Waiting for You without opening any fold.
        #expect(chats.sections.waiting.map(\.sessionID) == ["dir-wait"])
        // Unpinned quiet direction flows naturally into Recent alongside ordinary chats.
        #expect(chats.sections.recent.map(\.sessionID) == ["rec-1", "dir-quiet"])

        // Single-navigation uniqueness invariant across every section.
        let seenEverywhere = [main.sessionID] + chats.directions.map(\.id) + chats.pinned.map(\.sessionID)
            + chats.pinnedOutside.map(\.id) + chats.sections.waiting.map(\.sessionID)
            + chats.sections.recent.map(\.sessionID)
        #expect(Set(seenEverywhere).count == seenEverywhere.count)
    }

    @Test func directionMembershipLogicSupportsThreeStatesSearchAndSubmissionGuards() {
        let choices = [
            DirectionFilings.Choice(id: "d1", name: "Product Roadmap"),
            DirectionFilings.Choice(id: "d2", name: "Infra Migration"),
            DirectionFilings.Choice(id: "d3", name: "季度读书笔记"),
        ]

        #expect(DirectionMembershipLogic.initialMode(currentFiledID: nil) == .standalone)
        #expect(DirectionMembershipLogic.initialMode(currentFiledID: "d2") == .filed)

        #expect(DirectionMembershipLogic.filteredChoices(choices, query: "").map(\.id) == ["d1", "d2", "d3"])
        #expect(DirectionMembershipLogic.filteredChoices(choices, query: "road").map(\.id) == ["d1"])
        #expect(DirectionMembershipLogic.filteredChoices(choices, query: "读书").map(\.id) == ["d3"])
        #expect(DirectionMembershipLogic.filteredChoices(choices, query: "missing").isEmpty)

        #expect(DirectionMembershipLogic.effectiveSelectedDirectionID(selected: "d2", currentFiledID: "d1", choices: choices) == "d2")
        #expect(DirectionMembershipLogic.effectiveSelectedDirectionID(selected: "gone", currentFiledID: "d2", choices: choices) == "d2")
        #expect(DirectionMembershipLogic.effectiveSelectedDirectionID(selected: nil, currentFiledID: nil, choices: choices) == "d1")
        #expect(DirectionMembershipLogic.effectiveSelectedDirectionID(selected: nil, currentFiledID: nil, choices: []) == nil)

        // Standalone submits only when unfiling an already-filed chat.
        #expect(!DirectionMembershipLogic.canSubmit(mode: .standalone, currentFiledID: nil, selectedDirectionID: "d1", canFile: true))
        #expect(DirectionMembershipLogic.canSubmit(mode: .standalone, currentFiledID: "d1", selectedDirectionID: "d1", canFile: true))
        // Filed submits only when a different target direction is chosen and filing is available.
        #expect(!DirectionMembershipLogic.canSubmit(mode: .filed, currentFiledID: "d1", selectedDirectionID: "d1", canFile: true))
        #expect(DirectionMembershipLogic.canSubmit(mode: .filed, currentFiledID: "d1", selectedDirectionID: "d2", canFile: true))
        #expect(!DirectionMembershipLogic.canSubmit(mode: .filed, currentFiledID: nil, selectedDirectionID: "d2", canFile: false))
        // Standalone direction promotion always enables Make Direction.
        #expect(DirectionMembershipLogic.canSubmit(mode: .direction, currentFiledID: nil, selectedDirectionID: nil, canFile: false))
    }

    @Test func allChatsOrthogonalSectionsSeparatePinnedFromDateOrCustomRecentGroups() throws {
        let now = Date(timeIntervalSince1970: 1_760_000_000)
        let pin1 = try Self.session("pin-1", updated: now.timeIntervalSince1970 - 86_400 * 10)
        let pin2 = try Self.session("pin-2", updated: now.timeIntervalSince1970 - 60)
        let today = try Self.session("today-1", updated: now.timeIntervalSince1970 - 120)
        let older = try Self.session("older-1", updated: now.timeIntervalSince1970 - 86_400 * 20)

        let byDate = AutoConversationsView.orthogonalSections(
            [pin2, today, pin1, older], pinnedIDs: ["pin-1", "pin-2"], customOrder: false, now: now
        )
        #expect(byDate.first?.id == "pinned")
        #expect(byDate.first?.sessions.map(\.sessionID) == ["pin-1", "pin-2"])
        #expect(byDate.first?.movable == false)
        #expect(byDate.dropFirst().flatMap(\.sessions).map(\.sessionID) == ["today-1", "older-1"])
        #expect(byDate.dropFirst().allSatisfy { $0.movable })

        // With a custom order, unpinned chats collapse into a single movable Recent section.
        let byCustom = AutoConversationsView.orthogonalSections(
            [pin2, today, pin1, older], pinnedIDs: ["pin-1", "pin-2"], customOrder: true, now: now
        )
        #expect(byCustom.map(\.id) == ["pinned", "recent"])
        #expect(byCustom[1].sessions.map(\.sessionID) == ["today-1", "older-1"])
        #expect(byCustom[1].movable == true)

        // When nothing is pinned, the Pinned section is omitted.
        let noPins = AutoConversationsView.orthogonalSections([today], pinnedIDs: [], customOrder: true, now: now)
        #expect(noPins.map(\.id) == ["recent"])
    }
}
