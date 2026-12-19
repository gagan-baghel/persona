import AVFoundation
import Contacts
import CoreLocation
import EventKit
import Foundation
import HealthKit
import Photos
import UserNotifications
import PersonaWire

// MARK: - Authorization

/// What the user has allowed for one group of phone data.
enum PhoneAuthStatus: String, Sendable {
    case notDetermined, granted, denied, limited, notNeeded, unavailable

    var isUsable: Bool { self == .granted || self == .limited || self == .notNeeded }

    var title: String {
        switch self {
        case .notDetermined: String(localized: "Not Allowed Yet")
        case .granted: String(localized: "Allowed [Phone Tool Registry 521e65]")
        case .denied: String(localized: "Denied")
        case .limited: String(localized: "Limited [Phone Tool Registry 027f40]")
        case .notNeeded: String(localized: "Not Needed")
        case .unavailable: String(localized: "Unavailable")
        }
    }
}

/// Everything the registry knows about permissions, so the settings screen and
/// the tools agree on one answer.
enum PhoneAuthorization {
    static func status(_ source: PhoneDataSource) -> PhoneAuthStatus {
        switch source {
        case .contacts: ContactsAccess.status()
        case .calendar: CalendarAccess.status()
        case .reminders: CalendarAccess.reminderStatus()
        case .location: LocationAccess.status()
        case .health: HealthAccess.cachedStatus()
        case .photos: PhotosAccess.status()
        case .notifications: NotificationsAccess.cachedStatus()
        case .device, .clipboard: .notNeeded
        case .alarms, .messages, .calls, .shortcuts, .media, .home: SystemAccess.status(source)
        }
    }

    static func request(_ source: PhoneDataSource) async -> PhoneAuthStatus {
        switch source {
        case .contacts: await ContactsAccess.request()
        case .calendar: await CalendarAccess.requestEvents()
        case .reminders: await CalendarAccess.requestReminders()
        case .location: await LocationAccess.request()
        case .health: await HealthAccess.request()
        case .photos: await PhotosAccess.request()
        case .notifications: await NotificationsAccess.request()
        case .device, .clipboard: .notNeeded
        case .alarms, .messages, .calls, .shortcuts, .media, .home: await SystemAccess.request(source)
        }
    }
}

// MARK: - Registry

/// The catalogue of `phone_*` tools Claude can call, and the single entry point
/// the WebSocket layer uses to run one.
enum PhoneToolRegistry {
    /// Every tool, whatever the user's toggles say. Tests walk this list.
    static var all: [PhoneTool] {
        ContactsTool.tools
            + CalendarTool.tools
            + RemindersTool.tools
            + LocationTool.tools
            + healthTools
            + PhotosTool.tools
            + DeviceTool.tools
            + ClipboardTool.tools
            + NotificationsTool.tools
            + MapsTool.tools
            + AlarmsTool.tools
            + MessagesTool.tools
            + CallTool.tools
            + ShortcutsTool.tools
            + MediaTool.tools
            + HomeTool.tools
    }

    /// A Mac has HealthKit's API but no health data: no health tools there.
    private static var healthTools: [PhoneTool] {
        #if os(iOS)
        // The generic type, sample, source, access and watch tools (#13740) are iPhone only.
        HealthTool.tools + WorkoutTool.tools + HealthRecords.tools
        #elseif os(visionOS)
        HealthTool.tools + WorkoutTool.tools
        #else
        []
        #endif
    }

    /// The tool definitions announced to the hub in `register_phone`; `eventKit`: calendar's and reminders'
    /// authorizations asked already (off the main thread, `CalendarAccess.statusesOffMain`). Each source is asked once.
    /// A source iOS hasn't asked about yet is offered when its first use asks (`PhoneDataSource.offered`, #7659).
    static func enabledSpecs(eventKit: (events: PhoneAuthStatus, reminders: PhoneAuthStatus)? = nil) -> [ToolSpec] {
        var active: [PhoneDataSource: Bool] = [:]
        func usable(_ source: PhoneDataSource) -> Bool {
            if let known = active[source] { return known }
            let status = switch (source, eventKit) {
            case (.calendar, let ek?): ek.events
            case (.reminders, let ek?): ek.reminders
            default: PhoneAuthorization.status(source)
            }
            let now = source.isEnabled && source.offered(status)
            active[source] = now
            return now
        }
        return all.filter { usable($0.source) }.map(\.spec)
    }

    /// Current permission state of one data source, for the settings screen.
    static func authorizationStatus(_ source: PhoneDataSource) -> PhoneAuthStatus {
        PhoneAuthorization.status(source)
    }

    /// Asks the system for access; the settings screen calls this from its
    /// toggle or button.
    static func requestAccess(_ source: PhoneDataSource) async -> PhoneAuthStatus {
        await PhoneAuthorization.request(source)
    }

    /// The hub's `phoneConfirmedTools` (server/internal/hub/hub.go), including tools this phone may not offer, so the
    /// check below says what the hub says. A tool outside this list is never autonomous.
    nonisolated static let hubConfirmedTools: Set<String> = [
        "phone_calendar_create_event", "phone_calendar_update_event", "phone_calendar_delete_event",
        "phone_reminders_create", "phone_reminders_complete", "phone_reminders_update", "phone_reminders_delete",
        "phone_health_write_sample", "phone_alarm_create", "phone_timer_start", "phone_alarm_cancel",
        "phone_messages_compose", "phone_call_start", "phone_shortcuts_register",
        "phone_home_control", "phone_home_run_scene", "phone_contacts_create", "phone_contacts_update",
    ]

    /// Home controls that always ask, autonomous or not (the hub's list).
    nonisolated static let homeSecurityControls: Set<String> = ["lock", "door", "garage_door", "security_system"]

