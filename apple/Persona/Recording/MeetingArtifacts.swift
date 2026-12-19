#if os(iOS)
import Foundation
import Observation
import UIKit

/// Shared online-meeting artifacts (`GET /api/v1/recordings/{id}/artifacts` and `/artifacts/{n}`) as the iPhone
/// pages display them: magic-share documents and in-meeting chat images, files, and links. Mirrors `MeetingPhotos`:
/// per-recording `@Observable` `Shelf` so unrelated pages never redraw (P5), off-main JSON decoding and ImageIO
/// downsampling (P1, P8), bounded `NSCache` for thumbnails and raw image bytes (P11), and live refresh on
/// `meeting_live` `"artifacts"` events and `GET …/live` `revs.artifacts`.
@MainActor @Observable
final class MeetingArtifacts {
    static let shared = MeetingArtifacts(deps: .live)

    /// One recording's shared artifacts as its pages draw them: pages read this shelf, never the whole store (P5).
    @MainActor @Observable
    final class Shelf {
        /// Listed artifacts oldest first (`n` ascending).
        fileprivate(set) var items: [RecordingArtifact] = []
        /// O(1) lookup by artifact number `n` for inline minutes citations and reference rows (P4).
        fileprivate(set) var byNumber: [Int: RecordingArtifact] = [:]
        /// The hub answered at least once for this recording (or `404`/`410` confirmed none exist).
        fileprivate(set) var loaded = false
    }

    struct Deps {
        var api: () -> APIClient?
    }

    private(set) var listed: [UUID: [RecordingArtifact]] = [:] {
        didSet { reproject(Set(oldValue.keys).union(listed.keys).filter { oldValue[$0] != listed[$0] }) }
    }
    private(set) var loaded: Set<UUID> = [] {
        didSet { reproject(oldValue.symmetricDifference(loaded)) }
    }

    @ObservationIgnored var deps: Deps
    @ObservationIgnored private var shelves: [UUID: Shelf] = [:]
    /// One `GET …/artifacts` per recording at a time; callers arriving meanwhile share the next read.
    @ObservationIgnored private var lastRead: [UUID: Read] = [:]
    @ObservationIgnored private var waitingRead: [UUID: Read] = [:]
    /// Active watchers (e.g. read-only `KnowledgeDetailView` watching a live Feishu bot meeting) and their full credentials.
    @ObservationIgnored private var watched: [UUID: Set<UUID>] = [:]
    @ObservationIgnored private var watchAPIs: [UUID: APIClient] = [:]
    @ObservationIgnored private var knownRevs: [UUID: Int64] = [:]
    /// Bounded thumbnail cache (48 MiB, mirroring `MeetingPhotos`, P11).
    @ObservationIgnored private let thumbs: NSCache<NSString, UIImage> = {
        let cache = NSCache<NSString, UIImage>()
        cache.totalCostLimit = 48 << 20
        return cache
    }()
    /// Bounded raw image bytes cache (24 MiB) so opening the full-screen viewer reuses already-downloaded bytes.
    @ObservationIgnored private let rawCache: NSCache<NSString, NSData> = {
        let cache = NSCache<NSString, NSData>()
        cache.totalCostLimit = 24 << 20
        return cache
    }()
    @ObservationIgnored private var inflightThumbs: [String: Task<UIImage?, Never>] = [:]
    @ObservationIgnored private var inflightBytes: [String: Task<Data?, Never>] = [:]
    @ObservationIgnored private var thumbKeys: [String: Set<String>] = [:]
    @ObservationIgnored private var imageGeneration: [String: Int] = [:]
    #if DEBUG
    @ObservationIgnored private var sampleRecordings: Set<UUID> = []
    #endif

    private struct Read {
        var token: UUID
        var task: Task<Bool, Never>
    }

    init(deps: Deps) {
        self.deps = deps
    }

    /// The pages' view of one recording's shared artifacts (created on first ask).
    func shelf(_ recording: UUID) -> Shelf {
        if let shelf = shelves[recording] { return shelf }
        let shelf = Shelf()
        shelves[recording] = shelf
        project(recording, into: shelf)
        return shelf
    }

    func listed(for recording: UUID) -> [RecordingArtifact] { listed[recording] ?? [] }

    /// Registers a page watching `recording` (e.g. a hub-only Feishu meeting recording in `KnowledgeDetailView`),
    /// remembers its full-credential `APIClient`, and triggers an initial refresh.
    func watch(_ recording: UUID, by owner: UUID, api: APIClient? = nil) {
        if watched[recording]?.contains(owner) != true { watched[recording, default: []].insert(owner) }
        if let api { watchAPIs[recording] = api }
        Task { await refresh(recording, api: api) }
    }

