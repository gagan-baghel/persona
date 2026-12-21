#if os(iOS)
import PersonaWire
import SwiftUI

// Meetings page UI for sending the Persona Feishu meeting bot into one meeting the owner picks
// (phase 1, docs/protocol/protocol.md "Joining a Feishu meeting the owner picks").
//
// - `LarkMeetingJoinEntryRow`: shown in Quick Start only while the hub advertises `lark_meeting_join`.
// - `LarkMeetingJoinSheet`: upcoming Feishu meetings + calendar authorization row + meeting number/link
//   + optional password (`SecretField`, max 64, never stored) + "Let Persona Join".
// - `LarkMeetingJoinStatusSection`: status card on the Meetings page (`joining`, `joined`, `waiting`, `failed`).

/// Quick Start row that opens the Feishu meeting picker sheet. Renders nothing when `lark_meeting_join`
/// is unavailable or hidden by refusal.
struct LarkMeetingJoinEntryRow: View {
    var joinModel: LarkMeetingJoinModel
    var disabled: Bool
    var openPicker: () -> Void

    var body: some View {
        if joinModel.isOffered {
            Button {
                Haptics.tap()
                openPicker()
            } label: {
                HStack(spacing: Theme.Space.m) {
                    BrandMark(Theme.Brand.lark, side: Theme.Size.icon)
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Feishu Meeting [Lark Meeting Join]")
                            .font(Theme.Font.body)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                        Text(joinModel.isWaiting
                             ? String(localized: "Cancel the waiting meeting above to choose another.")
                             : String(localized: "Send Persona into an online meeting"))
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    ThemedIcon(Theme.Icon.disclosure)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.tertiary)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(disabled || joinModel.status?.isJoining == true || joinModel.isWaiting)
            .accessibilityIdentifier("meeting-lark-entry")
        }
    }
}

/// Picker sheet: upcoming Feishu meetings from `GET /api/v1/meetings/lark/upcoming` (or calendar
/// authorization), a meeting number / link field, an optional folded password field (`SecretField`),
/// and the prominent "Let Persona Join" button.
struct LarkMeetingJoinSheet: View {
    var joinModel: LarkMeetingJoinModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase

    @State private var selectedEvent: LarkUpcomingEventRow?
    @State private var numberText = ""
    @State private var numberTouched = false
    @State private var passwordExpanded = false
    /// Ephemeral password: kept only in memory while typing, clamped to 64 chars, never persisted.
    @State private var password = ""
    @State private var loadedUpcoming = false
    @FocusState private var numberFocused: Bool

    private var canJoin: Bool {
        selectedEvent != nil || LarkMeetingJoinRules.extractDigits(from: numberText) != nil
    }

    private var numberInvalid: Bool {
        let trimmed = numberText.trimmingCharacters(in: .whitespacesAndNewlines)
        return !trimmed.isEmpty && numberTouched && !numberFocused
            && LarkMeetingJoinRules.extractDigits(from: trimmed) == nil
    }

    private var numberBinding: Binding<String> {
        Binding(
            get: { numberText },
            set: { newValue in
                let formatted = LarkMeetingJoinRules.formatNumberField(newValue)
                numberText = formatted
                if !formatted.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    selectedEvent = nil
                }
            }
        )
    }

    private var passwordBinding: Binding<String> {
        Binding(
            get: { password },
            set: { password = LarkMeetingJoinRules.clampPassword($0) }
        )
    }

