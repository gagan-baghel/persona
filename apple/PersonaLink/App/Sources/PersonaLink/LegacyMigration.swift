import Darwin
import Foundation

/// Safe, idempotent, rollback-capable migration from loose `~/Library/LaunchAgents/*.plist`
/// agents to bundled `SMAppService` agents (`com.persona.link.connector` & `com.persona.link.node`).
nonisolated struct LegacyMigration: Sendable {
    struct CommandResult: Equatable, Sendable {
        var exitCode: Int32
        var output: String

        init(exitCode: Int32, output: String = "") {
            self.exitCode = exitCode
            self.output = output
        }
    }

    struct MacServiceProfile: Codable, Equatable, Sendable {
        var persona_home: String
        var path: String?
        var env: [String: String]?
    }

    enum Outcome: Equatable, Sendable {
        case alreadyMigrated(ServiceManager.Snapshot)
        case unsupportedBundle
        case hubOrManagerHost(personaHome: String)
        case multipleProfiles(personaHomes: [String])
        case migrated(personaHome: String, backupURL: URL, snapshot: ServiceManager.Snapshot)
        case requiresApproval(personaHome: String, backupURL: URL, snapshot: ServiceManager.Snapshot)
        case rolledBack(reason: String, backupURL: URL, rollbackError: String?)
    }

    private struct LegacyPlistInfo {
        let url: URL
        let filename: String
        let label: String
        let isNode: Bool
        let isLink: Bool
        let active: Bool
        let personaHome: String?
        let path: String?
        let customEnv: [String: String]
    }

    private struct BinaryBackup {
        enum Kind {
            case regularFile
            case symlink(target: String)
        }

        let name: String
        let kind: Kind
        let backupFile: URL?
    }

    private static var previousHomeKey: String { LegacyNames.product.uppercased() + "_HOME" }
    private static var legacyNodeFilename: String { "com.\(LegacyNames.product).node.plist" }
    private static var legacyNodeExtraPrefix: String { "com.\(LegacyNames.product).node." }
    static let defaultVerifyStartupTimeout: TimeInterval = 20

    private static let linkPlistFilename = "com.persona.link.plist"
    private static let nodePlistFilename = "com.persona.node.plist"
    private static let helperBinaryNames = ["persona-node", "persona-link"]
    private static let helperBundleNames = ["Persona Screen.app", "Persona Input.app"]
    private static let migrationLock = NSLock()

    let home: URL
    let bundleURL: URL
    let environment: [String: String]
    let uid: uid_t
    let serviceManager: ServiceManager
    let runCommand: @Sendable (String, [String]) -> CommandResult
    let isOfficialSignedOverride: (@Sendable (URL) -> Bool)?
    let verifyStartupOverride: (@Sendable (URL) -> Bool)?
    let now: @Sendable () -> Date
    let rollbackBootstrapRetryDelay: TimeInterval
    let verifyStartupTimeout: TimeInterval
    let verifyStartupPollInterval: TimeInterval

    init(
        home: URL = FileManager.default.homeDirectoryForCurrentUser,
        bundleURL: URL = Bundle.main.bundleURL,
        environment: [String: String] = ProcessInfo.processInfo.environment,
        uid: uid_t = Darwin.getuid(),
        serviceManager: ServiceManager? = nil,
        runCommand: (@Sendable (String, [String]) -> CommandResult)? = nil,
        isOfficialSigned: (@Sendable (URL) -> Bool)? = nil,
        verifyStartup: (@Sendable (URL) -> Bool)? = nil,
        now: @escaping @Sendable () -> Date = { Date() },
        rollbackBootstrapRetryDelay: TimeInterval = 0.3,
        verifyStartupTimeout: TimeInterval = LegacyMigration.defaultVerifyStartupTimeout,
        verifyStartupPollInterval: TimeInterval = 0.2
    ) {
        self.home = home
        self.bundleURL = bundleURL
        self.environment = environment
        self.uid = uid
        let commandRunner: @Sendable (String, [String]) -> CommandResult = runCommand ?? { Self.defaultRunCommand($0, $1) }
        self.runCommand = commandRunner
        self.serviceManager = serviceManager ?? ServiceManager(bundleURL: bundleURL)
        self.isOfficialSignedOverride = isOfficialSigned
        self.verifyStartupOverride = verifyStartup
        self.now = now
        self.rollbackBootstrapRetryDelay = rollbackBootstrapRetryDelay
        self.verifyStartupTimeout = verifyStartupTimeout
        self.verifyStartupPollInterval = verifyStartupPollInterval
    }

    private func isHelperOfficialSigned(_ helperURL: URL) -> Bool {
        if let override = isOfficialSignedOverride {
            return override(helperURL)
        }
        return Self.defaultIsOfficialSigned(helperURL, runCommand: runCommand)
    }

    private func checkStartupReady(
        personaHome: URL,
        excludingLinkPID: Int32? = nil,
        excludingNodePID: Int32? = nil
    ) -> Bool {
        if let override = verifyStartupOverride {
            return override(personaHome)
        }
        return Self.defaultVerifyStartup(
            personaHome: personaHome,
            excludingLinkPID: excludingLinkPID,
            excludingNodePID: excludingNodePID,
            timeout: verifyStartupTimeout,
            pollInterval: verifyStartupPollInterval
        )
    }

    private var launchAgentsDir: URL {
        home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
    }

    private var bundledNodeURL: URL {
        bundleURL.appendingPathComponent("Contents/Helpers/persona-node")
    }

    private var bundledLinkURL: URL {
        bundleURL.appendingPathComponent("Contents/Helpers/persona-link")
    }

    private var bundledHelpersDir: URL {
        bundleURL.appendingPathComponent("Contents/Helpers", isDirectory: true)
    }

    func hasLegacyPlists() -> Bool {
        let fm = FileManager.default
        guard let files = try? fm.contentsOfDirectory(
            at: launchAgentsDir,
            includingPropertiesForKeys: nil,
            options: [.skipsHiddenFiles]
        ) else {
            return false
        }
        return files.contains { url in
            let name = url.lastPathComponent
            guard name.hasSuffix(".plist") else { return false }
            return name == Self.nodePlistFilename ||
                name == Self.legacyNodeFilename ||
                name == Self.linkPlistFilename ||
                name.hasPrefix("com.persona.node.") ||
                name.hasPrefix(Self.legacyNodeExtraPrefix)
        }
    }

    func hostsHubOrManager(personaHome: URL) -> Bool {
        let fm = FileManager.default
        if fm.fileExists(atPath: personaHome.appendingPathComponent("hub.json").path) {
            return true
        }
        let managersDir = personaHome.appendingPathComponent("managers", isDirectory: true)
        guard let children = try? fm.contentsOfDirectory(
            at: managersDir,
            includingPropertiesForKeys: nil,
            options: [.skipsHiddenFiles]
        ) else {
            return false
        }
        return children.contains { dir in
            fm.fileExists(atPath: dir.appendingPathComponent("manager.json").path)
        }
    }

    static func bundleHasConfiguredUpdater(bundleURL: URL) -> Bool {
        let infoURL = bundleURL.appendingPathComponent("Contents/Info.plist")
        guard let data = try? Data(contentsOf: infoURL),
              let dict = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any] else {
            return false
        }
        return AppUpdater.isConfigurationValid(infoDictionary: dict)
    }

    /// Serializes migrations process-wide so launch auto-migration and menu actions never race on global
    /// `SMAppService` registrations, backup copies, or rollback state.
    func migrate(preferredPersonaHome: String? = nil) -> Outcome {
        Self.migrationLock.lock()
        defer { Self.migrationLock.unlock() }
        return performMigrate(preferredPersonaHome: preferredPersonaHome)
    }

    private func performMigrate(preferredPersonaHome: String? = nil) -> Outcome {
        let fm = FileManager.default
        guard serviceManager.supportsBundledAgents,
              Self.bundleHasConfiguredUpdater(bundleURL: bundleURL),
              fm.isExecutableFile(atPath: bundledNodeURL.path),
              fm.isExecutableFile(atPath: bundledLinkURL.path) else {
            return .unsupportedBundle
        }

        let legacyPlists = discoverLegacyPlists()
        let currentSnapshot = serviceManager.snapshot()
        if legacyPlists.isEmpty && currentSnapshot.anyRegistered {
            return .alreadyMigrated(currentSnapshot)
        }

        let preferredNormalized = preferredPersonaHome.flatMap { Self.normalizePersonaHome($0, home: home) }
        let conflictCheck = resolveTargetPersonaHome(
            from: legacyPlists,
            preferredPersonaHome: preferredNormalized
        )
        let targetHomePath: String
        switch conflictCheck {
        case .conflict(let homes):
            return .multipleProfiles(personaHomes: homes)
        case .resolved(let resolvedPath):
            targetHomePath = resolvedPath
        }

        let targetHomeURL = URL(fileURLWithPath: targetHomePath, isDirectory: true)
        if hostsHubOrManager(personaHome: targetHomeURL) {
            return .hubOrManagerHost(personaHome: targetHomePath)
        }

        let plistsToRetire = selectPlistsToRetire(
            from: legacyPlists,
            targetPersonaHome: targetHomePath
        )

        let backupDir: URL
        do {
            backupDir = try makeBackupDirectory(under: targetHomeURL)
        } catch {
            return .rolledBack(
                reason: "could not create migration backup directory: \(error.localizedDescription)",
                backupURL: targetHomeURL.appendingPathComponent("migration-backup", isDirectory: true),
                rollbackError: nil
            )
        }

        let profileURL = LinkStatePaths.macServiceProfileURL(home: home, environment: environment)
        let existingProfileData = try? Data(contentsOf: profileURL)
        let existingProfile = existingProfileData.flatMap { try? JSONDecoder().decode(MacServiceProfile.self, from: $0) }

        var retiredBackups: [(info: LegacyPlistInfo, backupPath: URL)] = []
        var binBackups: [BinaryBackup] = []
        var removedHelperBundles: [String] = []
        var wroteProfile = false

        func performRollback(reason: String) -> Outcome {
            let errText = rollback(
                targetHomeURL: targetHomeURL,
                backupDir: backupDir,
                profileURL: profileURL,
                hadExistingProfile: existingProfileData != nil,
                retiredBackups: retiredBackups,
                binBackups: binBackups,
                removedHelperBundles: removedHelperBundles
            )
            return .rolledBack(reason: reason, backupURL: backupDir, rollbackError: errText)
        }

        do {
            if let existingProfileData {
                try existingProfileData.write(to: backupDir.appendingPathComponent("mac-service.json"), options: [.atomic])
            }

            let launchBackupDir = backupDir.appendingPathComponent("LaunchAgents", isDirectory: true)
            if !plistsToRetire.isEmpty {
                try fm.createDirectory(at: launchBackupDir, withIntermediateDirectories: true)
                for info in plistsToRetire {
                    let dst = launchBackupDir.appendingPathComponent(info.filename)
                    try fm.copyItem(at: info.url, to: dst)
                    retiredBackups.append((info: info, backupPath: dst))
                }
            }

            let binDir = targetHomeURL.appendingPathComponent("bin", isDirectory: true)
            let binBackupDir = backupDir.appendingPathComponent("bin", isDirectory: true)
            try fm.createDirectory(at: binBackupDir, withIntermediateDirectories: true)
            for name in Self.helperBinaryNames {
                let candidate = binDir.appendingPathComponent(name)
                if let backup = try backUpBinary(at: candidate, name: name, into: binBackupDir) {
                    binBackups.append(backup)
                }
            }

            for bundleName in Self.helperBundleNames {
                let bundledHelper = bundledHelpersDir.appendingPathComponent(bundleName)
                guard isHelperOfficialSigned(bundledHelper) else { continue }
                let legacyCopy = binDir.appendingPathComponent(bundleName)
                if fm.fileExists(atPath: legacyCopy.path) {
                    try backUpDirectory(at: legacyCopy, to: binBackupDir.appendingPathComponent(bundleName))
                    removedHelperBundles.append(bundleName)
                }
                let sourceSidecar = binDir.appendingPathComponent("\(bundleName).source")
                if fm.fileExists(atPath: sourceSidecar.path) {
                    try backUpFile(at: sourceSidecar, to: binBackupDir.appendingPathComponent("\(bundleName).source"))
                    removedHelperBundles.append("\(bundleName).source")
                }
            }

            let mergedProfile = buildMacServiceProfile(
                targetPersonaHome: targetHomePath,
                plists: plistsToRetire,
                existing: existingProfile
            )
            try writeMacServiceProfile(mergedProfile, to: profileURL)
            wroteProfile = true

            let oldLinkPID = Self.readLiveLinkPID(personaHome: targetHomeURL)
            let oldNodePID = Self.pingNodeSocketInfo(at: targetHomeURL.appendingPathComponent("node.sock").path).pid

            for entry in retiredBackups {
                _ = runCommand("/bin/launchctl", ["bootout", "gui/\(uid)/\(entry.info.label)"])
                try fm.removeItem(at: entry.info.url)
            }

            cleanStaleUpdaterFiles(in: binDir)

            try Self.ensureHelperSymlink(binaryName: "persona-node", personaHome: targetHomeURL, bundleURL: bundleURL)
            try Self.ensureHelperSymlink(binaryName: "persona-link", personaHome: targetHomeURL, bundleURL: bundleURL)

            for item in removedHelperBundles {
                try? fm.removeItem(at: binDir.appendingPathComponent(item))
            }

            let snapshot = try serviceManager.registerAll(includeNode: true)
            if snapshot.requiresApproval {
                return .requiresApproval(
                    personaHome: targetHomePath,
                    backupURL: backupDir,
                    snapshot: snapshot
                )
            }

            if !checkStartupReady(
                personaHome: targetHomeURL,
                excludingLinkPID: oldLinkPID,
                excludingNodePID: oldNodePID
            ) {
                return performRollback(reason: "new SMAppService agents did not become ready")
            }

            return .migrated(
                personaHome: targetHomePath,
                backupURL: backupDir,
                snapshot: snapshot
            )
        } catch {
            if wroteProfile || !retiredBackups.isEmpty || !binBackups.isEmpty || !removedHelperBundles.isEmpty {
                return performRollback(reason: error.localizedDescription)
            }
            return .rolledBack(reason: error.localizedDescription, backupURL: backupDir, rollbackError: nil)
        }
    }

    // MARK: - Discovery & Guards

    private func discoverLegacyPlists() -> [LegacyPlistInfo] {
        let fm = FileManager.default
        guard let files = try? fm.contentsOfDirectory(
            at: launchAgentsDir,
            includingPropertiesForKeys: nil,
            options: [.skipsHiddenFiles]
        ) else {
            return []
        }

        let sortedFiles = files.sorted { $0.lastPathComponent < $1.lastPathComponent }
        var out: [LegacyPlistInfo] = []
        for url in sortedFiles {
            let name = url.lastPathComponent
            let isNode = name == Self.nodePlistFilename ||
                name == Self.legacyNodeFilename ||
                name.hasPrefix("com.persona.node.") ||
                name.hasPrefix(Self.legacyNodeExtraPrefix)
            let isLink = name == Self.linkPlistFilename
            guard isNode || isLink else { continue }
            guard let parsed = parsePlist(at: url, isNode: isNode, isLink: isLink) else { continue }
            out.append(parsed)
        }
        return out
    }

    private func parsePlist(at url: URL, isNode: Bool, isLink: Bool) -> LegacyPlistInfo? {
        guard let data = try? Data(contentsOf: url),
              let dict = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any] else {
            return nil
        }
        let fallbackLabel = url.deletingPathExtension().lastPathComponent
        let label = (dict["Label"] as? String).flatMap { $0.isEmpty ? nil : $0 } ?? fallbackLabel
        let envVars = dict["EnvironmentVariables"] as? [String: String] ?? [:]
        let rawHome = envVars["PERSONA_HOME"] ?? envVars[Self.previousHomeKey]
        let normalizedHome = rawHome.flatMap { Self.normalizePersonaHome($0, home: home) }
        let cleanedPath = envVars["PATH"].flatMap { Self.sanitizePATH($0) }
        let customEnv = Self.sanitizeCustomEnv(envVars)
        let active = runCommand("/bin/launchctl", ["print", "gui/\(uid)/\(label)"]).exitCode == 0
        return LegacyPlistInfo(
            url: url,
            filename: url.lastPathComponent,
            label: label,
            isNode: isNode,
            isLink: isLink,
            active: active,
            personaHome: normalizedHome,
            path: cleanedPath,
            customEnv: customEnv
        )
    }

    private enum TargetResolution {
        case resolved(String)
        case conflict([String])
    }

    private func resolveTargetPersonaHome(
        from plists: [LegacyPlistInfo],
        preferredPersonaHome: String?
    ) -> TargetResolution {
        if let preferredPersonaHome {
            return .resolved(preferredPersonaHome)
        }

        let nodePlists = plists.filter(\.isNode)
        let activeNodeHomes = Set(nodePlists.filter(\.active).compactMap(\.personaHome))
        if activeNodeHomes.count > 1 {
            return .conflict(activeNodeHomes.sorted())
        }
        let allNodeHomes = Set(nodePlists.compactMap(\.personaHome))
        if activeNodeHomes.isEmpty && allNodeHomes.count > 1 {
            return .conflict(allNodeHomes.sorted())
        }

        if let selectedNodeHome = activeNodeHomes.first ?? allNodeHomes.first {
            let linkHomes = Set(plists.filter { $0.isLink }.compactMap(\.personaHome))
            if let mismatchedLinkHome = linkHomes.first(where: { $0 != selectedNodeHome }) {
                return .conflict([selectedNodeHome, mismatchedLinkHome].sorted())
            }
            return .resolved(selectedNodeHome)
        }
        if let linkHome = plists.first(where: { $0.isLink && $0.personaHome != nil })?.personaHome {
            return .resolved(linkHome)
        }

        let fallbackEnv = LinkStatePaths.serviceEnvironment(home: home, environment: environment)
        let fallbackRoot = LinkStatePaths.root(home: home, environment: fallbackEnv).path
        return .resolved(Self.cleanPOSIX(fallbackRoot))
    }

    private func selectPlistsToRetire(
        from plists: [LegacyPlistInfo],
        targetPersonaHome: String
    ) -> [LegacyPlistInfo] {
        plists.filter { $0.personaHome == nil || $0.personaHome == targetPersonaHome }
    }

    // MARK: - Profile Serialization & Atomic Writes

    private func buildMacServiceProfile(
        targetPersonaHome: String,
        plists: [LegacyPlistInfo],
        existing: MacServiceProfile?
    ) -> MacServiceProfile {
        var pathCandidates: [String] = []
        // Prefer node plists before link plists, then any previously configured mac-service.json path.
        for plist in plists.sorted(by: { ($0.isNode ? 0 : 1) < ($1.isNode ? 0 : 1) }) {
            if let p = plist.path {
                pathCandidates.append(p)
            }
        }
        if let existingPath = existing?.path, let sanitized = Self.sanitizePATH(existingPath) {
            pathCandidates.append(sanitized)
        }
        let mergedPath = Self.mergePATH(pathCandidates)

        var mergedEnv: [String: String] = [:]
        if let existingEnv = existing?.env {
            for (k, v) in Self.sanitizeCustomEnv(existingEnv) {
                mergedEnv[k] = v
            }
        }
        for plist in plists.sorted(by: { ($0.isLink ? 0 : 1) < ($1.isLink ? 0 : 1) }) {
            for (k, v) in plist.customEnv {
                mergedEnv[k] = v
            }
        }

        return MacServiceProfile(
            persona_home: targetPersonaHome,
            path: mergedPath,
            env: mergedEnv.isEmpty ? nil : mergedEnv
        )
    }

    private func writeMacServiceProfile(_ profile: MacServiceProfile, to url: URL) throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        var data = try encoder.encode(profile)
        data.append(0x0a)
        try writeAtomic0600(data, to: url)
    }

    private func writeAtomic0600(_ data: Data, to url: URL) throws {
        let fm = FileManager.default
        let dir = url.deletingLastPathComponent()
        try fm.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])

        let tmpURL = dir.appendingPathComponent(".\(url.lastPathComponent).tmp-\(UUID().uuidString)")
        let fd = Darwin.open(tmpURL.path, O_CREAT | O_EXCL | O_WRONLY, mode_t(0o600))
        if fd < 0 {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        var closed = false
        defer {
            if !closed { Darwin.close(fd) }
        }
        try data.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            var sent = 0
            while sent < raw.count {
                let n = Darwin.write(fd, base.advanced(by: sent), raw.count - sent)
                if n < 0 {
                    if errno == EINTR { continue }
                    let err = Int(errno)
                    _ = Darwin.unlink(tmpURL.path)
                    throw NSError(domain: NSPOSIXErrorDomain, code: err)
                }
                sent += n
            }
        }
        _ = Darwin.fchmod(fd, mode_t(0o600))
        _ = Darwin.fsync(fd)
        if Darwin.close(fd) != 0 {
            let err = Int(errno)
            closed = true
            _ = Darwin.unlink(tmpURL.path)
            throw NSError(domain: NSPOSIXErrorDomain, code: err)
        }
        closed = true
        if Darwin.rename(tmpURL.path, url.path) != 0 {
            let err = Int(errno)
            _ = Darwin.unlink(tmpURL.path)
            throw NSError(domain: NSPOSIXErrorDomain, code: err)
        }
    }

    // MARK: - Backup, Cleanup, Symlinks & Rollback

    private func makeBackupDirectory(under targetHome: URL) throws -> URL {
        let fm = FileManager.default
        let root = targetHome.appendingPathComponent("migration-backup", isDirectory: true)
        try fm.createDirectory(at: root, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])

        let formatter = DateFormatter()
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        formatter.dateFormat = "yyyyMMdd-HHmmss"
        let baseStamp = formatter.string(from: now())

        var candidate = root.appendingPathComponent(baseStamp, isDirectory: true)
        var suffix = 1
        while fm.fileExists(atPath: candidate.path) {
            suffix += 1
            candidate = root.appendingPathComponent("\(baseStamp)-\(suffix)", isDirectory: true)
        }
        try fm.createDirectory(at: candidate, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        return candidate
    }

    private func backUpBinary(at url: URL, name: String, into backupDir: URL) throws -> BinaryBackup? {
        var st = stat()
        guard Darwin.lstat(url.path, &st) == 0 else {
            return nil
        }
        let isSymlink = (st.st_mode & S_IFMT) == S_IFLNK
        if isSymlink {
            let target = try FileManager.default.destinationOfSymbolicLink(atPath: url.path)
            let meta = backupDir.appendingPathComponent("\(name).symlink")
            try Data((target + "\n").utf8).write(to: meta, options: [.atomic])
            return BinaryBackup(name: name, kind: .symlink(target: target), backupFile: meta)
        }
        let dst = backupDir.appendingPathComponent(name)
        try backUpFile(at: url, to: dst)
        return BinaryBackup(name: name, kind: .regularFile, backupFile: dst)
    }

    private func backUpFile(at src: URL, to dst: URL) throws {
        let fm = FileManager.default
        if fm.fileExists(atPath: dst.path) {
            try fm.removeItem(at: dst)
        }
        try fm.copyItem(at: src, to: dst)
    }

    private func backUpDirectory(at src: URL, to dst: URL) throws {
        let fm = FileManager.default
        if fm.fileExists(atPath: dst.path) {
            try fm.removeItem(at: dst)
        }
        try fm.copyItem(at: src, to: dst)
    }

    private func cleanStaleUpdaterFiles(in binDir: URL) {
        let fm = FileManager.default
        guard let entries = try? fm.contentsOfDirectory(at: binDir, includingPropertiesForKeys: nil) else {
            return
        }
        for entry in entries {
            let name = entry.lastPathComponent
            if name.hasSuffix(".node-update-pending.json") ||
                name.contains(".node-update-backup-") ||
                name.hasPrefix(".node-update-stage-") ||
                name.hasPrefix(".node-update-marker-") ||
                name.hasPrefix(".node-update-probe-") {
                try? fm.removeItem(at: entry)
            }
        }
    }

    static func ensureHelperSymlink(binaryName: String, personaHome: URL, bundleURL: URL) throws {
        let fm = FileManager.default
        let binDir = personaHome.appendingPathComponent("bin", isDirectory: true)
        try fm.createDirectory(at: binDir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o755])
        let target = bundleURL.appendingPathComponent("Contents/Helpers/\(binaryName)").path
        let destination = binDir.appendingPathComponent(binaryName).path
        try atomicSymlink(to: target, at: destination)
    }

    private static func atomicSymlink(to target: String, at destination: String) throws {
        let fm = FileManager.default
        let dstURL = URL(fileURLWithPath: destination)
        let dir = dstURL.deletingLastPathComponent()
        let tmp = dir.appendingPathComponent(".\(dstURL.lastPathComponent).link-\(UUID().uuidString)")
        try fm.createSymbolicLink(atPath: tmp.path, withDestinationPath: target)
        if Darwin.rename(tmp.path, destination) != 0 {
            let err = Int(errno)
            try? fm.removeItem(at: tmp)
            throw NSError(domain: NSPOSIXErrorDomain, code: err)
        }
    }

    private func rollback(
        targetHomeURL: URL,
        backupDir: URL,
        profileURL: URL,
        hadExistingProfile: Bool,
        retiredBackups: [(info: LegacyPlistInfo, backupPath: URL)],
        binBackups: [BinaryBackup],
        removedHelperBundles: [String]
    ) -> String? {
        let fm = FileManager.default
        var errorsList: [String] = []

        do {
            try serviceManager.unregisterAll(includeNode: true)
        } catch {
            errorsList.append("unregister SMAppService: \(error.localizedDescription)")
        }

        let backedProfile = backupDir.appendingPathComponent("mac-service.json")
        if hadExistingProfile, fm.fileExists(atPath: backedProfile.path) {
            do {
                let backedData = try Data(contentsOf: backedProfile)
                try writeAtomic0600(backedData, to: profileURL)
            } catch {
                errorsList.append("restore mac-service.json: \(error.localizedDescription)")
            }
        } else if !hadExistingProfile, fm.fileExists(atPath: profileURL.path) {
            do {
                try fm.removeItem(at: profileURL)
            } catch {
                errorsList.append("remove mac-service.json: \(error.localizedDescription)")
            }
        }

        let binDir = targetHomeURL.appendingPathComponent("bin", isDirectory: true)
        let backupByName = Dictionary(uniqueKeysWithValues: binBackups.map { ($0.name, $0) })
        for name in Self.helperBinaryNames {
            let dst = binDir.appendingPathComponent(name)
            if let backed = backupByName[name] {
                do {
                    switch backed.kind {
                    case .symlink(let target):
                        try Self.atomicSymlink(to: target, at: dst.path)
                    case .regularFile:
                        if let src = backed.backupFile {
                            let tmp = binDir.appendingPathComponent(".\(name).restore-\(UUID().uuidString)")
                            try fm.copyItem(at: src, to: tmp)
                            _ = Darwin.chmod(tmp.path, mode_t(0o755))
                            if Darwin.rename(tmp.path, dst.path) != 0 {
                                let err = Int(errno)
                                try? fm.removeItem(at: tmp)
                                throw NSError(domain: NSPOSIXErrorDomain, code: err)
                            }
                        }
                    }
                } catch {
                    errorsList.append("restore \(name): \(error.localizedDescription)")
                }
            } else {
                var st = stat()
                if Darwin.lstat(dst.path, &st) == 0 && (st.st_mode & S_IFMT) == S_IFLNK {
                    try? fm.removeItem(at: dst)
                }
            }
        }

        let binBackupDir = backupDir.appendingPathComponent("bin", isDirectory: true)
        for item in removedHelperBundles {
            let src = binBackupDir.appendingPathComponent(item)
            let dst = binDir.appendingPathComponent(item)
            if fm.fileExists(atPath: src.path), !fm.fileExists(atPath: dst.path) {
                do {
                    try fm.copyItem(at: src, to: dst)
                } catch {
                    errorsList.append("restore \(item): \(error.localizedDescription)")
                }
            }
        }

        for entry in retiredBackups {
            do {
                try fm.createDirectory(at: launchAgentsDir, withIntermediateDirectories: true)
                if fm.fileExists(atPath: entry.info.url.path) {
                    try fm.removeItem(at: entry.info.url)
                }
                try fm.copyItem(at: entry.backupPath, to: entry.info.url)
                if entry.info.active {
                    var lastResult = CommandResult(exitCode: 0)
                    for attempt in 1...5 {
                        lastResult = runCommand("/bin/launchctl", ["bootstrap", "gui/\(uid)", entry.info.url.path])
                        if lastResult.exitCode == 0 {
                            break
                        }
                        if attempt < 5 && rollbackBootstrapRetryDelay > 0 {
                            Thread.sleep(forTimeInterval: rollbackBootstrapRetryDelay)
                        }
                    }
                    if lastResult.exitCode != 0 {
                        errorsList.append("launchctl bootstrap \(entry.info.filename): \(lastResult.output)")
                    }
                }
            } catch {
                errorsList.append("restore \(entry.info.filename): \(error.localizedDescription)")
            }
        }

        return errorsList.isEmpty ? nil : errorsList.joined(separator: "; ")
    }

    // MARK: - Defaults & Sanitizers

    private static func defaultRunCommand(_ executable: String, _ arguments: [String]) -> CommandResult {
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: executable)
        proc.arguments = arguments
        let out = Pipe()
        proc.standardOutput = out
        proc.standardError = out
        do {
            try proc.run()
        } catch {
            return CommandResult(exitCode: 127, output: error.localizedDescription)
        }
        let data = out.fileHandleForReading.readDataToEndOfFile()
        proc.waitUntilExit()
        let text = (String(data: data, encoding: .utf8) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return CommandResult(exitCode: proc.terminationStatus, output: text)
    }

    private static func defaultIsOfficialSigned(
        _ helperURL: URL,
        runCommand: @Sendable (String, [String]) -> CommandResult
    ) -> Bool {
        let req = runCommand("/usr/bin/codesign", ["-d", "-r-", helperURL.path])
        guard req.exitCode == 0 else { return false }
        let text = req.output
        guard text.contains("designated => identifier "),
              text.contains("certificate"),
              !text.contains("cdhash") else {
            return false
        }
        return runCommand("/usr/bin/codesign", ["--verify", "--strict", helperURL.path]).exitCode == 0
    }

    static func readLiveLinkPID(personaHome: URL) -> Int32? {
        let statusURL = personaHome.appendingPathComponent("link.status.json")
        guard let data = try? Data(contentsOf: statusURL),
              let status = try? LinkModel.decoder.decode(LinkStatus.self, from: data),
              LinkModel.alive(status),
              let pid = status.pid,
              pid > 0 else {
            return nil
        }
        return Int32(pid)
    }

    static func defaultVerifyStartup(
        personaHome: URL,
        excludingLinkPID: Int32? = nil,
        excludingNodePID: Int32? = nil,
        timeout: TimeInterval = defaultVerifyStartupTimeout,
        pollInterval: TimeInterval = 0.2
    ) -> Bool {
        let nodeSockURL = personaHome.appendingPathComponent("node.sock")
        let deadline = Date().addingTimeInterval(max(0.05, timeout))
        while Date() < deadline {
            let liveLinkPID = readLiveLinkPID(personaHome: personaHome)
            let linkAlive: Bool
            if let liveLinkPID {
                linkAlive = excludingLinkPID.map { liveLinkPID != $0 } ?? true
            } else {
                linkAlive = false
            }

            let nodePing = pingNodeSocketInfo(at: nodeSockURL.path)
            let nodeReady: Bool
            if nodePing.ok {
                if let excludedNode = excludingNodePID {
                    nodeReady = nodePing.pid.map { $0 != excludedNode } ?? false
                } else {
                    nodeReady = true
                }
            } else {
                nodeReady = false
            }

            if linkAlive && nodeReady {
                return true
            }
            Thread.sleep(forTimeInterval: max(0.01, pollInterval))
        }
        return false
    }

    static func pingNodeSocketInfo(at socketPath: String) -> (ok: Bool, pid: Int32?) {
        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return (false, nil) }
        defer { Darwin.close(fd) }

        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path)
        let bytes = Array(socketPath.utf8)
        guard bytes.count < maxLen else { return (false, nil) }
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            raw.initializeMemory(as: UInt8.self, repeating: 0)
            for (idx, b) in bytes.enumerated() {
                raw[idx] = b
            }
        }
        var timeout = timeval(tv_sec: 1, tv_usec: 0)
        _ = withUnsafePointer(to: &timeout) { ptr in
            Darwin.setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, ptr, socklen_t(MemoryLayout<timeval>.size))
        }
        let connectResult = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                Darwin.connect(fd, sa, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connectResult == 0 else { return (false, nil) }
        let payload = Array("{\"kind\":\"ping\"}\n".utf8)
        let written = payload.withUnsafeBytes { raw in
            Darwin.write(fd, raw.baseAddress, raw.count)
        }
        guard written == payload.count else { return (false, nil) }
        var buffer = [UInt8](repeating: 0, count: 512)
        let readCount = Darwin.read(fd, &buffer, buffer.count)
        guard readCount > 0,
              let response = try? JSONSerialization.jsonObject(with: Data(buffer[..<readCount])) as? [String: Any],
              let ok = response["ok"] as? Bool else {
            return (false, nil)
        }
        let pidValue: Int32?
        if let rawPID = response["pid"] as? NSNumber {
            let candidate = rawPID.int32Value
            pidValue = candidate > 0 ? candidate : nil
        } else {
            pidValue = nil
        }
        return (ok, pidValue)
    }

    static func normalizePersonaHome(_ raw: String, home: URL) -> String? {
        guard !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              !hasControlChar(raw),
              !hasDotDotSegment(raw) else {
            return nil
        }
        let expanded: String
        if raw == "~" {
            expanded = home.path
        } else if raw.hasPrefix("~/") {
            expanded = home.path + "/" + raw.dropFirst(2)
        } else if raw.hasPrefix("/") {
            expanded = raw
        } else {
            return nil
        }
        let cleaned = cleanPOSIX(expanded)
        return cleaned == "/" ? nil : cleaned
    }

    static func sanitizePATH(_ raw: String) -> String? {
        guard !raw.isEmpty, !hasControlChar(raw) else { return nil }
        var seen = Set<String>()
        var out: [String] = []
        for entry in raw.split(separator: ":").map(String.init) {
            guard !entry.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  entry.hasPrefix("/"),
                  !hasDotDotSegment(entry),
                  !hasControlChar(entry) else {
                continue
            }
            let cleaned = cleanPOSIX(entry)
            if seen.insert(cleaned).inserted {
                out.append(cleaned)
            }
        }
        return out.isEmpty ? nil : out.joined(separator: ":")
    }

    private static func mergePATH(_ values: [String]) -> String? {
        guard !values.isEmpty else { return nil }
        return sanitizePATH(values.joined(separator: ":"))
    }

    static func sanitizeCustomEnv(_ raw: [String: String]) -> [String: String] {
        var out: [String: String] = [:]
        for (key, value) in raw {
            guard isValidPOSIXEnvKey(key),
                  !isDisallowedEnvKey(key),
                  !value.contains("\0"),
                  !value.contains("\r"),
                  !value.contains("\n") else {
                continue
            }
            out[key] = value
        }
        return out
    }

    private static func isValidPOSIXEnvKey(_ key: String) -> Bool {
        guard let first = key.unicodeScalars.first else { return false }
        let isStart: (UnicodeScalar) -> Bool = { s in
            (s.value >= 65 && s.value <= 90) || (s.value >= 97 && s.value <= 122) || s.value == 95
        }
        let isCont: (UnicodeScalar) -> Bool = { s in
            isStart(s) || (s.value >= 48 && s.value <= 57)
        }
        guard isStart(first) else { return false }
        return key.unicodeScalars.dropFirst().allSatisfy(isCont)
    }

    private static func isDisallowedEnvKey(_ key: String) -> Bool {
        if ["PATH", "HOME", "IFS", "PERSONA_HOME", previousHomeKey].contains(key) {
            return true
        }
        return key.hasPrefix("DYLD_") || key.hasPrefix("LD_")
    }

    private static func hasControlChar(_ s: String) -> Bool {
        s.unicodeScalars.contains { $0.value < 0x20 || $0.value == 0x7f }
    }

    private static func hasDotDotSegment(_ s: String) -> Bool {
        s.split(separator: "/", omittingEmptySubsequences: false).contains("..")
    }

    private static func cleanPOSIX(_ path: String) -> String {
        var parts: [Substring] = []
        for part in path.split(separator: "/") {
            if part == "." { continue }
            if part == ".." {
                if !parts.isEmpty { parts.removeLast() }
            } else {
                parts.append(part)
            }
        }
        return "/" + parts.joined(separator: "/")
    }
}
