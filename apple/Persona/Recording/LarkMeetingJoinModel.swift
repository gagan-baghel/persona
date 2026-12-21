#if os(iOS)
import Foundation
import Observation
import PersonaWire

// Sending the Persona Feishu meeting bot into one meeting the owner picks (phase 1,
// docs/protocol/protocol.md "Joining a Feishu meeting the owner picks",
// schema/wire/lark-meeting-join.schema.json).
//
// The hub is the source of truth:
// - Offered only while hello carries `lark_meeting_join` and the hub has not refused with
//   `forbidden` or `lark_meeting_join_off`.
// - Failure affordances come strictly from `retryable` and `action` (`password`,
//   `enable_permissions`, `none`), never mapped from `reason` on the client.
// - Waiting joins persist across relaunch with exactly `recording_id`, `name`, `give_up_at`,
//   `meeting_no`, and optional `event_id` — never the password.
// - Private calendar event titles stay strictly in-app (never notifications, widgets,
//   Live Activities, or logs).

/// Pure protocol helpers for Feishu meeting join validation, error decoding, and formatting.
nonisolated enum LarkMeetingJoinRules {
    static let feature = "lark_meeting_join"
    static let passwordMaxLength = 64
    /// Slightly above the hub's 45-second timeout for Feishu-backed join/upcoming/grant routes.
    static let requestTimeout: TimeInterval = 50
    static let waitingPollInterval: Duration = .seconds(15)
    static let grantPollInterval: Duration = .seconds(5)
    static let grantPollWindow: TimeInterval = 10 * 60
    static let cachePrefix = "lark-meeting-join"

    private static let allowedHosts = ["feishu.cn", "larksuite.com", "larkoffice.com"]

    private static let pathSegmentAllowed: CharacterSet = {
        var set = CharacterSet.urlPathAllowed
        set.remove(charactersIn: "/?#%")
        return set
    }()

    static func cacheKey(for hubGroup: String) -> String {
        hubGroup.isEmpty ? cachePrefix : "\(cachePrefix)-\(hubGroup)"
    }

    /// Percent-encodes an opaque identifier as a single URL path segment.
    static func encodePathSegment(_ raw: String) -> String {
        raw.addingPercentEncoding(withAllowedCharacters: pathSegmentAllowed) ?? raw
    }

    static func isAllowedMeetingHost(_ host: String) -> Bool {
        var normalized = host.lowercased()
        while normalized.hasSuffix(".") { normalized.removeLast() }
        return allowedHosts.contains { normalized == $0 || normalized.hasSuffix(".\($0)") }
    }

    private static func isNumberSeparator(_ ch: Character) -> Bool {
        ch == " " || ch == "-" || ch == "\t" || ch == "\u{00A0}"
    }

    /// Extracts the 9 meeting digits from typed digits (spaces, dashes, tabs, or NBSP allowed) or a
    /// pasted Feishu/Lark `/j/<9 digits>` link. Returns nil if invalid.
    static func extractDigits(from raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.contains("://") || trimmed.contains("/j/") {
            let candidate = trimmed.contains("://") ? trimmed : "https://" + trimmed
            guard let components = URLComponents(string: candidate),
                  let scheme = components.scheme?.lowercased(),
                  scheme == "http" || scheme == "https",
                  let host = components.host,
                  isAllowedMeetingHost(host) else { return nil }
            var path = components.path
            while path.hasSuffix("/") { path.removeLast() }
            let parts = path.split(separator: "/")
            guard parts.count >= 2, parts[parts.count - 2] == "j" else { return nil }
            let tail = String(parts[parts.count - 1])
            guard tail.count == 9, tail.allSatisfy(\.isASCII), tail.allSatisfy(\.isNumber) else { return nil }
            return tail
        }
        guard trimmed.allSatisfy({ ch in
            (ch.isASCII && ch.isNumber) || isNumberSeparator(ch)
        }) else { return nil }
        let digits = trimmed.filter(\.isNumber)
        return digits.count == 9 ? digits : nil
    }

    /// Normalizes a valid typed meeting number or pasted link for `LarkMeetingJoinRequest.meetingNo`.
    static func meetingNoForRequest(_ raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let digits = extractDigits(from: trimmed) else { return nil }
        if trimmed.contains("://") { return trimmed }
        return digits
    }

    /// Groups up to 9 digits into `123 456 789` for display.
    static func groupDigits(_ digits: String) -> String {
        let only = digits.filter { $0.isASCII && $0.isNumber }
        guard !only.isEmpty else { return digits }
        var out = ""
        for (idx, ch) in only.enumerated() {
            if idx > 0 && idx % 3 == 0 { out.append(" ") }
            out.append(ch)
        }
        return out
    }

    /// Formats the number input as the user types: groups up to 9 digits with allowed separators in
    /// threes, while leaving pasted links and over-long inputs (>9 digits) intact so invalid hints show.
    static func formatNumberField(_ raw: String) -> String {
        if raw.contains("://") || raw.contains("/j/") || raw.contains(".") { return raw }
        guard raw.allSatisfy({ ($0.isASCII && $0.isNumber) || isNumberSeparator($0) }) else { return raw }
        let digits = raw.filter { $0.isASCII && $0.isNumber }
        guard digits.count <= 9 else { return raw }
        return groupDigits(digits)
    }

    /// Clamps a meeting password to the protocol maximum (64 characters).
    static func clampPassword(_ raw: String) -> String {
        raw.count <= passwordMaxLength ? raw : String(raw.prefix(passwordMaxLength))
    }

    /// Fallback display title when joining by number without a calendar event title.
    static func defaultTitle(meetingNo: String) -> String {
        let formatted = extractDigits(from: meetingNo).map(groupDigits) ?? meetingNo
        return String(localized: "Meeting \(formatted) [Lark Meeting Join]")
    }

    /// Only `https://` links with a non-empty host are offered for the owner to open.
    static func safeExternalURL(_ raw: String?) -> URL? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty,
              let url = URL(string: trimmed),
              url.scheme?.lowercased() == "https",
              let host = url.host, !host.isEmpty else { return nil }
        return url
    }

    /// Decodes a `LarkMeetingJoinError` refusal body from an `APIError`, falling back to `fields["code"]`.
    static func decodeError(from error: Error) -> LarkMeetingJoinError? {
        guard let apiError = error as? APIError else { return nil }
        if let body = apiError.rawBody,
           let decoded = try? JSON.decoder.decode(LarkMeetingJoinError.self, from: body) {
            let hasCode: Bool
            if case .unknown(let raw) = decoded.code { hasCode = !raw.isEmpty } else { hasCode = true }
            if hasCode || !decoded.error.isEmpty {
                if !hasCode, let fallbackCode = apiError.code, !fallbackCode.isEmpty {
                    return LarkMeetingJoinError(error: decoded.error.isEmpty ? apiError.message : decoded.error,
                                                code: LarkMeetingJoinErrorCode(rawValue: fallbackCode))
                }
                return decoded
            }
        }
        if let code = apiError.code, !code.isEmpty {
            return LarkMeetingJoinError(error: apiError.message, code: LarkMeetingJoinErrorCode(rawValue: code))
        }
        return nil
    }

    /// Protocol rule: hide the Feishu meeting option on `forbidden` and `lark_meeting_join_off`.
    static func isFeatureHidden(by code: LarkMeetingJoinErrorCode) -> Bool {
        code == .forbidden || code == .larkMeetingJoinOff
    }

    /// Normalizes an optional wire action: absent or unknown reads as `.none`.
    static func normalizedAction(_ action: LarkMeetingJoinAction?) -> LarkMeetingJoinAction {
        guard let action else { return .none }
        switch action {
        case .password: return .password
        case .enablePermissions: return .enablePermissions
        case .none, .unknown: return .none
        }
    }

    static func parseISO8601(_ raw: String?) -> Date? {
        guard let raw = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        if let date = try? Date(raw, strategy: .iso8601) { return date }
        return try? Date(raw, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true))
    }

    /// Formats an ISO 8601 timestamp using the locale clock (adding abbreviated date when not today).
    static func formatLocaleClock(_ raw: String?, now: Date = .now, calendar: Calendar = .current,
                                  locale: Locale = .interface) -> String? {
        guard let date = parseISO8601(raw) else { return nil }
        if calendar.isDate(date, inSameDayAs: now) {
            return date.formatted(Date.FormatStyle(date: .omitted, time: .shortened).locale(locale))
        }
        return date.formatted(Date.FormatStyle(date: .abbreviated, time: .shortened).locale(locale))
    }
}

