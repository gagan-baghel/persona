import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Uninstall `keep_data=1` / `keep_data=0` dual-choice and `#30916` retained-data recovery across
/// `APIClient`, `ExtensionOperations`, `MarketExtensionModel`, and `ExtensionSettingsLifecycle`.
@MainActor
struct ExtensionUninstallRetentionTests {
    private static let singleDetail = #"{"id":"example","name":"示例扩展","kind":"ui","status":"running","source":"installed","enabled":true,"version":"1.0.0","origin":"market:m1/example","permissions":[]}"#
    private static let packDetail = #"{"id":"pack","name":"示例合集","kind":"extension_pack","status":"running","source":"installed","enabled":true,"version":"1.0.0","origin":"market:m1/pack","extension_pack":[{"id":"notes"},{"id":"mail"}],"permissions":[]}"#

    private static func catalogJSON(id: String = "example", name: String = "示例扩展", installed: String? = "1.0.0", fromMarket: Bool = true) -> String {
        let installedPart = installed.map { #","installed":"\#($0)","installed_source":"installed","from_this_market":\#(fromMarket)"# } ?? ""
        return #"{"markets":[{"id":"m1","spec":"https://plugins.example.com/","name":"Example","has_token":false}],"plugins":[{"market":"m1","id":"\#(id)","name":"\#(name)","version":"1.0.0"\#(installedPart)}]}"#
    }

    private static func validPreviewJSON(id: String = "example", name: String = "示例扩展", upgrade: Bool = false, expiresAt: String = "2099-01-01T00:00:00Z") -> String {
        let upgradePart = upgrade ? #","upgrade":true,"from":"0.9.0""# : ""
        return #"{"preview_id":"pv1","manifest":{"id":"\#(id)","name":"\#(name)","version":"1.0.0"},"permissions":[],"permissions_digest":"d1","expires_at":"\#(expiresAt)","market":"m1"\#(upgradePart)}"#
    }

    private static func uninstallOpJSON(id: String = "op-rm-1", state: String, extensionID: String = "example",
                                        updated: String = "2026-12-13T08:00:05Z", error: String? = nil) -> String {
        let errorJSON = error.map { "\"\($0)\"" } ?? "null"
        let removeState = state == "succeeded" ? "done" : state == "failed" ? "failed" : "running"
        return #"""
        {"id":"\#(id)","kind":"uninstall","extension":"\#(extensionID)","name":"示例扩展","market":"m1","state":"\#(state)",
         "step":"remove","retryable":false,"error":\#(errorJSON),"error_code":\#(state == "failed" ? #""uninstall_failed""# : "null"),
         "steps":[{"id":"stop","state":"done"},{"id":"remove","state":"\#(removeState)"}],
         "started_at":"2026-12-13T08:00:00Z","updated_at":"\#(updated)"}
        """#
    }

    private static func installOpJSON(id: String = "op-in-1", state: String, step: String = "install",
                                      updated: String = "2026-12-13T08:00:05Z", previewID: String? = nil,
                                      error: String? = nil, errorCode: String? = nil) -> String {
        let previewPart = previewID.map { "\"\($0)\"" } ?? "null"
        let errorPart = error.map { "\"\($0)\"" } ?? "null"
        let codePart = errorCode.map { "\"\($0)\"" } ?? "null"
        let installState = state == "succeeded" ? "done" : state == "failed" ? "failed" : "running"
        return #"""
        {"id":"\#(id)","kind":"install","extension":"example","name":"示例扩展","version":"1.0.0","market":"m1",
         "state":"\#(state)","step":"\#(step)","retryable":true,"preview_id":\#(previewPart),
         "error":\#(errorPart),"error_code":\#(codePart),
         "steps":[{"id":"download","state":"done"},{"id":"consent","state":"\#(state == "needs_consent" ? "running" : "done")"},
                  {"id":"install","state":"\#(installState)"}],
         "started_at":"2026-12-13T08:00:00Z","updated_at":"\#(updated)"}
        """#
    }

    private func ops(_ hub: FakeHub, stepped: Bool) -> ExtensionOperations {
        ExtensionOperations(deps: .init(api: { hub.client }, features: { stepped ? ["extension_operations"] : [] }, hub: { "fake" }, poll: .milliseconds(10)))
    }

    // MARK: - Query generation (sync + async + pack combinations)

    @Test func syncUninstallAlwaysSendsExplicitKeepDataAndPackFlags() async throws {
        let hub = FakeHub()
        hub.on("DELETE", "/api/v1/plugins/pack/-/", json: #"{"ok":true,"removed_members":["notes"]}"#)

        _ = try await hub.client.uninstallExtension("pack")
        _ = try await hub.client.uninstallExtension("pack", keepData: true, cascade: false, members: false)
        _ = try await hub.client.uninstallExtension("pack", keepData: false, cascade: false, members: false)
        _ = try await hub.client.uninstallExtension("pack", keepData: true, cascade: true, members: true)
        _ = try await hub.client.uninstallExtension("pack", keepData: false, cascade: true, members: true)

        let queries = hub.sent("DELETE", "/api/v1/plugins/pack/-/").map(\.query)
        #expect(queries == [
            ["keep_data": "1"],
            ["keep_data": "1"],
            ["keep_data": "0"],
            ["keep_data": "1", "cascade": "1", "members": "1"],
            ["keep_data": "0", "cascade": "1", "members": "1"],
        ])
    }

    @Test func asyncSteppedUninstallAlwaysSendsExplicitKeepDataAndTracksIntent() async throws {
        let hub = FakeHub()
        var call = 0
        hub.on("DELETE", "/api/v1/plugins/pack/-/") { _ in
            call += 1
            let opID = "op-rm-\(call)"
            hub.on("GET", "/api/v1/plugins/-/operations/\(opID)", json: Self.uninstallOpJSON(id: opID, state: "succeeded", extensionID: "pack", updated: "2026-12-13T08:00:09Z"))
            return Data((#"{"operation":"# + Self.uninstallOpJSON(id: opID, state: "running", extensionID: "pack") + "}").utf8)
        }

        let store = ops(hub, stepped: true)
        let kept = try await store.startUninstall("pack", keepData: true, cascade: false, members: true, manager: "work")
        #expect(kept.state == .succeeded)
        #expect(store.keepData(for: kept) == true)

        let deleted = try await store.startUninstall("pack", keepData: false, cascade: true, members: true, manager: "work")
        #expect(deleted.state == .succeeded)
        #expect(store.keepData(for: deleted) == false)

        let sent = hub.sent("DELETE", "/api/v1/plugins/pack/-/")
        #expect(sent.map(\.query) == [
            ["async": "1", "keep_data": "1", "members": "1"],
            ["async": "1", "keep_data": "0", "cascade": "1", "members": "1"],
        ])
        #expect(sent.allSatisfy { $0.headers[APIClient.managerHeader] == "work" })
    }

    // MARK: - Copy accuracy

    @Test func progressAndConfirmationCopyMatchesKeepVsDeleteData() {
        #expect(ExtensionOperationText.step("remove", kind: .uninstall, keepData: true) == "移除扩展并保留数据")
        #expect(ExtensionOperationText.step("remove", kind: .uninstall, keepData: false) == "彻底删除扩展、数据与备份")
        #expect(ExtensionOperationText.step("remove", kind: .uninstall, keepData: nil) == "移除扩展")

        let keepNote = ExtensionOperationText.waitingNote(.uninstall, keepData: true)
        let deleteNote = ExtensionOperationText.waitingNote(.uninstall, keepData: false)
        #expect(keepNote != deleteNote)
        #expect(keepNote.contains("保留"))
        #expect(!keepNote.contains("永久删除"))
        #expect(deleteNote.contains("永久删除"))

        let singleKeep = ExtensionUninstallText.confirmationMessage(isPack: false, memberNames: [], keepData: true)
        let singleDelete = ExtensionUninstallText.confirmationMessage(isPack: false, memberNames: [], keepData: false)
        #expect(singleKeep.contains("保留"))
        #expect(!singleKeep.contains("永久删除"))
        #expect(singleDelete.contains("永久删除"))

        #expect(ExtensionUninstallText.removalToast(keepData: true, members: false, removedCount: nil) == "已卸载")
        #expect(ExtensionUninstallText.removalToast(keepData: false, members: false, removedCount: nil) == "已卸载并删除数据")
        #expect(ExtensionUninstallText.removalToast(keepData: true, members: true, removedCount: 2) == "合集已卸载；成功卸载 2 个成员")
        #expect(ExtensionUninstallText.removalToast(keepData: false, members: true, removedCount: 2) == "合集及 2 个成员已卸载，数据已删除")
    }

    // MARK: - discard_retained payload & fail-closed guarantees

    @Test func installRequestOmitsDiscardRetainedByDefaultAndNeverSendsOnUpgrade() async throws {
        let preview = try JSON.decoder.decode(ExtensionPreview.self, from: Data(Self.validPreviewJSON().utf8))
        let defaultBody = try JSON.decoder.decode(JSONValue.self, from: JSON.encoder.encode(ExtensionInstallRequest(preview: preview)))
        #expect(defaultBody["discard_retained"] == nil)

        let discardBody = try JSON.decoder.decode(JSONValue.self, from: JSON.encoder.encode(ExtensionInstallRequest(preview: preview, background: true, discardRetained: true)))
        #expect(discardBody == .object([
            "preview_id": .string("pv1"),
            "permissions_digest": .string("d1"),
            "discard_retained": .bool(true),
            "async": .bool(true),
        ]))

        // Upgrade requests must never send discard_retained.
        let hub = FakeHub()
        var upgradeSent: JSONValue?
        hub.on("POST", "/api/v1/plugins/example/-/upgrade") { req in
            upgradeSent = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            return Data((#"{"operation":"# + Self.installOpJSON(state: "running") + "}").utf8)
        }
        let upgradePreview = try JSON.decoder.decode(ExtensionPreview.self, from: Data(Self.validPreviewJSON(upgrade: true).utf8))
        _ = try await hub.client.agreeExtensionInstall("example", preview: upgradePreview, discardRetained: true)
        #expect(upgradeSent?["discard_retained"] == nil)

        // Sync install with discardRetained sends it only in JSON body, never duplicated in query.
        hub.on("POST", "/api/v1/plugins/-/install", json: Self.singleDetail)
        _ = try await hub.client.installExtension(preview: preview, discardRetained: true)
        let req = try #require(hub.sent("POST", "/api/v1/plugins/-/install").first)
        #expect(req.query["discard_retained"] == nil, "server retentionChoice rejects duplicate query + body flags")
        let sentBody = try JSON.decoder.decode(JSONValue.self, from: try #require(req.body))
        #expect(sentBody["discard_retained"] == .bool(true))
    }

    @Test func retainedDataConflictMatchesAllServerLocalesAndIgnoresOtherErrors() {
        #expect(ExtensionRetainedDataConflict.matches(code: "install_failed", message: "Invalid extension identity transition."))
        #expect(ExtensionRetainedDataConflict.matches(code: "install_failed", message: "扩展身份变更无效。"))
        #expect(ExtensionRetainedDataConflict.matches(code: "install_failed", message: "拡張機能の識別子の変更が無効です。"))
        #expect(ExtensionRetainedDataConflict.matches(code: "identity_conflict", message: "anything"))
        #expect(!ExtensionRetainedDataConflict.matches(code: "install_failed", message: "checksum mismatch"))

        let failedUninstall = ExtensionOperation(id: "u1", kind: .uninstall, extensionID: "example", state: .failed,
                                                 error: "Invalid extension identity transition.", errorCode: "uninstall_failed")
        #expect(!ExtensionRetainedDataConflict.matches(operation: failedUninstall))
    }

    @Test func syncInstallWithIncompatibleRetainedDataFailsClosedUntilExplicitOwnerConfirmation() async throws {
        let hub = FakeHub()
        var installed = false
        hub.on("GET", "/api/v1/plugins/-/catalog") { _ in
            Data(Self.catalogJSON(installed: installed ? "1.0.0" : nil).utf8)
        }
        hub.on("GET", "/api/v1/plugins/example/-/", json: Self.singleDetail)
        hub.on("POST", "/api/v1/plugins/-/catalog/preview", json: Self.validPreviewJSON())
        var bodies: [JSONValue] = []
        hub.on("POST", "/api/v1/plugins/-/install") { req in
            let body = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            bodies.append(body)
            guard body["discard_retained"] == .bool(true) else {
                throw APIError(status: 400, message: "扩展身份变更无效。", fields: ["code": "install_failed"])
            }
            installed = true
            return Data(Self.singleDetail.utf8)
        }

        let page = MarketExtensionModel(market: "m1", id: "example", deps: .init(api: { hub.client }))
        await page.load()
        await page.prepare()
        #expect(await page.confirm() == false)
        #expect(bodies.count == 1, "must fail closed and never auto-retry with discard_retained")
        #expect(bodies[0]["discard_retained"] == nil)
        let conflict = try #require(page.retainedDataConflict)
        #expect(conflict.extensionID == "example" && conflict.preview?.previewID == "pv1")
        #expect(page.hasRetainedDataFailure)

        // Owner explicitly confirms discard_retained=true using the bound preview.
        #expect(await page.confirmDiscardRetainedAndInstall())
        #expect(bodies.count == 2)
        #expect(bodies[1] == .object([
            "preview_id": .string("pv1"),
            "permissions_digest": .string("d1"),
            "discard_retained": .bool(true),
        ]))
        #expect(page.retainedDataConflict == nil && page.step == .upToDate)
    }

    @Test func steppedInstallWithIncompatibleRetainedDataRecoversOnlyAfterConfirmation() async throws {
        let hub = FakeHub()
        var installed = false
        hub.on("GET", "/api/v1/plugins/-/catalog") { _ in
            Data(Self.catalogJSON(installed: installed ? "1.0.0" : nil).utf8)
        }
        hub.on("GET", "/api/v1/plugins/example/-/", json: Self.singleDetail)
        hub.on("POST", "/api/v1/plugins/-/catalog/preview", json: #"{"operation":"# + Self.installOpJSON(state: "running", step: "download") + "}")
        hub.on("GET", "/api/v1/plugins/-/operations/op-in-1") { _ in
            let waiting = Self.installOpJSON(state: "needs_consent", step: "consent", updated: "2026-12-13T08:00:06Z", previewID: "pv1")
            return Data((String(waiting.dropLast()) + #","preview":"# + Self.validPreviewJSON() + "}").utf8)
        }
        hub.on("DELETE", "/api/v1/plugins/-/operations/op-in-1") { _ in Data() }
        var bodies: [JSONValue] = []
        hub.on("POST", "/api/v1/plugins/-/install") { req in
            let body = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            bodies.append(body)
            if body["discard_retained"] == .bool(true) {
                installed = true
                hub.on("GET", "/api/v1/plugins/-/operations/op-in-2", json: Self.installOpJSON(id: "op-in-2", state: "succeeded", updated: "2026-12-13T08:00:12Z"))
                return Data((#"{"operation":"# + Self.installOpJSON(id: "op-in-2", state: "running", updated: "2026-12-13T08:00:10Z") + "}").utf8)
            }
            hub.on("GET", "/api/v1/plugins/-/operations/op-in-1", json: Self.installOpJSON(
                id: "op-in-1", state: "failed", updated: "2026-12-13T08:00:08Z",
                error: "Invalid extension identity transition.", errorCode: "install_failed"))
            return Data((#"{"operation":"# + Self.installOpJSON(id: "op-in-1", state: "running", updated: "2026-12-13T08:00:07Z") + "}").utf8)
        }

        let store = ops(hub, stepped: true)
        let page = MarketExtensionModel(market: "m1", id: "example", deps: .init(api: { hub.client }), operations: store)
        await page.load()
        await page.prepare()
        let pv = try #require(page.preview)
        let consent = page.takeConsent()
        #expect(await page.confirm(pv, consent: consent) == false)
        #expect(bodies.count == 1 && bodies[0]["discard_retained"] == nil)
        #expect(page.retainedDataConflict != nil && page.hasRetainedDataFailure)

        // Dismissing the sheet still lets the owner re-open recovery from the failed operation card.
        page.retainedDataConflict = nil
        page.openRetainedDataRecovery()
        #expect(page.retainedDataConflict?.preview?.previewID == "pv1")

        #expect(await page.confirmDiscardRetainedAndInstall())
        #expect(bodies.count == 2)
        #expect(bodies[1] == .object([
            "preview_id": .string("pv1"),
            "permissions_digest": .string("d1"),
            "discard_retained": .bool(true),
            "async": .bool(true),
        ]))
        #expect(page.retainedDataConflict == nil && page.operation == nil && page.step == .upToDate)
    }

    @Test func expiredPreviewBlocksDiscardRetainedInstall() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/-/catalog", json: Self.catalogJSON(installed: nil))
        let page = MarketExtensionModel(market: "m1", id: "example", deps: .init(api: { hub.client }))
        await page.load()
        let expired = try JSON.decoder.decode(ExtensionPreview.self, from: Data(Self.validPreviewJSON(expiresAt: "2020-01-01T00:00:00Z").utf8))
        page.retainedDataConflict = ExtensionRetainedDataConflict(extensionID: "example", name: "示例扩展", message: "扩展身份变更无效。", preview: expired)
        #expect(await page.confirmDiscardRetainedAndInstall() == false)
        #expect(hub.sent("POST", "/api/v1/plugins/-/install").isEmpty)
        #expect(page.error != nil)
    }

    // MARK: - Post-uninstall explicit purge & Market/Settings dual-choice flows

    @Test func marketUninstallKeepDataEnablesExplicitPurgeAndPreservesChoiceAcrossCascadeAndRetry() async throws {
        let hub = FakeHub()
        var installed = true
        hub.on("GET", "/api/v1/plugins/-/catalog") { _ in
            Data(Self.catalogJSON(installed: installed ? "1.0.0" : nil).utf8)
        }
        hub.on("GET", "/api/v1/plugins/example/-/", json: Self.singleDetail)
        var deletes: [[String: String]] = []
        hub.on("DELETE", "/api/v1/plugins/example/-/") { req in
            deletes.append(req.query)
            if installed {
                installed = false
                return Data(#"{"ok":true}"#.utf8)
            }
            return Data(#"{"ok":true,"warnings":["请手动删除 /tmp/example/backup"]}"#.utf8)
        }

        let page = MarketExtensionModel(market: "m1", id: "example", deps: .init(api: { hub.client }))
        await page.load()
        #expect(await page.uninstall(keepData: true))
        #expect(deletes == [["keep_data": "1"]])
        #expect(page.canPurgeRetainedData, "keeping data exposes explicit purge on the uninstalled extension")

        #expect(await page.purgeRetainedData())
        #expect(deletes == [["keep_data": "1"], ["keep_data": "0"]])
        #expect(!page.canPurgeRetainedData)
        #expect(page.removalNotice?.warnings == ["请手动删除 /tmp/example/backup"])
    }

    @Test func marketUninstallDeleteDataPreservesKeepDataFalseAcrossCascadeAndRetry() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/-/catalog", json: Self.catalogJSON(id: "pack", name: "示例合集", installed: "1.0.0"))
        hub.on("GET", "/api/v1/plugins/pack/-/", json: Self.packDetail)
        hub.on("GET", "/api/v1/plugins", json: #"{"plugins":[{"id":"notes","name":"示例笔记","kind":"ui","status":"running"}]}"#)
        var attempt = 0
        hub.on("DELETE", "/api/v1/plugins/pack/-/") { req in
            attempt += 1
            if attempt == 1 {
                throw APIError(status: 409, message: "需要确认", fields: ["code": "has_dependents"],
                               details: .object(["dependents": .array([.object(["name": .string("外部依赖者")])])]))
            }
            if attempt == 2 {
                throw APIError(status: 409, message: "合集没有卸载完", fields: ["code": "partial_uninstall"], details: .object([
                    "ok": .bool(false), "code": .string("partial_uninstall"), "error": .string("合集没有卸载完"),
                    "removed_members": .array([.string("notes")]),
                    "failed_members": .array([.object(["id": .string("mail"), "error": .string("仍在运行")])]),
                    "remaining_members": .array([.string("mail")]),
                ]))
            }
            return Data(#"{"ok":true,"removed_members":["mail"]}"#.utf8)
        }

        let page = MarketExtensionModel(market: "m1", id: "pack", deps: .init(api: { hub.client }))
        await page.load()
        #expect(await page.uninstall(keepData: false, members: true) == false)
        #expect(page.removingKeepData == false && page.removingMembers == true && page.uninstallConfirmation != nil)
        #expect(await page.uninstall(keepData: page.removingKeepData, cascade: true, members: page.removingMembers) == false)
        #expect(page.partialRemoval != nil)
        #expect(await page.retry())

        let sent = hub.sent("DELETE", "/api/v1/plugins/pack/-/").map(\.query)
        #expect(sent == [
            ["keep_data": "0", "members": "1"],
            ["keep_data": "0", "cascade": "1", "members": "1"],
            ["keep_data": "0", "cascade": "1", "members": "1"],
        ])
        #expect(page.removalMessage == "合集及 1 个成员已卸载，数据已删除")
    }

    @Test func extensionSettingsLifecycleUninstallsWithKeepDataChoiceAndManagerScope() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/-/upgrades", json: #"{"auto":true,"upgrades":[]}"#)
        var attempt = 0
        hub.on("DELETE", "/api/v1/plugins/pack/-/") { req in
            attempt += 1
            if attempt == 1 {
                throw APIError(status: 409, message: "需要确认", fields: ["code": "has_dependents"],
                               details: .object(["dependents": .array([.object(["name": .string("子扩展")])])]))
            }
            return Data(#"{"ok":true,"removed_members":["notes","mail"]}"#.utf8)
        }

        let detail = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.packDetail.utf8))
        let lifecycle = ExtensionSettingsLifecycle(id: "pack", manager: "work", deps: .init(api: { hub.client }))
        await lifecycle.loadMetadata(detail: detail)
        #expect(lifecycle.policy?.canUninstall == true && lifecycle.isPack)

        #expect(await lifecycle.uninstall(keepData: false, members: true) == false)
        #expect(lifecycle.uninstallConfirmation?.dependents == ["子扩展"])
        #expect(lifecycle.removingKeepData == false && lifecycle.removingMembers == true)
        #expect(!lifecycle.uninstalled)

        #expect(await lifecycle.uninstall(keepData: lifecycle.removingKeepData, cascade: true, members: lifecycle.removingMembers))
        #expect(lifecycle.uninstalled)
        #expect(lifecycle.removalMessage == "合集及 2 个成员已卸载，数据已删除")

        let sent = hub.sent("DELETE", "/api/v1/plugins/pack/-/")
        #expect(sent.map(\.query) == [
            ["keep_data": "0", "members": "1"],
            ["keep_data": "0", "cascade": "1", "members": "1"],
        ])
        #expect(sent.allSatisfy { $0.headers[APIClient.managerHeader] == "work" })
    }
}
