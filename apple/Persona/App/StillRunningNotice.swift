import Foundation

/// The toast after the owner marks a task done or passes it in the app while its Agent still runs something (#25811;
/// the hub's `still_running`, #25875): "Done: “…”. Agent “…” is still …", with View (the Agent's background work, in its
/// overview) and Undo (the task opens again), as the web says it (#25895). Without `still_running` the app says what it
/// always did.
nonisolated enum StillRunningContext {
    /// Set around a Pass that goes through the done write (`BriefActions.passDirectly`): its toast says Passed.
    @TaskLocal static var passing = false
}

@MainActor enum StillRunningNotice {

    /// Shows the toast for to-do `todoID` titled `title` (empty: the title the to-dos have for it); `passed`: it was
    /// passed (accepted), not ticked.
    static func show(_ work: StillRunningWork, title: String, todoID: String, passed: Bool, group: String) {
        guard work.isSaid else { return }
        let key = SessionKey(group: group, machineID: work.machineID, sessionID: work.sessionID)
        let title = title.isEmpty ? TodoStore.shared.todo(id: todoID)?.title ?? "" : title
        AppModel.shared.toast = Toast(message(work, title: title, passed: passed), style: .success,
            action: .init(title: String(localized: "Undo"), run: { reopen(todoID) }),
            secondary: .init(title: String(localized: "View [Still Running]"), run: {
                AppModel.shared.requestOverview(key, focus: .background)
                AppModel.shared.open(key)
            }))
    }

    /// "Done: “Fix the widget”. Agent “Widget” is still monitoring and waiting for a scheduled wake at 18:30", in the web's
    /// words (`todos.still_running_*`, #25895): "Its Agent" when the Agent carries the task's own title (or none), not
    /// the same name twice.
    nonisolated static func message(_ work: StillRunningWork, title: String, passed: Bool,
                                    calendar: Calendar = .autoupdatingCurrent, locale: Locale = .autoupdatingCurrent) -> String {
        let wake = work.wakeAt?.formatted(Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, calendar: calendar,
                                                           timeZone: calendar.timeZone))
        let things = work.kinds.map { kind -> String in
            switch kind {
            case .loop: String(localized: "running a loop [Still Running]")
            case .background: String(localized: "running background work [Still Running]")
            case .monitor: String(localized: "monitoring [Still Running]")
            case .wake:
                if let wake {
                    String(localized: "waiting for a scheduled wake at \(wake) [Still Running]")
                } else {
                    String(localized: "waiting for a scheduled wake [Still Running]")
                }
            }
        }.formatted(.list(type: .and).locale(locale))
        let agent = work.agent.trimmingCharacters(in: .whitespaces)
        if agent.isEmpty || agent == title.trimmingCharacters(in: .whitespaces) {
            return passed ? String(localized: "Passed: “\(title)”. Its Agent is still \(things) [Still Running]")
                : String(localized: "Done: “\(title)”. Its Agent is still \(things) [Still Running]")
        }
        return passed ? String(localized: "Passed: “\(title)”. Agent “\(agent)” is still \(things) [Still Running]")
            : String(localized: "Done: “\(title)”. Agent “\(agent)” is still \(things) [Still Running]")
    }

    /// Undo: the task opens again (`done: false`); a failure says so.
    private static func reopen(_ id: String) {
        Task {
            do {
                _ = try await TodoStore.shared.update(id: id, done: false, notice: false)
                AppModel.shared.toast = Toast(String(localized: "Task reopened [Action Tray]"), style: .success)
            } catch {
                AppModel.shared.toast = Toast(String(localized: "Couldn't reopen: \(error.localizedDescription)"), style: .error)
            }
            TasksStore.shared.reloadTodos()
        }
    }
}
