import Darwin
import Foundation
import XCTest
@testable import PersonaLink

private final class MigrationMockController: AgentServiceControlling, @unchecked Sendable {
    private let lock = NSLock()
    var statuses: [BundledAgent: AgentRegistrationStatus] = [
        .connector: .notRegistered,
        .node: .notRegistered,
    ]
    var postRegisterStatuses: [BundledAgent: AgentRegistrationStatus] = [:]
    var registerError: Error?
    private(set) var registerCalls: [BundledAgent] = []
    private(set) var unregisterCalls: [BundledAgent] = []

    func status(for agent: BundledAgent) -> AgentRegistrationStatus {
        lock.lock()
        defer { lock.unlock() }
        return statuses[agent] ?? .notRegistered
    }

    func register(_ agent: BundledAgent) throws {
        lock.lock()
        defer { lock.unlock() }
        registerCalls.append(agent)
        if let err = registerError {
            throw err
        }
        statuses[agent] = postRegisterStatuses[agent] ?? .enabled
    }

    func unregister(_ agent: BundledAgent) throws {
        lock.lock()
        defer { lock.unlock() }
        unregisterCalls.append(agent)
        statuses[agent] = .notRegistered
    }

    func openSystemSettingsLoginItems() {}
}

private final class CommandRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private var entries: [[String]] = []

    func record(_ entry: [String]) {
        lock.lock()
        entries.append(entry)
        lock.unlock()
    }

    var all: [[String]] {
        lock.lock()
        defer { lock.unlock() }
        return entries
    }
}

private final class LockedTestValue<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: Value

    init(_ value: Value) {
        self.storage = value
    }

    func get() -> Value {
        lock.lock()
        defer { lock.unlock() }
        return storage
    }

    func set(_ value: Value) {
        lock.lock()
        storage = value
        lock.unlock()
    }
}

final class LegacyMigrationTests: XCTestCase {
    private var previousHomeKey: String { LegacyNames.product.uppercased() + "_HOME" }