    func unwatch(_ recording: UUID, by owner: UUID) {
        guard var owners = watched[recording], owners.contains(owner) else { return }
        owners.remove(owner)
        if owners.isEmpty {
            watched[recording] = nil
            watchAPIs[recording] = nil
        } else {
            watched[recording] = owners
        }
    }

    /// Handles `meeting_live` for recordings watched directly through `MeetingArtifacts` (such as hub-only online
    /// meetings viewed in `KnowledgeDetailView`). Local meetings watched via `MeetingConversation` also refresh via
    /// `MeetingConversation.Deps.readArtifacts`, coalesced per recording here.
    func handleLiveEvent(recordingID: String, changed: [String], revs: [String: Int64]) {
        guard let id = UUID(uuidString: recordingID),
              watched[id]?.isEmpty == false,
              changed.contains("artifacts") else { return }
        let rev = revs["artifacts"]
        if let rev, let known = knownRevs[id], rev <= known { return }
        let client = watchAPIs[id]
        Task {
            guard await refresh(id, api: client), let rev else { return }
            knownRevs[id] = max(rev, knownRevs[id] ?? rev)
        }
    }

    /// The live socket came back (`hello`): refresh every watched recording's artifacts.
    func reconnected() {
        for (id, owners) in watched where !owners.isEmpty {
            let client = watchAPIs[id]
            Task { await refresh(id, api: client) }
        }
    }

    /// `GET /api/v1/recordings/{id}/artifacts`; returns whether a read that began after this call was applied.
    /// Coalesced to one read per recording at a time; callers arriving meanwhile share the next read.
    @discardableResult
    func refresh(_ recording: UUID, api: APIClient? = nil) async -> Bool {
        #if DEBUG
        if sampleRecordings.contains(recording) { return true }
        #endif
        if let api, watched[recording]?.isEmpty == false { watchAPIs[recording] = api }
        if let waiting = waitingRead[recording] { return await waiting.task.value }
        let previous = lastRead[recording]?.task
        let token = UUID()
        let task = Task<Bool, Never> {
            if let previous { _ = await previous.value }
            if waitingRead[recording]?.token == token { waitingRead[recording] = nil }
            return await read(recording, api: api)
        }
        let scheduled = Read(token: token, task: task)
        lastRead[recording] = scheduled
        if previous != nil { waitingRead[recording] = scheduled }
        let applied = await task.value
        if lastRead[recording]?.token == token { lastRead[recording] = nil }
        return applied
    }

    /// Downsampled thumbnail of artifact `n` (`GET /api/v1/recordings/{id}/artifacts/{n}`), decoded off the main actor
    /// to `side` pixels on its long side and cached in memory.
    func thumbnail(_ recording: UUID, n: Int, side: Int = MeetingPhotos.thumbSide, api: APIClient? = nil) async -> UIImage? {
        let itemKey = Self.cacheKey(recording, n)
        let key = "\(itemKey)@\(side)"
        if let hit = thumbs.object(forKey: key as NSString) { return hit }
        if let running = inflightThumbs[key] { return await running.value }
        let generation = imageGeneration[itemKey] ?? 0
        let task = Task<UIImage?, Never> { await self.decoded(recording, n: n, side: side, api: api) }
        inflightThumbs[key] = task
        let image = await task.value
        inflightThumbs[key] = nil
        if let image, let cg = image.cgImage, imageGeneration[itemKey] ?? 0 == generation {
            thumbs.setObject(image, forKey: key as NSString, cost: cg.bytesPerRow * cg.height)
            thumbKeys[itemKey, default: []].insert(key)
        }
        return image
    }

    /// Raw image bytes for artifact `n` (`GET /api/v1/recordings/{id}/artifacts/{n}`), used by the full-screen viewer.
    func data(_ recording: UUID, n: Int, api: APIClient? = nil) async -> Data? {
        await bytes(recording, n: n, api: api)
    }

    /// For tests: whether a decoded thumbnail of artifact `n` is kept in memory.
    func hasThumbnail(_ recording: UUID, n: Int) -> Bool {
        thumbKeys[Self.cacheKey(recording, n)]?.isEmpty == false
    }

    /// For tests: whether raw image bytes of artifact `n` are cached in memory.
    func hasCachedData(_ recording: UUID, n: Int) -> Bool {
        rawCache.object(forKey: Self.cacheKey(recording, n) as NSString) != nil
    }

    #if DEBUG
    /// Populates in-memory mock artifacts and optional image bytes for offline simulator screenshots.
    func installSample(_ recording: UUID, artifacts: [RecordingArtifact], images: [Int: Data] = [:]) {
        sampleRecordings.insert(recording)
        apply(recording, artifacts)
        for (n, bytes) in images {
            let key = Self.cacheKey(recording, n)
            rawCache.setObject(bytes as NSData, forKey: key as NSString, cost: bytes.count)
        }
    }