    var body: some View {
        NavigationStack {
            List {
                calendarSection
                numberSection
            }
            .listStyle(.insetGrouped)
            .scrollDismissesKeyboard(.interactively)
            .themedPage()
            .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) { footer }
            .navigationTitle(String(localized: "Feishu Meeting [Lark Meeting Join]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose(id: "lark-join-close") { closeSheet() } }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
        .task(id: scenePhase == .active) {
            guard scenePhase == .active else { return }
            let quiet = loadedUpcoming
            loadedUpcoming = true
            await joinModel.loadUpcoming(quiet: quiet)
        }
        .task(id: "\(scenePhase == .active)|\(joinModel.isGrantPending)|\(joinModel.grantPollEpoch)") {
            guard scenePhase == .active, joinModel.isGrantPending else { return }
            await joinModel.pollUpcomingWhileGrantPending()
        }
        .onChange(of: joinModel.hiddenByRefusal) { _, hidden in
            if hidden { closeSheet() }
        }
        .onChange(of: numberFocused) { oldValue, newValue in
            if oldValue && !newValue { numberTouched = true }
        }
        .onDisappear { password = "" }
        .accessibilityIdentifier("lark-meeting-picker")
    }

    // MARK: Calendar section

    @ViewBuilder private var calendarSection: some View {
        Section {
            switch joinModel.calendarState {
            case .idle, .loading:
                HStack(spacing: Theme.Space.s) {
                    ProgressView().controlSize(.small)
                    Text("Loading Feishu meetings…")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
                .accessibilityIdentifier("lark-calendar-loading")

            case .ready(let rows):
                if rows.isEmpty {
                    Text("No upcoming Feishu meetings in the next 12 hours.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("lark-calendar-empty")
                } else {
                    ForEach(rows) { row in
                        LarkUpcomingEventRowView(row: row, selected: selectedEvent?.id == row.id) {
                            Haptics.selection()
                            if selectedEvent?.id == row.id {
                                selectedEvent = nil
                            } else {
                                selectedEvent = row
                                numberText = ""
                                numberTouched = false
                            }
                        }
                    }
                }

            case .needsGrant(let pending, let link, let asking, let opened):
                grantRow(pending: pending, link: link, asking: asking, opened: opened)

            case .unavailable:
                Text("Calendar meetings aren't available on this server. Enter a meeting number or link below.")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityIdentifier("lark-calendar-unavailable")

            case .failed(let message):
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text(message)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button {
                        Haptics.tap()
                        Task { await joinModel.loadUpcoming(quiet: false) }
                    } label: {
                        Label { Text("Try Again [Lark Meeting Join]").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.retry) }
                            .font(Theme.Font.secondaryStrong)
                    }
                    .themedButton()
                    .buttonStyle(.borderless)
                    .accessibilityIdentifier("lark-calendar-retry")
                }
                .padding(.vertical, Theme.Space.xxs)
                .accessibilityIdentifier("lark-calendar-failed")
            }
        } header: {
            Text("Upcoming Feishu Meetings")
        }
    }

    @ViewBuilder private func grantRow(pending: Bool, link: URL?, asking: Bool, opened: Bool) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            HStack(alignment: .top, spacing: Theme.Space.m) {
                Group {
                    if pending {
                        ProgressView()
                            .scaledFrame(width: Theme.Size.well, height: Theme.Size.well)
                    } else {
                        IconTile(Theme.Icon.calendarEvent, tint: Theme.accent)
                    }
                }
                .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(pending
                         ? String(localized: "Waiting for Feishu authorization…")
                         : String(localized: "See your Feishu meetings"))
                        .font(Theme.Font.bodyStrong)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(pending
                         ? String(localized: "Allow calendar access in Feishu. Your meetings will appear here automatically.")
                         : String(localized: "Allow Persona to read your Feishu calendar so you can pick an upcoming meeting."))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }

            if pending {
                if let link {
                    // Opened directly from the owner's tap (Safari / iOS blocks opening after an await).
                    Button {
                        Haptics.tap()
                        joinModel.markGrantLinkOpened()
                        openURL(link)
                    } label: {
                        HStack(spacing: Theme.Space.xs) {
                            ThemedIcon(Theme.Icon.openExternal)
                            Text(opened
                                 ? String(localized: "Open Feishu Again")
                                 : String(localized: "Open Feishu"))
                                .lineLimit(1)
                                .minimumScaleFactor(0.8)
                        }
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(opened ? Theme.accent : Theme.onSolid)
                    }
                    .themedButton(prominent: !opened)
                    .buttonStyle(.borderless)
                    .accessibilityIdentifier("lark-grant-open")
                }
            } else {
                Button {
                    Haptics.tap()
                    Task { await joinModel.requestCalendarGrant() }
                } label: {
                    HStack(spacing: Theme.Space.s) {
                        Text("Allow [Lark Calendar Grant]").lineLimit(1).minimumScaleFactor(0.8)
                        if asking { ProgressView() }
                    }
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(Theme.onSolid)
                }
                .themedButton(prominent: true)
                .buttonStyle(.borderless)
                .disabled(asking)
                .accessibilityIdentifier("lark-grant-allow")
            }

            if let error = joinModel.grantError {
                Label {
                    Text(error).fixedSize(horizontal: false, vertical: true)
                } icon: {
                    ThemedIcon(Theme.Icon.error)
                }
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.danger)
                .accessibilityIdentifier("lark-grant-error")
            }
        }
        .padding(.vertical, Theme.Space.xs)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier(pending ? "lark-calendar-grant-pending" : "lark-calendar-grant")
    }

    // MARK: Meeting number & optional password section

    private var numberSection: some View {
        Section {
            TextField(
                String(localized: "9-digit number or Feishu meeting link"),
                text: numberBinding
            )
            .font(Theme.Font.body)
            .monospacedDigit()
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .submitLabel(.done)
            .focused($numberFocused)
            .accessibilityIdentifier("lark-number-field")

            if numberInvalid {
                Text("Enter a 9-digit meeting number or paste a Feishu meeting link.")
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.cautionText)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("lark-number-invalid")
            }

            DisclosureSection(isExpanded: $passwordExpanded) {
                SecretField(
                    String(localized: "Meeting password"),
                    text: passwordBinding,
                    identifier: "lark-password-field",
                    maxLength: LarkMeetingJoinRules.passwordMaxLength
                )
                .onSubmit { if canJoin { submitJoin() } }
            } label: {
                Text("Meeting Password (Optional)")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityIdentifier("lark-password-toggle")
            }
        } header: {
            Text("Meeting Number or Link")
        } footer: {
            Text("Persona joins only the meeting you choose, and never records on this iPhone while it attends.")
        }
    }

    // MARK: Footer action

    private var footer: some View {
        Button { submitJoin() } label: {
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.meeting)
                Text("Let Persona Join").lineLimit(1).minimumScaleFactor(0.8)
            }
            .font(Theme.Font.bodyStrong)
            .foregroundStyle(canJoin ? Theme.onSolid : Color.secondary)
            .frame(maxWidth: .infinity)
            .scaledFrame(minHeight: Theme.Size.tapTarget)
        }
        .themedButton(prominent: true)
        .disabled(!canJoin)
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background { Theme.groupedPage.ignoresSafeArea(edges: .bottom) }
        .accessibilityIdentifier("lark-join-submit")
    }

    private func submitJoin() {
        guard canJoin else { return }
        Haptics.tap()
        let picked = selectedEvent
        let meetingNo = picked?.event.meetingNo ?? numberText
        let eventID = picked?.event.eventId
        let title = picked?.displayTitle ?? ""
        let isPrivate = picked?.event.private ?? false
        let enteredPassword = password
        password = ""
        dismiss()
        Task {
            await joinModel.join(
                meetingNo: meetingNo,
                eventID: eventID,
                title: title,
                isPrivate: isPrivate,
                password: enteredPassword
            )
        }
    }

    private func closeSheet() {
        password = ""
        dismiss()
    }
}

