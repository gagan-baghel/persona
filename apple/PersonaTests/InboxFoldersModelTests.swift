import Foundation
import PersonaWire
import Testing
@testable import Persona

/// Inbox Folders PR 2 unit tests (#23577, Refs #18027): `InboxItem` folder decoding, folder filtering
/// and navigation state, Move-to-Folder reconciliation (`.path`, `.unfiled`, `.letAIDecide`),
/// settings load/save, multi-manager routing, and old-hub 404/405 degradation.
@MainActor
struct InboxFoldersModelTests {
    private static func makeItem(
        _ id: String,
        source: String = "lark",
        kind: String = "dm",
        account: String = "feishu",
        folder: String? = nil,
        folderBy: FolderBy? = nil,
        doneAt: Date? = nil,
        manager: String? = nil
    ) -> InboxItem {
        var item = InboxItem(
            id: id,
            source: source,
            kind: kind,
            account: account,
            accountName: account,
            title: "Title " + id,
            preview: "Preview " + id,
            count: 1
        )
        item.folder = folder
        item.folderBy = folderBy
        item.doneAt = doneAt
        item.manager = manager
        return item
    }

    private static func itemJSON(
        id: String,
        folder: String? = nil,
        folderBy: String? = nil,
        includeFolderKeys: Bool = true
    ) -> String {
        var parts = [
            #""id":"\#(id)""#,
            #""source":"lark""#,
            #""kind":"dm""#,
            #""account":"feishu""#,
            #""account_name":"Lark""#,
            #""title":"Build alert""#,
            #""preview":"CI failed""#,
            #""count":1"#
        ]
        if includeFolderKeys {
            if let folder {
                parts.append(#""folder":"\#(folder)""#)
            }
            if let folderBy {
                parts.append(#""folder_by":"\#(folderBy)""#)
            }
        }
        return "{" + parts.joined(separator: ",") + "}"
    }

    // MARK: - InboxItem decoding

    @Test func inboxItemDecodesFolderFieldsAndOmitsGracefullyOnOlderHubs() throws {
        let modelItem = try JSON.decoder.decode(
            InboxItem.self,
            from: Data(Self.itemJSON(id: "i1", folder: "work/alerts/engine", folderBy: "model").utf8)
        )
        #expect(modelItem.folder == "work/alerts/engine")
        #expect(modelItem.folderBy == .model)
        #expect(modelItem.folderFields == InboxFolderItemFields(folder: "work/alerts/engine", folderBy: .model, doneAt: nil))

        let userItem = try JSON.decoder.decode(
            InboxItem.self,
            from: Data(Self.itemJSON(id: "i2", folder: "", folderBy: "user").utf8)
        )
        #expect(userItem.folder == "")
        #expect(userItem.folderBy == .user)

        let futureItem = try JSON.decoder.decode(
            InboxItem.self,
            from: Data(Self.itemJSON(id: "i3", folder: "work/ci", folderBy: "rule").utf8)
        )
        #expect(futureItem.folderBy == .unknown("rule"))

        let legacyItem = try JSON.decoder.decode(
            InboxItem.self,
            from: Data(Self.itemJSON(id: "legacy", includeFolderKeys: false).utf8)
        )
        #expect(legacyItem.folder == nil)
        #expect(legacyItem.folderBy == nil)
    }

    // MARK: - Filtering & navigation state

    @Test func projectionFiltersByFolderPrefixUnfiledAndBuildsFolderBar() {
        let now = Date(timeIntervalSince1970: 1_700_000_000)
        let items = [
            Self.makeItem("a", folder: "work/alerts/engine", folderBy: .model),
            Self.makeItem("b", folder: "work/alerts/ci", folderBy: .user, doneAt: now),
            Self.makeItem("c", folder: "work/reviews", folderBy: .model),
            Self.makeItem("d", folder: "workshop/notes", folderBy: .model),
            Self.makeItem("e", folder: nil),
            Self.makeItem("f", folder: "", folderBy: .user, doneAt: now)
        ]

        let root = InboxProjection(items: items, filter: .init(folder: ""))
        #expect(root.hasAnyFiledItem)
        #expect(root.openItems.map(\.id) == ["a", "c", "d", "e"])
        #expect(root.doneItems.map(\.id) == ["b", "f"])
        #expect(root.folderBar.crumbs.isEmpty)
        #expect(root.folderBar.children.map(\.path) == ["work", "workshop"])
        #expect(root.folderBar.children.first { $0.path == "work" }?.count == 3)
        #expect(root.folderBar.children.first { $0.path == "work" }?.open == 2)
        #expect(root.folderBar.unfiled == UnfiledSummary(count: 2, open: 1))
        #expect(root.knownFolders == ["work", "work/alerts", "work/alerts/ci", "work/alerts/engine", "work/reviews", "workshop", "workshop/notes"])

        let inWork = InboxProjection(items: items, filter: .init(folder: "work"))
        #expect(inWork.openItems.map(\.id) == ["a", "c"])
        #expect(inWork.doneItems.map(\.id) == ["b"])
        #expect(inWork.folderBar.crumbs == [FolderCrumb(name: "work", path: "work")])
        #expect(inWork.folderBar.children.map(\.path) == ["work/alerts", "work/reviews"])

        let unfiled = InboxProjection(items: items, filter: .init(folder: InboxFolders.unfiledFilter))
        #expect(unfiled.openItems.map(\.id) == ["e"])
        #expect(unfiled.doneItems.map(\.id) == ["f"])
        #expect(unfiled.folderBar.isUnfiled)
        #expect(unfiled.folderBar.children.isEmpty)
    }

    @Test func waitingAgentsAppearOnlyInAllFoldersAndFolderCountsAsFiltered() throws {
        let interactionJSON = """
        {"id":"ix1","machine_id":"m1","session_id":"s1","kind":"question","title":"Need input","created_at":"2026-11-06T01:00:00Z"}
        """
        let ix = try JSON.decoder.decode(Interaction.self, from: Data(interactionJSON.utf8))

        #expect(InboxBar.waiting([ix], source: "", kind: "", query: "", folder: "", muted: { _ in false }).count == 1)
        #expect(InboxBar.waiting([ix], source: "", kind: "", query: "", folder: "work", muted: { _ in false }).isEmpty)
        #expect(InboxBar.waiting([ix], source: "", kind: "", query: "", folder: InboxFolders.unfiledFilter, muted: { _ in false }).isEmpty)

        #expect(InboxPage.emptyKind(source: "", kind: "", query: "", folder: "work") == .filtered)
        #expect(InboxPage.emptyKind(source: "", kind: "", query: "", folder: InboxFolders.unfiledFilter) == .filtered)

        let filter = InboxProjection.Filter(folder: "work")
        let projection = InboxProjection(items: [], filter: filter)
        let rows = InboxBar.Rows(projection, agents: 0, filter: filter, history: [], doneDays: ["2026-11-06": 5])
        #expect(rows.filtered)
        #expect(!rows.hasDone)
        #expect(InboxBar.empty(rows, chosen: .action, source: "", kind: "", query: "", folder: "work") == .filtered)
    }

    // MARK: - Move-to-Folder reconciliation

    @Test func moveToFolderReconcilesPathUnfiledAndLetAIDecideAndRoutesToItemManager() async throws {
        let hub = FakeHub()
        var capturedBodies: [String] = []
        var capturedManagers: [String?] = []

        let itemID = "mail:acc/1?a#b"
        let expectedPath = InboxFolderRequest.move(InboxItemID(itemID), to: .unfiled).percentEncodedPath

        var responseIndex = 0
        let responses = [
            Self.itemJSON(id: itemID, folder: "work/alerts", folderBy: "user"),
            Self.itemJSON(id: itemID, folder: "", folderBy: "user"),
            Self.itemJSON(id: itemID, includeFolderKeys: false)
        ]

        hub.on("PUT", expectedPath) { req in
            capturedManagers.append(req.headers[APIClient.managerHeader])
            capturedBodies.append(String(data: req.body ?? Data(), encoding: .utf8) ?? "")
            let json = responses[responseIndex]
            responseIndex += 1
            return Data(json.utf8)
        }

        var reconciled: [(InboxItem, String?)] = []
        var toasts: [Toast] = []
        let store = InboxFoldersStore(deps: .init(
            api: { hub.client },
            itemManager: { $0 },
            putItem: { reconciled.append(($0, $1)) },
            toast: { toasts.append($0) }
        ))

        let item = Self.makeItem(itemID, folder: "old/path", folderBy: .model, manager: "assistant-2")
        let moveModel = InboxMoveFolderModel(item: item, knownFolders: ["old", "old/path", "work", "work/alerts"], store: store)

        // Live normalization & validation
        moveModel.pathInput = "  /// ../ "
        #expect(moveModel.hasRawInput)
        #expect(moveModel.normalizedPath.isEmpty)
        #expect(!moveModel.canMoveToPath)

        moveModel.pathInput = " work//alerts "
        #expect(moveModel.normalizedPath == "work/alerts")
        #expect(moveModel.canMoveToPath)
        moveModel.refreshSuggestions(locale: Locale(identifier: "en_US_POSIX"))
        #expect(!moveModel.filteredSuggestions.contains("work/alerts"))

        // 1. Move to custom path
        #expect(await moveModel.moveToTypedPath())
        // 2. Move to manual Unfiled ("")
        #expect(await moveModel.moveToUnfiled())
        // 3. Hand back to AI (JSON null)
        #expect(await moveModel.letAIDecide())

        #expect(capturedManagers == ["assistant-2", "assistant-2", "assistant-2"])
        #expect(capturedBodies.count == 3)

        let body0 = try #require(try JSONSerialization.jsonObject(with: Data(capturedBodies[0].utf8)) as? [String: Any])
        #expect(body0["folder"] as? String == "work/alerts")

        let body1 = try #require(try JSONSerialization.jsonObject(with: Data(capturedBodies[1].utf8)) as? [String: Any])
        #expect(body1["folder"] as? String == "")

        let body2 = try #require(try JSONSerialization.jsonObject(with: Data(capturedBodies[2].utf8)) as? [String: Any])
        #expect(body2["folder"] is NSNull)

        #expect(reconciled.count == 3)
        #expect(reconciled[0].0.folder == "work/alerts" && reconciled[0].0.folderBy == .user && reconciled[0].0.manager == "assistant-2")
        #expect(reconciled[1].0.folder == "" && reconciled[1].0.folderBy == .user)
        #expect(reconciled[2].0.folder == nil && reconciled[2].0.folderBy == nil)
        #expect(toasts.count == 3)
        #expect(toasts.allSatisfy { $0.style == .success })

        // Manual Unfiled button disables when already manually unfiled; Let AI decide disables when untouched
        let manualUnfiledItem = Self.makeItem("u1", folder: "", folderBy: .user)
        let unfiledModel = InboxMoveFolderModel(item: manualUnfiledItem, knownFolders: [], store: store)
        #expect(!unfiledModel.canMarkUnfiled)
        #expect(unfiledModel.canLetAIDecide)

        let untouchedItem = Self.makeItem("u2", folder: nil, folderBy: nil)
        let untouchedModel = InboxMoveFolderModel(item: untouchedItem, knownFolders: [], store: store)
        #expect(untouchedModel.canMarkUnfiled)
        #expect(!untouchedModel.canLetAIDecide)
    }

    // MARK: - Settings load & save

    @Test func settingsLoadAndSaveRoundTripWithSourcesAll() async throws {
        let hub = FakeHub()
        var getQuery: [String: String] = [:]
        var putQuery: [String: String] = [:]
        var putBody: [String: Any] = [:]

        hub.on("GET", "/api/v1/inbox/folders") { req in
            getQuery = req.query
            return Data(#"{"enabled":false,"rules":"Existing rule","folders":[{"path":"work/ci","count":5,"open":2}]}"#.utf8)
        }
        hub.on("PUT", "/api/v1/inbox/folders") { req in
            putQuery = req.query
            putBody = (try? JSONSerialization.jsonObject(with: req.body ?? Data()) as? [String: Any]) ?? [:]
            return Data(#"{"enabled":true,"rules":"Build alerts go to work/builds","folders":[{"path":"work/ci","count":5,"open":2}]}"#.utf8)
        }

        var toasts: [Toast] = []
        let store = InboxFoldersStore(deps: .init(
            api: { hub.client },
            toast: { toasts.append($0) },
            sources: .all
        ))
        let settingsModel = InboxFolderSettingsModel(store: store)
        #expect(!settingsModel.canSave)

        await settingsModel.load()
        #expect(getQuery == ["sources": "all"])
        #expect(settingsModel.loaded)
        #expect(!settingsModel.enabled)
        #expect(settingsModel.rules == "Existing rule")
        #expect(settingsModel.canSave)
        #expect(store.supported)
        #expect(!store.isVisible(hasFiledItems: false))
        #expect(store.isVisible(hasFiledItems: true))
        #expect(store.effectiveFolder("work", hasFiledItems: false).isEmpty)

        settingsModel.enabled = true
        settingsModel.rules = "Build alerts go to work/builds"
        #expect(await settingsModel.save())
        #expect(putQuery == ["sources": "all"])
        #expect(putBody["enabled"] as? Bool == true)
        #expect(putBody["rules"] as? String == "Build alerts go to work/builds")
        #expect(store.enabled)
        #expect(store.rules == "Build alerts go to work/builds")
        #expect(store.isVisible(hasFiledItems: false))
        #expect(store.effectiveFolder("work", hasFiledItems: false) == "work")
        #expect(toasts.count == 1 && toasts[0].style == .success)
    }

    // MARK: - Old-hub 404/405 degradation & transient retry

    @Test func olderHub404And405DisableFolderControlsWithoutErrorAndTransientFailureRetries() async {
        // 1. 404 disables cleanly without error banner
        let hub404 = FakeHub()
        var toasts404: [Toast] = []
        let store404 = InboxFoldersStore(deps: .init(api: { hub404.client }, toast: { toasts404.append($0) }))

        await store404.load()
        #expect(!store404.supported)
        #expect(store404.loaded)
        #expect(!store404.enabled)
        #expect(store404.loadError == nil)
        #expect(toasts404.isEmpty)
        #expect(!store404.isVisible(hasFiledItems: true))
        #expect(store404.effectiveFolder("work", hasFiledItems: true).isEmpty)

        // Subsequent non-forced load does not re-hit the old hub
        await store404.load()
        #expect(hub404.sent("GET", "/api/v1/inbox/folders").count == 1)

        // 2. 405 disables cleanly too
        let hub405 = FakeHub()
        hub405.on("GET", "/api/v1/inbox/folders") { _ in
            throw APIError(status: 405, message: "Method Not Allowed")
        }
        let store405 = InboxFoldersStore(deps: .init(api: { hub405.client }))
        await store405.load()
        #expect(!store405.supported)
        #expect(store405.loaded)
        #expect(store405.loadError == nil)

        // 3. Transient 503 stays supported and retries on a later load
        let hubRetry = FakeHub()
        var attempts = 0
        hubRetry.on("GET", "/api/v1/inbox/folders") { _ in
            attempts += 1
            if attempts == 1 {
                throw APIError(status: 503, message: "Assistant temporarily unavailable")
            }
            return Data(#"{"enabled":true,"rules":"","folders":[]}"#.utf8)
        }
        let storeRetry = InboxFoldersStore(deps: .init(api: { hubRetry.client }))
        await storeRetry.load()
        #expect(storeRetry.supported)
        #expect(!storeRetry.loaded)
        #expect(storeRetry.loadError != nil)

        await storeRetry.load()
        #expect(attempts == 2)
        #expect(storeRetry.supported)
        #expect(storeRetry.loaded)
        #expect(storeRetry.enabled)
        #expect(storeRetry.loadError == nil)
    }

    @Test func scopeSwitchResetsCachedFolderSupportAndReloads() async {
        let hub = FakeHub()
        var currentScope = "hub-a\u{0}"
        hub.on("GET", "/api/v1/inbox/folders") { _ in
            if currentScope.hasPrefix("hub-a") {
                throw APIError(status: 404, message: "Not Found")
            }
            return Data(#"{"enabled":true,"rules":"New hub rules","folders":[]}"#.utf8)
        }
        let store = InboxFoldersStore(deps: .init(
            api: { hub.client },
            currentScope: { currentScope }
        ))

        await store.load()
        #expect(!store.supported)

        currentScope = "hub-b\u{0}"
        await store.load()
        #expect(store.supported)
        #expect(store.enabled)
        #expect(store.rules == "New hub rules")
    }
}