    func clearSample(_ recording: UUID) {
        sampleRecordings.remove(recording)
        let old = listed.removeValue(forKey: recording) ?? []
        loaded.remove(recording)
        for item in old { forgetImage(recording, n: item.n) }
        if let shelf = shelves[recording] { project(recording, into: shelf) }
    }
    #endif

    // MARK: Reading

    private func read(_ recording: UUID, api explicit: APIClient?) async -> Bool {
        guard !ReplayedMeeting.holds(recording), let api = explicit ?? watchAPIs[recording] ?? deps.api() else { return false }
        let data: Data
        do {
            data = try await api.request("GET", Self.path(recording, "artifacts"))
        } catch let error as APIError where Self.gone(error) {
            apply(recording, [])
            return true
        } catch {
            return false
        }
        let decoded = await Task.detached(priority: .userInitiated) { RecordingArtifact.decodeList(from: data) }.value
        guard let artifacts = decoded else { return false }
        apply(recording, artifacts)
        return true
    }

    private func apply(_ recording: UUID, _ artifacts: [RecordingArtifact]) {
        let sorted = artifacts.sorted { $0.n < $1.n }
        let previous = listed[recording] ?? []
        let keptImages = Set(sorted.filter(\.hasImage).map(\.n))
        for item in previous where item.hasImage && !keptImages.contains(item.n) {
            forgetImage(recording, n: item.n)
        }
        if listed[recording] != sorted { listed[recording] = sorted }
        if !loaded.contains(recording) { loaded.insert(recording) }
    }

    private nonisolated static func gone(_ error: APIError) -> Bool {
        (error.status == 404 && error.code == "recording_not_found") || (error.status == 410 && error.code == "recording_deleted")
    }

    // MARK: Projection

    private func reproject(_ recordings: Set<UUID>) {
        for recording in recordings {
            if let shelf = shelves[recording] { project(recording, into: shelf) }
        }
    }

    private func project(_ recording: UUID, into shelf: Shelf) {
        let items = listed[recording] ?? []
        let byNumber = Dictionary(items.map { ($0.n, $0) }, uniquingKeysWith: { first, _ in first })
        if shelf.items != items { shelf.items = items }
        if shelf.byNumber != byNumber { shelf.byNumber = byNumber }
        let isLoaded = loaded.contains(recording)
        if shelf.loaded != isLoaded { shelf.loaded = isLoaded }
    }

    // MARK: Images

    private func decoded(_ recording: UUID, n: Int, side: Int, api: APIClient?) async -> UIImage? {
        guard let data = await bytes(recording, n: n, api: api) else { return nil }
        let cg = await Task.detached(priority: .userInitiated) { MeetingPhotoPipeline.thumbnail(data, side: side) }.value
        return cg.map { UIImage(cgImage: $0) }
    }

    private func bytes(_ recording: UUID, n: Int, api explicit: APIClient?) async -> Data? {
        let key = Self.cacheKey(recording, n)
        if let cached = rawCache.object(forKey: key as NSString) { return cached as Data }
        if let running = inflightBytes[key] { return await running.value }
        guard !ReplayedMeeting.holds(recording), let api = explicit ?? watchAPIs[recording] ?? deps.api() else { return nil }
        let generation = imageGeneration[key] ?? 0
        let path = Self.path(recording, "artifacts/\(n)")
        let task = Task<Data?, Never> {
            try? await api.request("GET", path, timeout: 60)
        }
        inflightBytes[key] = task
        let data = await task.value
        inflightBytes[key] = nil
        if let data, !data.isEmpty, imageGeneration[key] ?? 0 == generation {
            rawCache.setObject(data as NSData, forKey: key as NSString, cost: data.count)
        }
        return data
    }

    private func forgetImage(_ recording: UUID, n: Int) {
        let key = Self.cacheKey(recording, n)
        imageGeneration[key, default: 0] += 1
        rawCache.removeObject(forKey: key as NSString)
        for thumbKey in thumbKeys.removeValue(forKey: key) ?? [] {
            thumbs.removeObject(forKey: thumbKey as NSString)
        }
    }

    private nonisolated static func wireID(_ id: UUID) -> String { id.uuidString.lowercased() }

    private nonisolated static func path(_ id: UUID, _ route: String) -> String {
        "/api/v1/recordings/\(wireID(id))/\(route)"
    }

    private nonisolated static func cacheKey(_ recording: UUID, _ n: Int) -> String {
        "\(wireID(recording))/a\(n)"
    }
}

extension MeetingArtifacts.Deps {
    static var live: Self {
        Self(api: { AppModel.shared.api })
    }
}
#endif
