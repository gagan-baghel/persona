import Foundation
import Testing
import UIKit
@testable import Persona
import PersonaWire

/// Steering a queue (#6088, #27885): which sessions get Send Now and Move Up / Down, and the order a move asks for.
@MainActor
struct QueueSteerTests {
    private func session(_ extra: String) throws -> Session {
        let json = #"{"machine_id":"m","session_id":"s","title":"t","cwd":"/tmp/p","status":"working","state":"working""# + extra + "}"
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    private func photoPayload() throws -> ImagePayload {
        let image = UIGraphicsImageRenderer(size: CGSize(width: 2, height: 2)).image { _ in }
        return ImagePayload(mime: "image/png", data: try #require(image.pngData()).base64EncodedString())
    }

    /// A folder of its own for each model: these tests share the session key m/s, and the composer's saved state would
    /// otherwise carry one test's draft into the next one's starting composer (#24231 saw "photo" from a sibling test).
    private static func scratch() -> URL {
        let url = URL.temporaryDirectory.appending(path: "queue-steer-\(UUID().uuidString)")
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    private func personaModel(_ raw: String, payload: ImagePayload) throws -> (model: AppModel, key: SessionKey) {
        let response: [String: Any] = ["queue": [raw], "images": [[["mime": payload.mime, "data": payload.data]]]]
        let hub = FakeHub()
        hub.on("POST", "/api/v1/sessions/m/s/queue", json: String(decoding: try JSONSerialization.data(withJSONObject: response), as: UTF8.self))
        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        let queued = String(decoding: try JSONSerialization.data(withJSONObject: [raw]), as: UTF8.self)
        model.applySessions([MachineRef(group: "", id: "m"): [try session(",\"assistant\":true,\"queued\":" + queued)]])
        return (model, SessionKey(machineID: "m", sessionID: "s"))
    }

    @Test func aMoveIsTheQueueInItsNewOrder() {
        #expect(QueueOrder.moved(count: 3, index: 1, by: -1) == [1, 0, 2])
        #expect(QueueOrder.moved(count: 3, index: 1, by: 1) == [0, 2, 1])
        #expect(QueueOrder.moved(count: 3, index: 0, by: -1) == nil, "the first one goes no higher")
        #expect(QueueOrder.moved(count: 3, index: 2, by: 1) == nil, "the last one goes no lower")
        #expect(QueueOrder.moved(count: 3, index: 5, by: -1) == nil, "an index the queue no longer has")
    }

    @Test func ownQueueCountLeavesRelayedMessagesOutAndClampsTheirCount() throws {
        let queue = #","queued":["one","two","relay"]"#
        #expect(try session(queue).ownQueuedCount == 3, "an older hub has only the user's own messages")
        #expect(try session(queue + #","queued_relayed":1"#).ownQueuedCount == 2)
        #expect(try session(queue + #","queued_relayed":99"#).ownQueuedCount == 0, "a stale count cannot make the own count negative")
        #expect(try session(queue + #","queued_relayed":-2"#).ownQueuedCount == 3, "a malformed negative count is none")
    }

    /// A capabilities object that sends, with `queue_send_now` and `queue_edit` as given (nil: the key left out, as an
    /// older node does).
    private static func caps(sendNow: Bool? = nil, queueEdit: Bool? = nil, send: Bool = true) -> String {
        let said = sendNow.map { #","queue_send_now":\#($0)"# } ?? ""
        let edited = queueEdit.map { #","queue_edit":\#($0)"# } ?? ""
        return #","capabilities":{"read":true,"send":\#(send),"interrupt":true,"terminal":true\#(said)\#(edited)}"#
    }

    @Test func queueSendNowDecodes() throws {
        let decode = { (raw: String) throws -> Bool? in
            try JSON.decoder.decode(SessionCapabilities.self, from: Data(raw.utf8)).queueSendNow
        }
        #expect(try decode(#"{"send":true,"queue_send_now":true}"#) == true)
        #expect(try decode(#"{"send":true,"queue_send_now":false}"#) == false)
        #expect(try decode(#"{"send":true}"#) == nil, "an older node leaves it out")
        #expect(try decode(#"{"send":true,"queue_send_now":"yes"}"#) == nil, "a value this app cannot read is no answer")
        let agy = try session(#","agent":"agy","pane_id":"w1:p1""# + Self.caps(sendNow: true))
        #expect(agy.capabilities?.queueSendNow == true)
        let again = try JSON.decoder.decode(Session.self, from: JSON.encoder.encode(agy))
        #expect(again.capabilities?.queueSendNow == true, "kept when the session is saved and read back")
    }

    @Test func queueEditDecodes() throws {
        let decode = { (raw: String) throws -> Bool? in
            try JSON.decoder.decode(SessionCapabilities.self, from: Data(raw.utf8)).queueEdit
        }
        #expect(try decode(#"{"send":true,"queue_edit":true}"#) == true)
        #expect(try decode(#"{"send":true,"queue_edit":false}"#) == false)
        #expect(try decode(#"{"send":true}"#) == nil, "an older node leaves it out")
        #expect(try decode(#"{"send":true,"queue_edit":"yes"}"#) == nil, "a value this app cannot read is no answer")
        // The Cursor ACP runtime declares both queue_edit and queue_send_now (cursoracp_bridge.go hello caps).
        let cursor = try session(#","agent":"cursor""# + Self.caps(sendNow: true, queueEdit: true))
        #expect(cursor.capabilities?.queueEdit == true)
        #expect(cursor.capabilities?.queueSendNow == true)
        let again = try JSON.decoder.decode(Session.self, from: JSON.encoder.encode(cursor))
        #expect(again.capabilities?.queueEdit == true, "kept when the session is saved and read back")
    }

    /// `queue_edit` decides editing (take back, delete) and reordering for every agent, as on the web (`editable`): an
    /// explicit true/false wins over the agent fallback, and a non-sending session never edits.
    @Test func queueEditDecidesEditingAndReordering() throws {
        let cursor = try session(#","agent":"cursor""# + Self.caps(sendNow: true, queueEdit: true))
        #expect(cursor.canEditQueue)
        #expect(cursor.reordersQueue, "a Cursor ACP queue that declares queue_edit can reorder")
        #expect(cursor.steersQueue)
        // Antigravity CLI: Send Now yes, edit and reorder no (the node says queue_edit: false).
        let agy = try session(#","agent":"agy","pane_id":"w1:p1""# + Self.caps(sendNow: true, queueEdit: false))
        #expect(agy.steersQueue)
        #expect(!agy.canEditQueue)
        #expect(!agy.reordersQueue)
        // An explicit no wins over the Claude-terminal fallback.
        let claude = try session(#","agent":"claude","pane_id":"w1:p1""# + Self.caps(queueEdit: false))
        #expect(!claude.canEditQueue)
        #expect(!claude.reordersQueue)
        // The read-only external Cursor owner (send: false) edits nothing even where the cap says true.
        let readOnly = try session(#","agent":"cursor""# + Self.caps(queueEdit: true, send: false))
        #expect(!readOnly.canEditQueue)
        #expect(!readOnly.reordersQueue)
    }

    /// With no `queue_edit` key (an older node), the app keeps the web fallback: a Persona conversation or any
    /// non-runtime agent except Antigravity CLI can edit; a runtime source or agy cannot until its node says so.
    @Test func queueEditFallbackMatchesTheWeb() throws {
        #expect(try session(#","agent":"cursor""#).canEditQueue, "a Cursor row from an older node is a non-runtime source")
        #expect(try session(#","agent":"claude","pane_id":"w1:p1""#).canEditQueue)
        #expect(try session(#","agent":"codex","pane_id":"w1:p1""#).canEditQueue)
        #expect(try session(#","agent":"opencode","pane_id":"w1:p1""#).canEditQueue)
        #expect(try session(#","assistant":true"#).canEditQueue, "a Persona conversation edits")
        #expect(try !session(#","agent":"agy","pane_id":"w1:p1""#).canEditQueue, "agy takes Send Now but no edit")
        #expect(try !session(#","agent":"agy","source_kind":"runtime""#).canEditQueue)
        #expect(try !session(#","agent":"cursor","source_kind":"runtime""#).canEditQueue, "a runtime source needs its cap")
        #expect(try !session(#","assistant":true,"source_kind":"runtime""#).canEditQueue,
                "a source-bearing row with no capabilities is not sendable, so it cannot edit")
        #expect(try session(#","assistant":true,"source_kind":"runtime""# + Self.caps()).canEditQueue,
                "a Persona chat with a send cap stays editable from a runtime source, as the web persona branch")
        #expect(try !session(#","agent":"agy","assistant":true"#).canEditQueue, "an agy Persona chat still fails the agent check")
    }

    /// The node's `queue_send_now` decides Send Now for every Agent that is not the main chat, as on the web (#27885):
    /// true and false win over the agent, and an omitted one falls back to Claude Code, Antigravity CLI and Codex.
    @Test func queueSendNowDecidesSendNowForEveryAgent() throws {
        for agent in ["agy", "codex", "claude"] {
            let pane = #","agent":"\#(agent)","pane_id":"w1:p1""#
            #expect(try session(pane + Self.caps(sendNow: true)).steersQueue, "\(agent): the node says it can")
            #expect(try !session(pane + Self.caps(sendNow: false)).steersQueue, "\(agent): the node says it cannot")
            #expect(try session(pane + Self.caps(sendNow: nil)).steersQueue, "\(agent): an older node, the web's fallback")
            #expect(try session(pane).steersQueue, "\(agent): an older node with no capabilities at all")
            #expect(try !session(pane + Self.caps(sendNow: true, send: false)).steersQueue,
                    "\(agent): never where nothing can be sent")
            #expect(try !session(pane + #","archived":true"#).steersQueue, "\(agent): a stopped Agent takes no messages")
        }
        #expect(try session(#","pane_id":"w1:p1""#).steersQueue, "an older hub that does not name the agent: Claude")
        #expect(try !session(#","agent":"opencode","pane_id":"w1:p1""# + Self.caps(sendNow: nil)).steersQueue,
                "an agent the fallback does not know waits for its node to say")
        #expect(try session(#","agent":"opencode","pane_id":"w1:p1""# + Self.caps(sendNow: true)).steersQueue)
    }

    /// A runtime's session (Orca, Paseo, agy's own runtime) takes Send Now only where its runtime says so (#27885).
    @Test func aRuntimeSessionSendsNowOnlyWhereItsRuntimeSays() throws {
        let runtime = #","agent":"agy","source_kind":"runtime""#
        #expect(try session(runtime + Self.caps(sendNow: true)).steersQueue)
        #expect(try !session(runtime + Self.caps(sendNow: false)).steersQueue)
        #expect(try !session(runtime + Self.caps(sendNow: nil)).steersQueue, "the web's fallback leaves runtimes out")
        let desktop = #","agent":"codex","source_kind":"codex_app_server""#
        #expect(try !session(desktop + Self.caps(sendNow: false)).steersQueue, "an external Codex owner says no")
    }

    /// Persona conversations other than the main one (another chat, a direction's or a space's) keep Send Now; the node's
    /// word wins there too, as on the web.
    @Test func everyPersonaConversationSendsNow() throws {
        #expect(try session(#","assistant":true"#).steersQueue, "a Persona conversation")
        #expect(try session(#","assistant":true,"space":"health""#).steersQueue, "a space's conversation")
        #expect(try session(#","assistant":true,"agent":"agy""#).steersQueue, "a Persona conversation running on agy")
        #expect(try session(#","assistant":true,"agent":"codex","pane_id":"w1:p1""#).steersQueue)
        #expect(try !session(#","assistant":true"# + Self.caps(sendNow: false)).steersQueue)
        #expect(try !session(#","assistant":true"# + Self.caps(sendNow: nil, send: false)).steersQueue)
    }

    /// Move Up / Down is not Send Now (#27885): an Antigravity CLI's node takes Send Now but no new order
    /// (`queue_edit: false`), so only a Claude Code in a terminal and a Persona conversation reorder, as before.
    @Test func onlyAClaudeInATerminalOrAPersonaChatReordersItsQueue() throws {
        #expect(try session(#","agent":"claude","pane_id":"w1:p1""#).reordersQueue)
        #expect(try session(#","pane_id":"w1:p1""#).reordersQueue, "an older hub that does not name the agent: Claude")
        #expect(try session(#","assistant":true"#).reordersQueue)
        #expect(try !session(#","agent":"agy","pane_id":"w1:p1""# + Self.caps(sendNow: true)).reordersQueue)
        #expect(try !session(#","agent":"codex","pane_id":"w1:p1""# + Self.caps(sendNow: true)).reordersQueue)
        #expect(try !session(#","agent":"claude""#).reordersQueue, "not in a terminal pane")
        #expect(try !session(#","agent":"claude","pane_id":"w1:p1""# + Self.caps(sendNow: true, send: false)).reordersQueue)
    }

    /// Send Now from an Agent that is not Claude Code reaches the hub (#27885): the app adds no Claude-only gate.
    @Test func sendNowFromAnAntigravityAgentReachesTheHub() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/sessions/m/s/queue/send-now", json: #"{"sent":true}"#)
        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        let agy = try session(#","agent":"agy","pane_id":"w1:p1","queued":["one"]"# + Self.caps(sendNow: true))
        #expect(agy.steersQueue)
        model.applySessions([MachineRef(group: "", id: "m"): [agy]])
        await model.sendQueuedNow(SessionKey(machineID: "m", sessionID: "s"))
        #expect(hub.sent("POST", "/api/v1/sessions/m/s/queue/send-now").count == 1)
        #expect(model.toast?.style == .success, "\(String(describing: model.toast?.message))")
    }

    /// A Cursor ACP queue edit rides the same hub REST route as every agent (`POST …/queue` → node
    /// `session.queue.edit`, `cursoracp_bridge.go`): `keep` are the original indexes in the wanted order, and the
    /// Codex-only `expected_queue` is absent. The capability (`queue_edit: true`) is what lets the UI offer it.
    @Test func cursorQueueEditAndMoveUseTheKeepContract() async throws {
        let hub = FakeHub()
        // The bridge answers the full pre-edit queue in original index order (its `QueueEdit.queue`).
        hub.on("POST", "/api/v1/sessions/m/s/queue", json: #"{"queue":["one","two"]}"#)
        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        let cursor = try session(#","agent":"cursor","queued":["one","two"]"# + Self.caps(sendNow: true, queueEdit: true))
        #expect(cursor.canEditQueue && cursor.reordersQueue)
        model.applySessions([MachineRef(group: "", id: "m"): [cursor]])
        let key = SessionKey(machineID: "m", sessionID: "s")

        await model.editQueued(key, index: 0, delete: true)
        let edits = hub.sent("POST", "/api/v1/sessions/m/s/queue")
        #expect(edits.count == 1)
        let editBody = try #require(edits.first?.body)
        let editJSON = try #require(JSONSerialization.jsonObject(with: editBody) as? [String: Any])
        #expect(editJSON["keep"] as? [Int] == [1], "delete index 0 keeps index 1")
        #expect(editJSON["expected_queue"] == nil, "only Codex sends expected_queue")
        #expect(model.toast?.style != .error, "\(String(describing: model.toast?.message))")

        await model.moveQueued(key, index: 0, by: 1)
        let moves = hub.sent("POST", "/api/v1/sessions/m/s/queue")
        #expect(moves.count == 2)
        let moveBody = try #require(moves.last?.body)
        let moveJSON = try #require(JSONSerialization.jsonObject(with: moveBody) as? [String: Any])
        #expect(moveJSON["keep"] as? [Int] == [1, 0], "moving the first row down reverses the two")
    }

    /// A node that says `queue_edit: false` still answers Send Now, but the model marks the queue uneditable so the
    /// row menu offers copy only (the agy mock shape `MOCK_QUEUE=agy`).
    @Test func queueEditFalseKeepsSendNowButHidesEditing() throws {
        let agy = try session(#","agent":"agy","pane_id":"w1:p1","queued":["one"]"# + Self.caps(sendNow: true, queueEdit: false))
        #expect(agy.steersQueue)
        #expect(!agy.canEditQueue)
        #expect(!agy.reordersQueue)
    }

    @Test func relayedMessagesCannotBeEditedMovedOrSentNow() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/sessions/m/s/queue", json: #"{"queue":["one","two","relay"]}"#)
        hub.on("POST", "/api/v1/sessions/m/s/queue/send-now", json: #"{"sent":true}"#)
        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        let ref = MachineRef(group: "", id: "m")
        model.applySessions([ref: [try session(#","assistant":true,"queued":["one","two","relay"],"queued_relayed":1"#)]])
        let key = SessionKey(machineID: "m", sessionID: "s")
        await model.editQueued(key, index: 2, delete: true)
        await model.moveQueued(key, index: 2, by: -1)

        model.applySessions([ref: [try session(#","assistant":true,"queued":["relay"],"queued_relayed":1"#)]])
        await model.sendQueuedNow(key)
        #expect(hub.sent("POST", "/api/v1/sessions/m/s/queue").isEmpty, "relayed messages are not queue-edit indexes")
        #expect(hub.sent("POST", "/api/v1/sessions/m/s/queue/send-now").isEmpty, "nothing of the user's own waits to send")
    }

    /// The shared wire samples of a Persona chat's take-back (spec/fixtures/wire/queue.json): a message without photos
    /// is `null` among the others' photos, and no `images` at all when none has any (#5858).
    private static func wireSample(_ name: String) throws -> Data {
        let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let all = try JSONSerialization.jsonObject(with: Data(contentsOf: repo.appending(path: "spec/fixtures/wire/queue.json"))) as? [[String: Any]]
        let sample = try #require(all?.first { $0["name"] as? String == name }?["input"])
        return try JSONSerialization.data(withJSONObject: sample)
    }

    @Test func theWireSamplesDecode() throws {
        let mixed = try JSON.decoder.decode(APIClient.QueueResponse.self, from: Self.wireSample("queue_edit_images"))
        #expect(mixed.queue == ["请看这张图。", "再检查一遍。"])
        #expect(mixed.images?.map(\.count) == [1, 0])
        #expect(mixed.images?.first?.first?.mime == "image/png")
        let words = try JSON.decoder.decode(APIClient.QueueResponse.self, from: Self.wireSample("queue_edit_words"))
        #expect(words.queue.count == 2 && words.images == nil)
    }

    /// Taking either message back from a queue where only one has photos works, and each comes back with its own
    /// photos (#5858: the null element failed the whole take-back).
    @Test func takeBackFromAQueueWhereOnlySomeHavePhotos() async throws {
        let answer = try Self.wireSample("queue_edit_images")
        for (index, text, photos) in [(1, "再检查一遍。", 0), (0, "请看这张图。", 1)] {
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m/s/queue", json: String(decoding: answer, as: UTF8.self))
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            model.applySessions([MachineRef(group: "", id: "m"): [try session(#","assistant":true,"queued":["请看这张图。","再检查一遍。"]"#)]])
            let key = SessionKey(machineID: "m", sessionID: "s")
            await model.editQueued(key, index: index, delete: false)
            #expect(model.toast?.style != .error, "message \(index): \(String(describing: model.toast?.message))")
            #expect(model.drafts[key] == text)
            #expect(model.composerAttachments(key).images.count == photos)
        }
    }

    @Test func personaPhotoOnlyTakeBackOmitsStandInWords() async throws {
        let standIn = String(localized: "Please look at the image [Assistant View 5ad878]")
        let (model, key) = try personaModel(standIn, payload: photoPayload())
        await model.editQueued(key, index: 0, delete: false)
        #expect((model.drafts[key] ?? "").isEmpty, "the composer wrote these words, not the person taking the photo back")
        #expect(model.composerAttachments(key).images.count == 1)
    }

    @Test func personaTakeBackKeepsOverflowPhotosButCannotSendThemAll() async throws {
        let restored = try photoPayload()
        let (model, key) = try personaModel("photo", payload: restored)
        let held = model.composerAttachments(key)
        let existing = ImagePayload(mime: "image/jpeg", data: "eA==")
        let limit = model.imageLimits(key).perMessage // the hub's (#12973): the standard 20 with no hello
        held.images = (0..<limit).map { _ in (UIImage(), existing) }

        await model.editQueued(key, index: 0, delete: false)
        #expect(held.images.count == limit + 1, "a pathless hub photo must not disappear when the composer is full")
        #expect(held.images.last?.1.data == restored.data)

        let accepted = model.sendNow(key, text: "next", images: held.images.map(\.1))
        #expect(!accepted)
        #expect(model.chat(key).pending.isEmpty, "restoring may exceed the hub's pictures, but sending more stays blocked")
        #expect(model.toast?.style == .error)
    }

    @Test func personaTakeBackKeepsAPhotoThatCannotBePreviewed() async throws {
        let invalid = ImagePayload(mime: "image/png", data: "AA==")
        let (model, key) = try personaModel("photo", payload: invalid)
        await model.editQueued(key, index: 0, delete: false)
        let held = model.composerAttachments(key)
        #expect(held.images.count == 1, "an undecodable thumbnail must not drop the original payload")
        #expect(held.images.first?.1.data == invalid.data)
        #expect(model.toast?.style == .info)
        #expect(model.toast?.message == String(localized: "Moved back to the input box. \(1) photos could not be previewed; their original data is kept."),
                "the person is told that the original could not be previewed")
    }

    @Test func queuePhotoMarksFollowTheOwnQueueAndOutbox() {
        let store = ChatStore(key: SessionKey(machineID: "m", sessionID: "s"))
        store.updateQueuePhotoMarks(queued: ["one", "relay"], own: 1)
        #expect(store.queuePhotoMarks == [0])

        store.pending = [PendingMessage(text: "one", images: [ImagePayload(mime: "image/png", data: "AA==")])]
        #expect(store.queuePhotoMarks == [1], "the outbox change derives the mark once for the view")

        store.updateQueuePhotoMarks(queued: ["relay"], own: 0)
        #expect(store.queuePhotoMarks.isEmpty, "relayed rows never borrow a local pending message's photos")
    }

    @Test func deliverQueuedRelaysGatingMatchesContract() throws {
        let quiet = "来自「日报」（不唤醒）：备忘"
        let deferred = "来自「日报」（稍后唤醒）：下午再看"
        let ordinary = "来自「日报」：会自动送达"
        let key = SessionKey(machineID: "m", sessionID: "s")
        let ref = MachineRef(group: "", id: "m")

        func makeModel(extra: String, online: Bool = true, compactionInFlight: Bool = false) throws -> AppModel {
            let model = AppModel(stateFolder: Self.scratch())
            model.linksUpForTests = online
            model.applySessions([ref: [try session(extra)]])
            if compactionInFlight { model.compactionRequests[key] = Date() }
            return model
        }

        // Eligible: assistant, editable, online, non-compacting, quiet or deferred relay in tail.
        #expect(try makeModel(extra: #","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try makeModel(extra: #","assistant":true,"queued":["\#(deferred)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try makeModel(extra: #","assistant":true,"queued":["我的一","\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))

        // Ineligible: ordinary relay only, or quiet lookalike in owner's own queue.
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(ordinary)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(quiet)","\#(ordinary)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(quiet)"],"queued_relayed":0"#).canDeliverQueuedRelays(key))

        // Ineligible: non-assistant, non-editable, archived, deleted, guest, aside, compacting, offline.
        #expect(try !makeModel(extra: #","assistant":false,"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"# + Self.caps(send: false)).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"archived":true,"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"deleted":true,"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"guest":true,"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"origin":"aside","queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"compaction":{"state":"running"},"queued":["\#(quiet)"],"queued_relayed":1"#).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#, compactionInFlight: true).canDeliverQueuedRelays(key))
        #expect(try !makeModel(extra: #","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#, online: false).canDeliverQueuedRelays(key))
    }

    @Test func deliverQueuedRelaysDistinguishesAdmissionEmptyAndFailureWithoutManufacturingMessages() async throws {
        let quiet = "来自「日报」（不唤醒）：备忘"
        let key = SessionKey(machineID: "m", sessionID: "target/1")
        let ref = MachineRef(group: "", id: "m")
        let route = "/api/v1/assistant/conversations/target%2F1/relays/deliver"
        let json = #"{"machine_id":"m","session_id":"target/1","title":"t","cwd":"/tmp/p","status":"idle","state":"idle","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1}"#
        let row = try JSON.decoder.decode(Session.self, from: Data(json.utf8))

        // Admission (> 0): reports queue admission, leaves queued rows visible, manufactures no owner message.
        let hub = FakeHub()
        var replies: [Result<Data, Error>] = [
            .success(Data(#"{"queued_count":2}"#.utf8)),
            .success(Data(#"{"queued_count":0}"#.utf8)),
            .failure(APIError(status: 500, message: "unavailable")),
            .success(Data(#"{"queued_count":-1}"#.utf8)),
        ]
        hub.on("POST", route) { _ in try replies.removeFirst().get() }

        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        model.linksUpForTests = true
        model.visibleSession = key
        model.applySessions([ref: [row]])

        await model.deliverQueuedRelays(key)
        #expect(hub.sent("POST", route).count == 1)
        #expect(hub.requests.allSatisfy { $0.path == route }, "must not send an owner message")
        #expect(model.chat(key).pending.isEmpty, "must not manufacture a local owner message")
        #expect(model.session(key)?.queued == [quiet], "queued rows stay visible until the hub projects the update")
        #expect(model.toast?.style == .success)
        #expect(model.toast?.message == String(localized: "Queued \(2) messages for delivery. [Queue Strip]"))

        // Empty (0): harmless info toast.
        await model.deliverQueuedRelays(key)
        #expect(model.toast?.style == .info)
        #expect(model.toast?.message == String(localized: "No messages were waiting for delivery. [Queue Strip]"))

        // Failure: error toast and queued rows stay visible.
        await model.deliverQueuedRelays(key)
        #expect(model.toast?.style == .error)
        #expect(model.toast?.message == String(localized: "Couldn't queue messages for delivery. Try again. [Queue Strip]"))
        #expect(model.session(key)?.queued == [quiet])

        // Malformed negative count: treated as failure.
        model.toast = nil
        await model.deliverQueuedRelays(key)
        #expect(model.toast?.style == .error)
        #expect(hub.sent("POST", route).count == 4)
    }

    @Test func deliverQueuedRelaysSingleFlightGuardPreventsDoubleSubmit() async throws {
        let quiet = "来自「日报」（稍后唤醒）：备忘"
        let key = SessionKey(machineID: "m", sessionID: "s")
        let ref = MachineRef(group: "", id: "m")
        let route = "/api/v1/assistant/conversations/s/relays/deliver"

        let hub = FakeHub()
        var release: CheckedContinuation<Data, Error>?
        hub.onAsync("POST", route) { _ in
            try await withCheckedThrowingContinuation { continuation in
                release = continuation
            }
        }

        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        model.linksUpForTests = true
        model.visibleSession = key
        model.applySessions([ref: [try session(#","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#)]])

        let first = Task { await model.deliverQueuedRelays(key) }
        for _ in 0..<50 where release == nil { await Task.yield() }
        #expect(release != nil)
        #expect(model.deliveringRelays.contains(key))

        // Second tap while first is in flight is ignored.
        await model.deliverQueuedRelays(key)
        #expect(hub.sent("POST", route).count == 1)

        release?.resume(returning: Data(#"{"queued_count":1}"#.utf8))
        await first.value
        #expect(!model.deliveringRelays.contains(key))
        #expect(model.toast?.style == .success)
    }

    @Test(arguments: [true, false])
    func deliverQueuedRelaysSuppressesLateFeedbackAfterConversationSwitch(succeeds: Bool) async throws {
        let quiet = "来自「日报」（不唤醒）：备忘"
        let keyA = SessionKey(machineID: "m", sessionID: "s")
        let keyB = SessionKey(machineID: "m", sessionID: "other")
        let ref = MachineRef(group: "", id: "m")
        let route = "/api/v1/assistant/conversations/s/relays/deliver"

        // Case 1: switch A -> B while request is in flight.
        do {
            let hub = FakeHub()
            var release: CheckedContinuation<Data, Error>?
            hub.onAsync("POST", route) { _ in
                try await withCheckedThrowingContinuation { continuation in
                    release = continuation
                }
            }
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            model.linksUpForTests = true
            model.visibleSession = keyA
            model.applySessions([ref: [try session(#","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#)]])

            let task = Task { await model.deliverQueuedRelays(keyA) }
            for _ in 0..<50 where release == nil { await Task.yield() }
            #expect(release != nil)

            model.visibleSession = keyB
            if succeeds {
                release?.resume(returning: Data(#"{"queued_count":1}"#.utf8))
            } else {
                release?.resume(throwing: APIError(status: 500, message: "unavailable"))
            }
            await task.value
            #expect(model.toast == nil, "late response from A must not show a toast in B")
        }

        // Case 2: switch A -> B -> A while request is still in flight.
        do {
            let hub = FakeHub()
            var release: CheckedContinuation<Data, Error>?
            hub.onAsync("POST", route) { _ in
                try await withCheckedThrowingContinuation { continuation in
                    release = continuation
                }
            }
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            model.linksUpForTests = true
            model.visibleSession = keyA
            model.applySessions([ref: [try session(#","assistant":true,"queued":["\#(quiet)"],"queued_relayed":1"#)]])

            let task = Task { await model.deliverQueuedRelays(keyA) }
            for _ in 0..<50 where release == nil { await Task.yield() }
            #expect(release != nil)

            model.visibleSession = keyB
            model.visibleSession = keyA
            if succeeds {
                release?.resume(returning: Data(#"{"queued_count":1}"#.utf8))
            } else {
                release?.resume(throwing: APIError(status: 500, message: "unavailable"))
            }
            await task.value
            #expect(model.toast == nil, "stale response from before an A->B->A switch must stay silent")
        }
    }

    @Test func queuedUnconfirmedDecodesPreservesSummaryAndToleratesLegacyOrMalformedPayloads() throws {
        // Older hub omits queued_unconfirmed: every own message remains sendable.
        let legacy = try session(#","agent":"agy","source_kind":"runtime","queued":["one","two"]"# + Self.caps(sendNow: true, queueEdit: true))
        #expect(legacy.queuedUnconfirmed == nil)
        #expect(legacy.unconfirmedQueuedIndexes.isEmpty)
        #expect(legacy.sendableOwnQueuedCount == 2)
        #expect(legacy.hasSendableQueued)
        #expect(!legacy.allOwnQueuedUnconfirmed)
        #expect(!legacy.hasUnconfirmedQueued)

        // Empty array normalizes to nil.
        let empty = try session(#","queued":["one"],"queued_unconfirmed":[]"#)
        #expect(empty.queuedUnconfirmed == nil)
        #expect(empty.hasSendableQueued)

        // Mixed queue decodes zero-based positions and survives encode/decode round-trip.
        let mixed = try session(#","agent":"agy","source_kind":"runtime","queued":["Earlier","Next","Later"],"queued_unconfirmed":[0,2]"# + Self.caps(sendNow: true, queueEdit: true))
        #expect(mixed.queuedUnconfirmed == [0, 2])
        #expect(mixed.unconfirmedQueuedIndexes == [0, 2])
        #expect(mixed.unconfirmedQueuedPositions == [0, 2])
        #expect(mixed.sendableOwnQueuedCount == 1)
        #expect(mixed.hasSendableQueued)
        #expect(!mixed.allOwnQueuedUnconfirmed)
        #expect(mixed.hasUnconfirmedQueued)
        let roundTripped = try JSON.decoder.decode(Session.self, from: JSON.encoder.encode(mixed))
        #expect(roundTripped.queuedUnconfirmed == [0, 2])

        // Out-of-range, negative, duplicate and relayed-tail indexes are safely ignored.
        let clamped = try session(#","queued":["one","two","relay"],"queued_relayed":1,"queued_unconfirmed":[-1,0,0,2,99]"#)
        #expect(clamped.ownQueuedCount == 2)
        #expect(clamped.unconfirmedQueuedIndexes == [0])
        #expect(clamped.sendableOwnQueuedCount == 1)

        // Malformed queued_unconfirmed never drops the Session row.
        let malformed = try session(#","queued":["one"],"queued_unconfirmed":"bad""#)
        #expect(malformed.queued == ["one"])
        #expect(malformed.queuedUnconfirmed == nil)
        #expect(malformed.hasSendableQueued)

        // Summary patch preserves queued_unconfirmed; a complete row omitting it clears it.
        let summary = try session(#","waiting":true"#).preservingDetails(from: mixed)
        #expect(summary.queued == ["Earlier", "Next", "Later"])
        #expect(summary.queuedUnconfirmed == [0, 2])
        let completeCleared = try session(#","queued":["Next"]"#).preservingDetails(from: mixed)
        #expect(completeCleared.queuedUnconfirmed == nil)
    }

    @Test func queueUnconfirmedStateCoversAllUnconfirmedMixedAndLegacyHeaders() {
        let allUnconfirmed = QueueUnconfirmedState(own: 2, positions: [0, 1])
        #expect(allUnconfirmed.hasUnconfirmed)
        #expect(allUnconfirmed.allOwnUnconfirmed)
        #expect(!allUnconfirmed.hasSendableOwn)
        #expect(allUnconfirmed.sendableOwnCount == 0)
        #expect(!allUnconfirmed.showsSendNow(sendsNow: true))
        #expect(allUnconfirmed.showsAllUnconfirmedHeader(sendingCount: 0, relayedCount: 0))
        #expect(!allUnconfirmed.showsAllUnconfirmedHeader(sendingCount: 1, relayedCount: 0))
        #expect(!allUnconfirmed.showsAllUnconfirmedHeader(sendingCount: 0, relayedCount: 1))
        #expect(allUnconfirmed.firstOwnIsUnconfirmed)

        let mixed = QueueUnconfirmedState(own: 3, positions: [0, 2])
        #expect(mixed.hasUnconfirmed)
        #expect(!mixed.allOwnUnconfirmed)
        #expect(mixed.hasSendableOwn)
        #expect(mixed.sendableOwnCount == 1)
        #expect(mixed.showsSendNow(sendsNow: true))
        #expect(!mixed.showsSendNow(sendsNow: false))
        #expect(!mixed.showsAllUnconfirmedHeader(sendingCount: 0, relayedCount: 0))
        #expect(mixed.firstOwnIsUnconfirmed)
        #expect(mixed.isUnconfirmed(0))
        #expect(!mixed.isUnconfirmed(1))
        #expect(mixed.isUnconfirmed(2))

        let legacy = QueueUnconfirmedState(own: 2, positions: [])
        #expect(!legacy.hasUnconfirmed)
        #expect(!legacy.allOwnUnconfirmed)
        #expect(legacy.hasSendableOwn)
        #expect(legacy.showsSendNow(sendsNow: true))
        #expect(!legacy.showsAllUnconfirmedHeader(sendingCount: 0, relayedCount: 0))
        #expect(!legacy.firstOwnIsUnconfirmed)
    }

    @Test func sendQueuedNowSkipsAllUnconfirmedAndAllowsMixedQueues() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/sessions/m/s/queue/send-now", json: #"{"sent":true}"#)
        let model = AppModel(stateFolder: Self.scratch())
        model.apiForTests = hub.client
        let ref = MachineRef(group: "", id: "m")
        let key = SessionKey(machineID: "m", sessionID: "s")

        // All-unconfirmed queue: Send Now must not call the hub (avoids "Result unconfirmed" error).
        let allUnconfirmed = try session(
            #","agent":"agy","source_kind":"runtime","queued":["Earlier","Also uncertain"],"queued_unconfirmed":[0,1]"#
                + Self.caps(sendNow: true, queueEdit: true)
        )
        model.applySessions([ref: [allUnconfirmed]])
        await model.sendQueuedNow(key)
        #expect(hub.sent("POST", "/api/v1/sessions/m/s/queue/send-now").isEmpty,
                "must not send when every own queued entry is delivery-unconfirmed")

        // Mixed queue: Send Now dispatches to the runtime, which skips unconfirmed positions and sends the eligible entry.
        let mixed = try session(
            #","agent":"agy","source_kind":"runtime","queued":["Earlier","Next","Later"],"queued_unconfirmed":[0,2]"#
                + Self.caps(sendNow: true, queueEdit: true)
        )
        model.applySessions([ref: [mixed]])
        await model.sendQueuedNow(key)
        #expect(hub.sent("POST", "/api/v1/sessions/m/s/queue/send-now").count == 1)
        #expect(model.toast?.style == .success)
    }

    @Test func editAndDeleteUnconfirmedQueueIncludeReviewSnapshotAndRestoreDraft() async throws {
        let photo = try photoPayload()
        let key = SessionKey(machineID: "m", sessionID: "s")
        let ref = MachineRef(group: "", id: "m")

        // 1. Delete an unconfirmed photo-only entry among identical empty-caption rows binds both expected_queue and expected_unconfirmed.
        do {
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m/s/queue", json: #"{"queue":["",""]}"#)
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            let runtime = try session(
                #","agent":"agy","source_kind":"runtime","queued":["",""],"queued_unconfirmed":[0]"#
                    + Self.caps(sendNow: true, queueEdit: true)
            )
            model.applySessions([ref: [runtime]])

            await model.editQueued(key, index: 0, delete: true)
            let req = try #require(hub.sent("POST", "/api/v1/sessions/m/s/queue").first)
            let body = try #require(req.body)
            let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
            #expect(json["keep"] as? [Int] == [1])
            #expect(json["expected_queue"] as? [String] == ["", ""])
            #expect(json["expected_unconfirmed"] as? [Int] == [0])
            #expect(model.toast?.style == .success)
        }

        // 2. Edit (take back) an unconfirmed entry sends the snapshot and restores both text and image into the composer.
        do {
            let response: [String: Any] = [
                "queue": ["Earlier", "Next"],
                "images": [[["mime": photo.mime, "data": photo.data]], NSNull()],
            ]
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m/s/queue",
                   json: String(decoding: try JSONSerialization.data(withJSONObject: response), as: UTF8.self))
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            let runtime = try session(
                #","agent":"agy","source_kind":"runtime","queued":["Earlier","Next"],"queued_unconfirmed":[0]"#
                    + Self.caps(sendNow: true, queueEdit: true)
            )
            model.applySessions([ref: [runtime]])

            await model.editQueued(key, index: 0, delete: false)
            let req = try #require(hub.sent("POST", "/api/v1/sessions/m/s/queue").first)
            let body = try #require(req.body)
            let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
            #expect(json["keep"] as? [Int] == [1])
            #expect(json["expected_queue"] as? [String] == ["Earlier", "Next"])
            #expect(json["expected_unconfirmed"] as? [Int] == [0])
            #expect(model.drafts[key] == "Earlier")
            #expect(model.composerAttachments(key).images.count == 1)
            #expect(model.toast?.style == .success)
        }

        // 3. Move on a queue with unconfirmed items also forwards expected_queue and expected_unconfirmed.
        do {
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m/s/queue", json: #"{"queue":["Earlier","Next"]}"#)
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            let runtime = try session(
                #","agent":"agy","source_kind":"runtime","queued":["Earlier","Next"],"queued_unconfirmed":[0]"#
                    + Self.caps(sendNow: true, queueEdit: true)
            )
            model.applySessions([ref: [runtime]])

            await model.moveQueued(key, index: 0, by: 1)
            let req = try #require(hub.sent("POST", "/api/v1/sessions/m/s/queue").first)
            let body = try #require(req.body)
            let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
            #expect(json["keep"] as? [Int] == [1, 0])
            #expect(json["expected_queue"] as? [String] == ["Earlier", "Next"])
            #expect(json["expected_unconfirmed"] as? [Int] == [0])
        }

        // 4. Stale review snapshot rejected by the runtime leaves the composer draft untouched and surfaces an error.
        do {
            let hub = FakeHub()
            hub.on("POST", "/api/v1/sessions/m/s/queue") { _ in
                throw APIError(status: 409, message: "The queue changed meanwhile: look again", fields: ["code": "queue_changed"])
            }
            let model = AppModel(stateFolder: Self.scratch())
            model.apiForTests = hub.client
            let runtime = try session(
                #","agent":"agy","source_kind":"runtime","queued":["Earlier","Next"],"queued_unconfirmed":[0]"#
                    + Self.caps(sendNow: true, queueEdit: true)
            )
            model.applySessions([ref: [runtime]])

            await model.editQueued(key, index: 0, delete: false)
            #expect((model.drafts[key] ?? "").isEmpty, "rejected stale edit must not mutate the composer draft")
            #expect(model.toast?.style == .error)
        }
    }
}