/// Persisted waiting join across app relaunch: holds strictly the five fields specified by the
/// protocol (`recording_id`, `name`, `give_up_at`, `meeting_no`, optional `event_id`), never a password.
nonisolated struct PersistedLarkMeetingJoin: Codable, Equatable, Sendable {
    var recordingID: LarkJoinRecordingID
    var name: String
    var giveUpAt: String?
    var meetingNo: String
    var eventID: LarkCalendarEventID?

    enum CodingKeys: String, CodingKey {
        case recordingID = "recording_id"
        case name
        case giveUpAt = "give_up_at"
        case meetingNo = "meeting_no"
        case eventID = "event_id"
    }
}

/// Response of `POST /api/v1/bots/feishu/meetings/configure` (`docs/extensions/bots.md`).
nonisolated struct LarkMeetingsConfigureResponse: Decodable, Equatable, Sendable {
    var ok: Bool
    var configured: Bool?
    var published: Bool?
    var skipped: Bool?
    var versionID: String?
    var issue: String?
    var reason: String?
    var applyURL: String?
    var consoleURL: String?

    enum CodingKeys: String, CodingKey {
        case ok, configured, published, skipped
        case versionID = "version_id"
        case issue, reason
        case applyURL = "apply_url"
        case consoleURL = "console_url"
    }
}

/// Follow-up details when `POST /api/v1/bots/feishu/meetings/configure` cannot finish automatically.
nonisolated struct LarkPermissionsFollowUp: Equatable, Sendable {
    var reason: String?
    var url: URL?
    /// True when `url` is `apply_url` (one-tap approval), false when `console_url` (developer console).
    var isApplyLink: Bool
}

/// Precomputed row data for an upcoming Feishu meeting (avoids date parsing/formatting in SwiftUI `body`, P4).
nonisolated struct LarkUpcomingEventRow: Identifiable, Equatable, Sendable {
    var event: LarkUpcomingMeeting
    var displayTitle: String
    var startClock: String
    var endClock: String
    var organizerLabel: String?

    var id: String { event.eventId.rawValue }

    init(event: LarkUpcomingMeeting, now: Date, calendar: Calendar, locale: Locale) {
        self.event = event
        let trimmed = event.title.trimmingCharacters(in: .whitespacesAndNewlines)
        self.displayTitle = trimmed.isEmpty ? String(localized: "Untitled Meeting [Lark Meeting Join]") : trimmed
        self.startClock = LarkMeetingJoinRules.formatLocaleClock(event.start, now: now, calendar: calendar, locale: locale) ?? ""
        self.endClock = LarkMeetingJoinRules.formatLocaleClock(event.end, now: now, calendar: calendar, locale: locale) ?? ""
        let org = event.organizerName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        self.organizerLabel = (!event.isOrganizer && !org.isEmpty) ? org : nil
    }
}

/// State of the upcoming Feishu calendar list inside the picker.
nonisolated enum LarkCalendarState: Equatable, Sendable {
    case idle
    case loading
    case ready([LarkUpcomingEventRow])
    case needsGrant(grantPending: Bool, grantLink: URL?, askingGrant: Bool, openedLink: Bool)
    case unavailable
    case failed(String)

    var isGrantPending: Bool {
        if case .needsGrant(let pending, _, _, _) = self { return pending }
        return false
    }

    var isAskingGrant: Bool {
        if case .needsGrant(_, _, let asking, _) = self { return asking }
        return false
    }
}

