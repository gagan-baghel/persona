import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Owner-confirmed scoped Agent communication (#31885): wire decoding, default-off switch with owner-approval polling
/// on the selected Manager, exact task / (machine, session) filtering, deadline status, and owner-confirmed revocation.
@MainActor
struct AgentCommunicationTests {
    private static let grantsJSON = #"""
    {"revision":7,"authorizations":[
      {"id":"sa_dir","machine_id":"macbook","directory":"/code/example","actions":["merge"],"conditions":["ci_green"],
       "quote":"Merge when checks pass.","source":"Main conversation","granted_at":"2026-11-11T07:00:00Z","reversible":true},
      {"id":"sa_comm_task","machine_id":"","directory":"","actions":["send"],"conditions":[],
       "quote":"Allow this Agent to coordinate release notes with Alex.","source":"owner conversation",
       "granted_at":"2026-11-11T08:00:00Z","reversible":true,
       "messages":{"channel":"larkcli","target":"agent_communication","scenario":"assistant_message","identity":"user",
         "delegation":{"machine_id":"server","session_id":"s1","todo_id":"todo_release",
           "recipients":["oc_dm_alex","oc_dm_pat","oc_dm_alex"],"topic":"Coordinate release notes",
           "expires_at":"2099-01-01T10:00:00Z","allow_groups":true,"allow_everyone":false}}},
      {"id":"sa_comm_other_session","machine_id":"","directory":"","actions":["send"],"conditions":[],
       "quote":"Check staging status.","source":"owner conversation",
       "granted_at":"2026-11-11T08:05:00Z","reversible":true,
       "messages":{"channel":"larkcli","target":"agent_communication","scenario":"assistant_message","identity":"bot",
         "delegation":{"machine_id":"server","session_id":"s2","todo_id":"todo_other",
           "recipients":["oc_dm_sam"],"topic":"Staging check",
           "expires_at":"2020-01-01T00:00:00Z","allow_groups":false,"allow_everyone":true}}},
      {"id":"sa_comm_other_machine","machine_id":"","directory":"","actions":["send"],"conditions":[],
       "quote":"Same session id on another computer.","source":"owner conversation",
       "granted_at":"2026-11-11T08:10:00Z","reversible":true,
       "messages":{"channel":"larkcli","target":"agent_communication","scenario":"assistant_message","identity":"user",
         "delegation":{"machine_id":"laptop","session_id":"s1",
           "recipients":["oc_dm_lee"],"topic":"Different machine",
           "expires_at":"2099-01-01T10:00:00Z","allow_groups":false,"allow_everyone":false}}}
    ]}
    """#

    private final class Toasts { var shown: [Toast] = [] }

    private func deps(_ hub: FakeHub, shown: String? = nil, toasts: Toasts = Toasts()) -> AssistantDeps {
        AssistantDeps(api: { hub.client.showing(shown) }, report: { _ in }, toast: { toasts.shown.append($0) }, open: { _ in })
    }

    @Test func outboundMessagesDefaultsAgentCommunicationOffWhenAbsent() throws {
        let missing = try JSON.decoder.decode(OutboundMessagesState.self, from: Data(#"{"identity":"user"}"#.utf8))
        #expect(missing.identity == "user")
        #expect(missing.agentCommunication == false)
        #expect(missing.approvalID == nil)

        let enabled = try JSON.decoder.decode(
            OutboundMessagesState.self,
            from: Data(#"{"identity":"bot","privacy":"rules_and_model","agent_communication":true,"approval_id":"ix_outbound_settings_1"}"#.utf8)
        )
        #expect(enabled.identity == "bot")
        #expect(enabled.privacy == "rules_and_model")
        #expect(enabled.agentCommunication == true)
        #expect(enabled.approvalID == "ix_outbound_settings_1")
    }

    @Test func standingAuthorizationDecodesCompleteCommunicationGrantScope() throws {
        let list = try JSON.decoder.decode(StandingAuthorizationList.self, from: Data(Self.grantsJSON.utf8))
        #expect(list.revision == 7)
        let grant = try #require(list.authorizations.first(where: { $0.id == "sa_comm_task" }))
        #expect(grant.isCommunicationGrant)
        let messages = try #require(grant.messages)
        #expect(messages.channel == "larkcli")
        #expect(messages.target == "agent_communication")
        #expect(messages.scenario == "assistant_message")
        #expect(messages.identity == "user")

        let scope = try #require(messages.delegation)
        #expect(scope.machineID == "server")
        #expect(scope.sessionID == "s1")
        #expect(scope.todoID == "todo_release")
        #expect(scope.recipients == ["oc_dm_alex", "oc_dm_pat"], "duplicate recipients are deduplicated")
        #expect(scope.topic == "Coordinate release notes")
        #expect(scope.allowGroups == true)
        #expect(scope.allowEveryone == false)
        #expect(scope.deadlineStatus(now: Date(timeIntervalSince1970: 1_700_000_000)) == .active)

        let expired = try #require(list.authorizations.first(where: { $0.id == "sa_comm_other_session" })?.communicationScope)
        #expect(expired.deadlineStatus(now: Date(timeIntervalSince1970: 1_700_000_000)) == .expired)

        let directoryGrant = try #require(list.authorizations.first(where: { $0.id == "sa_dir" }))
        #expect(!directoryGrant.isCommunicationGrant)
    }

    @Test func exactScopeFilteringNeverLeaksAcrossTasksSessionsOrMachines() throws {
        let grants = try JSON.decoder.decode(StandingAuthorizationList.self, from: Data(Self.grantsJSON.utf8)).authorizations

        #expect(AgentCommunicationFilter.filter(grants, by: .all).map(\.id) == [
            "sa_comm_task", "sa_comm_other_session", "sa_comm_other_machine"
        ])
        #expect(AgentCommunicationFilter.filter(grants, by: .task(todoID: "todo_release")).map(\.id) == ["sa_comm_task"])
        #expect(AgentCommunicationFilter.filter(grants, by: .task(todoID: "")).isEmpty)
        #expect(AgentCommunicationFilter.filter(grants, by: .agent(machineID: "server", sessionID: "s1")).map(\.id) == ["sa_comm_task"])
        #expect(AgentCommunicationFilter.filter(grants, by: .agent(machineID: "server", sessionID: "s2")).map(\.id) == ["sa_comm_other_session"])
        #expect(AgentCommunicationFilter.filter(grants, by: .agent(machineID: "laptop", sessionID: "s1")).map(\.id) == ["sa_comm_other_machine"])
        #expect(AgentCommunicationFilter.filter(grants, by: .agent(machineID: "server", sessionID: "")).isEmpty)
        #expect(AgentCommunicationFilter.filter(grants, by: .agent(machineID: "", sessionID: "s1")).isEmpty)
    }

    @Test func switchWaitsForOwnerApprovalOnSelectedManagerAndNeverFakesSaved() async {
        let hub = FakeHub()
        var serverEnabled = false
        var pollStatus = "pending"
        var postedBodies: [[String: Any]] = []

        hub.on("GET", "/api/v1/assistant/outbound-messages") { req in
            if let approval = req.query["approval"] {
                #expect(approval == "ix_outbound_settings_42")
                return Data(#"{"status":"\#(pollStatus)"}"#.utf8)
            }
            return Data(#"{"identity":"bot","agent_communication":\#(serverEnabled ? "true" : "false")}"#.utf8)
        }
        hub.on("POST", "/api/v1/assistant/outbound-messages") { req in
            if let body = req.body, let obj = try? JSONSerialization.jsonObject(with: body) as? [String: Any] {
                postedBodies.append(obj)
            }
            return Data(#"{"approval_id":"ix_outbound_settings_42","status":"pending"}"#.utf8)
        }

        var approvedCount = 0
        let model = AgentCommunicationSwitchModel(
            deps: deps(hub, shown: "work"),
            pollIntervalMilliseconds: 5,
            maxPollAttempts: 20
        )
        model.onApproved = { approvedCount += 1 }

        await model.load()
        #expect(model.availability == .ready)
        #expect(model.enabled == false)

        await model.requestToggle(true)
        #expect(model.enabled == false, "must not flip before owner approves")
        #expect(model.pendingApprovalID == "ix_outbound_settings_42")
        #expect(model.notice == .pending)
        #expect(model.isBusy == true)
        #expect(postedBodies.count == 1 && (postedBodies.first?["agent_communication"] as? Bool) == true)

        serverEnabled = true
        pollStatus = "approved"
        await model.checkPendingApproval()

        #expect(model.enabled == true)
        #expect(model.pendingApprovalID == nil)
        #expect(model.notice == .saved)
        #expect(approvedCount == 1)
        #expect(hub.requests.allSatisfy { $0.headers[APIClient.managerHeader] == "work" })
        model.stopPolling()
    }

    @Test func switchHandlesDeclinedUnchangedAndOldHubFallback() async {
        let hub = FakeHub()
        var pollStatus = "declined"
        hub.on("GET", "/api/v1/assistant/outbound-messages") { req in
            if req.query["approval"] != nil {
                return Data(#"{"status":"\#(pollStatus)"}"#.utf8)
            }
            return Data(#"{"identity":"bot","agent_communication":false}"#.utf8)
        }
        hub.on("POST", "/api/v1/assistant/outbound-messages", json: #"{"approval_id":"ix_outbound_settings_9","status":"pending"}"#)

        let model = AgentCommunicationSwitchModel(deps: deps(hub), pollIntervalMilliseconds: 5, maxPollAttempts: 5)
        await model.load()
        await model.requestToggle(true)
        await model.checkPendingApproval()
        #expect(model.enabled == false)
        #expect(model.pendingApprovalID == nil)
        #expect(model.notice == .declined)
        model.stopPolling()

        // Unchanged response clears notice and refreshes without pending banner.
        let unchangedHub = FakeHub()
        unchangedHub.on("GET", "/api/v1/assistant/outbound-messages", json: #"{"identity":"bot","agent_communication":false}"#)
        unchangedHub.on("POST", "/api/v1/assistant/outbound-messages", json: #"{"status":"unchanged"}"#)
        let unchangedModel = AgentCommunicationSwitchModel(deps: deps(unchangedHub), pollIntervalMilliseconds: 5, maxPollAttempts: 5)
        await unchangedModel.load()
        await unchangedModel.requestToggle(true)
        #expect(unchangedModel.pendingApprovalID == nil && unchangedModel.notice == nil)

        // Older hub returning 404 degrades gracefully to unsupported.
        let oldHub = FakeHub()
        oldHub.on("GET", "/api/v1/assistant/outbound-messages") { _ in throw APIError(status: 404, message: "Not found") }
        let oldModel = AgentCommunicationSwitchModel(deps: deps(oldHub), pollIntervalMilliseconds: 5, maxPollAttempts: 5)
        await oldModel.load()
        #expect(oldModel.availability == .unsupported)
    }

    @Test func scopedGrantsLoadAndRevokeOnSelectedManager() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant/standing-authorizations", json: Self.grantsJSON)
        hub.on("DELETE", "/api/v1/assistant/standing-authorizations/sa_comm_task", json: #"{"ok":true,"revision":8}"#)
        let toasts = Toasts()
        let model = AgentCommunicationGrantsModel(deps: deps(hub, shown: "other", toasts: toasts))

        await model.load(filter: .agent(machineID: "server", sessionID: "s1"), manager: "ops")
        #expect(model.grants?.map(\.id) == ["sa_comm_task"])
        #expect(hub.sent("GET", "/api/v1/assistant/standing-authorizations").first?.headers[APIClient.managerHeader] == "ops")

        let grant = try #require(model.grants?.first)
        await model.revoke(grant)
        #expect(model.grants?.isEmpty == true)
        #expect(hub.sent("DELETE", "/api/v1/assistant/standing-authorizations/sa_comm_task").first?.headers[APIClient.managerHeader] == "ops")
        #expect(toasts.shown.map(\.style) == [.success])

        // Stale read from hub does not bring back the revoked grant.
        await model.load(filter: .agent(machineID: "server", sessionID: "s1"), manager: "ops")
        #expect(model.grants?.isEmpty == true)
    }

    @Test func revokeFailureRestoresGrantAndShowsErrorToast() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant/standing-authorizations", json: Self.grantsJSON)
        hub.on("DELETE", "/api/v1/assistant/standing-authorizations/sa_comm_task") { _ in
            throw APIError(status: 503, message: "Unavailable")
        }
        let toasts = Toasts()
        let model = AgentCommunicationGrantsModel(deps: deps(hub, toasts: toasts))
        await model.load(filter: .task(todoID: "todo_release"))
        let grant = try #require(model.grants?.first)
        await model.revoke(grant)
        #expect(model.grants?.map(\.id) == ["sa_comm_task"])
        #expect(toasts.shown.map(\.style) == [.error])
    }
}