/// One upcoming Feishu calendar meeting row inside the picker. Private event titles are shown only
/// here inside the app (never in notifications, Live Activities, widgets, or shared surfaces).
private struct LarkUpcomingEventRowView: View {
    var row: LarkUpcomingEventRow
    var selected: Bool
    var pick: () -> Void

    var body: some View {
        Button(action: pick) {
            HStack(spacing: Theme.Space.m) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(row.startClock)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(row.event.inProgress ? Theme.positive : Color.primary)
                    Text(row.endClock)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                .monospacedDigit()
                .fixedSize()

                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    HStack(spacing: Theme.Space.xs) {
                        Text(row.displayTitle)
                            .font(Theme.Font.bodyStrong)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                        if row.event.private {
                            ThemedIcon(Theme.Icon.privateMeeting)
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                                .accessibilityLabel(Text("Private [Lark Meeting Join]"))
                        }
                    }
                    if row.event.inProgress || row.organizerLabel != nil {
                        HStack(spacing: Theme.Space.sm) {
                            if row.event.inProgress {
                                HStack(spacing: Theme.Space.xs) {
                                    Circle()
                                        .fill(Theme.positive)
                                        .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                                        .accessibilityHidden(true)
                                    Text("In progress [Lark Meeting Join]")
                                        .foregroundStyle(Theme.positive)
                                }
                                .fixedSize()
                            }
                            if let organizer = row.organizerLabel {
                                Text("Organizer: \(organizer)")
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                        .font(Theme.Font.caption)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                if selected {
                    ThemedIcon(Theme.Icon.done)
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(Theme.accent)
                        .accessibilityHidden(true)
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("lark-upcoming-event")
    }
}

/// Status card section on the Meetings page while Persona is joining, in, waiting for, or failed to
/// join a Feishu meeting.
struct LarkMeetingJoinStatusSection: View {
    var joinModel: LarkMeetingJoinModel
    var onOpenRecording: (_ id: String, _ name: String) -> Void
    var onRecordHere: (_ title: String) -> Void

    @Environment(\.openURL) private var openURL
    /// Ephemeral password entered on a `action: password` failure card; never persisted.
    @State private var retryPassword = ""

    private var retryPasswordBinding: Binding<String> {
        Binding(
            get: { retryPassword },
            set: { retryPassword = LarkMeetingJoinRules.clampPassword($0) }
        )
    }

    var body: some View {
        if let status = joinModel.status {
            Section {
                card(status)
            } header: {
                Text("Feishu Meeting [Lark Meeting Join]")
            }
            .onChange(of: status.phase) { _, newPhase in
                if case .failed(_, _, .password, _, _, _) = newPhase {
                    // Keep password field ready for the user's input.
                } else {
                    retryPassword = ""
                }
            }
        }
    }

    @ViewBuilder private func card(_ status: LarkJoinStatus) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            header(status)
            switch status.phase {
            case .joining:
                EmptyView()

            case .joined(let recordingID):
                HStack(spacing: Theme.Space.s) {
                    Button {
                        Haptics.tap()
                        let name = status.name
                        joinModel.dismissStatus()
                        onOpenRecording(recordingID.rawValue, name)
                    } label: {
                        Text("Open Meeting [Lark Meeting Join]").lineLimit(1).minimumScaleFactor(0.8)
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(Theme.onSolid)
                    }
                    .themedButton(prominent: true)
                    .accessibilityIdentifier("lark-status-open")

                    Button {
                        Haptics.tap()
                        joinModel.dismissStatus()
                    } label: {
                        Text("Done [Lark Meeting Join]").lineLimit(1)
                            .font(Theme.Font.secondaryStrong)
                    }
                    .themedButton()
                    .accessibilityIdentifier("lark-status-done")
                }
                .buttonStyle(.borderless)

            case .waiting(_, let message, _, let giveUpAtText, let cancelling):
                Text(message)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let giveUpAtText {
                    Text("Waiting until \(giveUpAtText)")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .accessibilityIdentifier("lark-status-give-up")
                }
                if let inlineError = status.inlineError {
                    errorLine(inlineError)
                }
                Button {
                    Haptics.tap()
                    Task { await joinModel.cancelWaiting() }
                } label: {
                    HStack(spacing: Theme.Space.s) {
                        if cancelling {
                            ProgressView().controlSize(.small)
                        } else {
                            ThemedIcon(Theme.Icon.close)
                        }
                        Text("Cancel [Lark Meeting Join]").lineLimit(1)
                    }
                    .font(Theme.Font.secondaryStrong)
                }
                .themedButton()
                .buttonStyle(.borderless)
                .disabled(cancelling)
                .accessibilityIdentifier("lark-status-cancel")

            case .failed(let message, let retryable, let action, let configuring, let followUp, let permissionsEnabled):
                failedBody(
                    status: status,
                    message: message,
                    retryable: retryable,
                    action: action,
                    configuring: configuring,
                    followUp: followUp,
                    permissionsEnabled: permissionsEnabled
                )
            }
        }
        .padding(.vertical, Theme.Space.xs)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier(cardIdentifier(for: status.phase))
    }

    private func header(_ status: LarkJoinStatus) -> some View {
        HStack(alignment: .center, spacing: Theme.Space.m) {
            statusMark(status.phase)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(status.name)
                    .font(Theme.Font.heading)
                    .lineLimit(2)
                Text(subtitle(for: status.phase))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(subtitleColor(for: status.phase))
                    .lineLimit(2)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private func statusMark(_ phase: LarkJoinPhase) -> some View {
        ZStack {
            Circle()
                .fill(markBackground(for: phase))
                .scaledFrame(width: Theme.Size.wellM, height: Theme.Size.wellM)
            switch phase {
            case .joining:
                ProgressView()
            case .joined:
                Circle()
                    .fill(Palette.recordingRed)
                    .scaledFrame(width: Theme.Size.dotL, height: Theme.Size.dotL)
            case .waiting:
                ThemedIcon(Theme.Icon.time)
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(Theme.accent)
            case .failed:
                ThemedIcon(Theme.Icon.error)
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(Theme.caution)
            }
        }
        .accessibilityHidden(true)
    }

    @ViewBuilder private func failedBody(
        status: LarkJoinStatus,
        message: String,
        retryable: Bool,
        action: LarkMeetingJoinAction,
        configuring: Bool,
        followUp: LarkPermissionsFollowUp?,
        permissionsEnabled: Bool
    ) -> some View {
        let asksPassword = action == .password
        let offersPermissions = action == .enablePermissions

        Text(message)
            .font(Theme.Font.secondary)
            .foregroundStyle(.primary)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityIdentifier("lark-status-message")

        if asksPassword {
            SecretField(
                String(localized: "Meeting password"),
                text: retryPasswordBinding,
                identifier: "lark-retry-password",
                maxLength: LarkMeetingJoinRules.passwordMaxLength
            )
            .onSubmit {
                if retryable, !retryPassword.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    submitRetry()
                }
            }
            .padding(.horizontal, Theme.Space.m)
            .scaledFrame(minHeight: Theme.Size.tapTarget)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        }

        if offersPermissions {
            if permissionsEnabled {
                Label {
                    Text("Meeting permissions enabled. Try joining again.")
                        .fixedSize(horizontal: false, vertical: true)
                } icon: {
                    ThemedIcon(Theme.Icon.success)
                }
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.positive)
                .accessibilityIdentifier("lark-permissions-enabled")
            }
            if let reason = followUp?.reason {
                Text(reason)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.cautionText)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("lark-permissions-reason")
            }
        }

        if let inlineError = status.inlineError {
            errorLine(inlineError)
        }

        // Actions allowed strictly by hub `retryable` and `action`.
        let showPermissionsAction = offersPermissions && !permissionsEnabled
        if showPermissionsAction || retryable {
            HStack(spacing: Theme.Space.s) {
                if showPermissionsAction {
                    if let url = followUp?.url {
                        Button {
                            Haptics.tap()
                            openURL(url)
                        } label: {
                            HStack(spacing: Theme.Space.xs) {
                                ThemedIcon(Theme.Icon.openExternal)
                                Text(followUp?.isApplyLink == true
                                     ? String(localized: "Approve Permissions [Lark Meeting Join]")
                                     : String(localized: "Open Developer Console [Lark Meeting Join]"))
                                    .lineLimit(1)
                                    .minimumScaleFactor(0.8)
                            }
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(Theme.onSolid)
                        }
                        .themedButton(prominent: true)
                        .accessibilityIdentifier("lark-permissions-link")
                    } else {
                        Button {
                            Haptics.tap()
                            Task { await joinModel.enableMeetingPermissions() }
                        } label: {
                            HStack(spacing: Theme.Space.s) {
                                Text("Enable Meeting Permissions").lineLimit(1).minimumScaleFactor(0.8)
                                if configuring { ProgressView() }
                            }
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(Theme.onSolid)
                        }
                        .themedButton(prominent: true)
                        .disabled(configuring)
                        .accessibilityIdentifier("lark-permissions-enable")
                    }
                }

                if retryable {
                    let prominent = !showPermissionsAction
                    let passwordMissing = asksPassword && retryPassword.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    Button { submitRetry() } label: {
                        HStack(spacing: Theme.Space.xs) {
                            ThemedIcon(Theme.Icon.retry)
                            Text("Try Again [Lark Meeting Join]").lineLimit(1).minimumScaleFactor(0.8)
                        }
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(passwordMissing ? Color.secondary : (prominent ? Theme.onSolid : Theme.accent))
                    }
                    .themedButton(prominent: prominent)
                    .disabled(passwordMissing)
                    .accessibilityIdentifier("lark-status-retry")
                }
            }
            .buttonStyle(.borderless)
        }

        Divider()

        HStack(spacing: Theme.Space.s) {
            Button {
                Haptics.tap()
                let title = status.localFallbackTitle
                retryPassword = ""
                joinModel.dismissStatus()
                onRecordHere(title)
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.recording)
                    Text("Record on This Device Instead").lineLimit(1).minimumScaleFactor(0.8)
                }
                .font(Theme.Font.secondaryStrong)
                .frame(maxWidth: .infinity)
            }
            .themedButton()
            .buttonStyle(.borderless)
            .accessibilityIdentifier("lark-status-record-here")

            Button {
                Haptics.tap()
                retryPassword = ""
                joinModel.dismissStatus()
            } label: {
                Text("Dismiss [Lark Meeting Join]").lineLimit(1)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, Theme.Space.s)
                    .scaledFrame(minHeight: Theme.Size.tapTarget)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("lark-status-dismiss")
        }
    }