/// Current phase of the Feishu meeting join status card.
nonisolated enum LarkJoinPhase: Equatable, Sendable {
    case joining
    case joined(recordingID: LarkJoinRecordingID)
    case waiting(recordingID: LarkJoinRecordingID, message: String, giveUpAtRaw: String?, giveUpAtText: String?, cancelling: Bool)
    case failed(message: String, retryable: Bool, action: LarkMeetingJoinAction, configuringPermissions: Bool, permissionsFollowUp: LarkPermissionsFollowUp?, permissionsEnabled: Bool)
}

/// Active Feishu meeting join shown in the Meetings page status card.
nonisolated struct LarkJoinStatus: Equatable, Sendable {
    var phase: LarkJoinPhase
    var name: String
    var meetingNo: String
    var eventID: LarkCalendarEventID?
    /// True when the picked calendar event had `private: true` (kept in memory only; never passed to Live Activities).
    var isPrivate: Bool
    /// True when restored from persistence after relaunch (privacy flag unknown, so never leaked to Live Activities).
    var wasRestored: Bool
    /// True when `name` came from a calendar event rather than a formatted meeting number.
    var hasCalendarTitle: Bool
    var inlineError: String?
    /// Set once when a live join transitions to `.joined`, signaling the Meetings page to open the recording.
    var shouldAutoOpen: Bool

    var isWaiting: Bool {
        if case .waiting = phase { return true }
        return false
    }

    var isJoining: Bool {
        if case .joining = phase { return true }
        return false
    }

    /// Title safe to pass to local device recording (omits private, restored, or number-only placeholder names).
    var localFallbackTitle: String {
        guard hasCalendarTitle, !isPrivate, !wasRestored else { return "" }
        return name
    }
}

/// View model for picking a Feishu meeting, authorizing calendar access, joining, polling,
/// cancelling, handling lost state, and persisting waiting joins across relaunch.
@MainActor @Observable
final class LarkMeetingJoinModel {
    static let shared = LarkMeetingJoinModel(deps: .live)

    struct Deps {
        var api: () -> APIClient?
        var hubFeatures: () -> Set<String>
        /// Active hub group (`""` for default single hub, non-empty for named hub, `nil` when unpaired).
        var hubScope: () -> String?
        var now: () -> Date
        var locale: () -> Locale
        var calendar: () -> Calendar
        var loadPersisted: (String) async -> PersistedLarkMeetingJoin?
        var savePersisted: (String, PersistedLarkMeetingJoin) -> Void
        var removePersisted: (String) -> Void
        var sleep: (Duration) async throws -> Void
    }

    @ObservationIgnored var deps: Deps
    @ObservationIgnored private var restoredScope: String?
    /// Sentinel differentiates "never synced" from `nil` (unpaired) and `""` (default hub).
    @ObservationIgnored private var hasSyncedScope = false
    @ObservationIgnored private var activeScope: String?
    /// Monotonic generation bumped on hub change, unpair, or refusal/revocation so stale in-flight
    /// responses are discarded instead of polluting the new hub's state or cache.
    @ObservationIgnored private var generation: UInt64 = 0
    /// Monotonic generation for calendar reads vs `calendar-grant` so a quiet `upcoming` refresh
    /// never overwrites an in-flight or newer grant authorization.
    @ObservationIgnored private var calendarGeneration: UInt64 = 0
    @ObservationIgnored private var pollingJoin = false
    @ObservationIgnored private var lastFeaturesHadJoin = false

    private(set) var calendarState: LarkCalendarState = .idle
    private(set) var grantError: String?
    private(set) var status: LarkJoinStatus?
    /// Set when the hub refuses any of the four routes with `forbidden` or `lark_meeting_join_off`.
    private(set) var hiddenByRefusal = false
    /// Monotonic counter bumped when the owner taps the grant link, resetting the 10-minute poll window.
    private(set) var grantPollEpoch = 0

    init(deps: Deps) {
        self.deps = deps
    }

    /// True when a hub is paired, advertises `lark_meeting_join`, and has not refused with `forbidden` / `lark_meeting_join_off`.
    var isOffered: Bool {
        deps.hubScope() != nil && deps.hubFeatures().contains(LarkMeetingJoinRules.feature) && !hiddenByRefusal
    }

    var isWaiting: Bool { status?.isWaiting == true }
    var isGrantPending: Bool { calendarState.isGrantPending }

    private func cacheKey(for scope: String?) -> String? {
        scope.map(LarkMeetingJoinRules.cacheKey(for:))
    }

    /// Captures the current hub context before an `await` so late responses from another hub or a
    /// revoked/unpaired session are discarded cleanly.
    private struct RequestContext {
        var scope: String?
        var cacheKey: String?
        var generation: UInt64
    }

    private func captureContext() -> RequestContext {
        let scope = deps.hubScope()
        return RequestContext(scope: scope, cacheKey: cacheKey(for: scope), generation: generation)
    }

    private func isCurrent(_ ctx: RequestContext) -> Bool {
        generation == ctx.generation && deps.hubScope() == ctx.scope
    }

    private func invalidateHubState() {
        generation &+= 1
        calendarGeneration &+= 1
        pollingJoin = false
        restoredScope = nil
        hiddenByRefusal = false
        calendarState = .idle
        grantError = nil
        status = nil
    }

    // MARK: Hub sync, unpair cleanup & relaunch restoration

