import Foundation
import PersonaNavigationSchedules
import PersonaWire
import PersonalTodos
import TasksKernel
import Testing
@testable import Persona

/// To-dos split into Personal To-dos and Tasks on the iPhone (#24893): the pages the sidebar and More list, the
/// Personal To-dos module's state on the assistant, and how its page reads a failure while the module is not up.
@MainActor
struct TodosSplitTests {
    private func catalog(todosSplit: Bool, hasPersonalTodos: Bool, hasTodos: Bool = true) -> [SidebarNavigationCatalog.PageItem] {
        SidebarNavigationCatalog.availablePages(
            hasMessages: false,
            hasStarred: false,
            hasTodos: hasTodos,
            todosSplit: todosSplit,
            hasPersonalTodos: hasPersonalTodos,
            hasHealth: false,
            extensionPages: []
        )
    }

    @Test func theHubsTaskKernelSplitsToDos() {
        #expect(TodosSplit.isOn(features: ["tasks_contracts_v1", "modules"]))
        #expect(!TodosSplit.isOn(features: ["modules", "module.personal-todos"]))
        #expect(!TodosSplit.isOn(features: []))
    }

    @Test func onlyTheLoadedModuleFlagEnablesPersonalToDosInNavigation() {
        #expect(TodosSplit.hasPersonalTodos(features: ["tasks_contracts_v1", "modules", "module.personal-todos"]))
        #expect(!TodosSplit.hasPersonalTodos(features: ["tasks_contracts_v1", "modules"]))
        #expect(!TodosSplit.hasPersonalTodos(features: []))
    }

    @Test func liveAssistantCapabilitiesSupersedeTheConnectionHello() throws {
        let enabled = try JSONDecoder().decode(HubManager.self, from: Data(
            #"{"id":"assistant","online":true,"tasks_contracts_v1":true,"module_features":["modules","module.personal-todos"]}"#.utf8
        ))
        let disabled = try JSONDecoder().decode(HubManager.self, from: Data(
            #"{"id":"assistant","online":true,"module_features":["modules"]}"#.utf8
        ))
        let offline = try JSONDecoder().decode(HubManager.self, from: Data(
            #"{"id":"assistant","online":false,"tasks_contracts_v1":true}"#.utf8
        ))
        let staleHello: Set<String> = ["tasks_contracts_v1", "modules", "module.personal-todos"]
        #expect(TodosSplit.isOn(features: [], assistant: enabled))
        #expect(TodosSplit.hasPersonalTodos(features: [], assistant: enabled))
        #expect(!TodosSplit.isOn(features: staleHello, assistant: disabled))
        #expect(!TodosSplit.hasPersonalTodos(features: staleHello, assistant: disabled))
        #expect(!TodosSplit.hasPersonalTodos(features: staleHello, assistant: offline))
        #expect(!TodosSplit.hasPersonalTodos(features: staleHello, isDefaultAssistant: false))
    }

    @Test func splitListsOnlyTasksWhilePersonalToDosIsUnavailable() {
        let expected = ["inbox", "tasks", "routines", "kb", "machines"]
        #expect(catalog(todosSplit: true, hasPersonalTodos: false).map(\.id.rawValue) == expected)
        #expect(catalog(todosSplit: true, hasPersonalTodos: false, hasTodos: false).map(\.id.rawValue) == expected)
    }

    @Test func splitListsPersonalToDosAndTasksUnderTheWebsKeysWhenTheModuleLoads() {
        let split = catalog(todosSplit: true, hasPersonalTodos: true)
        #expect(split.map(\.id.rawValue) == ["inbox", "personal-todos", "tasks", "routines", "kb", "machines"])
    }

    @Test func turningOffTheSplitRestoresTheLegacyCatalog() {
        let legacy = catalog(todosSplit: false, hasPersonalTodos: true)
        #expect(legacy.map(\.id.rawValue) == ["inbox", "todos", "routines", "kb", "machines"])
        let unsupported = catalog(todosSplit: false, hasPersonalTodos: false, hasTodos: false)
        #expect(unsupported.map(\.id.rawValue) == ["inbox", "routines", "kb", "machines"])
    }

