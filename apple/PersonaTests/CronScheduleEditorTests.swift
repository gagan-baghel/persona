#if os(iOS) && canImport(PersonaNavigationSchedules)
import Foundation
import PersonaNavigationSchedules
import Testing
@testable import Persona

@MainActor @Suite(.serialized) struct CronScheduleEditorTests {
    private static let previewPath = "/api/v1/assistant/tasks/cron"

    @Test func preservesComplexCustomExpressionUntouchedOnOpenAndAllowsNonScheduleSave() async {
        let hub = FakeHub()
        hub.on("GET", Self.previewPath) { req in
            #expect(req.query["cron"] == "  */30 9-18 * * MON-FRI  ")
            return Data(#"{"cron":"*/30 9-18 * * MON-FRI","text":"Every 30 minutes, 09:00-18:59, Mon-Fri","timezone":"Asia/Shanghai","next_runs":["2026-12-06T09:00:00+08:00"]}"#.utf8)
        }

        let model = CronScheduleEditorModel()
        model.debounceDuration = .zero
        let raw = "  */30 9-18 * * MON-FRI  "
        model.configure(initialExpression: raw, savedExpression: raw, isCreating: false, canAuthor: true, api: hub.client)
        #expect(model.expression == raw, "Opening a custom Cron expression must not normalize it")
        #expect(model.advancedExpanded)
        #expect(model.activeKind == .custom)
        #expect(model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: hub.client))

        await model.waitForPreview()
        #expect(model.preview?.timezone == "Asia/Shanghai")
        #expect(model.preview?.nextRuns.count == 1)
        #expect(model.previewError == nil)
    }

    @Test func visualPresetsCompileAndSurfacePresetErrors() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.previewPath) { req in
            let expr = req.query["cron"] ?? ""
            return Data(#"{"cron":"\#(expr)","text":"Preview","timezone":"UTC","next_runs":["2026-12-06T09:00:00Z"]}"#.utf8)
        }

        let model = CronScheduleEditorModel()
        model.debounceDuration = .zero
        model.configure(initialExpression: "0 9 * * *", savedExpression: "", isCreating: true, canAuthor: true, api: hub.client)
        #expect(model.activeKind == .daily)
        #expect(!model.advancedExpanded)

        let weekly = model.applyPreset(.weekly(try #require(CronTime(hour: 8, minute: 30)), [.monday, .friday]), canAuthor: true, api: hub.client)
        #expect(weekly == "30 8 * * 1,5")
        #expect(model.activeKind == .weekly)

        let monthly = model.applyPreset(.monthly(try #require(CronTime(hour: 10, minute: 0)), day: 31), canAuthor: true, api: hub.client)
        #expect(monthly == "0 10 31 * *")
        #expect(model.activeKind == .monthly)

        let hourly = model.applyPreset(.interval(.hours(2, minute: 15)), canAuthor: true, api: hub.client)
        #expect(hourly == "15 */2 * * *")
        #expect(model.activeKind == .interval)

        let minutes = model.applyPreset(.interval(.minutes(15)), canAuthor: true, api: hub.client)
        #expect(minutes == "*/15 * * * *")
        #expect(model.activeKind == .interval)

        await model.waitForPreview()
        #expect(model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: hub.client))

        // Invalid preset does not overwrite the expression and reports typed CronPresetError.
        let bad = model.applyPreset(.weekly(try #require(CronTime(hour: 9, minute: 0)), []), canAuthor: true, api: hub.client)
        #expect(bad == nil)
        #expect(model.presetError == .weekdaysRequired)
        #expect(model.expression == "*/15 * * * *")
    }

    @Test func localValidationBlocksPreviewAndSaveWithTypedMessages() async {
        let hub = FakeHub()
        hub.on("GET", Self.previewPath, json: #"{"cron":"","text":"","timezone":"UTC","next_runs":[]}"#)

        let model = CronScheduleEditorModel()
        model.debounceDuration = .zero

        for invalid in ["", "TZ=UTC 0 9 * * *", "@every 10m", "@reboot", "0 9 * *", "61 9 * * *", "*/2 * * * *", "0 0 31 2 *"] {
            model.updateExpression(invalid, canAuthor: true, api: hub.client)
            #expect(model.localValidationError != nil, "Expected local error for \(invalid)")
            if let error = model.localValidationError {
                #expect(!CronScheduleText.validationMessage(error).isEmpty)
            }
            #expect(!model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: hub.client))
            #expect(model.advancedExpanded)
        }
        #expect(hub.sent("GET", Self.previewPath).isEmpty, "Locally invalid expressions should not hit the preview endpoint")
    }

    @Test func previewMatchesBothInputAndAssistantScopeBeforeEnablingSave() async {
        let hub = FakeHub()
        let gate = PreviewGate()
        hub.onAsync("GET", Self.previewPath) { _ in await gate.wait() }

        let assistantA = hub.client.showing("mgr-a")
        let assistantB = hub.client.showing("mgr-b")

        let model = CronScheduleEditorModel()
        model.debounceDuration = .zero
        model.configure(initialExpression: "0 9 * * 1-5", savedExpression: "", isCreating: true, canAuthor: true, api: assistantA)
        #expect(model.isChecking)
        #expect(!model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: assistantA))

        await gate.arrived()
        gate.resume(Data(#"{"cron":"0 9 * * 1-5","text":"At 09:00, Mon-Fri","timezone":"UTC","next_runs":["2026-12-07T09:00:00Z"]}"#.utf8))
        await model.waitForPreview()

        #expect(model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: assistantA))
        #expect(!model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: assistantB),
                "Preview from assistant A must not enable Save for assistant B")
    }

    @Test func serverPreviewErrorBlocksSaveUntilValid() async {
        let hub = FakeHub()
        hub.on("GET", Self.previewPath) { _ in throw APIError(status: 400, message: "Invalid cron expression") }

        let model = CronScheduleEditorModel()
        model.debounceDuration = .zero
        model.configure(initialExpression: "0 9 * * 1-5", savedExpression: "", isCreating: true, canAuthor: true, api: hub.client)
        await model.waitForPreview()

        #expect(model.preview == nil)
        #expect(model.previewError == "Invalid cron expression")
        #expect(!model.canSave(isCronRepeat: true, canAuthor: true, currentAPI: hub.client))
    }

    @Test func taskCronFeatureGatingAndIntervalCompatibility() throws {
        let blank = AssistantRoutineTemplate.blank
        var existingCron = APIClient.ScheduledTask(id: "c1", title: "Weekly", prompt: "Report", repeats: .cron)
        existingCron.cron = "0 10 * * 1"

        let withFeature: Set<String> = [APIClient.ScheduledTask.cronFeature]
        let withoutFeature: Set<String> = []

        #expect(AssistantTaskEditor.offersCron(hubFeatures: withFeature, task: blank))
        #expect(AssistantTaskEditor.canAuthorCron(hubFeatures: withFeature))
        #expect(!AssistantTaskEditor.offersCron(hubFeatures: withoutFeature, task: blank))
        #expect(!AssistantTaskEditor.canAuthorCron(hubFeatures: withoutFeature))
        #expect(AssistantTaskEditor.offersCron(hubFeatures: withoutFeature, task: existingCron))

        // On an older hub without task_cron, existing Cron tasks remain savable for non-schedule edits without calling preview.
        let model = CronScheduleEditorModel()
        model.configure(initialExpression: existingCron.cron, savedExpression: existingCron.cron, isCreating: false, canAuthor: false, api: nil)
        #expect(model.canSave(isCronRepeat: true, canAuthor: false, currentAPI: nil))

        // Switching from Cron back to elapsed Interval keeps `repeat: "interval"` clean and omits `cron` on save.
        var editorState = AssistantTaskEditor.EditorState(task: existingCron)
        editorState.setRepeat(.interval)
        let savedInterval = editorState.taskForSave()
        #expect(savedInterval.repeats == .interval)
        #expect(savedInterval.everyMinutes == 30)
        #expect(savedInterval.cron.isEmpty)
        let encoded = try JSONSerialization.jsonObject(with: JSONEncoder().encode(savedInterval)) as? [String: Any]
        #expect(encoded?["cron"] == nil)
        #expect(encoded?["repeat"] as? String == "interval")
    }

    private final class PreviewGate {
        private var continuation: CheckedContinuation<Data, Never>?
        private var arrival: CheckedContinuation<Void, Never>?

        func wait() async -> Data {
            await withCheckedContinuation { cont in
                continuation = cont
                arrival?.resume()
                arrival = nil
            }
        }

        func arrived() async {
            if continuation == nil {
                await withCheckedContinuation { arrival = $0 }
            }
        }

        func resume(_ data: Data) {
            continuation?.resume(returning: data)
            continuation = nil
        }
    }
}
#endif
