#if os(iOS)
import SwiftUI

// What the iPhone shows of the hub's meeting stop and reminders (#22604, MeetingHubStop.swift): the reminder above the
// meeting page's bar, and the meetings other devices record now atop the Recordings page.

/// The hub's reminder for the meeting `id` while this phone records it (#22603): nobody has spoken for a while, or it
/// has run long. End asks first, as the bar's own End does (the question is the bar's); Keep Recording takes it away at
/// once and tells the hub (`MeetingTranscription.keep`). Nothing while none stands. A view of its own that reads only
/// `MeetingTranscription.reminders`, so the hub's captions never redraw it (docs/apple/performance.md P5).
struct MeetingGuardReminderBanner: View {
    var id: UUID
    @State private var transcription = MeetingTranscription.shared

    var body: some View {
        if let reminder = transcription.reminders[id] {
            NoticeBanner(text: reminder.words, tone: .caution, symbol: Theme.Icon.time, lineLimit: nil) {
                HStack(spacing: Theme.Space.l) {
                    Button {
                        Haptics.tap()
                        RecordingLivePresenter.shared.open(askingEnd: id.uuidString.lowercased())
                    } label: {
                        Text("End [Meeting Reminder]")
                    }
                    .foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("meeting-reminder-end")
                    Button {
                        Haptics.tap()
                        transcription.keep(id)
                    } label: {
                        Text("Keep Recording [Meeting Reminder]")
                    }
                    .accessibilityIdentifier("meeting-reminder-keep")
                }
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.bottom, Theme.Space.s)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("meeting-reminder")
            .transition(.opacity)
        }
    }
}

/// The meetings other devices record now (#21156), atop the Recordings page: each one's name, the device and how long
/// it has recorded, and End, which asks as the meeting page's End does and then ends it through the hub (#22551). The
/// row says Ending until the hub no longer lists it; the recording this phone makes is not one of them. Nothing without
/// a hub, or with an older one. The list is read by `MeetingElsewhereReads`, on a section that is always there: an empty
/// one in a List never appears, so it couldn't read.
struct MeetingElsewhereSection: View {
    var onOpenBotRecording: ((_ id: String, _ name: String) -> Void)? = nil
    @Environment(AppModel.self) private var model
    @State private var elsewhere = MeetingElsewhere.shared
    @State private var capture = RecordingCapture.shared
    /// The row whose End is asking.
    @State private var asking: MeetingElsewhere.Row?

    var body: some View {
        let rows = elsewhere.shown(own: capture.recordingID)
        if !rows.isEmpty {
            Section {
                ForEach(rows) { row in
                    MeetingElsewhereRow(
                        row: row,
                        ending: elsewhere.ending[row.id] == .stopping,
                        open: row.isBot ? {
                            let name = row.name.isEmpty ? String(localized: "Meeting") : row.name
                            onOpenBotRecording?(row.id.uuidString.lowercased(), name)
                        } : nil
                    ) { asking = row }
                }
            } header: {
                Text(MeetingElsewhere.sectionTitle(for: rows))
            }
            .accessibleConfirmationDialog(String(localized: "End the Meeting?"),
                                          isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                                          titleVisibility: .visible, hasCancel: true, presenting: asking) { row in
                Button(String(localized: "End and Write the Minutes"), role: .destructive) { end(row) }
                Button("Keep Going [Meeting Room]", role: .cancel) {}
            } message: { row in
                Text(MeetingElsewhere.endMessage(for: row))
            }
        }
    }

    private func end(_ row: MeetingElsewhere.Row) {
        asking = nil
        guard let api = model.api else { return }
        Haptics.tap()
        Task {
            if let refusal = await elsewhere.end(row.id, api: api) {
                model.toast = Toast(MeetingElsewhere.words(refusal), style: .error)
            }
        }
    }
}

/// Reads the meetings other devices record (`MeetingElsewhere`) while the view it is on shows and the app is in front:
/// at once, then every 30 seconds; the reading stops as the page goes.
struct MeetingElsewhereReads: ViewModifier {
    /// Off (the hub's recording module is off): nothing is read.
    var enabled: Bool
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var scenePhase

    func body(content: Content) -> some View {
        content.task(id: enabled && scenePhase == .active) {
            guard enabled, scenePhase == .active else { return }
            #if DEBUG
            MeetingElsewhere.shared.showSampleIfAsked()
            #endif
            while !Task.isCancelled {
                if let api = model.api { await MeetingElsewhere.shared.read(api) }
                try? await Task.sleep(for: MeetingElsewhere.every)
            }
        }
    }
}

/// One meeting another device records: a red dot, its name, the device and its running time, and End (Ending… once
/// asked).
struct MeetingElsewhereRow: View {
    var row: MeetingElsewhere.Row
    var ending: Bool
    /// Opens the bot's recording page when tapped (`device == "lark"`).
    var open: (() -> Void)? = nil
    var end: () -> Void

    var body: some View {
        HStack(spacing: Theme.Space.m) {
            rowLabel
            if ending {
                HStack(spacing: Theme.Space.xs) {
                    ProgressView().controlSize(.small)
                    Text("Ending…").font(Theme.Font.secondary).foregroundStyle(.secondary).lineLimit(1)
                }
                .fixedSize()
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("meeting-elsewhere-ending")
            } else {
                Button(action: end) {
                    HStack(spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.interrupt)
                        Text("End [Meeting Elsewhere]").lineLimit(1)
                    }
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(Theme.danger)
                }
                .themedButton()
                .buttonStyle(.borderless)
                .fixedSize()
                .accessibilityIdentifier("meeting-elsewhere-end")
            }
        }
        // Its words read together, End a button of its own (VoiceOver and the tests reach it).
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("meeting-elsewhere")
    }

    @ViewBuilder private var rowLabel: some View {
        let summary = HStack(spacing: Theme.Space.m) {
            Circle().fill(Palette.recordingRed)
                .scaledFrame(width: Theme.Size.dot, height: Theme.Size.dot)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(row.name.isEmpty ? String(localized: "Meeting") : row.name)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                // The running time moves each second; only this line redraws.
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    Text(detail(at: context.date))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .lineLimit(1)
                }
            }
            .accessibilityElement(children: .combine)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .contentShape(.rect)
        if let open {
            Button(action: open) { summary }
                .buttonStyle(.plain)
        } else {
            summary
        }
    }

    /// "Computer · 12:34": the device, and how long it has recorded when the hub said when it started.
    private func detail(at now: Date) -> String {
        let device = MeetingElsewhere.device(row.device)
        guard let started = row.startedAt else { return device }
        return device + " · " + RecordingFormat.clock(max(0, now.timeIntervalSince(started)))
    }
}
#endif