    private func submitRetry() {
        Haptics.tap()
        let pw = retryPassword
        retryPassword = ""
        Task { await joinModel.retryFailed(password: pw) }
    }

    private func errorLine(_ text: String) -> some View {
        Label {
            Text(text).fixedSize(horizontal: false, vertical: true)
        } icon: {
            ThemedIcon(Theme.Icon.error)
        }
        .font(Theme.Font.caption)
        .foregroundStyle(Theme.danger)
        .accessibilityIdentifier("lark-status-inline-error")
    }

    private func subtitle(for phase: LarkJoinPhase) -> String {
        switch phase {
        case .joining: String(localized: "Joining Feishu meeting…")
        case .joined: String(localized: "Persona is in the meeting")
        case .waiting: String(localized: "Waiting for the meeting to start")
        case .failed: String(localized: "Couldn't join the meeting")
        }
    }

    private func subtitleColor(for phase: LarkJoinPhase) -> Color {
        switch phase {
        case .joining, .waiting: .secondary
        case .joined: Theme.positive
        case .failed: Theme.cautionText
        }
    }

    private func markBackground(for phase: LarkJoinPhase) -> Color {
        switch phase {
        case .failed: Theme.softTint(Theme.caution)
        case .joined: Theme.softTint(Palette.recordingRed)
        case .joining, .waiting: Theme.Fill.chip
        }
    }

