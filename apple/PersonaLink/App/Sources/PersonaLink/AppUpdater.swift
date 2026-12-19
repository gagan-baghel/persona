import AppKit
import CryptoKit
import Darwin
import Foundation
import Observation
import Sparkle

/// Sends `bundle_update.*` and `ping` single-line JSON requests over `node.sock`.
nonisolated struct NodeSockBundleClient: Sendable {
    struct PingReply: Decodable, Equatable, Sendable {
        var ok: Bool?
        var standby: Bool?
        var program: String?
        var version: String?
        var pid: Int32?
    }

    struct PrepareReply: Decodable, Equatable, Sendable {
        var ok: Bool
        var parked: Bool?
        var token: String?
        var error: String?
    }

    struct CommitExitReply: Decodable, Equatable, Sendable {
        var ok: Bool
        var exiting: Bool?
        var error: String?
    }

    struct CancelReply: Decodable, Equatable, Sendable {
        var ok: Bool
        var canceled: Bool?
        var error: String?
    }

    let socketURL: URL

    init(socketURL: URL) {
        self.socketURL = socketURL
    }

    func ping(timeout: TimeInterval = 2) -> PingReply? {
        try? exchange(request: ["kind": "ping"], timeout: timeout, as: PingReply.self)
    }

    func prepareBundleUpdate(handoffGraceSeconds: Int = 15, parkTTLSeconds: Int = 60) throws -> PrepareReply {
        let payload: [String: Any] = [
            "kind": "bundle_update.prepare",
            "input": [
                "handoff_grace_seconds": handoffGraceSeconds,
                "park_ttl_seconds": parkTTLSeconds,
            ],
        ]
        return try exchange(
            request: payload,
            timeout: TimeInterval(max(handoffGraceSeconds, 0) + 10),
            as: PrepareReply.self
        )
    }

    func commitBundleExit(token: String?) throws -> CommitExitReply {
        var input: [String: Any] = [:]
        if let token, !token.isEmpty {
            input["token"] = token
        }
        return try exchange(
            request: ["kind": "bundle_update.commit_exit", "input": input],
            timeout: 5,
            as: CommitExitReply.self
        )
    }

    @discardableResult
    func cancelBundlePark(token: String?) throws -> CancelReply {
        var input: [String: Any] = [:]
        if let token, !token.isEmpty {
            input["token"] = token
        }
        return try exchange(
            request: ["kind": "bundle_update.cancel", "input": input],
            timeout: 5,
            as: CancelReply.self
        )
    }

    private func exchange<Reply: Decodable>(request: [String: Any], timeout: TimeInterval, as type: Reply.Type) throws -> Reply {
        let rawLine = try JSONSerialization.data(withJSONObject: request)
        var line = rawLine
        line.append(0x0A) // '\n'

        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        defer { Darwin.close(fd) }

        var nosigpipe: Int32 = 1
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &nosigpipe, socklen_t(MemoryLayout<Int32>.size))

        var tv = Self.makeTimeval(timeout)
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))

        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path)
        let pathBytes = Array(socketURL.path.utf8)
        guard pathBytes.count < maxLen else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(ENAMETOOLONG))
        }
        withUnsafeMutableBytes(of: &addr.sun_path) { rawPath in
            for idx in 0..<pathBytes.count {
                rawPath[idx] = pathBytes[idx]
            }
            rawPath[pathBytes.count] = 0
        }

        let connectRC = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sockPtr in
                Darwin.connect(fd, sockPtr, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connectRC == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }

        try Self.writeAll(fd: fd, data: line)

        var responseData = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while responseData.count < 1 << 20 {
            let n = Darwin.read(fd, &buf, buf.count)
            if n < 0 {
                if errno == EINTR { continue }
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
            }
            if n == 0 { break }
            if let nl = buf[0..<n].firstIndex(of: 0x0A) {
                responseData.append(contentsOf: buf[0..<nl])
                break
            }
            responseData.append(contentsOf: buf[0..<n])
        }
        return try JSONDecoder().decode(Reply.self, from: responseData)
    }

    private static func makeTimeval(_ seconds: TimeInterval) -> timeval {
        let clamped = max(0.1, seconds)
        let secs = Int(clamped)
        let usecs = Int32((clamped - TimeInterval(secs)) * 1_000_000)
        return timeval(tv_sec: secs, tv_usec: usecs)
    }

    private static func writeAll(fd: Int32, data: Data) throws {
        try data.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            var sent = 0
            while sent < raw.count {
                let written = Darwin.write(fd, base.advanced(by: sent), raw.count - sent)
                if written < 0 {
                    if errno == EINTR { continue }
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                sent += written
            }
        }
    }
}

