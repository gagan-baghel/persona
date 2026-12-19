import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Persona › Scheduled Tasks: the rules in words, the times, and what runs next (docs/assistant/assistant.md).
@MainActor
struct AssistantScheduleTests {
    private func routine(_ time: String, _ days: [Int], enabled: Bool = true, next: Date? = nil) -> APIClient.ScheduledTask {
        var r = APIClient.ScheduledTask(id: "r", title: "早报", prompt: "x", time: time, weekdays: days, enabled: enabled)
        r.nextRun = next
        return r
    }

    @Test func rulesInWords() {
        #expect(AssistantScheduleText.sentence(routine("09:00", [1, 2, 3, 4, 5])) == "每个工作日 09:00")
        #expect(AssistantScheduleText.sentence(routine("21:30", [])) == "每天 21:30")
        #expect(AssistantScheduleText.sentence(routine("17:00", [5])) == "每周五 17:00")
        #expect(AssistantScheduleText.sentence(routine("08:15", [6, 7])) == "每个周末 08:15")
        #expect(AssistantScheduleText.sentence(routine("00:05", [1, 3])) == "每周一、三 00:05")
        #expect(AssistantScheduleText.sentence(.init(title: "巡检", prompt: "x", repeats: .interval, everyMinutes: 30)) == "每 30 分钟")
        #expect(AssistantScheduleText.every(120) == "每 2 小时")
        #expect(AssistantScheduleText.every(90) == "每 1 小时 30 分钟")
    }

