import PersonaWire
import SwiftUI

@Observable @MainActor final class MemoryDreamHistoryModel {
    private(set) var status: MemoryDreamStatus?
    private(set) var unavailable = false
    private(set) var saving = false
    private(set) var failed = false
    @ObservationIgnored private var revision = 0
    @ObservationIgnored private let deps: AssistantDeps

    private let path = "/api/v1/assistant/memory/dreams"

    init(deps: AssistantDeps = .live) { self.deps = deps }

    func reset() {
        revision += 1
        status = nil
        unavailable = false
        saving = false
        failed = false
    }

    func load() async {
        guard let api = deps.api(), !saving else { return }
        revision += 1
        let ticket = revision
        do {
            let data = try await api.request("GET", path, timeout: 8)
            guard ticket == revision, !Task.isCancelled else { return }
            let read = try JSON.decoder.decode(MemoryDreamStatus.self, from: data)
            if read != status { status = read }
            unavailable = false
            failed = false
        } catch {
            guard ticket == revision, !Task.isCancelled else { return }
            if let error = error as? APIError, error.status == 404 || error.status == 405 {
                unavailable = true
            } else {
                failed = true
            }
        }
    }

    func observe() async {
        while !Task.isCancelled {
            await load()
            if unavailable { break }
            let moreOften = status?.current.state == .running ||
                status?.history.contains(where: { $0.change?.undo == .pending }) == true
            do { try await Task.sleep(for: .seconds(moreOften ? 4 : 12)) } catch { break }
        }
    }

    func undo(_ id: MemoryDreamOperationID) async {
        guard let api = deps.api(), !saving, status?.history.contains(where: { $0.id == id }) == true,
              id.rawValue.range(of: #"^[0-9]+-[0-9a-f]+$"#, options: .regularExpression) != nil else { return }
        revision += 1
        let ticket = revision
        saving = true
        failed = false
        do {
            let data = try await api.request("POST", "\(path)/\(id.rawValue)/undo", timeout: 20)
            guard ticket == revision else { return }
            status = try JSON.decoder.decode(MemoryDreamStatus.self, from: data)
            saving = false
        } catch {
            guard ticket == revision else { return }
            saving = false
            await load()
            let undo = status?.history.first(where: { $0.id == id })?.change?.undo
            if undo == nil || undo == .available { failed = true }
        }
    }
}

struct MemoryDreamHistorySection: View {
    let history: MemoryDreamHistoryModel
    let refreshMemory: () async -> Void
    @State private var showHistory = false

    var body: some View {
        if let status = history.status {
            Section("Automatic Memory Organization") {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(phase(status.current.state)).font(Theme.Font.heading)
                    if let reason = status.current.reason {
                        Text(explanation(reason)).font(Theme.Font.secondary).foregroundStyle(.secondary)
                    }
                    if let next = dreamDate(status.current.nextAt) {
                        Text(next, format: .dateTime.month().day().hour().minute())
                            .font(Theme.Font.secondary).foregroundStyle(.secondary)
                    }
                }
                .accessibilityIdentifier("memory-dream-current")
                if let last = status.last {
                    NavigationLink {
                        MemoryDreamRunDetail(history: history, id: last.id, refreshMemory: refreshMemory)
                    } label: {
                        VStack(alignment: .leading, spacing: Theme.Space.xs) {
                            Text("Last Organization").font(Theme.Font.secondary).foregroundStyle(.secondary)
                            MemoryDreamRunRow(run: last)
                        }
                    }
                    .accessibilityIdentifier("memory-dream-last")
                    if status.history.count > 1 {
                        DisclosureSection("Organization History", isExpanded: $showHistory) {
                            ForEach(status.history.dropFirst(), id: \.id) { run in
                                NavigationLink {
                                    MemoryDreamRunDetail(history: history, id: run.id, refreshMemory: refreshMemory)
                                } label: {
                                    MemoryDreamRunRow(run: run)
                                }
                            }
                        }
                    }
                } else {
                    Text("Memory Organization Hasn't Run Yet").font(Theme.Font.secondary).foregroundStyle(.secondary)
                }
                if history.failed {
                    Text("Couldn't Refresh Memory Organization").foregroundStyle(Theme.danger)
                }
            }
        } else if history.failed {
            Section("Automatic Memory Organization") {
                Button("Retry Memory Organization Status") { Task { await history.load() } }
            }
        }
    }
}

private struct MemoryDreamRunRow: View {
    let run: MemoryDreamRun

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(result(run.state)).font(Theme.Font.heading)
            Text(kind(run.kind)).font(Theme.Font.secondary).foregroundStyle(.secondary)
            if let date = dreamDate(run.finishedAt ?? run.startedAt) {
                Text(date, format: .dateTime.month().day().hour().minute())
                    .font(Theme.Font.secondary).foregroundStyle(.secondary)
            }
            if run.change?.sourceDeleted == true {
                Text("Original Conversation Deleted").font(Theme.Font.secondary).foregroundStyle(.secondary)
            } else if let summary = run.change?.summary {
                Text(verbatim: summary).font(Theme.Font.secondary).lineLimit(2)
            }
        }
    }
}