    /// The phone's own check before a call the hub marked `autonomous` skips the confirmation card (#26391; #26270 on Android):
    /// it mirrors the hub's `phoneToolAutonomousEligible` and never trusts the flag alone. Health access requests (an
    /// iOS permission sheet), clipboard writes of a file, and lock, door, garage door or security system controls
    /// always ask, as does an argument of the wrong type. Only the card is skipped: the source switch, iOS's permission
    /// dialog and the tool's own argument checks still apply.
    nonisolated static func autonomousEligible(name: String, args: JSONValue) -> Bool {
        if name == "phone_health_request_access" { return false }
        if name == "phone_clipboard_set" {
            guard case .object(let fields) = args else { return false }
            switch fields["file"] {
            case nil, .null?: return true
            case .string(let file)?: return file.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            default: return false
            }
        }
        guard hubConfirmedTools.contains(name) else { return false }
        if name == "phone_home_control" {
            // Stricter than the hub on a missing control: the tool refuses such a call anyway, so it may as well ask.
            guard case .object(let fields) = args, case .string(let control)? = fields["control"] else { return false }
            let normalized = control.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if homeSecurityControls.contains(normalized) { return false }
        }
        return true
    }

    /// Runs one tool call. Never throws: failures come back as an error result
    /// with a message meant for Claude and for the transcript on the phone.
    /// In order: the source's switch, the write's confirmation card, iOS's permission dialog for a source it hasn't
    /// asked about yet (`askOnFirstUse`), then the tool.
    /// `autonomous`: the hub's `tool_call` flag (full autonomy). The card is skipped only when the phone's own
    /// `autonomousEligible` agrees; nothing else is skipped, and no card is queued, so the call never waits behind one.
    static func call(
        name: String,
        args: JSONValue,
        autonomous: Bool = false,
        confirm: (String) async -> Bool
    ) async -> (content: [ToolContent], isError: Bool) {
        guard let tool = all.first(where: { $0.spec.name == name }) else {
            return ([.text("未知工具 / Unknown tool: \(name). 可用工具 / Available tools: \(enabledSpecs().map(\.name).joined(separator: ", ")).")], true) // i18n-ignore
        }
        guard tool.source.isEnabled else {
            return ([.text("“\(tool.source.title)” 已在手机上关闭 / The \(tool.source.rawValue) data source is turned off on the phone. " // i18n-ignore
                + "The user can enable it in Persona › Settings › Devices & Persona Server › This iPhone (设置 › 设备与 Persona 服务器 › 这台 iPhone).")], true) // i18n-ignore
        }
        // The card is only a question on iOS (no write is prepared by it), so an autonomous call skips building it too.
        let skipsCard = autonomous && autonomousEligible(name: name, args: args)
        if !skipsCard, let summary = tool.confirmation?(args) {
            let allowed = await confirm(summary)
            guard allowed else {
                return ([.text("The user declined on the phone.")], true)
            }
        }
        #if os(iOS)
        // After the card: a write the user turned down never asks iOS.
        if let refusal = await askOnFirstUse(tool.source) {
            return ([.text(refusal)], true)
        }
        #endif
        do {
            let content = try await tool.run(args)
            return (content.isEmpty ? [.text("完成 / Done.")] : content, false) // i18n-ignore
        } catch {
            return ([.text(ToolErrors.describe(error))], true)
        }
    }

    #if os(iOS)
    /// What a first use reads, whether Persona is in front, and the question (#7659): tests replace them, so no system
    /// dialog shows in a test run.
    static var accessStatus: (PhoneDataSource) async -> PhoneAuthStatus = { await currentStatus($0) }
    static var inFront: () -> Bool = { Foreground.isActive }
    static var askAccess: (PhoneDataSource) async -> PhoneAuthStatus = { await PhoneAuthorization.request($0) }

    /// The question on screen for each source: calls that arrive together wait for the same answer.
    private static var asking: [PhoneDataSource: Task<PhoneAuthStatus, Never>] = [:]

    /// The first use of a source iOS hasn't asked about (`PhoneDataSource.asksWhenUsed`, #7659): iOS shows its own
    /// permission dialog now, which it can only do while Persona is in front. nil: the call goes on; else what it answers.
    /// Either answer re-registers (`Notification.Name.phoneAccessAnswered`): a refused source leaves the hub's list.
    private static func askOnFirstUse(_ source: PhoneDataSource) async -> String? {
        guard source.asksWhenUsed else { return nil }
        if asking[source] == nil {
            guard await accessStatus(source) == .notDetermined else { return nil }
            guard inFront() else {
                return "Persona is not open on the iPhone, so iOS cannot ask the user for \(source.title) access yet. "
                    + "Ask the user to open Persona on the iPhone and try again: iOS asks once, then this works."
            }
        }
        let ask = askAccess
        let question = asking[source] ?? Task { await ask(source) } // another call may have asked while this one read
        asking[source] = question
        let answer = await question.value
        asking[source] = nil
        NotificationCenter.default.post(name: .phoneAccessAnswered, object: nil)
        return answer.isUsable ? nil : ToolErrors.describe(ToolFailure(.denied, source.title))
    }

    /// Calendar's and reminders' answers are read off the main thread, as the registration reads them (#1337).
    private static func currentStatus(_ source: PhoneDataSource) async -> PhoneAuthStatus {
        switch source {
        case .calendar: await CalendarAccess.statusesOffMain().events
        case .reminders: await CalendarAccess.statusesOffMain().reminders
        default: PhoneAuthorization.status(source)
        }
    }
    #endif
}

extension Notification.Name {
    /// A tool call asked iOS for a source's permission (#7659): the phone's registration follows the answer.
    static let phoneAccessAnswered: Notification.Name = Notification.Name("Persona.phoneAccessAnswered")
}