    @Test func theModulesStateSaysWhetherItIsOnAndRunning() throws {
        func state(_ json: String) throws -> PersonalTodosModuleSwitch.State {
            try JSONDecoder().decode(PersonalTodosModuleSwitch.State.self, from: Data(json.utf8))
        }
        let off = try state(#"{"enabled":[],"disabled":[],"opt_in":["personal-todos"],"loaded":[],"restart_required":false}"#)
        #expect(!off.isOn && !off.isLoaded)
        let waiting = try state(#"{"enabled":["personal-todos"],"loaded":[],"restart_required":true}"#)
        #expect(waiting.isOn && !waiting.isLoaded)
        let running = try state(#"{"loaded":["personal-todos"]}"#)
        #expect(running.isOn && running.isLoaded)
        let turnedOff = try state(#"{"disabled":["personal-todos"],"loaded":["personal-todos"]}"#)
        #expect(!turnedOff.isOn && turnedOff.isLoaded)
    }

    @Test(arguments: [true, false])
    func theEnableReceiptOpensOrRestartsOnlyTheSelectedAssistant(loaded: Bool) async throws {
        let receipt = loaded
            ? #"{"enabled":["personal-todos"],"disabled":["cold-module"],"loaded":["personal-todos"],"restart_required":true}"#
            : #"{"enabled":["personal-todos"],"loaded":["weekly-review"],"restart_required":true}"#
        let transport = TaskTransport(baseURL: URL(string: "https://example.com")!) { request in
            #expect(request.httpMethod == "PUT")
            #expect(request.url?.path == "/api/v1/assistant/modules")
            #expect(request.value(forHTTPHeaderField: "X-Persona-Manager") == "personal-manager")
            let response = HTTPURLResponse(url: try #require(request.url), statusCode: 200, httpVersion: nil, headerFields: nil)
            return (Data(receipt.utf8), try #require(response))
        }
        let moduleSwitch = PersonalTodosModuleSwitch(transport: transport, manager: TaskManagerID(rawValue: "personal-manager"))
        var actions: [String] = []
        try await PersonalTodosStartingView.enable(moduleSwitch,
                                                    onLoaded: { actions.append("open") },
                                                    onRestart: { actions.append("restart") })
        #expect(actions == [loaded ? "open" : "restart"])
    }

    @Test func aRestartingAssistantIsWaitedForAndAnOlderOneToldToUpdate() {
        #expect(PersonalTodosStartingView.isOffline(TaskRequestError.http(status: 503, code: "assistant_offline", message: nil)))
        #expect(!PersonalTodosStartingView.isOffline(TaskRequestError.http(status: 409, code: "manager_quiesced", message: nil)))
        #expect(PersonalTodosStartingView.isUnsupported(TaskRequestError.http(status: 404, code: nil, message: nil)))
        #expect(!PersonalTodosStartingView.isUnsupported(TaskRequestError.http(status: 500, code: nil, message: nil)))
        #expect(!PersonalTodosStartingView.isUnsupported(TaskRequestError.invalidResponse))
    }

    @Test func aLinkedToDoOpensOnItsOwnSide() {
        var task = TodoItem(id: "todo_1", title: "Ship the report")
        task.itemType = .task
        var personal = TodoItem(id: "todo_2", title: "Pay the rent")
        personal.itemType = .personal
        #expect(TodosSurfaceRequest.side(of: task, personalTodosOn: true) == .core)
        #expect(TodosSurfaceRequest.side(of: personal, personalTodosOn: true) == .personal)
        // one this app has not read opens on Tasks, as the web does
        #expect(TodosSurfaceRequest.side(of: nil, personalTodosOn: true) == .core)
    }

    /// While Personal To-dos is not on, the hub lists every to-do on Tasks (#26743): a link to any of them opens there,
    /// never on the page that only offers to turn the module on.
    @Test func everyToDoOpensOnTasksWhilePersonalToDosIsOff() {
        var personal = TodoItem(id: "todo_2", title: "Release check")
        personal.itemType = .personal
        var task = TodoItem(id: "todo_1", title: "Ship the report")
        task.itemType = .task
        #expect(TodosSurfaceRequest.side(of: personal, personalTodosOn: false) == .core)
        #expect(TodosSurfaceRequest.side(of: task, personalTodosOn: false) == .core)
        #expect(TodosSurfaceRequest.side(of: nil, personalTodosOn: false) == .core)

        let request = TodosSurfaceRequest()
        var opened = false
        request.open(todo: "todo_never_read", personalTodosOn: false) { opened = true }
        #expect(opened && request.surface == .core && !request.allowsPersonalSetup && request.detail == "todo_never_read")
    }

    @Test func aCalendarLinkSelectsThePersonalSideBeforeOpening() {
        let request = TodosSurfaceRequest()
        let mode = StoredValue(wrappedValue: TodosViewMode.list, "todos.view")
        let previousMode = mode.wrappedValue
        defer { mode.wrappedValue = previousMode }
        mode.wrappedValue = .list

        var opened = false
        request.openCalendar {
            opened = true
            #expect(request.surface == .personal)
            #expect(request.allowsPersonalSetup)
            #expect(mode.wrappedValue == .calendar)
        }
        #expect(opened)

        request.open(.core) {}
        #expect(request.surface == .core)
        #expect(!request.allowsPersonalSetup)
    }

    /// A saved key across the split (#24893): a pinned To-dos is Tasks while split, a pinned Tasks or Personal To-dos is
    /// To-dos once the Task Kernel is off, and a key no page answers to resolves to nothing.
    @Test func aSavedKeyNamesThePageInItsPlace() {
        func resolve(_ key: String, split: Bool, hasPersonalTodos: Bool = false) -> String? {
            let available = catalog(todosSplit: split, hasPersonalTodos: hasPersonalTodos)
            return SidebarNavigationCatalog.resolve(NavigationPageID(rawValue: key), in: available)?.id.rawValue
        }
        #expect(resolve("todos", split: true) == "tasks")
        #expect(resolve("tasks", split: false) == "todos")
        #expect(resolve("personal-todos", split: false) == "todos")
        #expect(resolve("tasks", split: true) == "tasks")
        #expect(resolve("personal-todos", split: true, hasPersonalTodos: true) == "personal-todos")
        #expect(resolve("personal-todos", split: true) == nil)
        #expect(resolve("inbox", split: true) == "inbox")
        #expect(resolve("health", split: true) == nil)
        #expect(resolve("p:gone/page", split: false) == nil)
        #expect(SidebarNavigationCatalog.todosSurface(for: SidebarNavigationCatalog.tasks) == .core)
        #expect(SidebarNavigationCatalog.todosSurface(for: SidebarNavigationCatalog.personalTodos) == .personal)
        #expect(SidebarNavigationCatalog.todosSurface(for: SidebarNavigationCatalog.todos) == nil)
    }
}
