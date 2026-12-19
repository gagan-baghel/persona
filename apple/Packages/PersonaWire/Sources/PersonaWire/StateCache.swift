import Foundation

/// The app's last known state on disk (Caches/state/<name>.json): every page paints from it at once — offline, on a
/// cold start, when switching tabs — and the network only refreshes it in the background.
///
/// `folder`: another place for the files than Caches/state, for a test's model to keep its own (`AppModel.stateFolder`).
public nonisolated enum StateCache {
    private static func url(_ name: String, in folder: URL? = nil) -> URL? {
        guard let dir = folder ?? FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first?.appending(path: "state")
        else { return nil }
        let safe = String(name.map { $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" ? $0 : "_" })
        return dir.appending(path: safe + ".json")
    }

    public static func load<T: Decodable>(_ name: String, as type: T.Type = T.self, in folder: URL? = nil) -> T? {
        guard let url = url(name, in: folder), let data = try? Data(contentsOf: url) else { return nil }
        return try? JSON.decoder.decode(T.self, from: data)
    }

    public static func remove(_ name: String, in folder: URL? = nil) {
        Task.detached(priority: .utility) {
            guard let url = url(name, in: folder) else { return }
            try? FileManager.default.removeItem(at: url)
        }
    }

    /// Removes an entry after earlier `saveIfChanged` writes and before any later ones.
    public static func removeInWriteOrder(_ name: String, in folder: URL? = nil) {
        CacheWrites.enqueue {
            guard let url = url(name, in: folder) else { return }
            try? FileManager.default.removeItem(at: url)
        }
    }

    /// Removes every entry whose name starts with `prefix`, before returning (a save made after it stays).
    public static func removeAll(prefix: String) {
        guard let dir = url(prefix)?.deletingLastPathComponent(), let leaf = url(prefix)?.deletingPathExtension().lastPathComponent,
              let names = try? FileManager.default.contentsOfDirectory(atPath: dir.path) else { return }
        for name in names where name.hasPrefix(leaf) { try? FileManager.default.removeItem(at: dir.appending(path: name)) }
    }

    public static func save<T: Encodable & Sendable>(_ name: String, _ value: T, in folder: URL? = nil) {
        Task.detached(priority: .utility) {
            saveNow(name, value, in: folder)
        }
    }

    /// Queues a cache snapshot in submission order and leaves identical JSON on disk alone.
    public static func saveIfChanged<T: Encodable & Sendable>(_ name: String, _ value: T, in folder: URL? = nil) {
        CacheWrites.enqueue {
            guard let url = url(name, in: folder), let data = try? CacheWrites.encoder.encode(value) else { return }
            CacheWrites.writeIfChanged(data, to: url)
        }
    }

    /// Writes before returning, for a background actor which serializes its own writes. Never call this on the main actor.
    public static func saveNow<T: Encodable & Sendable>(_ name: String, _ value: T, in folder: URL? = nil) {
        guard let url = url(name, in: folder), let data = try? JSON.encoder.encode(value) else { return }
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? data.write(to: url, options: .atomic)
    }
}

/// Serial disk work for the large todo and transcript caches. Submit directly from the snapshot owner so an older
/// encode cannot overtake a newer save. The app can await the queue before giving up its background time.
public nonisolated enum CacheWrites {
    private static let queue = DispatchQueue(label: "persona.cache-writes", qos: .utility)

    public static let encoder: JSONEncoder = {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        encoder.outputFormatting = [.sortedKeys]
        return encoder
    }()

    public static func enqueue(_ work: @escaping @Sendable () -> Void) {
        queue.async { work() }
    }

    public static func drain() async {
        await withCheckedContinuation { continuation in
            queue.async { continuation.resume() }
        }
    }

    /// Call off the main actor. Reading the current file also handles cache eviction and retries after write errors.
    public static func writeIfChanged(_ data: Data, to url: URL) {
        guard (try? Data(contentsOf: url, options: .mappedIfSafe)) != data else { return }
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? data.write(to: url, options: .atomic)
    }
}

/// Coalesces bursts of changes into one write a moment later without churning Tasks on every keystroke.
/// `flush()` runs any pending write immediately (e.g., when entering the background or terminating).
@MainActor
public final class Debouncer {
    private var task: Task<Void, Never>?
    private var work: (@MainActor () -> Void)?
    private var deadline: ContinuousClock.Instant?
    private let delay: Duration
    public init(_ delay: Duration = .seconds(1)) { self.delay = delay }

    public func run(_ work: @escaping @MainActor () -> Void) {
        self.work = work
        self.deadline = ContinuousClock.now + delay
        guard task == nil else { return }
        task = Task { [weak self] in
            while let self, let target = self.deadline {
                try? await Task.sleep(until: target, clock: .continuous)
                guard !Task.isCancelled else { return }
                if let latest = self.deadline, ContinuousClock.now < latest { continue }
                self.fire()
                return
            }
        }
    }

    public func flush() {
        guard work != nil else { return }
        task?.cancel()
        fire()
    }

    public func cancel() {
        task?.cancel()
        task = nil
        work = nil
        deadline = nil
    }

    private func fire() {
        task = nil
        deadline = nil
        let pending = work
        work = nil
        pending?()
    }
}

/// Like `Debouncer`, for a file rewritten on every change of something that changes all the time: one write `first`
/// after a quiet spell, then at most one every `gap`, the latest work winning; `flush()` writes what is waiting now
/// (the app leaving the foreground). A trailing debounce wrote the session snapshot every 7 s on a busy hub (#4684).
@MainActor
public final class Throttle {
    private var task: Task<Void, Never>?
    private var work: (@MainActor () -> Void)?
    private var last: ContinuousClock.Instant?
    private let first: Duration
    private let gap: Duration

    public init(first: Duration = .seconds(2), gap: Duration) {
        self.first = first
        self.gap = gap
    }

    public func run(_ work: @escaping @MainActor () -> Void) {
        self.work = work
        guard task == nil else { return }
        let wait = last.map { max(first, gap - (ContinuousClock.now - $0)) } ?? first
        task = Task { [weak self] in
            try? await Task.sleep(for: wait)
            guard !Task.isCancelled else { return }
            self?.fire()
        }
    }

    public func flush() {
        guard task != nil else { return }
        task?.cancel()
        fire()
    }

    public func cancel() {
        task?.cancel()
        task = nil
        work = nil
    }

    private func fire() {
        task = nil
        last = .now
        let pending = work
        work = nil
        pending?()
    }
}
