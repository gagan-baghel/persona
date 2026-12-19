import Foundation
import Testing
@testable import PersonaWire

struct StateCacheTests {
    @Test func orderedRemovalClearsPendingSavesAndAllowsANewerSave() async {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let name = "cache"
        StateCache.saveIfChanged(name, ["previous"], in: folder)
        StateCache.removeInWriteOrder(name, in: folder)
        await CacheWrites.drain()
        #expect(StateCache.load(name, as: [String].self, in: folder) == nil)

        StateCache.removeInWriteOrder(name, in: folder)
        StateCache.saveIfChanged(name, ["current"], in: folder)
        await CacheWrites.drain()
        #expect(StateCache.load(name, as: [String].self, in: folder) == ["current"])
    }

    @Test func orderedSavesKeepTheLatestValueAndSkipIdenticalJSON() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let name = "cache"
        let file = folder.appending(path: name + ".json")
        let changed = [["title": "Latest", "id": "one"]]
        StateCache.saveIfChanged(name, [["id": "one", "title": "Earlier"]], in: folder)
        StateCache.saveIfChanged(name, changed, in: folder)
        await CacheWrites.drain()
        #expect(StateCache.load(name, as: [[String: String]].self, in: folder) == changed)

        let attrs = try FileManager.default.attributesOfItem(atPath: file.path)
        let inode = try #require(attrs[.systemFileNumber] as? NSNumber)
        StateCache.saveIfChanged(name, [["id": "one", "title": "Latest"]], in: folder)
        await CacheWrites.drain()
        #expect(try FileManager.default.attributesOfItem(atPath: file.path)[.systemFileNumber] as? NSNumber == inode)

        try FileManager.default.removeItem(at: file)
        StateCache.saveIfChanged(name, changed, in: folder)
        await CacheWrites.drain()
        #expect(StateCache.load(name, as: [[String: String]].self, in: folder) == changed)
    }
}