/// Persistent handoff marker across an atomic `Persona Link.app` swap.
nonisolated struct BundleUpdateHandoff: Codable, Equatable, Sendable {
    var token: String
    var oldVersion: String?
    var oldPID: Int32?
    var oldLinkPID: Int32?
    var createdAt: Date
}

/// Coordinates idle-window parking before Sparkle installs and service reconciliation after launch.
nonisolated struct BundleUpdateCoordinator: Sendable {
    enum PrepareOutcome: Equatable, Sendable {
        case ready(BundleUpdateHandoff?)
        case postponed(String)
    }

    enum PostLaunchOutcome: Equatable, Sendable {
        case noAction
        case reconciled(registeredAgents: Bool, verifiedNodeVersion: String?, snapshot: ServiceManager.Snapshot)
        case requiresApproval(snapshot: ServiceManager.Snapshot)
        case verificationTimedOut(snapshot: ServiceManager.Snapshot)
    }

    static let handoffDefaultsKey = "PersonaLink.BundleUpdateHandoff"
    static let agentDigestDefaultsKey = "PersonaLink.RegisteredAgentDigest"
    static let defaultHandoffTTL: TimeInterval = 120

    private let customStateURL: URL?
    let defaultsSuiteName: String?
    let serviceManager: ServiceManager
    let sendSignal: @Sendable (Int32, Int32) -> Int32
    let pollInterval: TimeInterval

    init(
        stateURL: URL? = nil,
        defaultsSuiteName: String? = nil,
        serviceManager: ServiceManager = ServiceManager(),
        sendSignal: @escaping @Sendable (Int32, Int32) -> Int32 = { Darwin.kill($0, $1) },
        pollInterval: TimeInterval = 0.25
    ) {
        self.customStateURL = stateURL
        self.defaultsSuiteName = defaultsSuiteName
        self.serviceManager = serviceManager
        self.sendSignal = sendSignal
        self.pollInterval = pollInterval
    }

    var resolvedStateURL: URL { customStateURL ?? LinkModel.stateURL }
    var socketURL: URL { resolvedStateURL.appendingPathComponent("node.sock") }
    var statusURL: URL { resolvedStateURL.appendingPathComponent("link.status.json") }

    private static func makeDefaults(suiteName: String?) -> UserDefaults {
        if let suiteName, let suite = UserDefaults(suiteName: suiteName) {
            return suite
        }
        return .standard
    }

    private var defaults: UserDefaults {
        Self.makeDefaults(suiteName: defaultsSuiteName)
    }

    static func hasFreshHandoff(defaultsSuiteName: String? = nil, now: Date = Date()) -> Bool {
        let store = makeDefaults(suiteName: defaultsSuiteName)
        guard let data = store.data(forKey: handoffDefaultsKey),
              let handoff = try? JSONDecoder().decode(BundleUpdateHandoff.self, from: data) else {
            return false
        }
        return now.timeIntervalSince(handoff.createdAt) <= defaultHandoffTTL
    }

    func hasFreshHandoff(now: Date = Date()) -> Bool {
        Self.hasFreshHandoff(defaultsSuiteName: defaultsSuiteName, now: now)
    }

    func loadHandoff() -> BundleUpdateHandoff? {
        guard let data = defaults.data(forKey: Self.handoffDefaultsKey) else { return nil }
        return try? JSONDecoder().decode(BundleUpdateHandoff.self, from: data)
    }

    func saveHandoff(_ handoff: BundleUpdateHandoff?) {
        if let handoff, let data = try? JSONEncoder().encode(handoff) {
            defaults.set(data, forKey: Self.handoffDefaultsKey)
        } else {
            defaults.removeObject(forKey: Self.handoffDefaultsKey)
        }
    }

    /// Parks an active resident node across the brief `.app` bundle replacement without blind `SIGKILL`.
    func prepareForInstall(
        handoffGraceSeconds: Int = 15,
        parkTTLSeconds: Int = 60,
        now: Date = Date()
    ) -> PrepareOutcome {
        let linkPID = readLiveLinkPID()
        guard FileManager.default.fileExists(atPath: socketURL.path) else {
            let handoff = BundleUpdateHandoff(
                token: "",
                oldVersion: nil,
                oldPID: nil,
                oldLinkPID: linkPID,
                createdAt: now
            )
            saveHandoff(handoff)
            return .ready(handoff)
        }

        let client = NodeSockBundleClient(socketURL: socketURL)
        let priorPing = client.ping()
        do {
            let prep = try client.prepareBundleUpdate(
                handoffGraceSeconds: handoffGraceSeconds,
                parkTTLSeconds: parkTTLSeconds
            )
            guard prep.ok, let token = prep.token, !token.isEmpty else {
                return .postponed(prep.error ?? linkText("Persona on this computer could not prepare for the update."))
            }
            let handoff = BundleUpdateHandoff(
                token: token,
                oldVersion: priorPing?.version,
                oldPID: priorPing?.pid,
                oldLinkPID: linkPID,
                createdAt: now
            )
            saveHandoff(handoff)
            return .ready(handoff)
        } catch {
            return .postponed(error.localizedDescription)
        }
    }

    func cancelParkIfAny() {
        guard let handoff = loadHandoff() else { return }
        saveHandoff(nil)
        guard !handoff.token.isEmpty, FileManager.default.fileExists(atPath: socketURL.path) else { return }
        _ = try? NodeSockBundleClient(socketURL: socketURL).cancelBundlePark(token: handoff.token)
    }

    static func readBundledNodeVersion(
        bundleURL: URL,
        fallbackShortVersion: String? = nil,
        timeout: TimeInterval = 2
    ) -> String? {
        let helperURL = bundleURL.appendingPathComponent("Contents/Helpers/persona-node")
        if FileManager.default.isExecutableFile(atPath: helperURL.path) {
            let process = Process()
            let stdout = Pipe()
            let done = DispatchSemaphore(value: 0)
            process.executableURL = helperURL
            process.arguments = ["version"]
            process.standardOutput = stdout
            process.standardError = FileHandle.nullDevice
            process.standardInput = FileHandle.nullDevice
            process.terminationHandler = { _ in done.signal() }
            if (try? process.run()) != nil {
                let waitResult = done.wait(timeout: .now() + max(0.2, timeout))
                if waitResult == .timedOut {
                    if process.isRunning {
                        process.terminate()
                    }
                    _ = done.wait(timeout: .now() + 0.5)
                } else if process.terminationStatus == 0 {
                    let data = stdout.fileHandleForReading.readDataToEndOfFile()
                    if let output = String(data: data, encoding: .utf8) {
                        let line = output
                            .split(whereSeparator: \.isNewline)
                            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                            .first { !$0.isEmpty }
                        if let line, !line.isEmpty {
                            return line
                        }
                    }
                }
            }
        }
        if let fallback = fallbackShortVersion?.trimmingCharacters(in: .whitespacesAndNewlines), !fallback.isEmpty {
            return fallback
        }
        let plistURL = bundleURL.appendingPathComponent("Contents/Info.plist")
        if let data = try? Data(contentsOf: plistURL),
           let plist = try? PropertyListSerialization.propertyList(from: data, options: [], format: nil) as? [String: Any],
           let shortVersion = (plist["CFBundleShortVersionString"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
           !shortVersion.isEmpty {
            return shortVersion
        }
        return nil
    }

    /// Reconciles `SMAppService.agent` plists on launch, exits any parked old helper processes gracefully,
    /// and verifies `node.sock` responds with the new bundle version.
    func reconcileAfterLaunch(
        bundledNodeVersion: String? = nil,
        pollTimeout: TimeInterval = 45,
        now: Date = Date()
    ) -> PostLaunchOutcome {
        let handoff = loadHandoff()
        let freshHandoff = handoff.flatMap { now.timeIntervalSince($0.createdAt) <= Self.defaultHandoffTTL ? $0 : nil }
        if handoff != nil {
            saveHandoff(nil)
        }

        var didRegisterAgents = false
        var snapshot = serviceManager.snapshot()

        if !snapshot.anyRegistered && freshHandoff == nil {
            return .noAction
        }

        let digest = currentAgentDigest()
        let savedDigest = defaults.string(forKey: Self.agentDigestDefaultsKey)
        let digestChanged = (digest != nil && digest != savedDigest)

        if serviceManager.supportsBundledAgents {
            let hostsExternal = LegacyMigration(serviceManager: serviceManager).hostsHubOrManager(personaHome: resolvedStateURL)

            if let freshHandoff {
                if !snapshot.connectorInstalled && freshHandoff.oldLinkPID != nil {
                    _ = try? serviceManager.registerIfNeeded(.connector)
                    didRegisterAgents = true
                } else if snapshot.connectorInstalled && digestChanged {
                    _ = try? serviceManager.reregister(.connector)
                    didRegisterAgents = true
                }

                snapshot = serviceManager.snapshot()
                if !snapshot.nodeInstalled && (freshHandoff.oldPID != nil || !freshHandoff.token.isEmpty) && !hostsExternal {
                    _ = try? serviceManager.registerIfNeeded(.node)
                    didRegisterAgents = true
                } else if snapshot.nodeInstalled && digestChanged {
                    _ = try? serviceManager.reregister(.node)
                    didRegisterAgents = true
                }
            } else if snapshot.anyRegistered && digestChanged && savedDigest != nil {
                if snapshot.connectorInstalled {
                    _ = try? serviceManager.reregister(.connector)
                    didRegisterAgents = true
                }
                if snapshot.nodeInstalled {
                    _ = try? serviceManager.reregister(.node)
                    didRegisterAgents = true
                }
            }

            snapshot = serviceManager.snapshot()
            if let digest, snapshot.anyRegistered || didRegisterAgents {
                defaults.set(digest, forKey: Self.agentDigestDefaultsKey)
            }
            if snapshot.requiresApproval {
                return .requiresApproval(snapshot: snapshot)
            }
        }

        guard let freshHandoff else {
            return .noAction
        }

        // Ask parked old `persona-node` to exit gracefully (never SIGKILL) and send SIGTERM to old `persona-link`.
        if let oldLinkPID = freshHandoff.oldLinkPID, oldLinkPID > 0, oldLinkPID != Darwin.getpid() {
            _ = sendSignal(oldLinkPID, SIGTERM)
        }

        guard freshHandoff.oldPID != nil || !(freshHandoff.token.isEmpty) else {
            return .reconciled(registeredAgents: didRegisterAgents, verifiedNodeVersion: nil, snapshot: snapshot)
        }

        let client = NodeSockBundleClient(socketURL: socketURL)
        let expectedVersion = bundledNodeVersion?.trimmingCharacters(in: .whitespacesAndNewlines)
        func versionMatches(_ reply: NodeSockBundleClient.PingReply) -> Bool {
            if let expectedVersion, !expectedVersion.isEmpty {
                return reply.version == expectedVersion
            }
            return true
        }
        var knownOldPID = freshHandoff.oldPID
        func isConfirmedNewNode(_ reply: NodeSockBundleClient.PingReply, hasCommitted: Bool) -> Bool {
            guard reply.ok == true else { return false }
            if let old = knownOldPID {
                guard let current = reply.pid, current != old else { return false }
                return versionMatches(reply)
            }
            if let expectedVersion, !expectedVersion.isEmpty {
                guard reply.version == expectedVersion else { return false }
                return freshHandoff.oldVersion != expectedVersion || hasCommitted
            }
            return hasCommitted
        }

        var activeToken = freshHandoff.token
        var lastCommitSuccessAt: Date?
        let deadline = Date().addingTimeInterval(max(0.1, pollTimeout))
        while Date() < deadline {
            if let currentPing = client.ping(), currentPing.ok == true {
                if isConfirmedNewNode(currentPing, hasCommitted: lastCommitSuccessAt != nil) {
                    return .reconciled(
                        registeredAgents: didRegisterAgents,
                        verifiedNodeVersion: currentPing.version,
                        snapshot: serviceManager.snapshot()
                    )
                }

                // Confirmed old node (or stale version) is still serving `node.sock`: commit exit (or re-park if busy)
                // on a cooldown so a slow launchd respawn never triggers blind re-commits on a freshly started node.
                let shouldCommit = lastCommitSuccessAt.map { Date().timeIntervalSince($0) >= 2.0 } ?? true
                if shouldCommit, FileManager.default.fileExists(atPath: socketURL.path) {
                    if knownOldPID == nil, let observedPID = currentPing.pid {
                        knownOldPID = observedPID
                    }
                    if let reply = try? client.commitBundleExit(token: activeToken.isEmpty ? nil : activeToken), reply.ok {
                        lastCommitSuccessAt = Date()
                    } else {
                        let remaining = max(1, Int(deadline.timeIntervalSinceNow.rounded(.down)))
                        if let prep = try? client.prepareBundleUpdate(
                            handoffGraceSeconds: min(5, remaining),
                            parkTTLSeconds: min(15, max(5, remaining))
                        ), prep.ok, let freshToken = prep.token, !freshToken.isEmpty {
                            activeToken = freshToken
                            if let retryReply = try? client.commitBundleExit(token: activeToken), retryReply.ok {
                                lastCommitSuccessAt = Date()
                            }
                        }
                    }
                }
            }

            Thread.sleep(forTimeInterval: max(0.02, pollInterval))
        }

        return .verificationTimedOut(snapshot: serviceManager.snapshot())
    }

    func currentAgentDigest() -> String? {
        guard serviceManager.supportsBundledAgents else { return nil }
        var hasher = SHA256()
        let dir = serviceManager.bundleURL.appendingPathComponent("Contents/Library/LaunchAgents", isDirectory: true)
        for plist in BundledAgent.allCases.map(\.plistName).sorted() {
            let url = dir.appendingPathComponent(plist)
            if let data = try? Data(contentsOf: url) {
                hasher.update(data: Data(plist.utf8))
                hasher.update(data: data)
            }
        }
        let digest = hasher.finalize()
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    private func readLiveLinkPID() -> Int32? {
        guard let data = try? Data(contentsOf: statusURL),
              let status = try? LinkModel.decoder.decode(LinkStatus.self, from: data),
              LinkModel.alive(status),
              let pid = status.pid,
              pid > 0 else {
            return nil
        }
        return Int32(pid)
    }
}

/// Manages Sparkle 2 out-of-process `.app` updates with idle-window handover for `persona-node`.
@MainActor @Observable final class AppUpdater: NSObject, SPUUpdaterDelegate {
    private(set) var isConfigured: Bool
    private(set) var canCheckForUpdates = false
    private(set) var automaticallyUpdates: Bool
    private(set) var note: String?

    @ObservationIgnored private var controller: SPUStandardUpdaterController?
    @ObservationIgnored private var allowedChannelsOverride: Set<String>?
    @ObservationIgnored private let bundle: Bundle
    @ObservationIgnored private let customCoordinator: BundleUpdateCoordinator?
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private let maxRetryDelay: Duration
    @ObservationIgnored private var canCheckObservation: NSKeyValueObservation?
    @ObservationIgnored private var autoUpdatesObservation: NSKeyValueObservation?
    @ObservationIgnored private var postponeRetryTask: Task<Void, Never>?
    @ObservationIgnored private var pendingInstallHandler: (() -> Void)?

    var hasPendingInstall: Bool { pendingInstallHandler != nil }

    init(
        bundle: Bundle = .main,
        coordinator: BundleUpdateCoordinator? = nil,
        startSparkle: Bool? = nil,
        retryDelay: Duration = .seconds(5),
        maxRetryDelay: Duration = .seconds(30)
    ) {
        self.bundle = bundle
        self.customCoordinator = coordinator
        self.retryDelay = retryDelay
        self.maxRetryDelay = max(retryDelay, maxRetryDelay)
        let validConfig = Self.isConfigurationValid(infoDictionary: bundle.infoDictionary)
        self.isConfigured = validConfig
        self.automaticallyUpdates = Self.defaultAutomaticallyUpdates(infoDictionary: bundle.infoDictionary)
        super.init()

        let runningTests = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
        let isSnapshot = CommandLine.arguments.contains("--snapshot")
        let shouldStart = startSparkle ?? (validConfig && !runningTests && !isSnapshot)
        guard shouldStart, validConfig else { return }

        let updaterController = SPUStandardUpdaterController(
            startingUpdater: true,
            updaterDelegate: self,
            userDriverDelegate: nil
        )
        self.controller = updaterController
        self.canCheckForUpdates = updaterController.updater.canCheckForUpdates
        self.automaticallyUpdates = updaterController.updater.automaticallyDownloadsUpdates
        self.canCheckObservation = updaterController.updater.observe(\.canCheckForUpdates, options: [.initial, .new]) { [weak self] updater, _ in
            let canCheck = updater.canCheckForUpdates
            Task { @MainActor [weak self] in
                self?.canCheckForUpdates = canCheck
            }
        }
        self.autoUpdatesObservation = updaterController.updater.observe(\.automaticallyDownloadsUpdates, options: [.initial, .new]) { [weak self] updater, _ in
            let autoUpdates = updater.automaticallyDownloadsUpdates
            Task { @MainActor [weak self] in
                self?.automaticallyUpdates = autoUpdates
            }
        }
    }

    nonisolated static func defaultAutomaticallyUpdates(infoDictionary: [String: Any]?) -> Bool {
        (infoDictionary?["SUAutomaticallyUpdate"] as? Bool) ?? false
    }

    func setAutomaticallyUpdates(_ enabled: Bool) {
        automaticallyUpdates = enabled
        controller?.updater.automaticallyDownloadsUpdates = enabled
    }

    nonisolated static func backoffDelay(attempt: Int, base: Duration, maxDelay: Duration) -> Duration {
        let shift = min(max(0, attempt), 10)
        let factor = 1 << shift
        let upper = max(base, maxDelay)
        return min(base * factor, upper)
    }

    nonisolated static func isConfigurationValid(infoDictionary: [String: Any]?) -> Bool {
        guard let info = infoDictionary,
              let rawFeed = info["SUFeedURL"] as? String,
              let rawKey = info["SUPublicEDKey"] as? String else {
            return false
        }
        let feed = rawFeed.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = rawKey.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !feed.isEmpty,
              !feed.contains("__SPARKLE_"),
              !key.isEmpty,
              !key.contains("__SPARKLE_"),
              let components = URLComponents(string: feed),
              components.scheme?.lowercased() == "https",
              components.user == nil,
              components.password == nil,
              let host = components.host,
              !host.isEmpty else {
            return false
        }
        return true
    }

    nonisolated static func feedURLString(forAllowedChannels channels: Set<String>, infoDictionary: [String: Any]?) -> String? {
        guard let rawFeed = infoDictionary?["SUFeedURL"] as? String else {
            return nil
        }
        let feed = rawFeed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !feed.isEmpty,
              !feed.contains("__SPARKLE_"),
              let components = URLComponents(string: feed),
              components.scheme?.lowercased() == "https",
              components.user == nil,
              components.password == nil,
              let host = components.host,
              !host.isEmpty else {
            return nil
        }
        guard host.lowercased() == "github.com" else {
            return feed
        }
        guard components.port == nil else {
            return nil
        }
        let segments = components.path.split(separator: "/", omittingEmptySubsequences: false)
        guard segments.count >= 5,
              segments[0].isEmpty,
              segments[3] == "releases" else {
            return nil
        }
        let owner = String(segments[1])
        let repo = String(segments[2])
        guard isSafeGitHubSegment(owner), isSafeGitHubSegment(repo) else {
            return nil
        }
        if channels.contains("beta") {
            return "https://github.com/\(owner)/\(repo)/releases/download/beta-channel/appcast-beta.xml"
        }
        return "https://github.com/\(owner)/\(repo)/releases/latest/download/appcast.xml"
    }

    private nonisolated static func isSafeGitHubSegment(_ value: String) -> Bool {
        guard !value.isEmpty, value != ".", value != ".." else {
            return false
        }
        return value.unicodeScalars.allSatisfy { scalar in
            (scalar.value >= 48 && scalar.value <= 57)
                || (scalar.value >= 65 && scalar.value <= 90)
                || (scalar.value >= 97 && scalar.value <= 122)
                || scalar.value == 45
                || scalar.value == 46
                || scalar.value == 95
        }
    }

    var currentAllowedChannels: Set<String> {
        if let override = allowedChannelsOverride {
            return override
        }
        return Self.runningPrereleaseVersion(bundle: bundle) ? ["beta"] : []
    }

    func checkForUpdates(channel: String? = nil, userInitiated: Bool = true) {
        note = nil
        if let channel = Self.normalizedChannel(channel) {
            allowedChannelsOverride = channel == "beta" ? ["beta"] : []
        } else if Self.runningPrereleaseVersion(bundle: bundle) {
            allowedChannelsOverride = ["beta"]
        }
        guard let controller else {
            if userInitiated {
                note = linkText("Automatic updates are not configured in this local build.")
            }
            return
        }
        canCheckForUpdates = controller.updater.canCheckForUpdates
        if userInitiated {
            NSApp.activate(ignoringOtherApps: true)
            controller.checkForUpdates(nil)
        } else {
            controller.updater.checkForUpdatesInBackground()
        }
    }

    nonisolated static func normalizedChannel(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !trimmed.isEmpty else {
            return nil
        }
        switch trimmed {
        case "stable", "beta":
            return trimmed
        default:
            return nil
        }
    }

    nonisolated static func runningPrereleaseVersion(bundle: Bundle = .main) -> Bool {
        let shortVersion = bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
        return shortVersion.contains("-beta.")
    }

    // MARK: SPUUpdaterDelegate

    func allowedChannels(for updater: SPUUpdater) -> Set<String> {
        currentAllowedChannels
    }

    func feedURLString(for updater: SPUUpdater) -> String? {
        Self.feedURLString(forAllowedChannels: currentAllowedChannels, infoDictionary: bundle.infoDictionary)
    }

    func updater(_ updater: SPUUpdater, willInstallUpdateOnQuit item: SUAppcastItem, immediateInstallationBlock immediateInstallHandler: @escaping () -> Void) -> Bool {
        scheduleInstallWhenIdle(proceed: immediateInstallHandler)
        return true
    }

    func updater(_ updater: SPUUpdater, shouldPostponeRelaunchForUpdate item: SUAppcastItem, untilInvokingBlock installHandler: @escaping () -> Void) -> Bool {
        if BundleUpdateCoordinator.hasFreshHandoff(defaultsSuiteName: customCoordinator?.defaultsSuiteName) {
            postponeRetryTask?.cancel()
            postponeRetryTask = nil
            pendingInstallHandler = nil
            note = nil
            return false
        }
        scheduleInstallWhenIdle(proceed: installHandler)
        return true
    }

    func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        handleUpdateAborted()
    }

    func updater(_ updater: SPUUpdater, didFinishUpdateCycleFor updateCheck: SPUUpdateCheck, error: Error?) {
        handleUpdateCycleFinished(error: error)
    }

    func cancelPendingInstall() {
        postponeRetryTask?.cancel()
        postponeRetryTask = nil
        pendingInstallHandler = nil
        note = nil
        let coordOverride = customCoordinator
        Task.detached(priority: .utility) {
            (coordOverride ?? BundleUpdateCoordinator()).cancelParkIfAny()
        }
    }

    func handleUpdateAborted() {
        cancelPendingInstall()
        canCheckForUpdates = controller?.updater.canCheckForUpdates ?? false
    }

    func handleUpdateCycleFinished(error: Error?) {
        if error != nil {
            cancelPendingInstall()
        }
        canCheckForUpdates = controller?.updater.canCheckForUpdates ?? false
    }

    func scheduleInstallWhenIdle(proceed: @escaping () -> Void) {
        postponeRetryTask?.cancel()
        pendingInstallHandler = proceed
        let coordOverride = customCoordinator
        let baseDelay = retryDelay
        let maxDelay = maxRetryDelay
        postponeRetryTask = Task { @MainActor [weak self] in
            var attempt = 0
            while !Task.isCancelled {
                let outcome = await Task.detached(priority: .userInitiated) {
                    (coordOverride ?? BundleUpdateCoordinator()).prepareForInstall()
                }.value
                if Task.isCancelled {
                    if case .ready = outcome {
                        Task.detached(priority: .utility) {
                            (coordOverride ?? BundleUpdateCoordinator()).cancelParkIfAny()
                        }
                    }
                    return
                }
                switch outcome {
                case .ready:
                    guard let self else { return }
                    let handler = self.pendingInstallHandler
                    self.pendingInstallHandler = nil
                    self.postponeRetryTask = nil
                    self.note = nil
                    handler?()
                    return
                case .postponed(let reason):
                    self?.note = linkText("Waiting for active assistant work to finish before installing update: \(reason)")
                    let delay = Self.backoffDelay(attempt: attempt, base: baseDelay, maxDelay: maxDelay)
                    attempt += 1
                    try? await Task.sleep(for: delay)
                }
            }
        }
    }
}
