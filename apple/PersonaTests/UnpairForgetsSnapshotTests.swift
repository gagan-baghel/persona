import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Disconnect and Forget Hub (`unpair`) forgets the lists the app saved for each hub's group too (#28380): the next hub
/// paired takes the first group again, and Demo Mode is in it, so either would restore the forgotten hub's machines,
/// Agents and cards at its next launch.
@MainActor
struct UnpairForgetsSnapshotTests {
    private let folder = FileManager.default.temporaryDirectory.appending(path: "unpair-" + UUID().uuidString)
    private var names: [String] { ["", "second"].map { AppModel.snapshotName($0) } }

    private func model() throws -> AppModel {
        let first = FakeHub(url: "https://first.invalid"), second = FakeHub(url: "https://second.invalid")
        let registry = HubRegistry(hubs: [PairedHub(config: first.client.config), PairedHub(config: second.client.config, group: "second")])
        let defaults = try #require(UserDefaults(suiteName: folder.lastPathComponent))
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(registry) }, hubSelectionDefaults: defaults)
        model.saveRegistryForTests = { _ in }
        return model
    }

    private func kept(_ name: String) -> Bool {
        StateCache.load(name, as: AppModel.DevSnapshot.self, in: folder) != nil
    }

    @Test func unpairingDeletesEveryGroupsSavedLists() async throws {
        defer { try? FileManager.default.removeItem(at: folder) }
        let model = try model()
        let saved = AppModel.DevSnapshot(machines: [Machine(id: "studio", name: "Studio", kind: "agent", online: true)],
                                         sessions: [], interactions: [], assistant: nil)
        let names = names, folder = folder
        await Task.detached { for name in names { StateCache.saveNow(name, saved, in: folder) } }.value
        #expect(names.allSatisfy { kept($0) }, "the lists were not saved to begin with")

        model.unpair()
        await CacheWrites.drain()

        for name in names { #expect(!kept(name), "\(name) outlived Disconnect and Forget Hub") }
    }

    /// The lists written as the app went to the background a moment before (`flushSnapshot`), still on their way to the
    /// disk when Disconnect deletes them: the delete comes after them, in write order, and nothing brings them back.
    @Test func aSaveQueuedJustBeforeUnpairingDoesNotBringTheListsBack() async throws {
        defer { try? FileManager.default.removeItem(at: folder) }
        let model = try model()
        model.replaceMachines("", [Machine(id: "studio", name: "Studio", kind: "agent", online: true)])
        model.replaceMachines("second", [Machine(id: "box", name: "Box", kind: "agent", online: true)])
        model.saveSnapshot()
        model.flushSnapshot()
        await CacheWrites.drain()
        #expect(names.allSatisfy { kept($0) }, "the app wrote no lists to begin with")

        // A change, written at once (as the app leaves for the background), and Disconnect right after: the write and
        // the delete are queued in that order, whichever of them the queue has reached.
        model.replaceMachines("", [Machine(id: "studio", name: "Studio 2", kind: "agent", online: true)])
        model.saveSnapshot()
        model.flushSnapshot()
        model.unpair()
        model.flushSnapshot() // and a write still waiting finds the app unpaired: it writes nothing
        await CacheWrites.drain()

        for name in names { #expect(!kept(name), "\(name) came back after Disconnect and Forget Hub") }
    }
}