    /// Removes persisted waiting joins for unpaired/removed hub groups and drops in-memory state if active.
    func forget(groups: Set<String>, in folder: URL? = nil) {
        guard !groups.isEmpty else { return }
        for group in groups {
            let key = LarkMeetingJoinRules.cacheKey(for: group)
            if let folder {
                StateCache.removeInWriteOrder(key, in: folder)
            } else {
                deps.removePersisted(key)
            }
        }
        if let active = activeScope, groups.contains(active) {
            invalidateHubState()
            activeScope = deps.hubScope()
            hasSyncedScope = true
            lastFeaturesHadJoin = deps.hubFeatures().contains(LarkMeetingJoinRules.feature)
        }
    }

    /// Synchronizes hub scope and feature changes; isolates hub switches/unpairs and drops stale cards
    /// when `lark_meeting_join` is revoked by a new hello.
    func syncHubState() {
        let scope = deps.hubScope()
        let features = deps.hubFeatures()
        let listed = features.contains(LarkMeetingJoinRules.feature)

        if !hasSyncedScope || scope != activeScope {
            hasSyncedScope = true
            activeScope = scope
            invalidateHubState()
            lastFeaturesHadJoin = listed
            return
        }

        if scope == nil {
            if status != nil || calendarState != .idle || hiddenByRefusal {
                invalidateHubState()
            }
            lastFeaturesHadJoin = false
            return
        }

        // Hub hello arrived without `lark_meeting_join`: revoke any leftover waiting/failed card and persisted wait.
        if !features.isEmpty && !listed {
            if let key = cacheKey(for: scope) {
                deps.removePersisted(key)
            }
            if status != nil || calendarState != .idle || grantError != nil || lastFeaturesHadJoin {
                generation &+= 1
                calendarGeneration &+= 1
                pollingJoin = false
                calendarState = .idle
                grantError = nil
                status = nil
            }
            restoredScope = scope
            lastFeaturesHadJoin = false
            return
        }

        if listed && !lastFeaturesHadJoin {
            hiddenByRefusal = false
        }
        lastFeaturesHadJoin = listed
    }

    /// Loads any persisted waiting join for the active hub off the main actor, then checks its live status once.
    func restoreIfNeeded() async {
        syncHubState()
        guard let scope = deps.hubScope(), let key = cacheKey(for: scope) else { return }
        let features = deps.hubFeatures()
        if !features.isEmpty && !features.contains(LarkMeetingJoinRules.feature) {
            return
        }
        guard restoredScope != scope else { return }

        let ctx = captureContext()
        let saved = await deps.loadPersisted(key)
        guard isCurrent(ctx) else { return }
        guard let saved else {
            restoredScope = scope
            return
        }
        if status == nil {
            let giveUpText = LarkMeetingJoinRules.formatLocaleClock(
                saved.giveUpAt, now: deps.now(), calendar: deps.calendar(), locale: deps.locale()
            )
            status = LarkJoinStatus(
                phase: .waiting(
                    recordingID: saved.recordingID,
                    message: String(localized: "The meeting hasn't started. Persona will join when it does."),
                    giveUpAtRaw: saved.giveUpAt,
                    giveUpAtText: giveUpText,
                    cancelling: false
                ),
                name: saved.name,
                meetingNo: saved.meetingNo,
                eventID: saved.eventID,
                isPrivate: false,
                wasRestored: true,
                hasCalendarTitle: saved.eventID != nil,
                inlineError: nil,
                shouldAutoOpen: false
            )
        }
        if isOffered && deps.api() != nil {
            restoredScope = scope
            await pollJoinStatus()
        }
    }

    // MARK: Upcoming Feishu meetings & calendar grant

    /// Reads `GET /api/v1/meetings/lark/upcoming` (50s timeout). Quiet refreshes are discarded while
    /// a `calendar-grant` POST is in flight or when superseded by a newer calendar generation.
    func loadUpcoming(quiet: Bool = false) async {
        syncHubState()
        guard isOffered, let api = deps.api() else { return }
        if quiet && calendarState.isAskingGrant { return }
        if !quiet {
            calendarGeneration &+= 1
            calendarState = .loading
            grantError = nil
        }
        let ctx = captureContext()
        let calGen = calendarGeneration
        do {
            let data = try await api.request("GET", "/api/v1/meetings/lark/upcoming",
                                             timeout: LarkMeetingJoinRules.requestTimeout)
            let response = try JSON.decoder.decode(LarkUpcomingMeetings.self, from: data)
            guard isCurrent(ctx), calendarGeneration == calGen, !calendarState.isAskingGrant else { return }
            applyUpcomingResponse(response)
        } catch {
            guard isCurrent(ctx), calendarGeneration == calGen else { return }
            if let refusal = LarkMeetingJoinRules.decodeError(from: error),
               LarkMeetingJoinRules.isFeatureHidden(by: refusal.code) {
                handleHiddenRefusal(dropStatus: true, cacheKey: ctx.cacheKey)
                return
            }
            if !quiet && !calendarState.isAskingGrant {
                let message = LarkMeetingJoinRules.decodeError(from: error)?.error
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                let fallback = String(localized: "Couldn't load your Feishu meetings. You can still enter a meeting number below.")
                calendarState = .failed((message?.isEmpty == false ? message! : fallback))
            }
        }
    }

    private func applyUpcomingResponse(_ response: LarkUpcomingMeetings) {
        switch response.calendar {
        case .ready:
            grantError = nil
            let now = deps.now()
            let cal = deps.calendar()
            let loc = deps.locale()
            let rows = response.events.map { LarkUpcomingEventRow(event: $0, now: now, calendar: cal, locale: loc) }
            calendarState = .ready(rows)
        case .needsGrant:
            // Only enter `grantPending` when a valid HTTPS `grant_link` is present so the card never
            // ends up with neither "Open Feishu" nor "Allow".
            let link = response.grantPending == true ? LarkMeetingJoinRules.safeExternalURL(response.grantLink) : nil
            let pending = link != nil
            let alreadyOpened: Bool
            if pending, case .needsGrant(true, let oldLink, _, let opened) = calendarState, oldLink == link {
                alreadyOpened = opened
            } else {
                alreadyOpened = false
            }
            calendarState = .needsGrant(grantPending: pending, grantLink: link, askingGrant: false, openedLink: alreadyOpened)
        case .unavailable, .unknown:
            grantError = nil
            calendarState = .unavailable
        }
    }

