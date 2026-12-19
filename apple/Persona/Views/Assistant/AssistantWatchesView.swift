import BeautifulUI
import SwiftUI

/// Settings › Assistant › Watching for You (and Scheduled Tasks' link to it, #21594): each watch in plain words (what it
/// watches for, what happens on a match, whether it stays on, its state, when it last matched), a switch that pauses or
/// resumes it, and Delete after a confirmation. Reads again on the assistant's `assistant_watches` pushes.
struct AssistantWatchesView: View {
    @Environment(AppModel.self) private var model
    @State private var page = AssistantWatchesModel()
    /// The watch whose delete is being confirmed.
    @State private var confirming: AssistantWatch?

    var body: some View {
        List {
            if let watches = page.watches {
                if watches.isEmpty {
                    EmptyStateView(symbol: Theme.Icon.watching, title: String(localized: "Nothing being watched"),
                                   message: String(localized: "Ask Persona in a chat, for example “tell me when Alice emails me” or “let me know if someone mentions billing in this group”, and it shows up here."))
                        .listRowBackground(Color.clear)
                        .accessibilityIdentifier("watches.empty")
                } else {
                    Section {
                        ForEach(watches) { watch in row(watch) }
                    } header: {
                        if let counts = page.counts.flatMap(AssistantWatchText.counts) { Text(counts).monospacedDigit() }
                    } footer: {
                        Text("Persona watches incoming mail, chats and updates on its own, and tells you or follows up when something matches. Swipe left on one to delete it.")
                    }
                }
            } else if let failure = page.failure {
                switch failure {
                case .forbidden:
                    EmptyStateView(symbol: Theme.Icon.locked, title: String(localized: "Needs full access [Watching for You]"),
                                   message: String(localized: "Only a device with full access can see and change what Persona is watching for you."))
                        .listRowBackground(Color.clear)
                        .accessibilityIdentifier("watches.forbidden")
                case .unsupported:
                    EmptyStateView(symbol: Theme.Icon.watching, title: String(localized: "Not on this hub yet [Watching for You]"),
                                   message: String(localized: "Update Persona on the hub machine to see and manage what it's watching for you here."))
                        .listRowBackground(Color.clear)
                        .accessibilityIdentifier("watches.unsupported")
                case .unavailable(let text):
                    // A button, not only pull to refresh: the Mac's list has no pull.
                    EmptyStateView(symbol: Theme.Icon.error, title: String(localized: "Couldn't load what Persona is watching"), message: text,
                                   action: (title: String(localized: "Retry [Components b8784c]"), run: { Task { await page.load() } }))
                        .listRowBackground(Color.clear)
                        .accessibilityIdentifier("watches.failed")
                }
            } else {
                ProgressView().frame(maxWidth: .infinity).listRowBackground(Color.clear)
            }
        }
        .animation(Theme.Motion.layout, value: page.watches)
        .themedPage()
        .pageTitle(String(localized: "Watching for You"))
        .task { await load() }
        .refreshable { await page.load() }
        // Another assistant is current and the page is still up (in Settings): its watches are read instead.
        .onChange(of: model.assistantSwitches) {
            confirming = nil
            Task { await page.restart() }
        }
        .onChange(of: model.assistantWatchesEvent) { _, event in Task { await page.changed(manager: event.manager) } }
        // Back after the socket dropped: pushes may have been missed meanwhile.
        .onChange(of: model.hubHellos) { Task { await page.load() } }
        .accessibleConfirmationDialog(String(localized: "Stop watching?"),
                                      isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                                      titleVisibility: .visible, hasCancel: true, presenting: confirming) { watch in
            Button(String(localized: "Delete [Watching for You]"), role: .destructive) { Task { await page.delete(watch) } }
                .accessibilityIdentifier("watches.confirmDelete")
            Button(String(localized: "Cancel"), role: .cancel) {}
        } message: { watch in
            Text(AssistantWatchText.deleteMessage(watch))
        }
    }

    private func row(_ watch: AssistantWatch) -> some View {
        AssistantWatchRow(watch: watch, busy: page.busy.contains(watch.id)) { on in
            Haptics.tap()
            Task { await page.setWatching(watch, on: on) }
        }
        .modifier(AssistantWatchRowLook())
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            // Not a destructive role: the row stays until the confirmation's Delete.
            Button { confirming = watch } label: { Label(String(localized: "Delete [Watching for You]"), systemImage: Theme.Icon.delete) }
                .tint(Theme.danger)
        }
        .contextMenu {
            Button { Task { await page.setWatching(watch, on: !watch.isActive) } } label: {
                Label(AssistantWatchRow.switchWord(watch), systemImage: watch.isActive ? Theme.Icon.pause : Theme.Icon.resume)
            }
            Button(role: .destructive) { confirming = watch } label: {
                Label(String(localized: "Delete… [Watching for You]"), systemImage: Theme.Icon.delete)
            }
        }
    }

    private func load() async {
        await page.load()
        #if DEBUG
        // `-openAssistantPage watchDelete`: the first watch's delete confirmation, for screenshots.
        if UserDefaults.standard.string(forKey: "openAssistantPage") == "watchDelete", confirming == nil {
            confirming = page.watches?.first
        }
        #endif
    }
}