private struct MemoryDreamRunDetail: View {
    @Environment(AppModel.self) private var app
    @State private var confirmUndo = false
    @State private var missingSource = false
    let history: MemoryDreamHistoryModel
    let id: MemoryDreamOperationID
    let refreshMemory: () async -> Void

    var body: some View {
        List {
            if let run = history.status?.history.first(where: { $0.id == id }) {
                details(run)
            } else {
                Text("Memory Organization Status Unavailable").foregroundStyle(.secondary)
            }
        }
        .themedPage()
        .pageTitle(String(localized: "Memory Organization Details"))
        .alert("Undo This Memory Change?", isPresented: $confirmUndo) {
            Button("Cancel", role: .cancel) {}
            Button("Undo Memory Change", role: .destructive) {
                Task {
                    await history.undo(id)
                    await refreshMemory()
                }
            }
        } message: {
            Text("Persona will restore the earlier memory if it hasn't been edited since.")
        }
        .alert("Memory Source Unavailable", isPresented: $missingSource) {
            Button("OK", role: .cancel) {}
        }
        .tabActiveTask(id: id) { await history.observe() }
    }

    @ViewBuilder private func details(_ run: MemoryDreamRun) -> some View {
        Section {
            MemoryDreamRunRow(run: run)
            if let reason = run.reason {
                Text(explanation(reason)).foregroundStyle(.secondary)
            }
        }
        if let change = run.change {
            if change.sourceDeleted != true {
                Section("Before Memory Organization") { value(change.before) }
                Section("After Memory Organization") { value(change.after) }
            }
            if let sources = change.sources, !sources.isEmpty {
                Section("Memory Sources") {
                    ForEach(sources, id: \.href) { source in
                        Button(sourceText(source)) {
                            guard source.href.hasPrefix("/persona/"),
                                  let url = URL(string: "persona://open" + source.href) else {
                                missingSource = true
                                return
                            }
                            missingSource = app.openOwnLink(url) == nil
                        }
                        .lineLimit(1)
                    }
                }
            }
            Section {
                if change.undo == .available || change.undo == .pending {
                    Button("Undo Memory Change", role: .destructive) { confirmUndo = true }
                        .disabled(history.saving || change.undo == .pending)
                        .accessibilityIdentifier("memory-dream-undo")
                }
                if history.saving || change.undo == .pending {
                    ProgressView("Undo Requested")
                } else if change.undo == .undone {
                    Text("Memory Change Undone")
                } else if change.undo == .conflict {
                    Text("Memory Was Edited Later. Undo Kept Your Newer Changes.")
                } else if change.undo == .expired {
                    Text("Undo Is No Longer Available for This Change")
                }
                if history.failed {
                    Text("Couldn't Refresh Memory Organization").foregroundStyle(Theme.danger)
                }
            }
        }
    }

    @ViewBuilder private func value(_ text: String?) -> some View {
        if let text, !text.isEmpty {
            Text(verbatim: text).textSelection(.enabled)
        } else {
            Text("Nothing Saved").foregroundStyle(.secondary)
        }
    }

    private func sourceText(_ source: MemoryDreamSource) -> String {
        if let label = source.label, !label.isEmpty { return label }
        return source.kind == .message ? String(localized: "Open Source Message") : String(localized: "Open Source Conversation")
    }
}

private func dreamDate(_ date: String?) -> Date? {
    guard let date else { return nil }
    return try? Date.ISO8601FormatStyle().parse(date)
}

private func phase(_ state: MemoryDreamPhase) -> LocalizedStringResource {
    switch state {
    case .off: "Automatic Memory Organization Off"
    case .waiting: "Waiting to Organize Memory"
    case .running: "Organizing Memory"
    case .unknown: "Memory Organization Status Unavailable"
    }
}

private func result(_ state: MemoryDreamState) -> LocalizedStringResource {
    switch state {
    case .noChange: "No Memory Changes"
    case .changed: "Memory Updated"
    case .failed: "Couldn't Organize Memory"
    case .unknown: "Memory Organization Status Unavailable"
    }
}

private func kind(_ kind: MemoryDreamKind) -> LocalizedStringResource {
    switch kind {
    case .preferences: "Preferences from Your Main Chat"
    case .communicationStyle: "Communication Style"
    case .unknown: "Automatic Memory Organization"
    }
}

private func explanation(_ reason: MemoryDreamReason) -> LocalizedStringResource {
    switch reason {
    case .disabled: "Turn on automatic organization to let Persona review new information."
    case .noConversation: "Waiting for your first conversation with Persona."
    case .conversationBusy: "Persona waits until your main conversation is idle."
    case .computerOffline: "Persona will check again when your computer is online."
    case .dailyLimit: "Persona checks for new information at most once a day."
    case .noInput: "There's nothing new to review yet."
    case .checking: "Persona checks for new information in the background."
    case .model: "Persona couldn't finish the review. It will check again later."
    case .memory: "Persona couldn't access this memory. It will check again later."
    case .interrupted: "This review stopped before it could finish."
    case .computerUpdate: "Update Persona Link on your computer to organize memory."
    case .changedElsewhere: "Persona kept the newer changes you made to this memory."
    case .unknown: "Memory Organization Status Unavailable"
    }
}