    /// Calls `POST /api/v1/meetings/lark/calendar-grant` (50s timeout) ONLY when
    /// `calendar == .needsGrant` and `grantPending == false`.
    func requestCalendarGrant() async {
        syncHubState()
        guard isOffered,
              case .needsGrant(let pending, _, let asking, _) = calendarState,
              !pending, !asking,
              let api = deps.api() else { return }
        calendarGeneration &+= 1
        let ctx = captureContext()
        let calGen = calendarGeneration
        grantError = nil
        calendarState = .needsGrant(grantPending: false, grantLink: nil, askingGrant: true, openedLink: false)
        do {
            let response: LarkCalendarGrant = try await api.post(
                "/api/v1/meetings/lark/calendar-grant",
                timeout: LarkMeetingJoinRules.requestTimeout
            )
            guard isCurrent(ctx), calendarGeneration == calGen else { return }
            guard let link = LarkMeetingJoinRules.safeExternalURL(response.link) else {
                grantError = String(localized: "Couldn't start Feishu calendar authorization. Try again, or enter the meeting number below.")
                calendarState = .needsGrant(grantPending: false, grantLink: nil, askingGrant: false, openedLink: false)
                return
            }
            calendarState = .needsGrant(grantPending: true, grantLink: link, askingGrant: false, openedLink: false)
            grantPollEpoch += 1
        } catch {
            guard isCurrent(ctx), calendarGeneration == calGen else { return }
            if let refusal = LarkMeetingJoinRules.decodeError(from: error) {
                if LarkMeetingJoinRules.isFeatureHidden(by: refusal.code) {
                    handleHiddenRefusal(dropStatus: true, cacheKey: ctx.cacheKey)
                    return
                }
                if refusal.code == .larkCalendarGrantUnavailable {
                    grantError = nil
                    calendarState = .unavailable
                    return
                }
                if !refusal.error.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    grantError = refusal.error
                    calendarState = .needsGrant(grantPending: false, grantLink: nil, askingGrant: false, openedLink: false)
                    return
                }
            }
            grantError = String(localized: "Couldn't start Feishu calendar authorization. Try again, or enter the meeting number below.")
            calendarState = .needsGrant(grantPending: false, grantLink: nil, askingGrant: false, openedLink: false)
        }
    }

    /// Records that the owner tapped the authorization link and refreshes the 10-minute polling window.
    func markGrantLinkOpened() {
        guard case .needsGrant(true, let link, let asking, _) = calendarState else { return }
        calendarState = .needsGrant(grantPending: true, grantLink: link, askingGrant: asking, openedLink: true)
        grantPollEpoch += 1
    }

    /// Polls `GET /api/v1/meetings/lark/upcoming` every 5 seconds for up to 10 minutes while grant is pending.
    func pollUpcomingWhileGrantPending() async {
        let ctx = captureContext()
        let deadline = deps.now().addingTimeInterval(LarkMeetingJoinRules.grantPollWindow)
        while !Task.isCancelled && isCurrent(ctx) && isGrantPending && isOffered && deps.now() < deadline {
            do {
                try await deps.sleep(LarkMeetingJoinRules.grantPollInterval)
            } catch {
                return
            }
            guard !Task.isCancelled && isCurrent(ctx) && isGrantPending && isOffered else { return }
            await loadUpcoming(quiet: true)
        }
    }

    // MARK: Joining a meeting

    /// Sends `POST /api/v1/meetings/lark/join` (50s timeout) for an upcoming event or typed meeting
    /// number/link. `password` is sent as typed (up to 64 chars) when non-empty and never persisted.
    /// Refuses starting a new join while another join is already joining or waiting.
    func join(meetingNo: String, eventID: LarkCalendarEventID? = nil, title: String = "",
              isPrivate: Bool = false, password: String? = nil) async {
        syncHubState()
        guard isOffered, status?.isJoining != true, status?.isWaiting != true, let api = deps.api() else { return }
        guard let normalizedNo = LarkMeetingJoinRules.meetingNoForRequest(meetingNo) else { return }

        let ctx = captureContext()
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasCalendarTitle = !trimmedTitle.isEmpty
        let displayName = hasCalendarTitle ? trimmedTitle : LarkMeetingJoinRules.defaultTitle(meetingNo: normalizedNo)

        let passwordToSend: String?
        if let rawPassword = password, !rawPassword.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            passwordToSend = LarkMeetingJoinRules.clampPassword(rawPassword)
        } else {
            passwordToSend = nil
        }

        status = LarkJoinStatus(
            phase: .joining,
            name: displayName,
            meetingNo: normalizedNo,
            eventID: eventID,
            isPrivate: isPrivate,
            wasRestored: false,
            hasCalendarTitle: hasCalendarTitle,
            inlineError: nil,
            shouldAutoOpen: false
        )

        let request = LarkMeetingJoinRequest(meetingNo: normalizedNo, password: passwordToSend, eventId: eventID)
        do {
            let response: LarkMeetingJoin = try await api.post(
                "/api/v1/meetings/lark/join",
                body: request,
                timeout: LarkMeetingJoinRules.requestTimeout
            )
            guard isCurrent(ctx) else { return }
            applyJoinResponse(response, name: displayName, meetingNo: normalizedNo, eventID: eventID,
                              isPrivate: isPrivate, wasRestored: false, hasCalendarTitle: hasCalendarTitle,
                              fallbackRecordingID: nil, cacheKey: ctx.cacheKey)
        } catch {
            guard isCurrent(ctx) else { return }
            handleJoinRequestError(error, name: displayName, meetingNo: normalizedNo, eventID: eventID,
                                   isPrivate: isPrivate, wasRestored: false, hasCalendarTitle: hasCalendarTitle,
                                   cacheKey: ctx.cacheKey)
        }
    }

    private func applyJoinResponse(_ response: LarkMeetingJoin, name: String, meetingNo: String,
                                   eventID: LarkCalendarEventID?, isPrivate: Bool, wasRestored: Bool,
                                   hasCalendarTitle: Bool, fallbackRecordingID: LarkJoinRecordingID?,
                                   cacheKey: String?) {
        let resolvedID = nonEmptyID(response.recordingId) ?? fallbackRecordingID
        switch response.state {
        case .joined:
            if let cacheKey { deps.removePersisted(cacheKey) }
            guard let rid = resolvedID else {
                status = LarkJoinStatus(
                    phase: .failed(
                        message: nonEmptyMessage(response.message) ?? String(localized: "Couldn't join the Feishu meeting."),
                        retryable: true, action: .none, configuringPermissions: false,
                        permissionsFollowUp: nil, permissionsEnabled: false
                    ),
                    name: name, meetingNo: meetingNo, eventID: eventID,
                    isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                    inlineError: nil, shouldAutoOpen: false
                )
                return
            }
            status = LarkJoinStatus(
                phase: .joined(recordingID: rid),
                name: name, meetingNo: meetingNo, eventID: eventID,
                isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                inlineError: nil, shouldAutoOpen: true
            )

        case .waiting:
            guard let rid = resolvedID else {
                if let cacheKey { deps.removePersisted(cacheKey) }
                status = nil
                return
            }
            let message = nonEmptyMessage(response.message)
                ?? String(localized: "The meeting hasn't started. Persona will join when it does.")
            let giveUpText = LarkMeetingJoinRules.formatLocaleClock(
                response.giveUpAt, now: deps.now(), calendar: deps.calendar(), locale: deps.locale()
            )
            // Persist strictly the 5 protocol fields — never a password.
            if let cacheKey {
                deps.savePersisted(cacheKey, PersistedLarkMeetingJoin(
                    recordingID: rid,
                    name: name,
                    giveUpAt: response.giveUpAt,
                    meetingNo: meetingNo,
                    eventID: eventID
                ))
            }
            status = LarkJoinStatus(
                phase: .waiting(recordingID: rid, message: message, giveUpAtRaw: response.giveUpAt,
                                giveUpAtText: giveUpText, cancelling: false),
                name: name, meetingNo: meetingNo, eventID: eventID,
                isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                inlineError: nil, shouldAutoOpen: false
            )

        case .failed:
            if let cacheKey { deps.removePersisted(cacheKey) }
            let message = nonEmptyMessage(response.message)
                ?? String(localized: "Persona couldn't join this Feishu meeting.")
            let retryable = response.retryable == true
            let action = LarkMeetingJoinRules.normalizedAction(response.action)
            status = LarkJoinStatus(
                phase: .failed(
                    message: message,
                    retryable: retryable,
                    action: action,
                    configuringPermissions: false,
                    permissionsFollowUp: nil,
                    permissionsEnabled: false
                ),
                name: name, meetingNo: meetingNo, eventID: eventID,
                isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                inlineError: nil, shouldAutoOpen: false
            )

        case .cancelled:
            if let cacheKey { deps.removePersisted(cacheKey) }
            status = nil

        case .unknown:
            if let cacheKey { deps.removePersisted(cacheKey) }
            let message = nonEmptyMessage(response.message)
                ?? String(localized: "Persona couldn't join this Feishu meeting.")
            status = LarkJoinStatus(
                phase: .failed(
                    message: message,
                    retryable: false,
                    action: .none,
                    configuringPermissions: false,
                    permissionsFollowUp: nil,
                    permissionsEnabled: false
                ),
                name: name, meetingNo: meetingNo, eventID: eventID,
                isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                inlineError: nil, shouldAutoOpen: false
            )
        }
    }

    private func handleJoinRequestError(_ error: Error, name: String, meetingNo: String,
                                        eventID: LarkCalendarEventID?, isPrivate: Bool,
                                        wasRestored: Bool, hasCalendarTitle: Bool,
                                        cacheKey: String?) {
        if let cacheKey { deps.removePersisted(cacheKey) }
        if let refusal = LarkMeetingJoinRules.decodeError(from: error) {
            if LarkMeetingJoinRules.isFeatureHidden(by: refusal.code) {
                hiddenByRefusal = true
                calendarGeneration &+= 1
                calendarState = .idle
                grantError = nil
                let fallback = refusal.code == .forbidden
                    ? String(localized: "This device isn't allowed to send Persona into Feishu meetings.")
                    : String(localized: "Persona can't join Feishu meetings on this server right now.")
                status = LarkJoinStatus(
                    phase: .failed(
                        message: nonEmptyMessage(refusal.error) ?? fallback,
                        retryable: false, action: .none, configuringPermissions: false,
                        permissionsFollowUp: nil, permissionsEnabled: false
                    ),
                    name: name, meetingNo: meetingNo, eventID: eventID,
                    isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                    inlineError: nil, shouldAutoOpen: false
                )
                return
            }
            let retryable = refusal.code != .invalidMeetingNo
            status = LarkJoinStatus(
                phase: .failed(
                    message: nonEmptyMessage(refusal.error) ?? String(localized: "Persona couldn't join this Feishu meeting."),
                    retryable: retryable, action: .none, configuringPermissions: false,
                    permissionsFollowUp: nil, permissionsEnabled: false
                ),
                name: name, meetingNo: meetingNo, eventID: eventID,
                isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
                inlineError: nil, shouldAutoOpen: false
            )
            return
        }
        status = LarkJoinStatus(
            phase: .failed(
                message: String(localized: "Couldn't reach the Persona server. Check your connection and try again."),
                retryable: true, action: .none, configuringPermissions: false,
                permissionsFollowUp: nil, permissionsEnabled: false
            ),
            name: name, meetingNo: meetingNo, eventID: eventID,
            isPrivate: isPrivate, wasRestored: wasRestored, hasCalendarTitle: hasCalendarTitle,
            inlineError: nil, shouldAutoOpen: false
        )
    }

    // MARK: Polling waiting join & lost-state rule

    /// Polls `GET /api/v1/meetings/lark/join/{id}` once. On 404 (`join_not_found`), applies the
    /// protocol lost-state check against `GET /api/v1/kb/recordings/{id}`.
    func pollJoinStatus() async {
        guard !pollingJoin,
              let current = status,
              case .waiting(let rid, _, _, _, let cancelling) = current.phase,
              !cancelling,
              let api = deps.api() else { return }
        let ctx = captureContext()
        let encodedID = LarkMeetingJoinRules.encodePathSegment(rid.rawValue)
        pollingJoin = true
        defer { pollingJoin = false }

        do {
            let response: LarkMeetingJoin = try await api.get("/api/v1/meetings/lark/join/\(encodedID)")
            guard isCurrent(ctx), stillWaiting(on: rid) else { return }
            applyJoinResponse(response, name: current.name, meetingNo: current.meetingNo, eventID: current.eventID,
                              isPrivate: current.isPrivate, wasRestored: current.wasRestored,
                              hasCalendarTitle: current.hasCalendarTitle, fallbackRecordingID: rid,
                              cacheKey: ctx.cacheKey)
        } catch {
            guard isCurrent(ctx), stillWaiting(on: rid) else { return }
            let refusal = LarkMeetingJoinRules.decodeError(from: error)
            if let code = refusal?.code, LarkMeetingJoinRules.isFeatureHidden(by: code) {
                handleHiddenRefusal(dropStatus: true, cacheKey: ctx.cacheKey)
                return
            }
            let isLost = refusal?.code == .joinNotFound
                || ((error as? APIError)?.status == 404 && (refusal == nil || refusal?.code == .unknown("")))
            if isLost {
                await resolveLostJoin(recordingID: rid, current: current, api: api, ctx: ctx)
            }
            // Transient errors leave the waiting card intact for the next poll.
        }
    }

    /// Protocol lost-state rule: check `GET /api/v1/kb/recordings/{id}` — 200 opens the recording,
    /// 404 drops the card, other errors keep waiting until the next poll.
    private func resolveLostJoin(recordingID rid: LarkJoinRecordingID, current: LarkJoinStatus,
                                 api: APIClient, ctx: RequestContext) async {
        let encodedID = LarkMeetingJoinRules.encodePathSegment(rid.rawValue)
        do {
            _ = try await api.request("GET", "/api/v1/kb/recordings/\(encodedID)")
            guard isCurrent(ctx), stillWaiting(on: rid) else { return }
            if let cacheKey = ctx.cacheKey { deps.removePersisted(cacheKey) }
            status = LarkJoinStatus(
                phase: .joined(recordingID: rid),
                name: current.name,
                meetingNo: current.meetingNo,
                eventID: current.eventID,
                isPrivate: current.isPrivate,
                wasRestored: current.wasRestored,
                hasCalendarTitle: current.hasCalendarTitle,
                inlineError: nil,
                shouldAutoOpen: true
            )
        } catch let apiError as APIError where apiError.status == 404 {
            guard isCurrent(ctx), stillWaiting(on: rid) else { return }
            if let cacheKey = ctx.cacheKey { deps.removePersisted(cacheKey) }
            status = nil
        } catch {
            // Network/503: keep waiting card so we don't drop a live join on a transient outage.
        }
    }

    /// Polls every 15 seconds while a waiting join is active in the foreground; call with
    /// `pollImmediately: true` only when returning to foreground.
    func runWaitingPollLoop(pollImmediately: Bool) async {
        let ctx = captureContext()
        if pollImmediately && isCurrent(ctx) && isWaiting {
            await pollJoinStatus()
        }
        while !Task.isCancelled && isCurrent(ctx) && isWaiting {
            do {
                try await deps.sleep(LarkMeetingJoinRules.waitingPollInterval)
            } catch {
                return
            }
            guard !Task.isCancelled && isCurrent(ctx) && isWaiting else { return }
            await pollJoinStatus()
        }
    }

    // MARK: Cancel, retry, and enable permissions

    /// Cancels a waiting join through `POST /api/v1/recordings/{recording_id}/stop`.
    /// When the hub returns 404 (`recording_not_found`, i.e. the wait already ended, timed out, or
    /// was cancelled elsewhere), polls status once (applying lost-state rules) and never gets stuck
    /// on an uncancellable waiting card.
    func cancelWaiting() async {
        guard var current = status,
              case .waiting(let rid, let message, let giveUpRaw, let giveUpText, false) = current.phase,
              let api = deps.api() else { return }
        let ctx = captureContext()
        let encodedID = LarkMeetingJoinRules.encodePathSegment(rid.rawValue)
        current.phase = .waiting(recordingID: rid, message: message, giveUpAtRaw: giveUpRaw,
                                 giveUpAtText: giveUpText, cancelling: true)
        current.inlineError = nil
        status = current
        do {
            _ = try await api.request("POST", "/api/v1/recordings/\(encodedID)/stop")
            guard isCurrent(ctx) else { return }
            if let cacheKey = ctx.cacheKey { deps.removePersisted(cacheKey) }
            status = nil
        } catch let apiError as APIError where apiError.status == 404 {
            guard isCurrent(ctx),
                  var latest = status,
                  case .waiting(let latestID, let msg, let raw, let text, true) = latest.phase,
                  latestID == rid else { return }
            latest.phase = .waiting(recordingID: rid, message: msg, giveUpAtRaw: raw,
                                    giveUpAtText: text, cancelling: false)
            status = latest
            await pollJoinStatus()
            guard isCurrent(ctx) else { return }
            if stillWaiting(on: rid) {
                if let cacheKey = ctx.cacheKey { deps.removePersisted(cacheKey) }
                status = nil
            }
        } catch {
            guard isCurrent(ctx),
                  var latest = status,
                  case .waiting(let latestID, let msg, let raw, let text, true) = latest.phase,
                  latestID == rid else { return }
            latest.phase = .waiting(recordingID: rid, message: msg, giveUpAtRaw: raw,
                                    giveUpAtText: text, cancelling: false)
            latest.inlineError = String(localized: "Couldn't cancel waiting. Try again.")
            status = latest
        }
    }

    /// Retries a failed join only when the hub marked `retryable: true`.
    func retryFailed(password: String? = nil) async {
        guard isOffered,
              let current = status,
              case .failed(_, true, let action, _, _, _) = current.phase else { return }
        if action == .password {
            guard let pw = password, !pw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        }
        await join(
            meetingNo: current.meetingNo,
            eventID: current.eventID,
            title: current.hasCalendarTitle ? current.name : "",
            isPrivate: current.isPrivate || current.wasRestored,
            password: action == .password ? password : nil
        )
    }

    /// Calls `POST /api/v1/bots/feishu/meetings/configure` when the hub offered `action: enable_permissions`.
    func enableMeetingPermissions() async {
        syncHubState()
        guard isOffered,
              var current = status,
              case .failed(let message, let retryable, .enablePermissions, false, let existingFollowUp, _) = current.phase,
              let api = deps.api() else { return }
        let ctx = captureContext()
        current.phase = .failed(
            message: message, retryable: retryable, action: .enablePermissions,
            configuringPermissions: true, permissionsFollowUp: existingFollowUp, permissionsEnabled: false
        )
        current.inlineError = nil
        status = current
        do {
            let res: LarkMeetingsConfigureResponse = try await api.post("/api/v1/bots/feishu/meetings/configure")
            guard isCurrent(ctx),
                  var latest = status,
                  case .failed(let latestMsg, let latestRetry, .enablePermissions, _, _, _) = latest.phase else { return }
            if res.ok {
                latest.phase = .failed(
                    message: latestMsg, retryable: latestRetry, action: .enablePermissions,
                    configuringPermissions: false, permissionsFollowUp: nil, permissionsEnabled: true
                )
                latest.inlineError = nil
                status = latest
                return
            }
            let applyURL = LarkMeetingJoinRules.safeExternalURL(res.applyURL)
            let consoleURL = applyURL == nil ? LarkMeetingJoinRules.safeExternalURL(res.consoleURL) : nil
            let reason = nonEmptyMessage(res.reason)
            let followUp: LarkPermissionsFollowUp?
            if applyURL != nil || consoleURL != nil || reason != nil {
                followUp = LarkPermissionsFollowUp(reason: reason, url: applyURL ?? consoleURL, isApplyLink: applyURL != nil)
            } else {
                followUp = nil
                latest.inlineError = String(localized: "Couldn't enable meeting permissions. Open Feishu bot settings to configure them.")
            }
            latest.phase = .failed(
                message: latestMsg, retryable: latestRetry, action: .enablePermissions,
                configuringPermissions: false, permissionsFollowUp: followUp, permissionsEnabled: false
            )
            status = latest
        } catch {
            guard isCurrent(ctx),
                  var latest = status,
                  case .failed(let latestMsg, let latestRetry, .enablePermissions, _, let prevFollowUp, _) = latest.phase else { return }
            latest.phase = .failed(
                message: latestMsg, retryable: latestRetry, action: .enablePermissions,
                configuringPermissions: false, permissionsFollowUp: prevFollowUp, permissionsEnabled: false
            )
            latest.inlineError = (error as? APIError)?.message ?? String(localized: "Couldn't enable meeting permissions.")
            status = latest
        }
    }

    /// Consumes the one-shot auto-open signal once the bot has joined a meeting.
    func consumeAutoOpen() -> (id: String, name: String)? {
        guard var current = status,
              case .joined(let rid) = current.phase,
              current.shouldAutoOpen else { return nil }
        current.shouldAutoOpen = false
        status = current
        return (rid.rawValue, current.name)
    }

    /// Dismisses a non-waiting card (joined or failed).
    func dismissStatus() {
        guard let current = status, !current.isWaiting else { return }
        status = nil
    }

    // MARK: Private helpers

    private func handleHiddenRefusal(dropStatus: Bool, cacheKey: String?) {
        hiddenByRefusal = true
        generation &+= 1
        calendarGeneration &+= 1
        pollingJoin = false
        calendarState = .idle
        grantError = nil
        if dropStatus {
            if let cacheKey { deps.removePersisted(cacheKey) }
            status = nil
        }
    }

    private func stillWaiting(on rid: LarkJoinRecordingID) -> Bool {
        guard let current = status,
              case .waiting(let activeID, _, _, _, let cancelling) = current.phase else { return false }
        return activeID == rid && !cancelling
    }

    private func nonEmptyID(_ id: LarkJoinRecordingID?) -> LarkJoinRecordingID? {
        guard let id, !id.rawValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return id
    }

    private func nonEmptyMessage(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return nil }
        return trimmed
    }
}

extension LarkMeetingJoinModel.Deps {
    static var live: Self {
        Self(
            api: { AppModel.shared.api },
            hubFeatures: { AppModel.shared.hubFeatures },
            hubScope: { AppModel.shared.hub?.group },
            now: { .now },
            locale: { .interface },
            calendar: { .current },
            loadPersisted: { key in
                await Task.detached(priority: .utility) {
                    StateCache.load(key, as: PersistedLarkMeetingJoin.self)
                }.value
            },
            savePersisted: { key, value in
                StateCache.saveIfChanged(key, value)
            },
            removePersisted: { key in
                StateCache.removeInWriteOrder(key)
            },
            sleep: { duration in
                try await Task.sleep(for: duration)
            }
        )
    }
}
#endif