    private func makeTempDir(_ label: String) throws -> URL {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("LegacyMigration-\(label)-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: dir) }
        return dir
    }

    private func makeBundle(
        in root: URL,
        withPlists: Bool = true,
        updaterInfo: [String: Any]? = [
            "SUFeedURL": "https://github.com/nwverse/persona/releases/latest/download/appcast.xml",
            "SUPublicEDKey": "dGVzdC1wdWJsaWMta2V5",
        ]
    ) throws -> URL {
        let fm = FileManager.default
        let app = root.appendingPathComponent("Persona Link.app", isDirectory: true)
        let helpers = app.appendingPathComponent("Contents/Helpers", isDirectory: true)
        let launchAgents = app.appendingPathComponent("Contents/Library/LaunchAgents", isDirectory: true)
        try fm.createDirectory(at: helpers, withIntermediateDirectories: true)
        if let updaterInfo {
            let infoData = try PropertyListSerialization.data(fromPropertyList: updaterInfo, format: .xml, options: 0)
            try infoData.write(to: app.appendingPathComponent("Contents/Info.plist"))
        }
        for name in ["persona-node", "persona-link"] {
            let helper = helpers.appendingPathComponent(name)
            try Data("#!/bin/sh\necho \(name)\n".utf8).write(to: helper)
            _ = Darwin.chmod(helper.path, mode_t(0o755))
        }
        if withPlists {
            try fm.createDirectory(at: launchAgents, withIntermediateDirectories: true)
            for agent in BundledAgent.allCases {
                try Data("<plist/>".utf8).write(to: launchAgents.appendingPathComponent(agent.plistName))
            }
        }
        return app
    }

    private func writePlist(in launchAgentsDir: URL, filename: String, label: String, env: [String: String]) throws -> URL {
        let fm = FileManager.default
        try fm.createDirectory(at: launchAgentsDir, withIntermediateDirectories: true)
        let dict: [String: Any] = [
            "Label": label,
            "ProgramArguments": ["/tmp/\(label)"],
            "EnvironmentVariables": env,
            "KeepAlive": true,
        ]
        let data = try PropertyListSerialization.data(fromPropertyList: dict, format: .xml, options: 0)
        let url = launchAgentsDir.appendingPathComponent(filename)
        try data.write(to: url)
        return url
    }

    func testMigratesEnvCleansUpdaterCreatesSymlinksAndBacksUpWith0600Profile() throws {
        let tmp = try makeTempDir("happy")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let customHome = tmp.appendingPathComponent("custom-persona", isDirectory: true)
        let fm = FileManager.default
        let launchAgentsDir = home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
        let binDir = customHome.appendingPathComponent("bin", isDirectory: true)
        try fm.createDirectory(at: binDir, withIntermediateDirectories: true)

        try Data("old-node".utf8).write(to: binDir.appendingPathComponent("persona-node"))
        try Data("old-link".utf8).write(to: binDir.appendingPathComponent("persona-link"))
        try Data("{}".utf8).write(to: binDir.appendingPathComponent("persona-node.node-update-pending.json"))
        try Data("old".utf8).write(to: binDir.appendingPathComponent("persona-node.node-update-backup-0123abcd456789ef"))
        try Data("{}".utf8).write(to: binDir.appendingPathComponent(".node-update-pending.json"))
        try fm.createDirectory(at: binDir.appendingPathComponent(".node-update-backup-1"), withIntermediateDirectories: true)
        try fm.createDirectory(at: binDir.appendingPathComponent(".node-update-stage-1"), withIntermediateDirectories: true)
        try Data("m".utf8).write(to: binDir.appendingPathComponent(".node-update-marker-1"))
        try Data("p".utf8).write(to: binDir.appendingPathComponent(".node-update-probe-1"))
        try Data("keep".utf8).write(to: binDir.appendingPathComponent("custom-helper"))
        try fm.createDirectory(at: binDir.appendingPathComponent("Persona Screen.app"), withIntermediateDirectories: true)
        try Data("stamp".utf8).write(to: binDir.appendingPathComponent("Persona Screen.app.source"))
        try fm.createDirectory(at: binDir.appendingPathComponent("Persona Input.app"), withIntermediateDirectories: true)
        try Data("stamp".utf8).write(to: binDir.appendingPathComponent("Persona Input.app.source"))

        let bundleURL = try makeBundle(in: tmp)
        _ = try writePlist(
            in: launchAgentsDir,
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: [
                "PERSONA_HOME": customHome.path,
                "PATH": "/opt/homebrew/bin:relative/entry:/usr/bin/../sbin:/usr/local/bin/:/opt/homebrew/bin",
                "CLAUDE_CONFIG_DIR": "/Users/example/.claude",
                "DYLD_INSERT_LIBRARIES": "/tmp/evil.dylib",
                "LD_PRELOAD": "/tmp/evil.so",
                "HOME": "/tmp/override",
                "IFS": "\t",
                "1BAD": "x",
            ]
        )
        _ = try writePlist(
            in: launchAgentsDir,
            filename: "com.\(LegacyNames.product).node.plist",
            label: "com.\(LegacyNames.product).node",
            env: [previousHomeKey: customHome.path]
        )
        _ = try writePlist(
            in: launchAgentsDir,
            filename: "com.persona.link.plist",
            label: "com.persona.link",
            env: ["PERSONA_HOME": customHome.path, "PERSONA_LANG": "en"]
        )

        let recorder = CommandRecorder()
        let controller = MigrationMockController()
        let fixedNow = Date(timeIntervalSince1970: 1_793_500_000)
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { exe, args in
                recorder.record([exe] + args)
                if exe == "/bin/launchctl" && args.first == "print" {
                    return LegacyMigration.CommandResult(exitCode: 0, output: "state = running")
                }
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in true },
            verifyStartup: { _ in true },
            now: { fixedNow }
        )

        let outcome = migration.migrate()
        guard case .migrated(let migratedHome, let backupURL, let snap) = outcome else {
            return XCTFail("expected .migrated, got \(outcome)")
        }
        XCTAssertEqual(migratedHome, customHome.path)
        XCTAssertTrue(snap.connector == .enabled && snap.node == .enabled)

        // Atomic 0600 mac-service.json with sanitized PATH & env.
        let profileURL = xdg.appendingPathComponent("persona/mac-service.json")
        let attrs = try fm.attributesOfItem(atPath: profileURL.path)
        XCTAssertEqual((attrs[.posixPermissions] as? NSNumber)?.intValue, 0o600)
        let decoded = try JSONDecoder().decode(LegacyMigration.MacServiceProfile.self, from: Data(contentsOf: profileURL))
        XCTAssertEqual(decoded.persona_home, customHome.path)
        XCTAssertEqual(decoded.path, "/opt/homebrew/bin:/usr/local/bin")
        XCTAssertEqual(decoded.env?["CLAUDE_CONFIG_DIR"], "/Users/example/.claude")
        XCTAssertEqual(decoded.env?["PERSONA_LANG"], "en")
        XCTAssertNil(decoded.env?["DYLD_INSERT_LIBRARIES"])
        XCTAssertNil(decoded.env?["LD_PRELOAD"])
        XCTAssertNil(decoded.env?["HOME"])
        XCTAssertNil(decoded.env?["IFS"])
        XCTAssertNil(decoded.env?["1BAD"])

        // Legacy plists removed + backed up.
        XCTAssertFalse(fm.fileExists(atPath: launchAgentsDir.appendingPathComponent("com.persona.node.plist").path))
        XCTAssertFalse(fm.fileExists(atPath: launchAgentsDir.appendingPathComponent("com.\(LegacyNames.product).node.plist").path))
        XCTAssertFalse(fm.fileExists(atPath: launchAgentsDir.appendingPathComponent("com.persona.link.plist").path))
        XCTAssertTrue(fm.fileExists(atPath: backupURL.appendingPathComponent("LaunchAgents/com.persona.node.plist").path))
        XCTAssertTrue(fm.fileExists(atPath: backupURL.appendingPathComponent("bin/persona-node").path))
        XCTAssertTrue(fm.fileExists(atPath: backupURL.appendingPathComponent("bin/persona-link").path))

        // Stale updater files cleaned; helper apps removed when OfficialSigned == true; unrelated tools preserved.
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent("persona-node.node-update-pending.json").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent("persona-node.node-update-backup-0123abcd456789ef").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent(".node-update-pending.json").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent(".node-update-backup-1").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent(".node-update-stage-1").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent(".node-update-marker-1").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent(".node-update-probe-1").path))
        XCTAssertTrue(fm.fileExists(atPath: binDir.appendingPathComponent("custom-helper").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent("Persona Screen.app").path))
        XCTAssertFalse(fm.fileExists(atPath: binDir.appendingPathComponent("Persona Input.app").path))

        // Thin symlinks created atomically pointing into Contents/Helpers.
        XCTAssertEqual(
            try fm.destinationOfSymbolicLink(atPath: binDir.appendingPathComponent("persona-node").path),
            bundleURL.appendingPathComponent("Contents/Helpers/persona-node").path
        )
        XCTAssertEqual(
            try fm.destinationOfSymbolicLink(atPath: binDir.appendingPathComponent("persona-link").path),
            bundleURL.appendingPathComponent("Contents/Helpers/persona-link").path
        )
        XCTAssertTrue(recorder.all.contains(["/bin/launchctl", "bootout", "gui/501/com.persona.node"]))
        XCTAssertTrue(recorder.all.contains(["/bin/launchctl", "bootout", "gui/501/com.persona.link"]))

        // Second run is idempotent.
        XCTAssertEqual(migration.migrate(), .alreadyMigrated(snap))
    }

    func testPreservesSignedHelperCopiesWhenAdHocBuild() throws {
        let tmp = try makeTempDir("adhoc")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let customHome = home.appendingPathComponent(".persona", isDirectory: true)
        let binDir = customHome.appendingPathComponent("bin", isDirectory: true)
        let fm = FileManager.default
        try fm.createDirectory(at: binDir.appendingPathComponent("Persona Screen.app"), withIntermediateDirectories: true)
        try fm.createDirectory(at: binDir.appendingPathComponent("Persona Input.app"), withIntermediateDirectories: true)

        let bundleURL = try makeBundle(in: tmp)
        _ = try writePlist(in: home.appendingPathComponent("Library/LaunchAgents"), filename: "com.persona.node.plist", label: "com.persona.node", env: [:])

        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": tmp.appendingPathComponent("xdg").path],
            uid: 501,
            serviceManager: ServiceManager(controller: MigrationMockController(), bundleURL: bundleURL),
            runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in true }
        )
        guard case .migrated = migration.migrate() else {
            return XCTFail("expected .migrated")
        }
        XCTAssertTrue(fm.fileExists(atPath: binDir.appendingPathComponent("Persona Screen.app").path))
        XCTAssertTrue(fm.fileExists(atPath: binDir.appendingPathComponent("Persona Input.app").path))
    }

    func testHubAndManagerHostGuardsRefuseMigration() throws {
        for marker in ["hub.json", "managers/m-abcdef/manager.json"] {
            let tmp = try makeTempDir("hostguard")
            let home = tmp.appendingPathComponent("home", isDirectory: true)
            let stateDir = home.appendingPathComponent(".persona", isDirectory: true)
            let markerURL = stateDir.appendingPathComponent(marker)
            try FileManager.default.createDirectory(at: markerURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            try Data("{}".utf8).write(to: markerURL)

            let plist = try writePlist(in: home.appendingPathComponent("Library/LaunchAgents"), filename: "com.persona.node.plist", label: "com.persona.node", env: [:])
            let bundleURL = try makeBundle(in: tmp)
            let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
            let controller = MigrationMockController()
            let migration = LegacyMigration(
                home: home,
                bundleURL: bundleURL,
                environment: ["XDG_CONFIG_HOME": xdg.path],
                uid: 501,
                serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
                runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
                isOfficialSigned: { _ in true },
                verifyStartup: { _ in true }
            )
            XCTAssertEqual(migration.migrate(), .hubOrManagerHost(personaHome: stateDir.path))
            XCTAssertTrue(FileManager.default.fileExists(atPath: plist.path))
            XCTAssertFalse(controller.statuses.values.contains { $0.isRegistered })
            XCTAssertFalse(FileManager.default.fileExists(atPath: xdg.appendingPathComponent("persona/mac-service.json").path))
        }
    }

    func testMultiProfileGuardRefusesAndPreferredSelectionMigratesOnlyTarget() throws {
        let tmp = try makeTempDir("multiprofile")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let launchAgents = home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
        let profileA = tmp.appendingPathComponent("profile-a", isDirectory: true)
        let profileB = tmp.appendingPathComponent("profile-b", isDirectory: true)
        let plistA = try writePlist(in: launchAgents, filename: "com.persona.node.plist", label: "com.persona.node", env: ["PERSONA_HOME": profileA.path])
        let plistB = try writePlist(in: launchAgents, filename: "com.persona.node.alt.plist", label: "com.persona.node.alt", env: ["PERSONA_HOME": profileB.path])
        let bundleURL = try makeBundle(in: tmp)
        let controller = MigrationMockController()
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": tmp.appendingPathComponent("xdg").path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in true }
        )

        XCTAssertEqual(migration.migrate(), .multipleProfiles(personaHomes: [profileA.path, profileB.path].sorted()))
        XCTAssertTrue(FileManager.default.fileExists(atPath: plistA.path))
        XCTAssertTrue(FileManager.default.fileExists(atPath: plistB.path))

        guard case .migrated(let chosen, _, _) = migration.migrate(preferredPersonaHome: profileA.path) else {
            return XCTFail("expected selected profile migration to succeed")
        }
        XCTAssertEqual(chosen, profileA.path)
        XCTAssertFalse(FileManager.default.fileExists(atPath: plistA.path))
        XCTAssertTrue(FileManager.default.fileExists(atPath: plistB.path), "secondary profile plist must remain untouched")
    }

    func testRequiresApprovalStaysRegisteredWithoutRollback() throws {
        let tmp = try makeTempDir("approval")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let bundleURL = try makeBundle(in: tmp)
        let controller = MigrationMockController()
        controller.postRegisterStatuses[.connector] = .requiresApproval
        controller.postRegisterStatuses[.node] = .requiresApproval
        _ = try writePlist(in: home.appendingPathComponent("Library/LaunchAgents"), filename: "com.persona.link.plist", label: "com.persona.link", env: [:])

        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in XCTFail("startup verification should wait until approval"); return false }
        )
        guard case .requiresApproval(_, _, let snap) = migration.migrate() else {
            return XCTFail("expected .requiresApproval")
        }
        XCTAssertTrue(snap.requiresApproval)
        XCTAssertTrue(controller.unregisterCalls.isEmpty)
        XCTAssertTrue(FileManager.default.fileExists(atPath: xdg.appendingPathComponent("persona/mac-service.json").path))
    }

    func testRollbackOnStartupFailureRestoresLegacyPlistsBinariesAndProfile() throws {
        let tmp = try makeTempDir("rollback")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let stateDir = home.appendingPathComponent(".persona", isDirectory: true)
        let binDir = stateDir.appendingPathComponent("bin", isDirectory: true)
        let fm = FileManager.default
        try fm.createDirectory(at: binDir, withIntermediateDirectories: true)
        try Data("original-node".utf8).write(to: binDir.appendingPathComponent("persona-node"))
        try fm.createSymbolicLink(atPath: binDir.appendingPathComponent("persona-link").path, withDestinationPath: "/opt/custom/persona-link")

        let priorProfileURL = xdg.appendingPathComponent("persona/mac-service.json")
        try fm.createDirectory(at: priorProfileURL.deletingLastPathComponent(), withIntermediateDirectories: true)
        let priorProfileData = Data("{\"persona_home\":\"\(stateDir.path)\",\"env\":{\"KEEP\":\"1\"}}\n".utf8)
        try priorProfileData.write(to: priorProfileURL)

        let plistURL = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents"),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": stateDir.path]
        )
        let originalPlistData = try Data(contentsOf: plistURL)

        let recorder = CommandRecorder()
        let controller = MigrationMockController()
        let bundleURL = try makeBundle(in: tmp)
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { exe, args in
                recorder.record([exe] + args)
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in false }
        )

        guard case .rolledBack(_, _, let rollbackError) = migration.migrate() else {
            return XCTFail("expected .rolledBack on startup failure")
        }
        XCTAssertNil(rollbackError)
        XCTAssertEqual(controller.statuses[.connector], .notRegistered)
        XCTAssertEqual(controller.statuses[.node], .notRegistered)
        XCTAssertEqual(try Data(contentsOf: plistURL), originalPlistData)
        XCTAssertEqual(try Data(contentsOf: priorProfileURL), priorProfileData)
        XCTAssertEqual(try Data(contentsOf: binDir.appendingPathComponent("persona-node")), Data("original-node".utf8))
        XCTAssertEqual(try fm.destinationOfSymbolicLink(atPath: binDir.appendingPathComponent("persona-link").path), "/opt/custom/persona-link")
        XCTAssertTrue(recorder.all.contains {
            $0.prefix(3) == ["/bin/launchctl", "bootstrap", "gui/501"] &&
                URL(fileURLWithPath: $0[3]).resolvingSymlinksInPath() == plistURL.resolvingSymlinksInPath()
        }, "recorded commands: \(recorder.all)")
    }

    func testRollbackOnRegistrationFailureRemovesNewProfileAndRestoresBinaries() throws {
        let tmp = try makeTempDir("regfail")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let stateDir = home.appendingPathComponent(".persona", isDirectory: true)
        let plistURL = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents"),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": stateDir.path]
        )
        let controller = MigrationMockController()
        controller.registerError = NSError(domain: "BTM", code: 5)
        let bundleURL = try makeBundle(in: tmp)
        let recorder = CommandRecorder()
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { exe, args in
                recorder.record([exe] + args)
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in true }
        )

        guard case .rolledBack(_, _, let rollbackError) = migration.migrate() else {
            return XCTFail("expected .rolledBack on registration error")
        }
        XCTAssertNil(rollbackError)
        XCTAssertTrue(FileManager.default.fileExists(atPath: plistURL.path))
        XCTAssertFalse(FileManager.default.fileExists(atPath: xdg.appendingPathComponent("persona/mac-service.json").path))
        XCTAssertFalse(FileManager.default.fileExists(atPath: stateDir.appendingPathComponent("bin/persona-node").path))
        XCTAssertTrue(recorder.all.contains {
            $0.prefix(3) == ["/bin/launchctl", "bootstrap", "gui/501"] &&
                URL(fileURLWithPath: $0[3]).resolvingSymlinksInPath() == plistURL.resolvingSymlinksInPath()
        }, "recorded commands: \(recorder.all)")
    }

    func testRollbackRetriesTransientBootstrapFailure() throws {
        let tmp = try makeTempDir("retry")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let stateDir = home.appendingPathComponent(".persona", isDirectory: true)
        let plistURL = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents"),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": stateDir.path]
        )
        let controller = MigrationMockController()
        let bundleURL = try makeBundle(in: tmp)
        let recorder = CommandRecorder()
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { exe, args in
                recorder.record([exe] + args)
                if exe == "/bin/launchctl" && args.first == "bootstrap" {
                    let count = recorder.all.filter { $0.prefix(2) == ["/bin/launchctl", "bootstrap"] }.count
                    if count == 1 {
                        return LegacyMigration.CommandResult(exitCode: 5, output: "Input/output error")
                    }
                }
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in false },
            rollbackBootstrapRetryDelay: 0
        )

        guard case .rolledBack(_, _, let rollbackError) = migration.migrate() else {
            return XCTFail("expected .rolledBack")
        }
        XCTAssertNil(rollbackError)
        let bootstraps = recorder.all.filter {
            $0.prefix(3) == ["/bin/launchctl", "bootstrap", "gui/501"] &&
                URL(fileURLWithPath: $0[3]).resolvingSymlinksInPath() == plistURL.resolvingSymlinksInPath()
        }
        XCTAssertEqual(bootstraps.count, 2, "expected transient bootstrap failure to retry and succeed on attempt 2")
    }

    func testConcurrentMigrateCallsSerializeWithoutDuplicateRegistrationOrRollback() throws {
        let tmp = try makeTempDir("concurrent")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let stateDir = home.appendingPathComponent(".persona", isDirectory: true)
        _ = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents"),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": stateDir.path]
        )
        let controller = MigrationMockController()
        let bundleURL = try makeBundle(in: tmp)
        let enteredVerify = DispatchSemaphore(value: 0)
        let allowFinish = DispatchSemaphore(value: 0)
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in
                enteredVerify.signal()
                _ = allowFinish.wait(timeout: .now() + 5)
                return true
            },
            rollbackBootstrapRetryDelay: 0
        )

        let outcomesLock = NSLock()
        var outcomes: [LegacyMigration.Outcome] = []
        let group = DispatchGroup()

        group.enter()
        DispatchQueue.global().async {
            let outcome = migration.migrate()
            outcomesLock.lock()
            outcomes.append(outcome)
            outcomesLock.unlock()
            group.leave()
        }

        XCTAssertEqual(enteredVerify.wait(timeout: .now() + 5), .success)

        let secondStarted = DispatchSemaphore(value: 0)
        group.enter()
        DispatchQueue.global().async {
            secondStarted.signal()
            let outcome = migration.migrate()
            outcomesLock.lock()
            outcomes.append(outcome)
            outcomesLock.unlock()
            group.leave()
        }
        XCTAssertEqual(secondStarted.wait(timeout: .now() + 5), .success)
        // Release the first in-flight migration so the waiting caller proceeds cleanly.
        allowFinish.signal()

        XCTAssertEqual(group.wait(timeout: .now() + 5), .success)
        XCTAssertEqual(outcomes.count, 2)
        XCTAssertTrue(outcomes.contains { if case .migrated = $0 { return true }; return false }, "outcomes: \(outcomes)")
        XCTAssertTrue(outcomes.contains { if case .alreadyMigrated = $0 { return true }; return false }, "outcomes: \(outcomes)")
        XCTAssertEqual(controller.unregisterCalls, [], "serialized callers must never roll back an in-flight migration")
        XCTAssertEqual(controller.registerCalls, [.connector, .node])
    }

    func testDefaultVerifyStartupTimeoutIs20Seconds() {
        XCTAssertEqual(LegacyMigration.defaultVerifyStartupTimeout, 20)
    }

    func testDefaultVerifyStartupRejectsExcludedPreMigrationPIDsUntilNewPIDsAppear() throws {
        let shortHome = URL(fileURLWithPath: "/tmp/lm-\(String(UUID().uuidString.prefix(8)))", isDirectory: true)
        try FileManager.default.createDirectory(at: shortHome, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: shortHome) }

        let sleeper = Process()
        sleeper.executableURL = URL(fileURLWithPath: "/bin/sleep")
        sleeper.arguments = ["10"]
        try sleeper.run()
        defer { if sleeper.isRunning { sleeper.terminate() } }

        let oldLinkPID = Darwin.getpid()
        let newLinkPID = sleeper.processIdentifier
        let oldNodePID: Int32 = 4101
        let newNodePID: Int32 = 4102

        let statusURL = shortHome.appendingPathComponent("link.status.json")
        func writeLinkStatus(pid: Int32) throws {
            let payload: [String: Any] = [
                "state": "connected",
                "pid": Int(pid),
                "writer": "persona-link",
            ]
            let data = try JSONSerialization.data(withJSONObject: payload)
            try data.write(to: statusURL, options: [.atomic])
        }
        try writeLinkStatus(pid: oldLinkPID)

        let sockURL = shortHome.appendingPathComponent("node.sock")
        let currentNodePID = LockedTestValue<Int32>(oldNodePID)
        let sockFD = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(sockFD, 0)
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(sockURL.path.utf8)
        XCTAssertLessThan(bytes.count, MemoryLayout.size(ofValue: addr.sun_path))
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            raw.initializeMemory(as: UInt8.self, repeating: 0)
            for (idx, b) in bytes.enumerated() {
                raw[idx] = b
            }
        }
        let bindRC = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                Darwin.bind(sockFD, sa, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        XCTAssertEqual(bindRC, 0)
        XCTAssertEqual(Darwin.listen(sockFD, 16), 0)

        let isStopped = LockedTestValue(false)
        DispatchQueue.global(qos: .userInitiated).async {
            while true {
                if isStopped.get() { break }
                let client = Darwin.accept(sockFD, nil, nil)
                if client < 0 { break }
                var buf = [UInt8](repeating: 0, count: 512)
                _ = Darwin.read(client, &buf, buf.count)
                let pidToSend = currentNodePID.get()
                let resp = Data("{\"ok\":true,\"pid\":\(pidToSend)}\n".utf8)
                _ = resp.withUnsafeBytes { raw in Darwin.write(client, raw.baseAddress, raw.count) }
                Darwin.close(client)
            }
        }
        defer {
            isStopped.set(true)
            _ = Darwin.shutdown(sockFD, SHUT_RDWR)
            Darwin.close(sockFD)
        }

        // Returning only pre-migration PIDs must fail verification within the timeout.
        XCTAssertFalse(
            LegacyMigration.defaultVerifyStartup(
                personaHome: shortHome,
                excludingLinkPID: oldLinkPID,
                excludingNodePID: oldNodePID,
                timeout: 0.15,
                pollInterval: 0.02
            )
        )

        // Updating only link PID while node PID is still the excluded old PID must still fail.
        try writeLinkStatus(pid: newLinkPID)
        XCTAssertFalse(
            LegacyMigration.defaultVerifyStartup(
                personaHome: shortHome,
                excludingLinkPID: oldLinkPID,
                excludingNodePID: oldNodePID,
                timeout: 0.15,
                pollInterval: 0.02
            )
        )

        // Once both new link and new node PIDs are live, verification succeeds.
        currentNodePID.set(newNodePID)
        XCTAssertTrue(
            LegacyMigration.defaultVerifyStartup(
                personaHome: shortHome,
                excludingLinkPID: oldLinkPID,
                excludingNodePID: oldNodePID,
                timeout: 1.0,
                pollInterval: 0.02
            )
        )
    }

    func testMigrateRollsBackWhenOnlyPreMigrationPIDsRespond() throws {
        let tmp = try makeTempDir("stale-pids-rollback")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let shortHome = URL(fileURLWithPath: "/tmp/lm-\(String(UUID().uuidString.prefix(8)))", isDirectory: true)
        try FileManager.default.createDirectory(at: shortHome, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: shortHome) }

        let oldLinkPID = Darwin.getpid()
        let oldNodePID: Int32 = 5201
        let statusData = try JSONSerialization.data(withJSONObject: [
            "state": "connected",
            "pid": Int(oldLinkPID),
            "writer": "persona-link",
        ])
        try statusData.write(to: shortHome.appendingPathComponent("link.status.json"), options: [.atomic])

        let sockURL = shortHome.appendingPathComponent("node.sock")
        let sockFD = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(sockFD, 0)
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(sockURL.path.utf8)
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            raw.initializeMemory(as: UInt8.self, repeating: 0)
            for (idx, b) in bytes.enumerated() {
                raw[idx] = b
            }
        }
        XCTAssertEqual(withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                Darwin.bind(sockFD, sa, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }, 0)
        XCTAssertEqual(Darwin.listen(sockFD, 8), 0)

        let isStopped = LockedTestValue(false)
        DispatchQueue.global(qos: .userInitiated).async {
            while true {
                if isStopped.get() { break }
                let client = Darwin.accept(sockFD, nil, nil)
                if client < 0 { break }
                var buf = [UInt8](repeating: 0, count: 512)
                _ = Darwin.read(client, &buf, buf.count)
                let resp = Data("{\"ok\":true,\"pid\":\(oldNodePID)}\n".utf8)
                _ = resp.withUnsafeBytes { raw in Darwin.write(client, raw.baseAddress, raw.count) }
                Darwin.close(client)
            }
        }
        defer {
            isStopped.set(true)
            _ = Darwin.shutdown(sockFD, SHUT_RDWR)
            Darwin.close(sockFD)
        }

        _ = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents"),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": shortHome.path]
        )
        let controller = MigrationMockController()
        let bundleURL = try makeBundle(in: tmp)
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { _, _ in LegacyMigration.CommandResult(exitCode: 0) },
            isOfficialSigned: { _ in false },
            rollbackBootstrapRetryDelay: 0,
            verifyStartupTimeout: 0.15,
            verifyStartupPollInterval: 0.02
        )

        guard case .rolledBack(let reason, _, let rollbackError) = migration.migrate() else {
            return XCTFail("expected rollback when only dying pre-migration PIDs respond")
        }
        XCTAssertNil(rollbackError)
        XCTAssertTrue(reason.contains("did not become ready"))
        XCTAssertEqual(controller.statuses[.connector], .notRegistered)
        XCTAssertEqual(controller.statuses[.node], .notRegistered)
    }

    func testSkipsMigrationWhenBundleHasNoConfiguredSparkleUpdater() throws {
        let tmp = try makeTempDir("local-unconfigured")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let customHome = tmp.appendingPathComponent("custom-persona", isDirectory: true)
        let fm = FileManager.default
        let binDir = customHome.appendingPathComponent("bin", isDirectory: true)
        try fm.createDirectory(at: binDir, withIntermediateDirectories: true)
        let nodeBin = binDir.appendingPathComponent("persona-node")
        try Data("standalone-node".utf8).write(to: nodeBin)

        let launchAgentsDir = home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
        let nodePlist = try writePlist(
            in: launchAgentsDir,
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: ["PERSONA_HOME": customHome.path]
        )

        let bundleURL = try makeBundle(
            in: tmp,
            updaterInfo: [
                "SUFeedURL": "",
                "SUPublicEDKey": "",
            ]
        )
        let controller = MigrationMockController()
        let recorder = CommandRecorder()
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { cmd, args in
                recorder.record([cmd] + args)
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in true },
            rollbackBootstrapRetryDelay: 0
        )

        XCTAssertEqual(migration.migrate(), .unsupportedBundle)
        XCTAssertTrue(fm.fileExists(atPath: nodePlist.path))
        XCTAssertEqual(try Data(contentsOf: nodeBin), Data("standalone-node".utf8))
        XCTAssertEqual(controller.registerCalls, [])
        XCTAssertEqual(recorder.all, [])
    }

    func testSkipsMigrationWhenInfoPlistIsMissing() throws {
        let tmp = try makeTempDir("missing-info-plist")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        let xdg = tmp.appendingPathComponent("xdg", isDirectory: true)
        let launchAgentsDir = home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
        let nodePlist = try writePlist(
            in: launchAgentsDir,
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: [:]
        )

        let bundleURL = try makeBundle(in: tmp, updaterInfo: nil)
        let controller = MigrationMockController()
        let recorder = CommandRecorder()
        let migration = LegacyMigration(
            home: home,
            bundleURL: bundleURL,
            environment: ["XDG_CONFIG_HOME": xdg.path],
            uid: 501,
            serviceManager: ServiceManager(controller: controller, bundleURL: bundleURL),
            runCommand: { cmd, args in
                recorder.record([cmd] + args)
                return LegacyMigration.CommandResult(exitCode: 0)
            },
            isOfficialSigned: { _ in false },
            verifyStartup: { _ in true },
            rollbackBootstrapRetryDelay: 0
        )

        XCTAssertEqual(migration.migrate(), .unsupportedBundle)
        XCTAssertTrue(FileManager.default.fileExists(atPath: nodePlist.path))
        XCTAssertEqual(controller.registerCalls, [])
        XCTAssertEqual(recorder.all, [])
    }

    func testAutoMigrationGuardSkipsUnconfiguredBundle() throws {
        let tmp = try makeTempDir("auto-guard")
        let home = tmp.appendingPathComponent("home", isDirectory: true)
        _ = try writePlist(
            in: home.appendingPathComponent("Library/LaunchAgents", isDirectory: true),
            filename: "com.persona.node.plist",
            label: "com.persona.node",
            env: [:]
        )

        let controller = MigrationMockController()
        let unconfiguredBundle = try makeBundle(
            in: tmp.appendingPathComponent("local", isDirectory: true),
            updaterInfo: [
                "SUFeedURL": "",
                "SUPublicEDKey": "",
            ]
        )
        let configuredBundle = try makeBundle(in: tmp.appendingPathComponent("release", isDirectory: true))

        XCTAssertFalse(
            LinkModel.shouldAutoMigrateBundledAgents(
                serviceManager: ServiceManager(controller: controller, bundleURL: unconfiguredBundle),
                home: home
            )
        )
        XCTAssertTrue(
            LinkModel.shouldAutoMigrateBundledAgents(
                serviceManager: ServiceManager(controller: controller, bundleURL: configuredBundle),
                home: home
            )
        )
    }

    func testHelperURLPrefersInstalledHelperWhenBundledAgentsNotRegistered() throws {
        let tmp = try makeTempDir("helper-url")
        let bundleURL = try makeBundle(
            in: tmp,
            updaterInfo: [
                "SUFeedURL": "",
                "SUPublicEDKey": "",
            ]
        )
        let bundled = bundleURL.appendingPathComponent("Contents/Helpers/persona-link")
        let installed = tmp.appendingPathComponent("installed/persona-link")

        let controller = MigrationMockController()
        let manager = ServiceManager(controller: controller, bundleURL: bundleURL)
        XCTAssertEqual(
            LinkModel.resolvedHelperURL(
                serviceManager: manager,
                bundledHelperURL: bundled,
                installedHelperURL: installed,
                isExecutable: { _ in true }
            ),
            installed
        )

        controller.statuses[.connector] = .enabled
        XCTAssertEqual(
            LinkModel.resolvedHelperURL(
                serviceManager: manager,
                bundledHelperURL: bundled,
                installedHelperURL: installed,
                isExecutable: { _ in true }
            ),
            bundled
        )
    }
}
