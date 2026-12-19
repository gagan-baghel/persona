import SwiftUI

/// Recording metadata section for read-only hub recordings opened in Knowledge (`GET /api/v1/kb/recordings/{id}`),
/// displaying the recording device (mapping `meta.device == "lark"` to Feishu meeting bot), start time, duration and,
/// for a meeting Persona attends, its role. While a hub-hosted meeting runs and its bot can speak, the role is a
/// Participant / Listener choice (`HubMeetingAttendance`, #28480), as on the web meeting page and the Feishu card.
struct KBRecordingMetaSection: View {
    var meta: KBRecordingMeta
    /// The recording, for its live role (iPhone); nil: the role is the recording's own.
    var recording: UUID? = nil

    var body: some View {
        #if os(iOS)
        if let recording {
            KBRecordingFactsSection(meta: meta, shelf: HubMeetingAttendance.shared.shelf(recording),
                                    switchRole: { _ = HubMeetingAttendance.shared.set(recording, $0, from: $1) })
        } else {
            KBRecordingFactsSection(meta: meta, shelf: nil, switchRole: { _, _ in })
        }
        #else
        KBRecordingFactsSection(meta: meta)
        #endif
    }
}

/// The facts rows; reads only its recording's attendance shelf (docs/apple/performance.md P5).
private struct KBRecordingFactsSection: View {
    var meta: KBRecordingMeta
    #if os(iOS)
    var shelf: HubMeetingAttendance.Shelf?
    var switchRole: (HubMeetingRole, HubMeetingRole?) -> Void
    #endif

    /// The recording's own role, before (or without) the hub's live word.
    private var recordedRole: HubMeetingRole? { meta.attendance.flatMap(HubMeetingRole.init(wire:)) }

    /// The role the row shows: the switch on its way, else the hub's live word, else the recording's.
    private var shownRole: HubMeetingRole? {
        #if os(iOS)
        (shelf?.state ?? HubMeetingAttendanceState()).shown(fallback: recordedRole)
        #else
        recordedRole
        #endif
    }

    /// The role can be switched here: the meeting runs and its bot can speak (`HubMeetingAttendanceState.offersSwitch`).
    private var switchable: Bool {
        #if os(iOS)
        guard let shelf else { return false }
        return shelf.state.offersSwitch(recordingEnded: meta.ended || meta.isTrimmed)
        #else
        false
        #endif
    }

    var body: some View {
        let role = shownRole
        if meta.deviceLabel != nil || meta.startedAt != nil || meta.durationSeconds != nil || role != nil {
            if let role, switchable {
                Section { rows(role: role) } footer: {
                    Text(role.hint).accessibilityIdentifier("kb-recording-persona-hint")
                }
            } else {
                Section { rows(role: role) }
            }
        }
    }

    @ViewBuilder private func rows(role: HubMeetingRole?) -> some View {
        if let deviceLabel = meta.deviceLabel {
            LabeledContent(String(localized: "Recorded by [Recording Meta]")) {
                Text(deviceLabel)
                    .lineLimit(1)
                    .accessibilityIdentifier("kb-recording-device")
            }
        }
        if let startedAt = meta.startedAt {
            LabeledContent(String(localized: "Started")) {
                Text(ItemFacts.format(startedAt)).monospacedDigit().lineLimit(1)
            }
        }
        if let duration = meta.durationSeconds, duration > 0 {
            LabeledContent(String(localized: "Duration [Recording Meta]")) {
                Text(RecordingFormat.clock(duration)).monospacedDigit().lineLimit(1)
            }
        }
        if let role {
            #if os(iOS)
            if switchable {
                roleChoice(role)
            } else {
                roleRow(role)
            }
            if let problem = shelf?.state.problem {
                Label(problem, systemImage: Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("kb-recording-persona-problem")
            }
            #else
            roleRow(role)
            #endif
        }
    }

    /// "Persona   Listener": the role, as the other facts read.
    private func roleRow(_ role: HubMeetingRole) -> some View {
        LabeledContent("Persona") {
            Text(role.title)
                .lineLimit(1)
                .accessibilityIdentifier("kb-recording-persona")
        }
    }

    #if os(iOS)
    /// "Persona   Listener ⌃⌄": the same row as the list's own picker row, its value a menu of the two roles, with a
    /// spinner by the label while a switch is on its way (the choice shows at once and waits for the hub's answer).
    private func roleChoice(_ role: HubMeetingRole) -> some View {
        let busy = shelf?.state.busy == true
        return Picker(selection: Binding(get: { role }, set: { switchRole($0, role) })) {
            ForEach(HubMeetingRole.allCases) { Text($0.title).lineLimit(1).tag($0) }
        } label: {
            HStack(spacing: Theme.Space.s) {
                Text("Persona").lineLimit(1)
                if busy { ProgressView().controlSize(.small) }
            }
        }
        .pickerStyle(.menu)
        .disabled(busy)
        .accessibilityIdentifier("kb-recording-persona-choice")
    }
    #endif
}

/// Read-only transcript section for hub recordings opened in Knowledge, supporting timestamp jumps from the minutes.
struct KBRecordingTranscriptSection: View {
    var sentences: [RecordingSentence]
    var lit: Int?

    var body: some View {
        if !sentences.isEmpty {
            let ids = RecordingDetailView.stableIDs(sentences)
            Section("Transcript") {
                ForEach(Array(sentences.enumerated()), id: \.offset) { index, sentence in
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        Text(RecordingFormat.clock(sentence.start))
                            .font(Theme.Font.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Text(sentence.text)
                            .readingContent()
                            .font(Theme.Font.body)
                            .textSelection(.enabled)
                    }
                    .id(ids[index])
                    .listRowBackground(lit == index ? Theme.accentTint : nil)
                    .accessibilityIdentifier(lit == index ? "kb-recording-sentence-lit" : "kb-recording-sentence")
                }
            }
        }
    }
}
