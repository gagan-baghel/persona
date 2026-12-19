import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Settings › Agent › "Changed files after each reply" (#23287): the hub's switch (`GET`/`PUT
/// /api/v1/agents/turn-changes/settings`) in `AgentsDisplayStore`. Off until the hub says it is on, off on a hub without
/// it (and never shown as saved there), kept only once acknowledged, cached per hub, and Retry after a failed save.
@MainActor
struct TurnChangesSettingTests {
    private static let path = "/api/v1/agents/turn-changes/settings"
    private static let display = "/api/v1/agents/display-settings"

    private func hub(shown: Bool, canWrite: Bool = true) -> FakeHub {
        let hub = FakeHub()
        hub.on("GET", Self.display, json: #"{"show_botmux":true,"configured":true}"#)
        hub.on("GET", Self.path, json: #"{"shown":\#(shown),"configured":true,"can_write":\#(canWrite)}"#)
        return hub
    }

    @Test func offUntilTheHubSaysItIsOn() async {
        let hub = hub(shown: true)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        #expect(store.turnChangesShown == nil)
        #expect(!store.turnChangesOn)
        await store.refresh()
        #expect(store.turnChangesShown == true)
        #expect(store.turnChangesOn)
        #expect(!store.turnChangesUnsupported)
        #expect(store.turnChangesCanWrite)
        #expect(hub.sent("GET", Self.path).count == 1)
    }

    @Test func aSaveIsKeptOnlyOnceTheHubAcknowledgesIt() async throws {
        let hub = hub(shown: false)
        var persisted: AgentsDisplayStore.Cached?
        hub.on("PUT", Self.path) { req in
            let body = try #require(req.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] })
            #expect(body.count == 1 && (body["shown"] as? Bool) == true)
            return Data(#"{"shown":true,"configured":true,"can_write":true}"#.utf8)
        }
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }, loadCache: { persisted }, saveCache: { persisted = $0 }))
        await store.refresh()
        #expect(store.turnChangesShown == false)
        let saved = await store.setTurnChangesShown(true)
        #expect(saved)
        #expect(store.turnChangesOn)
        #expect(!store.savingTurnChanges)
        #expect(persisted?.turnChangesShown == true)

        // the next launch's first frame: the acknowledged value, before the hub answers
        let next = AgentsDisplayStore(deps: .init(api: { nil }, loadCache: { persisted }))
        #expect(next.turnChangesOn)
    }

    @Test func aFailedSaveKeepsTheLastValueAndRetrySendsItAgain() async {
        let hub = hub(shown: false)
        var fail = true
        hub.on("PUT", Self.path) { _ in
            if fail { throw APIError(status: 503, message: "Hub offline") }
            return Data(#"{"shown":true,"configured":true,"can_write":true}"#.utf8)
        }
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        await store.refresh()
        let saved = await store.setTurnChangesShown(true)
        #expect(!saved)
        #expect(store.turnChangesShown == false)
        #expect(store.turnChangesError != nil)
        #expect(store.pendingTurnChangesSave == true)

        fail = false
        await store.retryTurnChanges()
        #expect(store.turnChangesShown == true)
        #expect(store.turnChangesError == nil)
        #expect(store.pendingTurnChangesSave == nil)
        #expect(hub.sent("PUT", Self.path).count == 2)
    }

    @Test func anOlderHubKeepsItOffAndDoesNotPretendToSave() async {
        let hub = FakeHub()
        hub.on("GET", Self.display, json: #"{"show_botmux":true,"configured":true}"#)
        hub.on("GET", Self.path) { _ in throw APIError(status: 404, message: "Not found") }
        hub.on("PUT", Self.path) { _ in throw APIError(status: 404, message: "Not found") }
        var persisted: AgentsDisplayStore.Cached? = AgentsDisplayStore.Cached(useHerdrTabName: nil, turnChangesShown: true)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }, loadCache: { persisted }, saveCache: { persisted = $0 }))
        await store.refresh()
        #expect(store.turnChangesShown == nil)
        #expect(!store.turnChangesOn)
        #expect(store.turnChangesUnsupported)
        #expect(persisted?.turnChangesShown == nil)

        let saved = await store.setTurnChangesShown(true)
        #expect(!saved)
        #expect(!store.turnChangesOn)
        #expect(store.turnChangesUnsupported)
        #expect(store.turnChangesError == nil)
        #expect(!store.savingTurnChanges)
    }

    @Test func aTransientReadFailureKeepsWhatTheHubLastSaid() async {
        let hub = hub(shown: true)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        await store.refresh()
        hub.on("GET", Self.path) { _ in throw APIError(status: 503, message: "Offline") }
        await store.refresh()
        #expect(store.turnChangesOn)
        #expect(!store.turnChangesUnsupported)
    }

    @Test func aDeviceThatMayOnlyReadSeesItButCannotChangeIt() async {
        let hub = hub(shown: true, canWrite: false)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        await store.refresh()
        #expect(store.turnChangesOn)
        #expect(!store.turnChangesCanWrite)
    }

    @Test func aStaleReadDoesNotUndoANewerSave() async {
        let hub = FakeHub()
        hub.on("GET", Self.display, json: #"{"show_botmux":true,"configured":true}"#)
        var resumeRead: CheckedContinuation<Data, Error>?
        var readStarted: CheckedContinuation<Void, Never>?
        hub.onAsync("GET", Self.path) { _ in
            try await withCheckedThrowingContinuation { cont in
                resumeRead = cont
                readStarted?.resume()
                readStarted = nil
            }
        }
        hub.on("PUT", Self.path, json: #"{"shown":true,"configured":true,"can_write":true}"#)
        let store = AgentsDisplayStore(deps: .init(api: { hub.client }))
        let read = Task { await store.refresh() }
        await withCheckedContinuation { cont in
            if resumeRead != nil { cont.resume() } else { readStarted = cont }
        }
        let saved = await store.setTurnChangesShown(true)
        #expect(saved)
        resumeRead?.resume(returning: Data(#"{"shown":false,"configured":true,"can_write":true}"#.utf8))
        await read.value
        #expect(store.turnChangesOn, "a read started before the save must not put the old value back")
    }
}
