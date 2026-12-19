import Foundation
import PersonaWire

public actor CoreTasksClient {
    private let transport: TaskTransport
    private var writing: Set<TaskManagerID> = []

    public init(transport: TaskTransport) {
        self.transport = transport
    }

    public func roster() async throws -> TaskManagerRoster {
        try await transport.request(["managers"]).decode(TaskManagerRoster.self)
    }

    public func settings(for manager: TaskManagerID) async throws -> TaskKernelSettings {
        try await transport.request(["assistant"], manager: manager).decode(TaskKernelSettings.self)
    }

    public func setExperiment(enabled: Bool, for manager: TaskManagerID) async throws -> TaskKernelSettings {
        let body = try JSONEncoder().encode(["tasks_kernel": enabled])
        let settings = try await transport.request(["assistant"], method: "PUT", manager: manager, body: body)
            .decode(TaskKernelSettings.self)
        guard settings.experiment == (enabled ? .enabled : .disabled) else {
            throw TaskRequestError.invalidResponse
        }
        return settings
    }

    public func list(
        scope: TaskScope,
        filter: CoreTaskFilter = .all,
        limit: Int? = nil,
        cursor: TaskPageCursor? = nil,
        search: String? = nil,
        ifNoneMatch: String? = nil
    ) async throws -> ConditionalTaskRead<TaskList> {
        var query: [URLQueryItem] = []
        if filter != .all { query.append(.init(name: "filter", value: filter.rawValue)) }
        // The words the manager keeps tasks by (#24893); only where `TasksDiscovery.searches` says it takes them.
        if let search, !search.isEmpty { query.append(.init(name: "q", value: search)) }
        if let limit { query.append(.init(name: "limit", value: String(limit))) }
        if let cursor { query.append(.init(name: "cursor", value: cursor.rawValue)) }
        let response = try await transport.request(
            ["tasks"], manager: scope.manager, query: query, headers: conditionalHeaders(ifNoneMatch)
        )
        let validators = response.validators(scope: scope, sentETag: ifNoneMatch)
        if response.http.statusCode == 304 {
            guard ifNoneMatch != nil else { throw TaskRequestError.invalidResponse }
            return .notModified(validators)
        }
        let page = try response.decode(TaskList.self)
        if let manager = scope.manager, page.tasks.contains(where: { $0.manager != manager }) {
            throw TaskRequestError.invalidResponse
        }
        return .updated(page, validators)
    }

    public func revision(scope: TaskScope, ifNoneMatch: String? = nil) async throws -> ConditionalTaskRead<TaskRevision> {
        let response = try await transport.request(
            ["tasks", "revision"], manager: scope.manager, headers: conditionalHeaders(ifNoneMatch)
        )
        let validators = response.validators(scope: scope, sentETag: ifNoneMatch)
        if response.http.statusCode == 304 {
            guard let sent = ifNoneMatch else { throw TaskRequestError.invalidResponse }
            let revision = validators.revision ?? TaskRevision(scope: scope, value: sent)
            return .notModified(TaskReadValidators(etag: validators.etag, revision: revision))
        }
        let body = try response.decode(RevisionBody.self)
        guard !body.revision.isEmpty else { throw TaskRequestError.invalidResponse }
        let revision = TaskRevision(scope: scope, value: body.revision)
        guard validators.revision == nil || validators.revision == revision else {
            throw TaskRequestError.invalidResponse
        }
        return .updated(revision, TaskReadValidators(etag: validators.etag, revision: revision))
    }

    /// Checks the live revision before a command. The Hub does not enforce an atomic write precondition.
    public func validate(_ expected: TaskRevision) async throws {
        switch try await revision(scope: expected.scope, ifNoneMatch: expected.value) {
        case .notModified(let validators):
            guard let current = validators.revision else { throw TaskRequestError.revisionUnavailable }
            try expected.requireSame(as: current)
        case .updated(let current, _):
            try expected.requireSame(as: current)
        }
    }

    public func detail(_ address: TaskAddress) async throws -> CoreTaskDetail {
        let detail = try await transport.request(path(address), manager: address.manager).decode(CoreTaskDetail.self)
        guard TaskAddress(detail.task.summary) == address else { throw TaskRequestError.invalidResponse }
        return detail
    }

    public func timeline(_ address: TaskAddress) async throws -> CoreTaskTimeline {
        let timeline = try await transport.request(path(address) + ["timeline"], manager: address.manager)
            .decode(CoreTaskTimeline.self)
        guard TaskAddress(manager: timeline.manager, id: timeline.id) == address else {
            throw TaskRequestError.invalidResponse
        }
        return timeline
    }

    /// Builds the private image request from its owning task and ID.
    public func image(_ id: String, in address: TaskAddress) async throws -> Data {
        try await transport.request(path(address) + ["images", id], manager: address.manager).checked().data
    }

    /// Reuse operationID when retrying a create after an ambiguous connection failure.
    public func create(_ input: CoreTaskCreate, for manager: TaskManagerID, operationID: String) async throws
        -> CoreTaskWritten {
        try await write(for: manager) {
            let body = try JSONEncoder().encode(input)
            let reply = try await transport.request(
                ["tasks"], method: "POST", manager: manager, headers: ["X-Persona-Op-Id": operationID], body: body
            ).decode(WriteReply.self)
            guard reply.task.manager == manager else { throw TaskRequestError.invalidResponse }
            return reply.task
        }
    }

    public func edit(_ input: CoreTaskEdit, at address: TaskAddress, expected: TaskRevision) async throws
        -> CoreTaskWritten {
        try await change(address, suffix: [], method: "PATCH", input: input, expected: expected)
    }

    public func markSeen(_ seen: Bool, at address: TaskAddress) async throws -> CoreTaskWritten {
        try await change(address, suffix: ["seen"], method: seen ? "PUT" : "DELETE")
    }

    public func setQuiet(_ quiet: Bool, at address: TaskAddress) async throws -> CoreTaskWritten {
        try await change(address, suffix: ["quiet"], method: "PUT", input: ["quiet": quiet])
    }

    /// Makes the task wait for `input` (#26743, `POST /tasks/{id}/gates`): the blocker as the hub recorded it.
    public func addGate(_ input: CoreTaskGateInput, to address: TaskAddress) async throws -> CoreTaskDetail.Gate {
        try await write(for: address.manager) {
            let body = try JSONEncoder().encode(input)
            return try await transport.request(path(address) + ["gates"], method: "POST", manager: address.manager, body: body)
                .decode(GateReply.self).gate
        }
    }

    /// Clears a blocker: `done` marks something the owner waits on as done (only a `manual_wait` one; the hub refuses
    /// the others), otherwise the blocker is removed and the task no longer waits for it.
    public func finishGate(_ gateID: String, done: Bool, at address: TaskAddress) async throws {
        try await write(for: address.manager) {
            let reply = try await transport.request(
                path(address) + ["gates", gateID] + (done ? ["satisfy"] : []), method: done ? "POST" : "DELETE",
                manager: address.manager
            ).decode(DeleteReply.self)
            guard reply.ok else { throw TaskRequestError.invalidResponse }
        }
    }

    public func delete(_ address: TaskAddress, expected: TaskRevision) async throws {
        try await write(for: address.manager) {
            try await validate(expected, for: address)
            let reply = try await transport.request(path(address), method: "DELETE", manager: address.manager)
                .decode(DeleteReply.self)
            guard reply.ok else { throw TaskRequestError.invalidResponse }
        }
    }

    private func validate(_ expected: TaskRevision, for address: TaskAddress) async throws {
        guard expected.scope == .manager(address.manager) else { throw TaskRequestError.invalidRevisionScope }
        try await validate(expected)
    }

    private func change(
        _ address: TaskAddress, suffix: [String], method: String, input: (any Encodable)? = nil,
        expected: TaskRevision? = nil
    ) async throws -> CoreTaskWritten {
        try await write(for: address.manager) {
            if let expected { try await validate(expected, for: address) }
            let body = try input.map { try JSONEncoder().encode($0) }
            let reply = try await transport.request(
                path(address) + suffix, method: method, manager: address.manager, body: body
            ).decode(WriteReply.self)
            guard TaskAddress(manager: reply.task.manager, id: reply.task.id) == address else {
                throw TaskRequestError.invalidResponse
            }
            return reply.task
        }
    }

    private func write<Value: Sendable>(
        for manager: TaskManagerID, _ operation: () async throws -> Value
    ) async throws -> Value {
        guard writing.insert(manager).inserted else { throw TaskRequestError.writeInProgress }
        defer { writing.remove(manager) }
        return try await operation()
    }

    private func path(_ address: TaskAddress) -> [String] { ["tasks", address.id.rawValue] }

    private func conditionalHeaders(_ etag: String?) -> [String: String] {
        etag.map { ["If-None-Match": $0] } ?? [:]
    }

    private struct RevisionBody: Decodable { let revision: String }
    private struct WriteReply: Decodable { let task: CoreTaskWritten }
    private struct DeleteReply: Decodable { let ok: Bool }
    private struct GateReply: Decodable { let gate: CoreTaskDetail.Gate }
}

private extension TaskScope {
    var manager: TaskManagerID? {
        if case .manager(let id) = self { return id }
        return nil
    }
}

private extension TaskTransport.Response {
    func validators(scope: TaskScope, sentETag: String?) -> TaskReadValidators {
        let etag = http.value(forHTTPHeaderField: "ETag") ?? (http.statusCode == 304 ? sentETag : nil)
        let revision = http.value(forHTTPHeaderField: "X-Persona-Tasks-Revision").flatMap {
            $0.isEmpty ? nil : TaskRevision(scope: scope, value: $0)
        }
        return TaskReadValidators(etag: etag, revision: revision)
    }
}

extension TaskRevision {
    func requireSame(as other: TaskRevision) throws {
        guard self == other else { throw TaskRequestError.revisionConflict(expected: self, current: other) }
    }
}
