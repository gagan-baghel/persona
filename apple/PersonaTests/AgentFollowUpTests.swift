import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Assistant Profile › Agent Follow-Up (#7005): the hub's values shown, one sparse PUT per change naming the assistant
/// that answered, the hub's answer kept and a refusal put back; the menus' words and choices. Made-up values.
@MainActor
struct AgentFollowUpTests {
    private static let state = #"""
    {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant",
     "default_permission_mode":"default",
     "start_requested_tasks":true,"task_workspace_preference":"prefer-existing","orchestration_policy":"guided","main_supervises_own_tasks":false,
     "agent_tasks":false,"close_ended_terminals":false,"herdr_terminal_reclaim":true,"idle_close_hours":12,"archive_closed_days":3,
     "agent_auto_naming":true,"agent_auto_naming_max":1,"agent_auto_naming_interval_hours":0}
    """#
    private static let old = #"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[]}"#

    private final class Seen {
        var toasts: [Toast] = []
        var saved: [APIClient.AssistantState] = []
    }

    private func page(_ hub: FakeHub, shown: String? = nil, held: APIClient.AssistantState? = nil, seen: Seen = Seen()) -> AgentFollowUpModel {
        AgentFollowUpModel(deps: .init(api: { hub.client.showing(shown) }, held: { held },
                                       saved: { seen.saved.append($0) }, toast: { seen.toasts.append($0) }))
    }

    private static func object(_ data: Data?) -> [String: Any] {
        data.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
    }

    /// A value as it reads back from JSON (a Bool comes back a number), for comparing with what was decoded.
    private static func norm(_ value: Any?) -> String {
        guard let value else { return "nil" }
        return "\(object(try? JSONSerialization.data(withJSONObject: ["v": value]))["v"] ?? "nil")"
    }

    /// The state as the hub's JSON, to compare one field by its wire name.
    private static func wire(_ s: APIClient.AssistantState?) -> [String: Any] {
        object(s.flatMap { try? JSONEncoder().encode($0) })
    }

    @Test func theHubsValuesAreReadAndAnOlderHubOffersNone() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        let page = page(hub)
        await page.load()
        let s = try #require(page.state)
        #expect(s.startRequestedTasks == true && s.taskWorkspacePreference == "prefer-existing" && s.agentTasks == false)
        #expect(s.closeEndedTerminals == false, "close-on-end is off by default (#10355)")
        #expect(s.herdrTerminalReclaim == true)
        #expect(s.idleCloseHours == 12 && s.archiveClosedDays == 3 && s.agentAutoNaming == true && s.agentAutoNamingMax == 1)
        #expect(s.agentAutoNamingIntervalHours == 0 && s.manager == "assistant" && page.namesShown)
        #expect(Self.wire(s)["default_permission_mode"] as? String == "default", "the shared new-conversation default must survive decoding")
        #expect(AgentFollowUpModel.offered(s))

        let older = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.old.utf8))
        #expect(!AgentFollowUpModel.offered(older), "no row on the profile for a hub without them")
    }

    @Test func whatTheAppHoldsShowsAtOnce() async throws {
        let held = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.state.utf8))
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant") { _ in throw APIError(status: 503, message: "Unavailable") }
        let seen = Seen()
        let page = page(hub, held: held, seen: seen)
        await page.load()
        #expect(page.state?.idleCloseHours == 12 && page.error == nil, "the app's values, though the page's own read failed")
        #expect(seen.toasts.map(\.style) == [.error])
    }

    @Test func eachChangeSendsOnlyItsFieldNamingTheAssistantThatAnswered() async throws {
        let cases: [(AgentFollowUpModel.Change, String, Any)] = [
            (.startRequested(false), "start_requested_tasks", false), (.defaultPermission("bypassPermissions"), "default_permission_mode", "bypassPermissions"),
            (.workspace("prefer-new"), "task_workspace_preference", "prefer-new"),
            (.orchestrationPolicy("guided"), "orchestration_policy", "guided"),
            (.promptSlim(.runtime, true), "prompt_runtime_slim", true),
            (.promptSlim(.contextDedup, true), "prompt_context_dedup", true),
            (.promptSlim(.worker, false), "prompt_worker_slim", false),
            (.mainSupervises(true), "main_supervises_own_tasks", true), (.agentTasks(true), "agent_tasks", true), (.waitUntil(true), "wait_until", true),
            (.digestEnabled(true), "supervision_digest_enabled", true),
            (.digestBatch(15), "supervision_batch_minutes", 15),
            (.digestTodoInterval(7), "supervision_todo_interval_minutes", 7),
            (.digestDedupWindow(9), "supervision_dedup_window_minutes", 9),
            (.closeEndedTerminals(true), "close_ended_terminals", true),
            (.herdrTerminalReclaim(false), "herdr_terminal_reclaim", false),
            (.herdrTerminalGrace(15), "herdr_terminal_grace_minutes", 15),
            (.idleHours(0), "idle_close_hours", 0), (.archiveDays(30), "archive_closed_days", 30),
            (.naming(false), "agent_auto_naming", false), (.namingMax(1000), "agent_auto_naming_max", 1000),
            (.namingInterval(24), "agent_auto_naming_interval_hours", 24),
        ]
        for (change, key, value) in cases {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/assistant", json: Self.state)
            hub.on("PUT", "/api/v1/assistant") { req in
                var echoed = Self.object(Data(Self.state.utf8))
                for (k, v) in Self.object(req.body) { echoed[k] = v }
                return try JSONSerialization.data(withJSONObject: echoed)
            }
            let seen = Seen()
            let page = page(hub, seen: seen)
            await page.load()
            await page.set(change)
            let sent = hub.sent("PUT", "/api/v1/assistant")
            let b = Self.object(sent.first?.body)
            #expect(sent.count == 1 && b.count == 1 && b.keys.first == key, "\(key): \(b)")
            #expect(Self.norm(b[key]) == Self.norm(value), "\(key)")
            // The default's manager, named: the hub takes the session-name settings only so.
            #expect(sent.first?.headers[APIClient.managerHeader] == "assistant", "\(key)")
            #expect(Self.norm(Self.wire(page.state)[key]) == Self.norm(value), "\(key) kept")
            #expect(seen.saved.count == 1 && seen.toasts.isEmpty, "\(key)")
        }
    }

    @Test func aRefusedChangePutsTheHubsValueBack() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        hub.on("PUT", "/api/v1/assistant") { _ in throw APIError(status: 400, message: "idle_close_hours must be 0–8760") }
        let seen = Seen()
        let page = page(hub, seen: seen)
        await page.load()
        await page.set(.idleHours(9000))
        #expect(page.state?.idleCloseHours == 12)
        #expect(seen.toasts.map(\.style) == [.error] && seen.saved.isEmpty)
        #expect(page.saving.isEmpty)
    }

    @Test func theHubsAnswerWinsOverWhatWasAsked() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        // A hub that keeps another value than the one asked for (it clamps, or another device changed it meanwhile).
        hub.on("PUT", "/api/v1/assistant", json: Self.state.replacingOccurrences(of: #""archive_closed_days":3"#, with: #""archive_closed_days":7"#))
        let page = page(hub)
        await page.load()
        await page.set(.archiveDays(30))
        #expect(page.state?.archiveClosedDays == 7)
    }

    @Test func orchestrationPolicyRollsBackOnUnconfirmedOrMismatchedManagerEcho() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        hub.on("PUT", "/api/v1/assistant", json: Self.state)
        let seen = Seen()
        let page = page(hub, seen: seen)
        await page.load()
        await page.set(.orchestrationPolicy("autonomous", confirmAutonomous: true))
        #expect(page.state?.orchestrationPolicy == "guided")
        #expect(seen.toasts.map(\.style) == [.error] && seen.saved.isEmpty)
        #expect(page.saving.isEmpty)

        hub.on("PUT", "/api/v1/assistant", json: Self.state
            .replacingOccurrences(of: #""manager":"assistant""#, with: #""manager":"other""#)
            .replacingOccurrences(of: #""orchestration_policy":"guided""#, with: #""orchestration_policy":"autonomous""#))
        await page.set(.orchestrationPolicy("autonomous", confirmAutonomous: true))
        #expect(page.state?.orchestrationPolicy == "guided")
        #expect(seen.toasts.count == 2 && seen.saved.isEmpty)
        #expect(page.saving.isEmpty)
    }

    /// Full Autonomy (#26391): the second of two tiers (#29028); only the owner's confirmation sends `confirm_autonomous: true`.
    @Test func fullAutonomyIsTheSecondChoiceAndOnlyItsConfirmedWriteCarriesTheConfirmation() throws {
        #expect(AgentFollowUpText.orchestrationPolicies == ["guided", "autonomous"], "model_led is retired and never offered")
        #expect(AgentFollowUpText.orchestrationPolicyLabel("autonomous") != "autonomous", "a word, not the wire value")
        func sent(_ change: AgentFollowUpModel.Change) throws -> [String: Any] {
            Self.object(try JSONEncoder().encode(change.body))
        }
        let up = try sent(.orchestrationPolicy("autonomous", confirmAutonomous: true))
        #expect(up.count == 2 && up["orchestration_policy"] as? String == "autonomous" && up["confirm_autonomous"] as? Bool == true)
        for down in ["guided"] {
            let b = try sent(.orchestrationPolicy(down))
            #expect(b.count == 1 && b["orchestration_policy"] as? String == down, "\(down): \(b)")
            // A confirmation is never attached to another tier, even if asked.
            let asked = try sent(.orchestrationPolicy(down, confirmAutonomous: true))
            #expect(asked.count == 1 && asked["confirm_autonomous"] == nil, "\(down): \(asked)")
        }
        let unconfirmed = try sent(.orchestrationPolicy("autonomous"))
        #expect(unconfirmed.count == 1 && unconfirmed["confirm_autonomous"] == nil, "unconfirmed: the hub refuses it")
    }

    /// A page on the guided state whose PUT answers with Full Autonomy turned on.
    private func autonomousPage(_ hub: FakeHub, seen: Seen = Seen()) async -> AgentFollowUpModel {
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        hub.on("PUT", "/api/v1/assistant", json: Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#,
                                                                                   with: #""orchestration_policy":"autonomous""#))
        let page = page(hub, seen: seen)
        await page.load()
        return page
    }

    /// The one write the confirmation sends: Full Autonomy with `confirm_autonomous: true`, naming the assistant.
    private func expectOneConfirmedWrite(_ hub: FakeHub, _ page: AgentFollowUpModel, _ seen: Seen,
                                         sourceLocation: SourceLocation = #_sourceLocation) {
        let puts = hub.sent("PUT", "/api/v1/assistant")
        let b = Self.object(puts.first?.body)
        #expect(puts.count == 1 && b.count == 2, sourceLocation: sourceLocation)
        #expect(b["orchestration_policy"] as? String == "autonomous" && b["confirm_autonomous"] as? Bool == true, sourceLocation: sourceLocation)
        #expect(puts.first?.headers[APIClient.managerHeader] == "assistant", sourceLocation: sourceLocation)
        #expect(page.state?.orchestrationPolicy == "autonomous" && !page.autonomousConfirmShown && page.autonomousConfirmation == nil,
                sourceLocation: sourceLocation)
        #expect(seen.saved.count == 1 && seen.toasts.isEmpty, sourceLocation: sourceLocation)
    }

    /// Choosing Full Autonomy asks first: Cancel sends nothing, and its confirmation cannot be used afterwards.
    @Test func choosingFullAutonomyAsksBeforeAnyWriteAndCancelSendsNothing() async throws {
        let hub = FakeHub()
        let page = await autonomousPage(hub)

        await page.chooseOrchestrationPolicy("autonomous")
        let asked = try #require(page.autonomousConfirmation)
        #expect(page.autonomousConfirmShown)
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty && page.state?.orchestrationPolicy == "guided")
        // SwiftUI closes the alert, then Cancel's action runs.
        page.autonomousConfirmClosed()
        page.cancelAutonomous()
        #expect(!page.autonomousConfirmShown && page.autonomousConfirmation == nil)
        await page.confirmAutonomous(asked)
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty && page.state?.orchestrationPolicy == "guided", "cancelled: nothing sent")
    }

    /// SwiftUI writes `isPresented = false` before the button's action, whose task then runs: the confirmation it
    /// captured still sends the one write (#26456: the dismissal used to cancel it, so nothing was ever sent).
    @Test func confirmingAfterTheAlertClosedSendsTheConfirmedWrite() async throws {
        let hub = FakeHub()
        let seen = Seen()
        let page = await autonomousPage(hub, seen: seen)

        await page.chooseOrchestrationPolicy("autonomous")
        let asked = try #require(page.autonomousConfirmation)
        page.autonomousConfirmClosed()
        #expect(!page.autonomousConfirmShown && page.autonomousConfirmation == asked, "closing answers nothing")
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty)
        await page.confirmAutonomous(asked)
        expectOneConfirmedWrite(hub, page, seen)

        // The same confirmation again, or a late dismissal, sends nothing more.
        await page.confirmAutonomous(asked)
        page.autonomousConfirmClosed()
        #expect(hub.sent("PUT", "/api/v1/assistant").count == 1, "a confirmation is used once")
    }

    /// The other order, the button's task before the dismissal, sends the same single write.
    @Test func confirmingBeforeTheAlertClosedSendsTheConfirmedWriteOnce() async throws {
        let hub = FakeHub()
        let seen = Seen()
        let page = await autonomousPage(hub, seen: seen)

        await page.chooseOrchestrationPolicy("autonomous")
        let asked = try #require(page.autonomousConfirmation)
        await page.confirmAutonomous(asked)
        page.autonomousConfirmClosed()
        expectOneConfirmedWrite(hub, page, seen)
        await page.confirmAutonomous(asked)
        #expect(hub.sent("PUT", "/api/v1/assistant").count == 1, "a confirmation is used once")
    }

    /// Only the confirmation the alert was shown with counts: a made-up one, or one from an earlier alert, sends nothing.
    @Test func aForgedOrEarlierConfirmationSendsNothing() async throws {
        let hub = FakeHub()
        let seen = Seen()
        let page = await autonomousPage(hub, seen: seen)

        await page.confirmAutonomous(AgentFollowUpModel.AutonomousConfirmation())
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty, "nothing was asked")

        await page.chooseOrchestrationPolicy("autonomous")
        let first = try #require(page.autonomousConfirmation)
        page.autonomousConfirmClosed()
        // The alert went without an answer; asking again replaces the first confirmation.
        await page.chooseOrchestrationPolicy("autonomous")
        let second = try #require(page.autonomousConfirmation)
        #expect(first != second && page.autonomousConfirmShown)
        await page.confirmAutonomous(first)
        await page.confirmAutonomous(AgentFollowUpModel.AutonomousConfirmation())
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty && page.autonomousConfirmation == second)
        await page.confirmAutonomous(second)
        page.autonomousConfirmClosed()
        expectOneConfirmedWrite(hub, page, seen)
    }

    /// A confirmation left by an alert that closed without an answer is dropped by a reload or another choice.
    @Test func aReloadOrAnotherChoiceDropsALeftoverConfirmation() async throws {
        let hub = FakeHub()
        let page = await autonomousPage(hub)
        await page.chooseOrchestrationPolicy("autonomous")
        let left = try #require(page.autonomousConfirmation)
        page.autonomousConfirmClosed()
        await page.load()
        #expect(page.autonomousConfirmation == nil)
        await page.confirmAutonomous(left)
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty, "reloaded: nothing sent")

        // From an older hub still on Model-led (shown as Guided), Guided saves at once and drops the leftover confirmation.
        let modelLed = Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#, with: #""orchestration_policy":"model_led""#)
        let other = FakeHub()
        other.on("GET", "/api/v1/assistant", json: modelLed)
        other.on("PUT", "/api/v1/assistant", json: Self.state)
        let switching = self.page(other)
        await switching.load()
        await switching.chooseOrchestrationPolicy("autonomous")
        let stale = try #require(switching.autonomousConfirmation)
        switching.autonomousConfirmClosed()
        await switching.chooseOrchestrationPolicy("guided")
        #expect(switching.autonomousConfirmation == nil && switching.state?.orchestrationPolicy == "guided")
        await switching.confirmAutonomous(stale)
        let puts = other.sent("PUT", "/api/v1/assistant")
        #expect(puts.count == 1 && Self.object(puts.first?.body)["confirm_autonomous"] == nil, "only the Guided write")
    }

    /// Stepping down from Full Autonomy is one tap: no confirmation, no `confirm_autonomous`.
    @Test func steppingDownFromFullAutonomySavesAtOnce() async throws {
        let autonomous = Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#, with: #""orchestration_policy":"autonomous""#)
        for target in ["guided"] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/assistant", json: autonomous)
            hub.on("PUT", "/api/v1/assistant", json: autonomous.replacingOccurrences(of: #""orchestration_policy":"autonomous""#,
                                                                                     with: #""orchestration_policy":"\#(target)""#))
            let seen = Seen()
            let page = page(hub, seen: seen)
            await page.load()
            await page.chooseOrchestrationPolicy(target)
            let b = Self.object(hub.sent("PUT", "/api/v1/assistant").first?.body)
            #expect(hub.sent("PUT", "/api/v1/assistant").count == 1 && b.count == 1 && b["orchestration_policy"] as? String == target, "\(target)")
            #expect(!page.autonomousConfirmShown && page.autonomousConfirmation == nil, "\(target)")
            #expect(page.state?.orchestrationPolicy == target && seen.toasts.isEmpty, "\(target)")
        }
    }

    /// Two tiers (#29028): an older hub's `model_led` is shown as Guided; the notice and the switches decode; choosing
    /// Guided there writes `guided`; the model_led bundle route is never asked for.
    @Test func anOlderHubsModelLedShowsAsGuidedAndTheRetiredNoticeDecodes() async throws {
        #expect(AgentFollowUpText.displayedPolicy("model_led") == "guided")
        #expect(AgentFollowUpText.displayedPolicy("guided") == "guided" && AgentFollowUpText.displayedPolicy("autonomous") == "autonomous")
        #expect(AgentFollowUpText.displayedPolicy("custom_future") == "custom_future")

        let migrated = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.state
            .replacingOccurrences(of: #""orchestration_policy":"guided""#,
                                  with: #""orchestration_policy":"guided","orchestration_policy_notice":"model_led_retired""#).utf8))
        #expect(migrated.orchestrationPolicyNotice == AgentFollowUpText.modelLedRetiredNotice)
        #expect(Self.wire(migrated)["orchestration_policy_notice"] as? String == "model_led_retired")
        let plain = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.state.utf8))
        #expect(plain.orchestrationPolicyNotice == nil && plain.promptRuntimeSlim == nil, "an older hub sends neither")

        let modelLed = Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#, with: #""orchestration_policy":"model_led""#)
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: modelLed)
        hub.on("PUT", "/api/v1/assistant", json: Self.state)
        let seen = Seen()
        let page = page(hub, seen: seen)
        await page.load()
        await page.chooseOrchestrationPolicy("model_led")
        #expect(hub.sent("PUT", "/api/v1/assistant").isEmpty, "model_led is never written")
        await page.chooseOrchestrationPolicy("guided")
        let b = Self.object(hub.sent("PUT", "/api/v1/assistant").first?.body)
        #expect(b.count == 1 && b["orchestration_policy"] as? String == "guided")
        #expect(page.state?.orchestrationPolicy == "guided" && seen.toasts.isEmpty)
        #expect(hub.sent("GET", "/api/v1/assistant/settings/model-led-bundle").isEmpty)
    }

    /// The prompt-slimming switches (#29028): read-only when on under Full Autonomy; a saved false an older hub lets win
    /// there stays editable; a tier change takes the effective values the hub answers with.
    @Test func promptSlimSwitchesLockOnlyWhenOnUnderFullAutonomy() async throws {
        func state(_ policy: String, runtime: Bool, dedup: Bool, worker: Bool) throws -> APIClient.AssistantState {
            try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(Self.state.replacingOccurrences(
                of: #""orchestration_policy":"guided""#,
                with: #""orchestration_policy":"\#(policy)","prompt_runtime_slim":\#(runtime),"prompt_context_dedup":\#(dedup),"prompt_worker_slim":\#(worker)"#).utf8))
        }
        let guided = try state("guided", runtime: true, dedup: false, worker: true)
        #expect(AgentFollowUpText.PromptSlim.allCases.map { $0.locked(in: guided) } == [false, false, false])
        #expect(AgentFollowUpText.PromptSlim.allCases.map { $0.value(in: guided) } == [true, false, true])
        let autonomous = try state("autonomous", runtime: true, dedup: true, worker: true)
        #expect(AgentFollowUpText.PromptSlim.allCases.map { $0.locked(in: autonomous) } == [true, true, true])
        let olderHub = try state("autonomous", runtime: true, dedup: false, worker: true)
        #expect(AgentFollowUpText.PromptSlim.allCases.map { $0.locked(in: olderHub) } == [true, false, true])
        let modelLed = try state("model_led", runtime: true, dedup: true, worker: true)
        #expect(AgentFollowUpText.PromptSlim.allCases.map { $0.locked(in: modelLed) } == [false, false, false])

        let onAutonomous = Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#,
            with: #""orchestration_policy":"autonomous","prompt_runtime_slim":true,"prompt_context_dedup":true,"prompt_worker_slim":true"#)
        let backToGuided = Self.state.replacingOccurrences(of: #""orchestration_policy":"guided""#,
            with: #""orchestration_policy":"guided","prompt_runtime_slim":false,"prompt_context_dedup":true,"prompt_worker_slim":false"#)
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: onAutonomous)
        hub.on("PUT", "/api/v1/assistant", json: backToGuided)
        let page = page(hub)
        await page.load()
        await page.chooseOrchestrationPolicy("guided")
        let s = try #require(page.state)
        #expect(s.orchestrationPolicy == "guided" && s.promptRuntimeSlim == false && s.promptContextDedup == true && s.promptWorkerSlim == false)
    }

    @Test func orchestrationPolicyPreservesUnknownFutureValueAndHidesWhenBlank() throws {
        let future = try JSON.decoder.decode(APIClient.AssistantState.self,
                                             from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"orchestration_policy":"custom_future"}"#.utf8))
        #expect(future.orchestrationPolicy == "custom_future")
        #expect(AgentFollowUpModel.offered(future))
        #expect(AgentFollowUpText.orchestrationPolicyLabel("custom_future") == "custom_future")

        let blank = try JSON.decoder.decode(APIClient.AssistantState.self,
                                            from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"orchestration_policy":""}"#.utf8))
        #expect(!AgentFollowUpModel.offered(blank))
    }

    @Test func defaultPermissionRollsBackWhenTheHubDoesNotConfirmIt() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state)
        hub.on("PUT", "/api/v1/assistant", json: Self.state.replacingOccurrences(of: "     \"default_permission_mode\":\"default\",\n", with: ""))
        let seen = Seen()
        let page = page(hub, seen: seen)
        await page.load()
        await page.set(.defaultPermission("bypassPermissions"))
        #expect(page.state?.defaultPermissionMode == "default")
        #expect(seen.toasts.map(\.style) == [.error] && seen.saved.isEmpty)
        #expect(page.saving.isEmpty)
    }

    @Test func defaultPermissionAloneDoesNotOfferAgentFollowUp() throws {
        let json = #"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"default_permission_mode":"default"}"#
        let state = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(json.utf8))
        #expect(state.defaultPermissionMode == "default")
        #expect(!AgentFollowUpModel.offered(state), "Default Permissions lives in Settings › Agent and Direction, not on the Agent Follow-Up page")
    }

    @Test func anotherAssistantsPageNamesThatOne() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/assistant", json: Self.state.replacingOccurrences(of: #""manager":"assistant""#, with: #""manager":"work""#))
        hub.on("PUT", "/api/v1/assistant", json: Self.state)
        let page = page(hub, shown: "work")
        await page.load()
        await page.set(.agentTasks(true))
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == ["work", "work"])
    }

    @Test func sessionNamesNeedAllThreeSettingsAndTheManager() async throws {
        for json in [Self.state.replacingOccurrences(of: #""manager":"assistant","#, with: ""),
                     Self.state.replacingOccurrences(of: #","agent_auto_naming_interval_hours":0"#, with: "")] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/assistant", json: json)
            let page = page(hub)
            await page.load()
            #expect(page.state != nil && !page.namesShown)
        }
    }

    @Test func theMenusSayTheirValuesPlainly() {
        let never = "never"
        #expect(AgentFollowUpText.hours(0, never: never) == never)
        #expect(AgentFollowUpText.hours(12, never: never) == Duration.seconds(12 * 3600).formatted(.units(allowed: [.hours], width: .wide)))
        #expect(AgentFollowUpText.hours(48, never: never) == Duration.seconds(48 * 3600).formatted(.units(allowed: [.days], width: .wide)))
        #expect(AgentFollowUpText.hours(168, never: never) == Duration.seconds(168 * 3600).formatted(.units(allowed: [.weeks], width: .wide)))
        #expect(AgentFollowUpText.days(0, never: never) == never)
        #expect(AgentFollowUpText.names(1000) == String(localized: "Unlimited [Agent Follow-Up]"))
        #expect(AgentFollowUpText.names(5) == 5.formatted())
        // A value set elsewhere is a choice of its own, in order; a preset is not listed twice.
        #expect(AgentFollowUpText.choices([0, 12, 24], current: 36) == [0, 12, 24, 36])
        #expect(AgentFollowUpText.choices([0, 12, 24], current: 12) == [0, 12, 24])
        #expect(AgentFollowUpText.namePresets == [1, 3, 5, 10, 1000])
    }
}