    private func cardIdentifier(for phase: LarkJoinPhase) -> String {
        switch phase {
        case .joining: "lark-status-joining"
        case .joined: "lark-status-joined"
        case .waiting: "lark-status-waiting"
        case .failed: "lark-status-failed"
        }
    }
}

/// Lifecycle modifier on the Meetings page: syncs hub state, restores persisted waiting joins,
/// polls `GET .../join/{id}` every 15 seconds while visible & active (and once on foreground),
/// and auto-opens the bot's recording page once joined.
struct LarkMeetingJoinLifecycle: ViewModifier {
    var joinModel: LarkMeetingJoinModel
    var onOpenRecording: (_ id: String, _ name: String) -> Void

    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var scenePhase
    /// Bumped only when returning from background while a waiting join is already active.
    @State private var foregroundPollToken = 0
    @State private var handledForegroundToken = 0

    func body(content: Content) -> some View {
        let scopeID = model.hub?.group ?? "<unpaired>"
        content
            .task(id: "\(scopeID)|\(model.hubFeatures.contains(LarkMeetingJoinRules.feature))") {
                await joinModel.restoreIfNeeded()
            }
            .task(id: "\(scenePhase == .active)|\(joinModel.isWaiting)|\(foregroundPollToken)") {
                guard scenePhase == .active, joinModel.isWaiting else { return }
                let pollNow = foregroundPollToken != handledForegroundToken
                handledForegroundToken = foregroundPollToken
                await joinModel.runWaitingPollLoop(pollImmediately: pollNow)
            }
            .onChange(of: scenePhase) { oldPhase, newPhase in
                if oldPhase != .active && newPhase == .active && joinModel.isWaiting {
                    foregroundPollToken += 1
                }
            }
            .task(id: joinModel.status?.shouldAutoOpen == true ? joinModel.status?.phase : nil) {
                guard let status = joinModel.status,
                      case .joined(let rid) = status.phase,
                      status.shouldAutoOpen else { return }
                if let api = model.api {
                    Task { await MeetingElsewhere.shared.read(api) }
                }
                #if DEBUG
                if ProcessInfo.processInfo.arguments.contains("-larkJoinHoldJoined") { return }
                #endif
                try? await Task.sleep(for: .milliseconds(1200))
                guard !Task.isCancelled else { return }
                if let target = joinModel.consumeAutoOpen(), target.id == rid.rawValue {
                    joinModel.dismissStatus()
                    onOpenRecording(target.id, target.name)
                }
            }
    }
}
#endif
