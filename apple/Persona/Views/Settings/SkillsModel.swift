import Foundation
import Observation

/// A launcher-specific, read-only inventory. The ID belongs to this execution environment.
nonisolated struct CLISkill: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let name: String
    let description: String?
    let source: String
}

nonisolated struct CLISkillCatalog: Codable, Sendable {
    let version: Int
    let skills: [CLISkill]
    let complete: Bool

    enum CodingKeys: String, CodingKey {
        case version = "catalog_version", skills, complete
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        version = try values.decode(Int.self, forKey: .version)
        // A node can send a nil slice as JSON null.
        skills = try values.decodeIfPresent([CLISkill].self, forKey: .skills) ?? []
        complete = try values.decode(Bool.self, forKey: .complete)
    }
}

/// The shared inventory uses the existing AgentSkill contract and also returns the execution machine's ID.
nonisolated struct SharedSkillsInventory: Codable, Sendable {
    let machineID: String
    let machine: String?
    let skills: [AgentSkill]

    enum CodingKeys: String, CodingKey {
        case machineID = "machine_id", machine, skills
    }
}

nonisolated struct SharedSkillImportInput: Codable, Sendable {
    enum Operation: String, Codable, Sendable {
        case preview, install, cancel, undo, status
    }

    var op: Operation
    /// JSONEncoder encodes Data as the base64 string the hub expects.
    var archive: Data? = nil
    var reference: String? = nil
    var environment: String? = nil
}

nonisolated struct SharedSkillImportResult: Codable, Sendable {
    let environment: String
    let machine: String
    let status: String?
    let name: String?
    let description: String?
    let destination: String?
    let files: Int?
    let bytes: Int?
    let reference: String?
    let expiresAt: Date?
    let recovery: String?

    enum CodingKeys: String, CodingKey {
        case environment, machine, status, name, description, destination, files, bytes, reference, recovery
        case expiresAt = "expires_at"
    }
}

nonisolated extension APIClient {
    func cliSkillCatalog(machineID: String, launcher: String, sessionID: String? = nil) async throws -> CLISkillCatalog {
        var query = ["machine_id": machineID, "launcher": launcher]
        query["session_id"] = sessionID
        return try await currentAssistantSettings().getDecodedOffMain("/api/v1/assistant/skills", query: query)
    }

    func sharedSkillsInventory() async throws -> SharedSkillsInventory {
        try await currentAssistantSettings().getDecodedOffMain("/api/v1/skills")
    }

    func importSharedSkill(_ input: SharedSkillImportInput) async throws -> SharedSkillImportResult {
        try await currentAssistantSettings().post("/api/v1/skills/import", body: input, timeout: 45)
    }
}

@Observable @MainActor final class CLISkillsModel {
    struct Deps {
        var api: () -> APIClient?

        static var live: Deps { Deps(api: { AppModel.shared.api }) }
    }

    private(set) var catalog: CLISkillCatalog?
    private(set) var isLoading = false
    private(set) var error: String?

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var client: APIClient?
    @ObservationIgnored private var loadID = 0

    init(deps: Deps = .live) { self.deps = deps }

    func load(machineID: String, launcher: String) async {
        loadID += 1
        let id = loadID
        catalog = nil
        error = nil
        if client == nil { client = deps.api()?.currentAssistantSettings() }
        guard let client else {
            error = String(localized: "Not connected to the hub yet")
            return
        }
        isLoading = true
        defer { if id == loadID { isLoading = false } }
        do {
            let reply = try await client.cliSkillCatalog(machineID: machineID, launcher: launcher)
            guard id == loadID, !Task.isCancelled else { return }
            catalog = reply
        } catch {
            guard id == loadID, !Task.isCancelled else { return }
            if !error.isCancellation {
                self.error = error.shown ?? String(localized: "Couldn't Load Skills")
            }
        }
    }
}