/// One watch: its mark, its name, what it watches for, what happens on a match and whether it stays on, its state and
/// when it last matched, and its switch (on: watching; off: paused, or a one-time one that matched).
struct AssistantWatchRow: View {
    var watch: AssistantWatch
    var busy: Bool
    var toggle: (Bool) -> Void

    /// What the switch (and the menu) does next: pause, resume, or watch a one-time one that matched again.
    static func switchWord(_ watch: AssistantWatch) -> String {
        switch watch.status {
        case .active: String(localized: "Pause [Watching for You]")
        case .completed: String(localized: "Watch Again [Watching for You]")
        case .paused, .other: String(localized: "Resume [Watching for You]")
        }
    }

    private var tint: Color {
        switch watch.status {
        case .active: Theme.accent
        case .completed: Theme.positive
        case .paused, .other: Theme.Hue.gray
        }
    }

    var body: some View {
        if StyleSpec.current.components == .beautiful { capsule } else { plain }
    }

    private var toggleView: some View {
        Toggle(watch.title, isOn: Binding(get: { watch.isActive }, set: toggle))
            .labelsHidden()
            .disabled(busy)
            .accessibilityHint(Self.switchWord(watch))
            .accessibilityIdentifier("watch-switch-\(watch.id)")
    }

    /// The BeautifulUI style: its task capsule, as Scheduled Tasks draws a task.
    private var capsule: some View {
        // The capsule's footnote is one line: the state's short words there, when it last matched with the rest.
        let what = [AssistantWatchText.match(watch), AssistantWatchText.onMatch(watch) + " · " + AssistantWatchText.lifecycle(watch),
                    watch.instruction, AssistantWatchText.lastMatched(watch)].compactMap { $0 }
        let state = [AssistantWatchText.status(watch), watch.spaceLabel].compactMap { $0 }
        return TaskRow(TaskItem(id: watch.id, title: watch.title, subtitle: what.joined(separator: "\n"),
                                footnote: state.joined(separator: " · "), status: .pending(step: 0)),
                       accessory: .none, titleLines: 2, subtitleLines: 8, action: nil) {
            IconTile(AssistantWatchText.symbol(watch), tint: tint)
        } trailing: {
            toggleView
        } detail: {
            EmptyView()
        }
        .opacity(watch.isActive ? 1 : 0.75)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("watch-\(watch.id)")
    }

    private var plain: some View {
        HStack(alignment: .top, spacing: Theme.Space.m) {
            ThemedIcon(AssistantWatchText.symbol(watch))
                .font(Theme.Font.heading)
                .foregroundStyle(.white)
                .scaledFrame(width: Theme.Size.wellM, height: Theme.Size.wellM)
                .background(tint.gradient, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(watch.title).font(Theme.Font.heading).lineLimit(2)
                Text(AssistantWatchText.match(watch))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                Label(AssistantWatchText.onMatch(watch) + " · " + AssistantWatchText.lifecycle(watch),
                      systemImage: watch.onMatch == "wake" ? Theme.Icon.conversation : Theme.Icon.notifications)
                    .labelStyle(AssistantCompactLabel())
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                if let instruction = watch.instruction {
                    Text(instruction)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                // The state's chips, then when it last matched; the words go under them when they don't fit beside.
                FlowLayoutRow(spacing: Theme.Space.sm) {
                    Chip(text: AssistantWatchText.status(watch), look: .tint(tint), compact: true)
                    if let space = watch.spaceLabel { Chip(text: space, compact: true) }
                    Text(AssistantWatchText.lastMatched(watch))
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("watch-\(watch.id)")
            toggleView
        }
        .padding(.vertical, Theme.Space.xxs)
        .opacity(watch.isActive ? 1 : 0.75)
    }
}

/// A watch on the list: in the BeautifulUI style its capsule stands on the page (no list background or line), as
/// Scheduled Tasks' rows; otherwise the list's row.
private struct AssistantWatchRowLook: ViewModifier {
    func body(content: Content) -> some View {
        if StyleSpec.current.components == .beautiful {
            content
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: Theme.Space.xs, leading: Theme.Space.l, bottom: Theme.Space.xs, trailing: Theme.Space.l))
        } else {
            content
        }
    }
}