    /// A cron task (hubs with task_cron, #4399): the hub's expression, its words and next runs come in; the list says the
    /// expression first, then the words; a save sends the expression back so the hub keeps it, and a task without one sends none.
    @Test func cronTasks() throws {
        let json = #"{"id":"c","title":"部署","prompt":"x","repeat":"cron","cron":"*/30 9-18 * * 1-5","cron_text":"每隔 30 分钟","enabled":true,"#
            + #""next_runs":["2026-11-12T09:00:00+08:00","2026-11-12T09:30:00+08:00"],"next_run":"2026-11-12T09:00:00+08:00","at":"0001-01-01T00:00:00Z"}"#
        let t = try JSON.decoder.decode(APIClient.ScheduledTask.self, from: Data(json.utf8))
        #expect(t.repeats == .cron && t.cron == "*/30 9-18 * * 1-5" && t.cronText == "每隔 30 分钟")
        #expect(t.nextRuns.count == 2 && t.nextRun == t.nextRuns.first && t.at == nil)
        #expect(AssistantScheduleText.sentence(t) == "*/30 9-18 * * 1-5 · 每隔 30 分钟")
        #expect(AssistantScheduleText.symbol(t) == "alarm")
        var bare = t
        bare.cronText = nil // the hub has no words for it
        #expect(AssistantScheduleText.sentence(bare) == "按计划 */30 9-18 * * 1-5")
        func body(_ t: APIClient.ScheduledTask) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(t)) as! [String: Any]
        }
        #expect(try body(t)["cron"] as? String == "*/30 9-18 * * 1-5")
        #expect(try body(t)["repeat"] as? String == "cron")
        #expect(try body(routine("09:00", []))["cron"] == nil, "a daily task sends no cron: an older hub never gets the field")
    }

    @Test func whatATaskRunsWith() {
        var t = APIClient.ScheduledTask(title: "巡检", prompt: "x", repeats: .interval, everyMinutes: 30)
        #expect(AssistantScheduleText.runsWith(t) == nil, "the defaults say nothing")
        t.launcher = "claude-fast"
        t.permissionMode = "acceptEdits"
        t.effort = "low"
        #expect(AssistantScheduleText.runsWith(t)?.text == "claude-fast · 允许编辑 · 思考低")
        #expect(AssistantScheduleText.runsWith(t)?.danger == false)
        t.permissionMode = "bypassPermissions"
        #expect(AssistantScheduleText.runsWith(t)?.danger == true)
    }

    /// Push When Done (#2676): "asked" comes from the hub and goes back; a hub that never sends it, or sends "", is Every Run, and
    /// such a task saves no `push` at all (an older hub never gets the field).
    @Test func pushRoundTrip() throws {
        func decode(_ push: String) throws -> APIClient.ScheduledTask {
            try JSON.decoder.decode(APIClient.ScheduledTask.self,
                                    from: Data(#"{"id":"p","title":"巡检","prompt":"x","repeat":"interval","every_minutes":30,"enabled":true\#(push)}"#.utf8))
        }
        func body(_ t: APIClient.ScheduledTask) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(t)) as! [String: Any]
        }
        let asked = try decode(",\"push\":\"asked\"")
        #expect(asked.pushesOnlyAsked)
        #expect(try body(asked)["push"] as? String == "asked")
        for old in ["", ",\"push\":\"\""] {
            let t = try decode(old)
            #expect(t.push == nil && !t.pushesOnlyAsked)
            #expect(try body(t)["push"] == nil, "left out: the hub keeps it")
        }
        var back = asked
        back.push = "" // switched back to Every Run
        #expect(try body(back)["push"] as? String == "")
    }

    /// The capsule row says "Pushes only when it alerts you" on its rule line, the plain row on a line of its own; the editor sees a switch to it as a change, and nil and "" as the same.
    @Test func pushOnTheRowAndInTheEditor() {
        var t = APIClient.ScheduledTask(id: "p", title: "巡检", prompt: "x", repeats: .interval, everyMinutes: 30)
        #expect(AssistantScheduleText.ruleLine(t) == "每 30 分钟")
        var asked = t
        asked.push = APIClient.ScheduledTask.pushAsked
        #expect(AssistantScheduleText.ruleLine(asked) == "每 30 分钟 · 只在提醒时推送")
        #expect(AssistantScheduleText.pushMark(t) == nil)
        #expect(AssistantScheduleText.rule(asked) == "每 30 分钟", "the plain row keeps the mark off its one-line rule")
        #expect(AssistantScheduleText.pushMark(asked) == "只在提醒时推送")
        #expect(!AssistantTaskEditor.same(t, asked))
        var every = t
        every.push = ""
        #expect(AssistantTaskEditor.same(t, every))
        t = APIClient.ScheduledTask(id: "f", title: "", prompt: "x", repeats: .once, at: .now.addingTimeInterval(600))
        t.push = APIClient.ScheduledTask.pushAsked
        #expect(AssistantScheduleText.ruleLine(t) == "一次 · 新对话 · 只在提醒时推送")
    }

    /// Newly created recurring tasks (daily, interval, cron) and templates default to "asked" and always encode `push` on
    /// POST (including "" when Every Run is chosen); new one-offs keep Every Run and omit "" on POST (#21168).
    @Test func templatesAndNewRecurringTasksDefaultToPushAsked() throws {
        func body(_ t: APIClient.ScheduledTask) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(t)) as! [String: Any]
        }

        #expect(AssistantRoutineTemplate.blank.push == APIClient.ScheduledTask.pushAsked)
        #expect(AssistantRoutineTemplate.blank.pushesOnlyAsked)
        #expect(try body(AssistantRoutineTemplate.blank)["push"] as? String == "asked")

        #expect(!AssistantRoutineTemplate.all.isEmpty)
        for template in AssistantRoutineTemplate.all {
            #expect(template.routine.push == APIClient.ScheduledTask.pushAsked, "\(template.routine.title) should default to asked")
            #expect(template.routine.pushesOnlyAsked)
            #expect(try body(template.routine)["push"] as? String == "asked")
        }

        for repeats in [APIClient.ScheduledTask.Repeat.daily, .interval, .cron] {
            let created = APIClient.ScheduledTask(title: "Watch", prompt: "Check", repeats: repeats)
            #expect(created.push == APIClient.ScheduledTask.pushAsked)
            #expect(try body(created)["push"] as? String == "asked")

            let explicitEvery = APIClient.ScheduledTask(title: "Brief", prompt: "Send", repeats: repeats, push: "")
            #expect(!explicitEvery.pushesOnlyAsked)
            #expect(try body(explicitEvery)["push"] as? String == "")

            var nilEvery = explicitEvery
            nilEvery.push = nil
            #expect(try body(nilEvery)["push"] as? String == "", "nil push on a new recurring task still sends explicit empty string")
        }

        let once = APIClient.ScheduledTask(title: "", prompt: "Remind me", repeats: .once, at: .now.addingTimeInterval(600))
        #expect(once.push == nil && !once.pushesOnlyAsked)
        #expect(try body(once)["push"] == nil, "new one-off pushing every run omits push")

        var onceEvery = once
        onceEvery.push = ""
        #expect(try body(onceEvery)["push"] == nil, "new one-off with empty push still omits push")

        var onceAsked = once
        onceAsked.push = APIClient.ScheduledTask.pushAsked
        #expect(try body(onceAsked)["push"] as? String == "asked")
    }

    /// While creating a new task, switching Repeat toggles the untouched push default between Every Run (once) and Only Its
    /// Alerts (recurring); once the user manually chooses Push When Done, their choice sticks across repeat switches (#21168).
    @Test func taskEditorPushDefaultsAndRepeatSwitching() throws {
        func body(_ t: APIClient.ScheduledTask) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(t)) as! [String: Any]
        }

        var state = AssistantTaskEditor.EditorState(task: AssistantRoutineTemplate.blank)
        #expect(state.creating && !state.pushTouched)
        #expect(state.draft.pushesOnlyAsked)

        state.setRepeat(.once)
        #expect(!state.draft.pushesOnlyAsked && state.draft.push == "")
        #expect(try body(state.taskForSave())["push"] == nil)

        state.setRepeat(.interval)
        #expect(state.draft.pushesOnlyAsked && state.draft.push == "asked")
        #expect(try body(state.taskForSave())["push"] as? String == "asked")

        state.setRepeat(.once)
        #expect(!state.draft.pushesOnlyAsked)

        state.setRepeat(.cron)
        #expect(state.draft.pushesOnlyAsked && state.draft.push == "asked")
        #expect(try body(state.taskForSave())["push"] as? String == "asked")

        // Manual choice sticks across further repeat switches and sends explicit "" on recurring POST.
        state.setPush("")
        #expect(state.pushTouched && !state.draft.pushesOnlyAsked)
        state.setRepeat(.daily)
        #expect(!state.draft.pushesOnlyAsked && state.draft.push == "")
        state.setRepeat(.interval)
        #expect(!state.draft.pushesOnlyAsked && state.draft.push == "")
        state.draft.title = "Morning brief"
        state.draft.prompt = "Send summary"
        #expect(try body(state.taskForSave())["push"] as? String == "")

        // Manual "asked" on a new one-off also sticks across switches and clears sessionID.
        var oneOff = APIClient.ScheduledTask(title: "", prompt: "Check build", repeats: .once, at: .now.addingTimeInterval(600))
        oneOff.sessionID = "s1"
        var onceState = AssistantTaskEditor.EditorState(task: oneOff)
        #expect(!onceState.draft.pushesOnlyAsked)
        onceState.setPush(APIClient.ScheduledTask.pushAsked)
        #expect(onceState.draft.pushesOnlyAsked && onceState.draft.sessionID == nil)
        onceState.setRepeat(.daily)
        onceState.setRepeat(.once)
        #expect(onceState.draft.pushesOnlyAsked)
        #expect(try body(onceState.taskForSave())["push"] as? String == "asked")
    }

    /// Editing an existing task never alters its push setting on repeat switches, omits `push` on PUT when unchanged, and
    /// hides the Push section on hubs without `task_push` for new tasks and legacy tasks (#21168).
    @Test func taskEditorEditingExistingTaskPreservesPushAndRespectsHubFeature() throws {
        func body(_ t: APIClient.ScheduledTask) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: JSONEncoder().encode(t)) as! [String: Any]
        }

        let legacy = try JSON.decoder.decode(APIClient.ScheduledTask.self,
                                             from: Data(#"{"id":"rt_old","title":"Legacy","prompt":"Daily report","repeat":"daily","time":"09:00","weekdays":[],"enabled":true}"#.utf8))
        #expect(legacy.push == nil && !legacy.pushesOnlyAsked)
        var legacyState = AssistantTaskEditor.EditorState(task: legacy)
        legacyState.setRepeat(.interval)
        #expect(legacyState.draft.push == nil && !legacyState.draft.pushesOnlyAsked)
        #expect(try body(legacyState.taskForSave())["push"] == nil)

        // Switching to asked and back to Every Run is still unchanged vs saved, so PUT omits push.
        legacyState.setPush(APIClient.ScheduledTask.pushAsked)
        legacyState.setPush("")
        legacyState.draft.title = "Legacy renamed"
        #expect(try body(legacyState.taskForSave())["push"] == nil)

        // Switching legacy to asked includes push on PUT.
        legacyState.setPush(APIClient.ScheduledTask.pushAsked)
        #expect(try body(legacyState.taskForSave())["push"] as? String == "asked")

        // Existing asked task keeps asked across repeat switches and omits push on PUT when unchanged.
        let asked = try JSON.decoder.decode(APIClient.ScheduledTask.self,
                                            from: Data(#"{"id":"rt_asked","title":"Watch","prompt":"Check","repeat":"daily","time":"09:00","weekdays":[],"enabled":true,"push":"asked"}"#.utf8))
        var askedState = AssistantTaskEditor.EditorState(task: asked)
        askedState.setRepeat(.once)
        #expect(askedState.draft.pushesOnlyAsked)
        #expect(try body(askedState.taskForSave())["push"] == nil)
        askedState.setPush("")
        #expect(try body(askedState.taskForSave())["push"] as? String == "")

        // Hub feature gating: hubs without task_push hide Push on new tasks and legacy tasks, but still show it for existing asked tasks.
        let withPush: Set<String> = [APIClient.ScheduledTask.pushFeature]
        let withoutPush: Set<String> = []
        #expect(AssistantTaskEditor.showsPush(hubFeatures: withPush, task: AssistantRoutineTemplate.blank))
        #expect(AssistantTaskEditor.showsPush(hubFeatures: withPush, task: legacy))
        #expect(AssistantTaskEditor.showsPush(hubFeatures: withPush, task: asked))
        #expect(!AssistantTaskEditor.showsPush(hubFeatures: withoutPush, task: AssistantRoutineTemplate.blank))
        #expect(!AssistantTaskEditor.showsPush(hubFeatures: withoutPush, task: legacy))
        #expect(AssistantTaskEditor.showsPush(hubFeatures: withoutPush, task: asked))
    }

    /// 17:00 is "17:00": the system's two-digit hour without AM/PM is 12-hour in a Chinese locale ("05:00").
    @Test func timesAre24Hour() {
        let d = Calendar.current.date(bySettingHour: 17, minute: 5, second: 0, of: .now)!
        #expect(AssistantScheduleText.hm(d) == "17:05")
        #expect(AssistantScheduleText.moment(d) == "今天 17:05")
    }

    /// A daily rule's time reads like the next run under it (#7499): one clock on a row, with no part of the day. Anything that
    /// is not a time of day stays as it came.
    @Test func ruleTimeReadsLikeTheNextRun() {
        for (hhmm, hour, minute) in [("00:05", 0, 5), ("08:15", 8, 15), ("12:30", 12, 30), ("17:00", 17, 0), ("21:30", 21, 30)] {
            let next = Calendar.current.date(bySettingHour: hour, minute: minute, second: 0, of: .now)!
            #expect(AssistantScheduleText.clock(hhmm) == AssistantScheduleText.hm(next))
            #expect(AssistantScheduleText.sentence(routine(hhmm, [], next: next)).hasSuffix(" " + AssistantScheduleText.hm(next)))
        }
        #expect(AssistantScheduleText.clock("9:00") == "09:00")
        for odd in ["", "9", "24:00", "09:60", "09:", "a:b", "09:00:00"] {
            #expect(AssistantScheduleText.clock(odd) == odd)
        }
    }

    @Test func upcomingMergesEveryKindSoonestFirst() {
        let now = Date.now
        var off = routine("10:00", [], enabled: false, next: now.addingTimeInterval(60))
        off.id = "off"
        var f = APIClient.ScheduledTask(id: "f", title: "", prompt: "看看 CI\n细节", repeats: .once, at: now.addingTimeInterval(600))
        f.machineID = "m"
        f.sessionID = "s"
        var p = APIClient.ScheduledTask(id: "p", title: "巡检", prompt: "x", repeats: .interval, everyMinutes: 30)
        p.nextRun = now.addingTimeInterval(1200)
        let up = AssistantUpcoming.merge([routine("09:00", [], next: now.addingTimeInterval(7200)), off, f, p])
        #expect(up.map(\.id) == ["t-f", "t-p", "t-r"]) // the switched-off one is not coming up
        #expect(up[1].detail == "每 30 分钟")
        #expect(up[0].title == "看看 CI")
        #expect(up[0].key == SessionKey(machineID: "m", sessionID: "s"))
    }

    @Test func runDetail() {
        let due = Date(timeIntervalSince1970: 1_000_000)
        func run(_ late: TimeInterval, _ status: String = "ok", manual: Bool? = nil) -> APIClient.ScheduleRun {
            APIClient.ScheduleRun(id: "x", kind: "routine", refID: "r", title: "早报", due: due, at: due.addingTimeInterval(late),
                                  status: status, error: status == "failed" ? "offline" : nil, manual: manual)
        }
        #expect(AssistantRunText.detail(run(0.4)) == "准时")
        #expect(AssistantRunText.detail(run(21)) == "晚了 21 秒")
        #expect(AssistantRunText.detail(run(40 * 60)) == "晚了 40 分钟")
        #expect(AssistantRunText.detail(run(0, "failed")) == "offline")
        #expect(AssistantRunText.detail(run(0, manual: true)) == "手动运行")
    }

    @Test func scheduledRunPhaseClassifiesAllKnownUnknownAndLegacyValues() {
        #expect(ScheduledRunPhase.resolve(phase: "accepted", status: "ok") == .accepted)
        #expect(ScheduledRunPhase.resolve(phase: "running", status: "ok") == .running)
        #expect(ScheduledRunPhase.resolve(phase: "unconfirmed", status: "ok") == .unconfirmed)
        #expect(ScheduledRunPhase.resolve(phase: "succeeded", status: "ok") == .succeeded)
        #expect(ScheduledRunPhase.resolve(phase: "failed", status: "failed") == .failed)
        #expect(ScheduledRunPhase.resolve(phase: "skipped", status: "skipped") == .skipped)

        // Unknown future phases stay unresolved and are never misclassified as succeeded or failed.
        let future = ScheduledRunPhase.resolve(phase: "queued_remote", status: "ok")
        #expect(future == .unknown("queued_remote"))
        #expect(future.isUnresolved)
        #expect(future.isUncertain)
        #expect(!future.isConfirmedSuccess)
        #expect(!future.isDefiniteFailure)

        // delivery_unknown always yields .unconfirmed even if legacy status is ok/failed or phase is succeeded.
        #expect(ScheduledRunPhase.resolve(phase: "succeeded", status: "ok", deliveryUnknown: true) == .unconfirmed)
        #expect(ScheduledRunPhase.resolve(phase: nil, status: "failed", deliveryUnknown: true) == .unconfirmed)

        // Absent phase falls back to legacy status; legacy ok is .legacyRan (not confirmed success) unless quiet.
        let legacyOk = ScheduledRunPhase.resolve(phase: nil, status: "ok")
        #expect(legacyOk == .legacyRan)
        #expect(!legacyOk.isConfirmedSuccess && !legacyOk.isUnresolved && !legacyOk.isDefiniteFailure)
        #expect(ScheduledRunPhase.resolve(phase: nil, status: "ok", quiet: true) == .succeeded)
        #expect(ScheduledRunPhase.resolve(phase: "", status: "failed") == .failed)
        #expect(ScheduledRunPhase.resolve(phase: "  ", status: "skipped") == .skipped)
        #expect(ScheduledRunPhase.resolve(phase: nil, status: nil) == .unconfirmed)
    }

    @Test func runsBodyPrefersRunStatesAndFallsBackToLegacyRuns() throws {
        let withRunStates = #"""
        {
          "runs": [
            {"id":"r_done","kind":"routine","ref_id":"t1","title":"早报","due":"2026-12-05T09:00:00Z","at":"2026-12-05T09:00:02Z","status":"ok","phase":"succeeded","machine_id":"m1","session_id":"s_done"}
          ],
          "run_states": [
            {"id":"r_acc","kind":"routine","ref_id":"t1","title":"早报","due":"2026-12-05T10:00:00Z","at":"2026-12-05T10:00:01Z","status":"ok","phase":"accepted","machine_id":"m1","session_id":"s_acc"},
            {"id":"r_unk","kind":"routine","ref_id":"t2","title":"巡检","due":"2026-12-05T09:30:00Z","at":"2026-12-05T09:30:01Z","status":"failed","delivery_unknown":true,"origin_machine_id":"m_orig","origin_session_id":"s_orig"},
            {"id":"r_fut","kind":"routine","ref_id":"t3","title":"汇总","due":"2026-12-05T09:15:00Z","at":"2026-12-05T09:15:01Z","status":"ok","phase":"verifying_remote"},
            {"id":"r_done","kind":"routine","ref_id":"t1","title":"早报","due":"2026-12-05T09:00:00Z","at":"2026-12-05T09:00:02Z","status":"ok","phase":"succeeded","machine_id":"m1","session_id":"s_done"}
          ]
        }
        """#
        let decoded = try JSON.decoder.decode(APIClient.RunsBody.self, from: Data(withRunStates.utf8))
        #expect(decoded.effectiveRuns.map(\.id) == ["r_acc", "r_unk", "r_fut", "r_done"])
        #expect(decoded.effectiveRuns[0].resolvedPhase == .accepted)
        #expect(decoded.effectiveRuns[1].resolvedPhase == .unconfirmed)
        #expect(decoded.effectiveRuns[2].resolvedPhase == .unknown("verifying_remote"))
        #expect(decoded.effectiveRuns[3].resolvedPhase == .succeeded)

        // Legacy hub omits run_states: smoothly falls back to runs.
        let legacyOnly = #"""
        {
          "runs": [
            {"id":"r_leg","kind":"routine","ref_id":"t1","title":"早报","due":"2026-12-05T09:00:00Z","at":"2026-12-05T09:00:01Z","status":"ok","machine_id":"m1","session_id":"s1"}
          ]
        }
        """#
        let legacyDecoded = try JSON.decoder.decode(APIClient.RunsBody.self, from: Data(legacyOnly.utf8))
        #expect(legacyDecoded.runStates == nil)
        #expect(legacyDecoded.effectiveRuns.map(\.id) == ["r_leg"])
        #expect(legacyDecoded.effectiveRuns[0].resolvedPhase == .legacyRan)
    }

    @Test func taskDecodesLastPhaseAndLastPhaseAtWithoutEncodingThem() throws {
        let json = #"""
        {"id":"rt_1","title":"早报","prompt":"写早报","repeat":"daily","time":"09:00","weekdays":[1,2,3,4,5],"enabled":true,
         "machine_id":"m_orig","session_id":"s_orig",
         "last_run":"2026-12-04T09:00:00Z","last_status":"ok","last_phase":"running","last_phase_at":"2026-12-05T09:00:05Z"}
        """#
        let task = try JSON.decoder.decode(APIClient.ScheduledTask.self, from: Data(json.utf8))
        #expect(task.lastPhase == "running")
        #expect(task.lastPhaseAt != nil)
        #expect(task.effectiveLastRunAt == task.lastPhaseAt)
        #expect(task.resolvedLastPhase == .running)

        let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(task)) as! [String: Any]
        #expect(body["last_phase"] == nil && body["last_phase_at"] == nil)

        // Unresolved task summary with no execution session keeps its explicit source chat openable.
        let summary = try #require(AssistantScheduleText.lastRun(task, fallbackMachine: "m_fallback"))
        #expect(summary.phase == .running)
        #expect(summary.chatTarget == .init(key: SessionKey(machineID: "m_orig", sessionID: "s_orig"), isSource: true))
    }

    @Test func runChatTargetPrefersExecutionChatAndNeverGuessesSourceMachine() {
        let now = Date(timeIntervalSince1970: 1_796_463_000)
        let exec = APIClient.ScheduleRun(id: "1", kind: "routine", refID: "t1", title: "早报", due: now, at: now, status: "ok",
                                         machineID: nil, sessionID: "s_exec", phase: "running",
                                         originMachineID: "m_orig", originSessionID: "s_orig")
        #expect(exec.chatTarget(fallbackMachine: "m_fallback") == .init(key: SessionKey(machineID: "m_fallback", sessionID: "s_exec"), isSource: false))

        let source = APIClient.ScheduleRun(id: "2", kind: "routine", refID: "t1", title: "早报", due: now, at: now, status: "failed",
                                           deliveryUnknown: true, originMachineID: "m_orig", originSessionID: "s_orig")
        #expect(source.chatTarget(fallbackMachine: "m_fallback") == .init(key: SessionKey(machineID: "m_orig", sessionID: "s_orig"), isSource: true))

        // Missing origin_machine_id must not guess fallbackMachine for a source chat.
        let incompleteSource = APIClient.ScheduleRun(id: "3", kind: "routine", refID: "t1", title: "早报", due: now, at: now, status: "failed",
                                                     deliveryUnknown: true, originMachineID: nil, originSessionID: "s_orig")
        #expect(incompleteSource.chatTarget(fallbackMachine: "m_fallback") == nil)
    }

    @Test func onlyConfirmedSucceededPhaseEarnsSuccessIconAndHonestDetail() {
        let due = Date(timeIntervalSince1970: 1_000_000)
        func make(_ phase: String?, status: String = "ok", deliveryUnknown: Bool? = nil, quiet: Bool? = nil,
                  ownerSkipped: Bool? = nil, summary: String? = nil, error: String? = nil) -> APIClient.ScheduleRun {
            APIClient.ScheduleRun(id: "id", kind: "routine", refID: "r", title: "早报", due: due, at: due, status: status,
                                  error: error, phase: phase, deliveryUnknown: deliveryUnknown,
                                  ownerSkipped: ownerSkipped, quiet: quiet, summary: summary)
        }

        let succeeded = make("succeeded")
        #expect(AssistantRunText.symbol(succeeded).0 == Theme.Icon.successFilled)
        #expect(AssistantRunText.detail(succeeded) == "已完成 · 准时")

        let quietDone = make("succeeded", quiet: true, summary: "一切正常")
        #expect(AssistantRunText.symbol(quietDone).0 == Theme.Icon.successFilled)
        #expect(AssistantRunText.detail(quietDone) == "无事可报 · 一切正常")

        for nonSuccess in [
            make("accepted"),
            make("running"),
            make("unconfirmed"),
            make("future_phase"),
            make(nil, status: "ok"), // legacy ok
            make("failed", status: "failed", error: "offline"),
            make("skipped", status: "skipped", ownerSkipped: true),
            make("succeeded", deliveryUnknown: true),
        ] {
            #expect(AssistantRunText.symbol(nonSuccess).0 != Theme.Icon.successFilled,
                    "only confirmed succeeded should earn the success checkmark: \(nonSuccess.resolvedPhase)")
        }

        #expect(AssistantRunText.statusWord(make("accepted")) == "已接收")
        #expect(AssistantRunText.statusWord(make("running")) == "运行中")
        #expect(AssistantRunText.statusWord(make("unconfirmed")) == "结果未确认")
        #expect(AssistantRunText.statusWord(make("future_phase")) == "结果未确认")
        #expect(AssistantRunText.statusWord(make(nil, status: "ok")) == "已运行")
        #expect(AssistantRunText.statusWord(make("skipped", status: "skipped", ownerSkipped: true)) == "已由你跳过")
        #expect(AssistantRunText.detail(make("unconfirmed"), isSourceChat: true) == "结果未确认 · 打开来源对话")
    }
}
