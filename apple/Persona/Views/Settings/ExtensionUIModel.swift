import Foundation
import Observation
import PersonaWire

// A plugin's declarative UI (docs/extensions/extensions.md「Declarative UI」): the plugin sends a View made of a few fixed kinds of items, the
// app draws them with its own design system (ExtensionViewRenderer) and sends the buttons back. Nothing of the plugin
// runs here; its tones become the app's role colors, it gives no colors, sizes or icons.

// The View, its components, actions and places are the schema's (apple/Packages/PersonaWire/Sources/PersonaWire/ExtensionWire.swift,
// schema/extension/view.schema.json); what follows is how the app reads them.

nonisolated extension ExtensionUIPlace: Identifiable {
    /// The extension that draws it: `extension` under /api/v1/extensions, `plugin` under the old path (#1844).
    var owner: String { self.extension?.isEmpty == false ? self.extension! : (plugin ?? "") }
    /// Stable identity for lists containing slots from more than one extension.
    var scopedID: String { owner + "/" + id }
    /// The extension's name (its entries say whose they are).
    var ownerName: String? { extensionName?.isEmpty == false ? extensionName : pluginName }

    /// The slots this app draws (anything else from a newer hub is ignored). `extension_page` is UI version 3's name for
    /// `plugin_page` (docs/extensions/extensions.md「UI version 3」, compatibility).
    static let slots: Set<String> = ["plugin_page", "extension_page", "launcher_section", "nav_page", "overview_card",
                                     "machine_section", "inbox_item"]

    /// An extension's own page in Settings › Extensions › it.
    var isExtensionPage: Bool { placement.isEmpty || placement == "plugin_page" || placement == "extension_page" }
}

/// Only a mounted native page host can offer a concrete presentation. An
/// extension's preferred layout never determines what the app advertises.
nonisolated enum ExtensionConversationPresentation: String, Equatable, Sendable {
    case panel, sheet, page
}

nonisolated extension ExtensionUIContext {
    func offeringConversation(_ presentation: ExtensionConversationPresentation?) -> Self {
        var copy = self
        copy.conversationPresentations = presentation.map { [$0.rawValue] }
        return copy
    }

    #if os(iOS)
    /// The UI version a whole page of the app draws (`ExtensionPageView`): 8's columns (#9158), 9's gauge rings
    /// (`ExtensionTiles.swift`), 10's native graph canvas (`ExtensionGraph.swift`, #9727), 11's 3D scene
    /// (`ExtensionScene.swift`, #12544), 12's interactive map (`ExtensionMap.swift`), 13's code navigate,
    /// 14's native reactive engine (`cell_strip`, `matrix_grid`, `diagram`, `formula`, `control_bar`, `$expr`),
    /// 15's visibility, graph steps and sortable tables, 16's header thumbnails, 17's charts and 18's local forms, copy, folding and sheets.
    static let pageVersion = 18

    /// The UI version the app's cards and sections draw: the same components, with code components read-only and a
    /// graph, 3D scene or map as a still preview which opens full screen. Widgets, the watch and the system extensions
    /// keep `version` (Shared, 3): they draw none of it.
    static let cardVersion = 18
    #else
    /// Other older surfaces keep the version they can actually draw.
    static let pageVersion = 8
    static let cardVersion = 8
    #endif

    /// This context for a whole page: the page's UI version.
    func forPage() -> Self {
        var c = self
        if c.size == nil || c.size == "full" { c.uiVersion = Self.pageVersion }
        return c
    }

    /// This context drawn by the app's own renderer (a page or a card): at least the cards' version.
    func drawnByApp() -> Self {
        var c = self
        c.uiVersion = max(c.uiVersion ?? 0, Self.cardVersion)
        return c
    }
}

nonisolated extension ExtensionChoice: Identifiable {
    public var id: String { value }
    var label: String { title?.isEmpty == false ? title! : value }
}

nonisolated extension ExtensionComponent {
    /// The name a field or a segmented sends its value under.
    var valueName: String? {
        switch self {
        case .field(let f): f.name.isEmpty ? nil : f.name
        case .segmented(let s): s.name.isEmpty ? nil : s.name
        default: nil
        }
    }

    /// The component's `key` (unique on the page): what keeps its place when the page is drawn again.
    var key: String? { layout.key }

    var layout: (key: String?, span: ExtensionComponentSpan?) {
        switch self {
        case .text(let c): (c.key, c.span)
        case .metric(let c): (c.key, c.span)
        case .progress(let c): (c.key, c.span)
        case .row(let c): (c.key, c.span)
        case .button(let c): (c.key, c.span)
        case .link(let c): (c.key, c.span)
        case .field(let c): (c.key, c.span)
        case .divider(let c): (c.key, c.span)
        case .chart(let c): (c.key, c.span)
        case .statGrid(let c): (c.key, c.span)
        case .segmented(let c): (c.key, c.span)
        case .markdown(let c): (c.key, c.span)
        case .table(let c): (c.key, c.span)
        case .empty(let c): (c.key, c.span)
        case .loading(let c): (c.key, c.span)
        case .html(let c): (c.key, c.span)
        case .header(let c): (c.key, c.span)
        case .breadcrumb(let c): (c.key, c.span)
        case .fileTree(let c): (c.key, c.span)
        case .code(let c): (c.key, c.span)
        case .diff(let c): (c.key, c.span)
        case .commentThread(let c): (c.key, c.span)
        case .composer(let c): (c.key, c.span)
        case .image(let c): (c.key, c.span)
        case .grid(let c): (c.key, c.span)
        case .carousel(let c): (c.key, c.span)
        case .graph(let c): (c.key, c.span)
        case .scene(let c): (c.key, c.span)
        case .map(let c): (c.key, c.span)
        case .cellStrip(let c): (c.key, c.span)
        case .matrixGrid(let c): (c.key, c.span)
        case .diagram(let c): (c.key, c.span)
        case .formula(let c): (c.key, c.span)
        case .controlBar(let c): (c.key, c.span)
        case .unknown: (nil, nil)
        }
    }
}

/// `persona://inbox/<item id>/source` (the id path-escaped): an inbox_item page asking to open its item's own source
/// page, what opening the item showed before the slot (a Feishu chat at the item's first message). The only `open_url`
/// that is not https, and only for the item the page is drawn for (docs/extensions/extensions.md「Inbox items」).
nonisolated enum InboxSourceLink {
    /// The item `url` opens the source of, nil when it is no such link.
    static func item(_ url: URL) -> String? {
        guard HubNaming.accepts(scheme: url.scheme),
              let c = URLComponents(url: url, resolvingAgainstBaseURL: false), c.host?.lowercased() == "inbox" else { return nil }
        let parts = c.percentEncodedPath.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 3, parts[0].isEmpty, parts[2] == "source",
              let id = String(parts[1]).removingPercentEncoding, !id.isEmpty else { return nil }
        return id
    }
}

/// `persona://settings/extensions/<extension id>` (the id path-escaped, #5906): an extension's page asking to open its
/// own settings, Settings › Extensions › it. The hub lets an extension open only its own (docs/extensions/extensions.md).
nonisolated enum ExtensionSettingsLink {
    /// The extension whose settings `url` opens, nil when it is no such link.
    static func extensionID(_ url: URL) -> String? {
        guard HubNaming.accepts(scheme: url.scheme),
              let c = URLComponents(url: url, resolvingAgainstBaseURL: false), c.host?.lowercased() == "settings" else { return nil }
        let parts = c.percentEncodedPath.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 3, parts[0].isEmpty, parts[1] == "extensions",
              let id = String(parts[2]).removingPercentEncoding, !id.isEmpty else { return nil }
        return id
    }
}

/// A validated internal destination an extension page's `action.open` may navigate to (#14617):
/// `persona://session/<machine>/<session>` or `persona://task/<id>` (and the legacy scheme alias).
nonisolated enum ExtensionOpenTarget: Equatable, Hashable, Sendable {
    case session(machine: String, session: String)
    case task(id: String)

    /// Parses `raw` with the same structural rules as `sdk/go/wire/assistantview.go:CheckExtensionOpen`,
    /// reusing `AssistantViewLink.parseInternal` with case-sensitive host matching (`session` with 2 segments,
    /// `task` with 1 segment).
    static func parse(_ raw: String) -> ExtensionOpenTarget? {
        guard let parsed = AssistantViewLink.parseInternal(raw, caseSensitiveHost: true) else { return nil }
        switch parsed.host {
        case "session" where parsed.parts.count == 2:
            return .session(machine: parsed.parts[0], session: parsed.parts[1])
        case "task" where parsed.parts.count == 1:
            return .task(id: parsed.parts[0])
        default:
            return nil
        }
    }

    static func parse(_ url: URL) -> ExtensionOpenTarget? { parse(url.absoluteString) }
}

/// Manager-owned pages use HTTP rather than negotiating an extension stream.
nonisolated enum ReservedExtensionUI {
    static let paths = [SubscriptionsUI.id: SubscriptionsUI.path, HealthIntakeUI.id: HealthIntakeUI.path]

    /// Whether `ext`'s pages are drawn over HTTP only, never the native page stream: the reserved pages above, and every
    /// id that starts with "-", which no installed extension can have and a manager answers for (Dashboards' `-pages`,
    /// #15017). The hub refuses the stream for them.
    static func httpOnly(_ ext: String) -> Bool { paths[ext] != nil || reserved(ext) }

    /// Whether `ext` is a reserved id: one that starts with "-", which no installed extension can have.
    static func reserved(_ ext: String) -> Bool { ext.hasPrefix("-") }
}

extension APIClient {
    var extensionUIHeaders: [String: String] {
        extensionsAPI && ExtensionSlotCatalog.supported ? ["X-Persona-UI-Capabilities": "web_bundle"] : [:]
    }

    /// What enabled extensions draw at a placement (a launcher's section: only the extensions whose gateway it is).
    /// No placement: every slot's but launchers' sections (docs/extensions/extensions.md「UI slots」). Placements this app does not
    /// draw are left out.
    func pluginUI(placement: String?, launcher: String? = nil, machine: String? = nil) async throws -> [ExtensionUIPlace] {
        try await extensionCatalog(placement: placement, launcher: launcher, machine: machine).map(\.place)
    }

    @concurrent func extensionCatalog(placement: String? = nil, launcher: String? = nil,
                                      machine: String? = nil) async throws -> [ExtensionSlotCatalog.Page] {
        let query = ["placement": placement, "launcher": launcher, "machine": machine].compactMapValues { $0?.isEmpty == false ? $0 : nil }
        let data = try await request("GET", extensionPath("/-/ui"), query: query, extraHeaders: extensionUIHeaders)
        let list = try JSON.decoder.decode(ExtensionSlotCatalog.self, from: data)
        return list.ui.filter { $0.place.placement.isEmpty || ExtensionUIPlace.slots.contains($0.place.placement) }
    }

    /// Draws (no action) or uses a control (an action, with the fields' values it sends).
    func pluginUI(_ ext: String, _ ui: String, context: ExtensionUIContext, state: String?, action: String? = nil,
                  values: [String: String]? = nil, manager: String? = nil, assistant: String? = nil) async throws -> ExtensionActionResult {
        var pageClient = self
        if pageClient.session === URLSession.shared { pageClient.session = Self.uncachedSession }
        let body = ExtensionUIRequest(context: context, state: state, action: action, values: values)
        let query = manager.map { ["manager": $0] } ?? [:]
        if let path = ReservedExtensionUI.paths[ext] {
            // Health belongs to the default manager even when the client explicitly names another one.
            let client = ext == HealthIntakeUI.id ? pageClient.manager(nil) : pageClient
            let scope = ext == HealthIntakeUI.id ? ["space": Session.healthSpace] : query
            // Only subscriptions receive the assistant's name and their app-owned link capabilities.
            let sent: any Encodable = ext == SubscriptionsUI.id ? SubscriptionsUI.Request(request: body, assistant: assistant) : body
            return try JSON.decoder.decode(ExtensionPageActionResult.self, from: try await client.request("POST", path, query: scope, body: sent)).result
        }
        let path = extensionPath("/\(ext)/-/ui/\(ui)")
        return try JSON.decoder.decode(ExtensionPageActionResult.self, from: try await pageClient.request("POST", path, query: query, body: body)).result
    }
}

/// The extension models alive now, so that `ui.invalidate` reaches the ones drawing that extension (docs/extensions/extensions.md
/// 「ui.invalidate」). A model on screen draws again at once, one that is not when it is next shown (`ExtensionRefresh`).
@MainActor final class ExtensionUIRegistry {
    static let shared = ExtensionUIRegistry()
    private var models: [WeakModel] = []

    private struct WeakModel { weak var model: ExtensionViewModel? }

    func add(_ model: ExtensionViewModel) {
        models.removeAll { $0.model == nil }
        models.append(WeakModel(model: model))
    }

    /// The extension's data changed: `ui` the one of its interfaces, nil all of them.
    func invalidate(extension ext: String, ui: String?, group: String = "") {
        models.removeAll { $0.model == nil }
        for case let m? in models.map(\.model)
            where m.plugin == ext && (ui == nil || ui == m.ui) && m.group == group {
            m.invalidate()
        }
    }
}

/// One extension view on a page: drawing it, the fields' values as typed, using its controls (buttons, rows, search,
/// filter, load more), the page it asks to push or to pop back from.
@Observable final class ExtensionViewModel {
    struct Deps {
        var api: () -> APIClient?
        var connection: () -> LiveConnection? = { nil }
        /// The assistant's name as the composer shows it ("Ask {name}…"), for the subscription pages (#5278): every page
        /// of them gets it, a pushed one (built with its hub's group) too; only those pages are sent it (`pluginUI`).
        var assistant: () -> String? = { AppModel.shared.persona.name }
        var pinnedGroup: String? = nil
        var conversationOwner: (String?) -> ExtensionConversationOrigin.Owner? = { _ in nil }
        var openConversation: (SessionKey, String) -> Bool = { _, _ in false }

        static func live(group: String, app: AppModel = .shared) -> Deps {
            .init(api: { app.api(group) }, connection: { app.socket(group) }, pinnedGroup: group,
                  conversationOwner: { app.extensionConversationOwner(group: group, manager: $0) },
                  openConversation: { app.openExtensionConversation($0, manager: $1) })
        }

        /// Resolve the active Hub per read. Only the slot catalogs use this dependency.
        static func active(app: AppModel) -> Deps {
            .init(api: { app.api }, connection: { app.hub?.live })
        }

        /// A child keeps the same API and connection used to discover its contribution.
        func pinned(to api: APIClient) -> Deps {
            let socket = connection()
            return .init(api: { api }, connection: { socket }, assistant: assistant, pinnedGroup: api.group)
        }
    }

    /// What using a control came to, for the page to show: a word (a toast), a link to open in the app, or why it failed.
    struct Outcome: Equatable {
        var toast: String?
        var url: URL?
        var error: String?
        var lines: ExtensionUIStreamFileLines?
        var cancelled = false
        /// The page's manager for links that stay in its assistant, including settings and compose.
        var settingsOwner: ExtensionSettingsOwner = .current
        /// A validated `action.open` internal destination (`persona://session/...` or `persona://task/...`).
        var openTarget: ExtensionOpenTarget?
        /// The hub group the page belongs to when opening an in-app target.
        var openGroup = ""
    }

    private(set) var fileLines: [String: ExtensionUIStreamFileLines] = [:]
    @ObservationIgnored private(set) var stream: ExtensionPageStream?
    @ObservationIgnored private(set) var visible = false
    @ObservationIgnored let isExtensionPage: Bool
    /// Static `plugin` and `ui` identifier validation cached once at init so redraws avoid repeated regex matching.
    @ObservationIgnored let hasValidConversationOriginIDs: Bool
    @ObservationIgnored weak var conversationHost: (any ExtensionConversationHost)?
    @ObservationIgnored var mountedAccess: ConversationAccess?
    @ObservationIgnored var conversation: ExtensionConversation?
    private(set) var confirmation: ExtensionPageStream.Frozen?
    @ObservationIgnored private var confirmReply: CheckedContinuation<Outcome, Never>?
    var managesConfirmation: Bool { stream?.supported == true }
    var fieldsEnabled: Bool { true } // Local drafts remain editable during snapshot recovery.
    func isEnabled(_ action: ExtensionAction) -> Bool { action.copy != nil || running == nil && (stream == nil || stream?.supported == false || stream?.ready == true) }

    private func revokeConversationAccess() {
        mountedAccess = nil
        closeConversation()
    }

    func leaveConversationPage() {
        generation += 1
        closeConversation()
    }

    func setVisible(_ visible: Bool) {
        if self.visible && !visible { leaveConversationPage() }
        self.visible = visible
        if visible { stream?.updateConversationAccess() }
        if !visible { cancelConfirmation(); clearSecrets() }
        stream?.setVisible(visible)
    }
    func cancelConfirmation() {
        confirmation = nil; confirmReply?.resume(returning: Outcome(cancelled: true)); confirmReply = nil
    }
    func approveConfirmation() {
        guard let frozen = confirmation, let reply = confirmReply else { return }
        confirmation = nil; confirmReply = nil
        Task { reply.resume(returning: await performFrozen(frozen, confirmed: true)) }
    }
    private func clearSecrets() {
        for case .field(let field) in components where field.kind == "secret" { values[field.name] = "" }
    }
    private func openActionOutcome(_ target: String) -> Outcome {
        guard let parsed = ExtensionOpenTarget.parse(target) else {
            return Outcome(error: String(localized: "Can't open this card target"))
        }
        return Outcome(openTarget: parsed, openGroup: group)
    }

    private func performFrozen(_ frozen: ExtensionPageStream.Frozen, confirmed: Bool = false) async -> Outcome {
        guard let stream else { return Outcome() }
        do {
            if let target = frozen.action.open, !target.isEmpty {
                guard stream.isCurrent(frozen) else {
                    throw ExtensionStreamJSON.Failure.version
                }
                return openActionOutcome(target)
            }
            if let push = frozen.action.push {
                guard stream.isCurrent(frozen) else {
                    throw ExtensionStreamJSON.Failure.version
                }
                if depth < Self.maxDepth { pushed = push }
                return Outcome()
            }
            let access = stream.negotiatedAccess
            let requestGeneration = generation
            let previous = conversation
            let result = try await stream.perform(frozen, confirmed: confirmed)
            guard let result else { return Outcome() }
            guard stream.canPresent(frozen), !Task.isCancelled else { return Outcome(cancelled: true) }
            if let intent = result.conversation {
                guard requestGeneration == generation, conversation === previous, access == conversationAccess else { return Outcome(cancelled: true) }
                guard presentConversation(intent, access: access) else {
                    return Outcome(error: String(localized: "Couldn't Load This Page"))
                }
            }
            if let lines = result.lines, lines.path == frozen.chosen["path"],
               lines.side == nil || lines.side == frozen.chosen["side"],
               components.contains(where: { $0.key == frozen.interaction.key }) {
                if fileLines.count < 64 || fileLines[frozen.interaction.key] != nil { fileLines[frozen.interaction.key] = lines }
            }
            if let push = result.push, depth < Self.maxDepth {
                pushed = ExtensionPush(ui: push.ui, presentation: push.presentation, state: push.state, title: push.title)
            }
            if result.pop == true { popped = true }
            return linkOutcome(result.openUrl, toast: result.toast, lines: result.lines)
        } catch {
            return stream.visible ? Outcome(error: String(localized: "Couldn't Load This Page")) : Outcome(cancelled: true)
        }
    }

    let plugin: String
    let ui: String
    /// Where it is drawn: the launcher or machine, the size, and the app's time zone, language, platform and UI version.
    let context: ExtensionUIContext
    /// How deep in its navigation stack the page is (the first is 1): no push past `maxDepth`.
    let depth: Int
    private(set) var view: ExtensionView?
    private(set) var v14Runtime: ExtensionV14Runtime?
    private(set) var loading = false
    private(set) var error: String?
    /// The hub's status when the last draw failed (403, 404, 502…); nil when it did not fail or never got an answer.
    private(set) var failedStatus: Int?
    /// The extension says this is not its business (a launcher whose gateway is not its own: 404 `unsupported`): the
    /// section is not drawn at all, and that is no error.
    private(set) var unsupported = false
    /// The control being used (its spinner), by action id.
    private(set) var running: String?
    /// Only the newest foreground operation may replace this page or present navigation effects.
    private(set) var generation = 0
    @ObservationIgnored private var runningGeneration = 0
    @ObservationIgnored private var tabSelectionGeneration = 0
    /// The fields' and segmented's values by name (a toggle "true" / "false"); a secret starts empty, whatever the
    /// extension sends.
    let sectionFolds = ExtensionSectionFolds()
    private(set) var keepsComponentState = false
    var values: [String: String] = [:]
    @ObservationIgnored private var editedFields: Set<String> = []

    func fieldValue(_ field: ExtensionFieldComponent) -> String {
        field.displayedValue(values[field.name], model: v14Runtime?.model ?? [:])
    }

    func edit(_ field: ExtensionFieldComponent, to value: String) {
        values[field.name] = value
        editedFields.insert(field.name)
        guard let bind = field.localBinding else { return }
        for case .field(let peer) in components where peer.localBinding == bind && peer.name != field.name {
            values[peer.name] = value
            editedFields.insert(peer.name)
        }
        updateBinding(field, value)
    }

    private func updateBinding(_ field: ExtensionFieldComponent, _ value: String) {
        guard let bind = field.localBinding else { return }
        v14Runtime?.setValue(field.boundValue(value, snapshot: view?.model?.additionalProperties[bind]), forKey: bind)
    }
    /// What is typed in the page's search field.
    var query = ""
    /// The search the extension last answered or was last asked (the View's `search.value`): what is typed and not yet
    /// asked is not this, and a View drawn meanwhile leaves it alone.
    private(set) var searchedQuery = ""
    /// The page the extension asks to show on top of this one (`push`), shown by the page that hosts this view.
    var pushed: ExtensionPush?
    /// The extension asked to go back (`pop: true`): the page that hosts this view closes itself.
    var popped = false
    /// `ui.invalidate` came for it: drawn again at once while on screen, else when it is next shown.
    private(set) var stale = false
    /// Every invalidation bumps the version, so a second event arriving while a request is merged is not swallowed by the first refresh.
    private(set) var invalidationVersion = 0
    /// A refresh held back while busy is retried once the current operation ends; starting a request does not change the task key.
    private(set) var completedOperations = 0
    var group: String { deps.pinnedGroup ?? deps.api()?.group ?? "" }
    /// The page identity beneath a graph's component key. The graph hashes this before using it as a persistence key.
    var graphPersistenceNamespace: String {
        [deps.api()?.config.url.absoluteString ?? "", group, selectedManager ?? "", plugin, ui,
         context.launcher ?? "", context.machine ?? "", context.item ?? "", initialState ?? ""].joined(separator: "\n")
    }

    func invalidate() {
        invalidationVersion += 1
        stale = true
    }
    /// It pushed a page by value (`splitPush`): drawn again when it is shown again.
    @ObservationIgnored var returning = false
    /// A section's `more` being loaded, by its action id: not asked again until it answers.
    private(set) var loadingMore: String?
    @ObservationIgnored let deps: Deps
    /// The state the page starts with (a pushed page's `push.state`).
    @ObservationIgnored private let initialState: String?
    @ObservationIgnored private let initialManager: String?
    var selectedManager: String? { stream?.manager ?? initialManager }

    private func linkOutcome(_ raw: String?, toast: String?, lines: ExtensionUIStreamFileLines? = nil) -> Outcome {
        guard let raw, let url = URL(string: raw), Self.opens(url, item: context.item, owner: plugin, raw: raw) else {
            return Outcome(toast: toast, lines: lines)
        }
        return Outcome(toast: toast, url: url, lines: lines, settingsOwner: .page(selectedManager), openGroup: group)
    }

    /// When the view on screen was last drawn (its `refresh_after` counts from here).
    private(set) var drawnAt: Date?

    static let maxDepth = 8

    nonisolated static func isValidConversationIdentifier(_ value: String) -> Bool {
        value.wholeMatch(of: /[a-z0-9][a-z0-9_-]{0,31}/) != nil
    }

    init(plugin: String, ui: String, context: ExtensionUIContext = .here(), state: String? = nil, depth: Int = 1,
         deps: Deps = .live(group: AppModel.shared.hub?.group ?? ""), manager: String? = nil) {
        self.plugin = plugin
        self.initialManager = manager
        self.ui = ui
        // A whole page (`forPage()`) is told from a card or a section by the version it was given, before every model
        // says what the app's renderer draws (both 8): only a page opens the native stream.
        let isPage = context.uiVersion == ExtensionUIContext.pageVersion && (context.size == nil || context.size == "full")
        self.isExtensionPage = isPage && !ReservedExtensionUI.httpOnly(plugin)
        self.hasValidConversationOriginIDs = Self.isValidConversationIdentifier(plugin) && Self.isValidConversationIdentifier(ui)
        self.context = context.drawnByApp().offeringConversation(nil)
        self.initialState = state
        self.depth = depth
        self.deps = deps
        ExtensionUIRegistry.shared.add(self)
        #if os(iOS)
        // Reserved pages belong to the manager and are drawn over HTTP only.
        if isExtensionPage, let connection = deps.connection() {
            let stream = ExtensionPageStream(connection: connection, owner: plugin, contribution: ui,
                                             context: context, state: state ?? "", manager: manager)
            self.stream = stream
            stream.conversationAccess = { [weak self] in self?.conversationAccess }
            stream.onSessionEnd = { [weak self] in self?.closeConversation() }
            stream.onForbidden = { [weak self] in self?.revokeConversationAccess() }
            stream.onView = { [weak self] view in
                guard let self else { return }
                let old = self.components
                let next = view.sections.flatMap(\.items)
                self.fileLines = self.fileLines.filter { key, _ in
                    let previous = old.first { $0.key == key }
                    let current = next.first { $0.key == key }
                    return previous != nil && previous == current
                }
                self.clearSecrets()
                self.show(view, keeping: self.values)
            }
            stream.onFailure = { [weak self] _ in self?.error = String(localized: "Couldn't Load This Page") }
            stream.onLegacy = { [weak self] in Task { await self?.load() } }
            stream.resolveHostConfirmation = { [weak self] interaction in
                guard let self, let api = self.deps.api() else { throw ExtensionStreamJSON.Failure.unsupported }
                _ = try await api.resolve(interaction.id, Resolution(allow: true), occurrence: interaction.createdAtWire)
            }
        }
        #endif
    }

    deinit {
        if let stream { Task { @MainActor in stream.close() } }
    }

    func load() async {
        if let stream {
            if stream.tree != nil { stream.refresh(); return }
            // Negotiate only with this connection's hello; a declaration is not support.
            for _ in 0..<30 where stream.supported == nil {
                try? await Task.sleep(for: .milliseconds(100))
                if Task.isCancelled { return }
            }
            if stream.supported == true { stream.refresh(); return }
        }
        guard !loading, running == nil else { return }
        generation += 1
        let requestGeneration = generation
        loading = true
        defer { loading = false; completedOperations += 1 }
        do {
            let r = try await call(nil, values: nil)
            guard generation == requestGeneration, !Task.isCancelled else { return }
            failedStatus = nil
            show(r.view, keeping: values)
            if r.view == nil { error = String(localized: "The extension returned nothing") }
        } catch let e as APIError where Self.isUnsupported(e) || (context.machine != nil && e.status == 404) {
            // A machine's section the hub says is not there (404: no such machine, or not the extension's business)
            // is not drawn at all.
            guard generation == requestGeneration else { return }
            unsupported = true
            error = nil
            failedStatus = e.status
        } catch {
            guard generation == requestGeneration else { return }
            self.error = error.localizedDescription
            failedStatus = (error as? APIError)?.status
        }
    }

    /// Capture on the native control's tap, before scheduling a Task or showing confirmation.
    func prepared(_ action: ExtensionAction, with chosen: [String: String] = [:],
                  displayed: ExtensionDisplayedRevision? = nil) -> @MainActor () async -> Outcome {
        if let copy = action.copy {
            return {
                guard displayed == nil || displayed == self.stream?.displayedRevision else { return Outcome(cancelled: true) }
                return ExtensionLocalCopy.write(copy)
            }
        }
        guard let stream, stream.supported != false else {
            let access = conversationAccess
            let captured = generation
            return { [weak self] in
                guard let self, access == nil || (self.conversationAccess == access && self.generation == captured) else {
                    return Outcome(cancelled: true)
                }
                guard self.stream == nil || self.stream?.supported == false else { return Outcome(error: String(localized: "Couldn't Load This Page")) }
                return await self.perform(action, with: chosen)
            }
        }
        do {
            let sent = (action.submit == true ? submitted : [:]).merging(chosen) { _, c in c }
                .merging(action.values ?? [:]) { _, own in own }
            let secretNames = Set(components.compactMap { item -> String? in
                if case .field(let field) = item, field.kind == "secret" { return field.name }; return nil
            })
            let frozen = try stream.freeze(action, values: sent.filter { !secretNames.contains($0.key) }, displayed: displayed)
            return { [weak self] in
                guard let self else { return Outcome(cancelled: true) }
                guard self.running == nil, stream.isCurrent(frozen) else { return Outcome(error: String(localized: "Couldn't Load This Page")) }
                self.running = action.id
                defer { self.running = nil; self.completedOperations += 1 }
                if action.confirm?.isEmpty == false {
                    return await withCheckedContinuation { reply in self.confirmation = frozen; self.confirmReply = reply }
                }
                return await self.performFrozen(frozen)
            }
        } catch { return { Outcome(error: String(localized: "Couldn't Load This Page")) } }
    }

    func preparedMore(_ more: ExtensionMore, displayed: ExtensionDisplayedRevision) -> @MainActor () async -> Outcome {
        var chosen: [String: String] = [:]
        if view?.search != nil { chosen["q"] = query }
        if let filter = view?.filter { chosen[filter.name] = values[filter.name] ?? filter.value }
        let execute = prepared(more.action, with: chosen, displayed: displayed)
        return { [weak self] in
            guard let self, self.loadingMore == nil else { return Outcome(cancelled: true) }
            self.loadingMore = more.action.id
            defer { self.loadingMore = nil }
            return await execute()
        }
    }

    /// Uses a button or row (asked first by the page when it has `confirm`). A `push` opens its page without asking the
    /// extension; otherwise a new view replaces this one, and nothing in the answer draws it again.
    func perform(_ action: ExtensionAction, with chosen: [String: String] = [:]) async -> Outcome {
        await perform(action, with: chosen, navigation: false)
    }

    /// Keep the public controller protocol entry point unchanged; only native navigation can supersede an HTTP action.
    private func perform(_ action: ExtensionAction, with chosen: [String: String], navigation: Bool) async -> Outcome {
        if let copy = action.copy { return ExtensionLocalCopy.write(copy) }
        if let set = action.set {
            guard action.confirm?.isEmpty != false, action.submit != true,
                  action.reply == nil, action.open == nil, action.push == nil, action.pop != true,
                  v14Runtime?.applySet(set) == true else { return Outcome(cancelled: true) }
            return Outcome()
        }
        if let target = action.open, !target.isEmpty, stream == nil || stream?.supported == false {
            return openActionOutcome(target)
        }
        if let push = action.push, stream == nil || stream?.supported == false {
            generation += 1
            if depth < Self.maxDepth { pushed = push }
            return Outcome()
        }
        guard running == nil || (navigation && (stream == nil || stream?.supported == false)) else { return Outcome(cancelled: true) }
        generation += 1
        let requestGeneration = generation
        runningGeneration = requestGeneration
        running = action.id
        defer {
            if runningGeneration == requestGeneration { running = nil }
            completedOperations += 1
        }
        if let stream, stream.supported != false {
            do {
                let sent = (action.submit == true ? submitted : [:]).merging(chosen) { _, c in c }
                    .merging(action.values ?? [:]) { _, own in own }
                let safe = sent.filter { key, _ in !components.contains { item in
                    if case .field(let field) = item { return field.name == key && field.kind == "secret" }; return false
                } }
                let frozen = try stream.freeze(action, values: safe)
                if action.confirm?.isEmpty == false {
                    return await withCheckedContinuation { reply in confirmation = frozen; confirmReply = reply }
                }
                return await performFrozen(frozen)
            } catch { return Outcome(error: String(localized: "Couldn't Load This Page")) }
        }
        do {
            // The page's fields (submit), then the component's own values (a path, a line, what was written), then the
            // action's own (UI version 4): the later wins (docs/extensions/extensions.md「UI version 4: code hosting」).
            let sent = (action.submit == true ? submitted : [:]).merging(chosen) { _, c in c }
                .merging(action.values ?? [:]) { _, own in own }
            let before = values
            let r = try await call(action.id, values: sent.isEmpty ? nil : sent)
            guard generation == requestGeneration, !Task.isCancelled else { return Outcome(cancelled: true) }
            return await take(r, generation: requestGeneration, newerEdits: values.filter { before[$0.key] != $0.value }) { running = nil }
        } catch let e as APIError where Self.isUnsupported(e) {
            guard generation == requestGeneration else { return Outcome(cancelled: true) }
            unsupported = true
            return Outcome()
        } catch {
            guard generation == requestGeneration, !(error is CancellationError) else { return Outcome(cancelled: true) }
            return Outcome(error: error.localizedDescription)
        }
    }

    /// An answer to a control: its view, its page to push or the way back, its word and link.
    /// `searched`: the answer to the search, which need not say again what was searched for (its `q` is in its state).
    /// `done`: ends the control's busy state (`running`, `loadingMore`) just before the answer is drawn. A view drawn while
    /// it is still busy keeps its new controls disabled after the state clears (#1937); an answer with nothing in it is
    /// drawn again first, still busy, so nothing else starts meanwhile.
    private func take(_ r: ExtensionActionResult, searched: Bool = false, generation requestGeneration: Int? = nil, newerEdits: [String: String] = [:], done: () -> Void = {}) async -> Outcome {
        // UI version 5: `items` replace the components with their keys, and nothing else is drawn again.
        let items = r.view == nil ? (r.items ?? []) : []
        let again = r.view == nil && items.isEmpty && r.toast == nil && r.conversation == nil && r.openUrl == nil && r.push == nil && r.pop != true
            ? try? await call(nil, values: nil) : nil
        if let requestGeneration, generation != requestGeneration || Task.isCancelled { return Outcome(cancelled: true) }
        done()
        if let v = r.view { show(v, keeping: r.conversation == nil ? newerEdits : values, searched: searched) } else if let v = again?.view { show(v, keeping: values) }
        if !items.isEmpty { replace(items) }
        if let p = r.push, depth < Self.maxDepth { pushed = p }
        if r.pop == true { popped = true }
        return linkOutcome(r.openUrl, toast: r.toast?.isEmpty == false ? r.toast : nil)
    }

    /// A `segmented` picked: shown picked at once, and its action sent with `{name: value}` (and the page's fields when it
    /// submits); the extension answers with the view for it. Picking the one already picked does nothing.
    func choose(_ name: String, _ value: String, action: ExtensionAction) async -> Outcome {
        guard values[name] != value else { return Outcome() }
        let before = values[name]
        values[name] = value
        let o = await perform(action, with: [name: value])
        if o.error != nil || o.cancelled { values[name] = before }
        return o
    }

    /// Capture a tab on tap, before scheduling its task. Selection identity is separate from page request identity:
    /// choosing B, A, then B again must not let the first B roll back or navigate for the last B.
    func preparedTab(_ value: String, displayed: ExtensionDisplayedRevision? = nil) -> @MainActor () async -> Outcome {
        guard let tabs = view?.tabs, (values[tabs.name] ?? tabs.value) != value else { return { Outcome() } }
        tabSelectionGeneration += 1
        let selection = tabSelectionGeneration
        // Invalidate a background read immediately, including the gap between the tap and its task starting.
        generation += 1
        let before = values[tabs.name] ?? tabs.value
        values[tabs.name] = value
        var sent = [tabs.name: value]
        if view?.search != nil { sent["q"] = query }
        let chosen = sent
        let execute: @MainActor () async -> Outcome
        if let displayed {
            execute = prepared(tabs.action, with: chosen, displayed: displayed)
        } else {
            execute = { [weak self] in
                guard let self else { return Outcome(cancelled: true) }
                return await self.perform(tabs.action, with: chosen, navigation: true)
            }
        }
        return { [weak self] in
            guard let self, self.tabSelectionGeneration == selection else { return Outcome(cancelled: true) }
            let outcome = await execute()
            guard self.tabSelectionGeneration == selection else { return Outcome(cancelled: true) }
            if outcome.error != nil || outcome.cancelled || self.view?.tabs?.value != value {
                self.values[tabs.name] = self.view?.tabs?.value ?? before
            }
            return outcome
        }
    }

    /// Callers without a displayed stream revision use the same captured selection and rollback rules.
    func pickTab(_ value: String) async -> Outcome {
        await preparedTab(value)()
    }

    func searched(_ query: String, outcome: Outcome) {
        if outcome.error == nil && !outcome.cancelled { searchedQuery = query }
    }

    /// The page's search: its action with `{q}` (and the filter's value), once the typing pauses (the page waits). A
    /// newer search makes an older one's answer moot: only the last one's is shown.
    func search() async -> Outcome {
        guard let s = view?.search, s.action.copy == nil else { return Outcome() }
        if stream?.supported == true {
            searchedQuery = query
            var sent = ["q": query]
            if let filter = view?.filter { sent[filter.name] = values[filter.name] ?? filter.value }
            return await perform(s.action, with: sent)
        }
        searches += 1
        generation += 1
        let requestGeneration = generation
        let mine = searches
        defer { completedOperations += 1 }
        searchedQuery = query
        var sent = ["q": query]
        if let f = view?.filter { sent[f.name] = values[f.name] ?? f.value }
        do {
            let r = try await call(s.action.id, values: sent)
            guard mine == searches, generation == requestGeneration else { return Outcome(cancelled: true) }
            return await take(r, searched: true, generation: requestGeneration)
        } catch {
            return mine == searches && generation == requestGeneration ? Outcome(error: error.localizedDescription) : Outcome(cancelled: true)
        }
    }

    @ObservationIgnored private var searches = 0

    /// The page's filter picked: shown picked at once, its action sent with `{name: value}` and what is in the search
    /// field.
    func filter(_ value: String) async -> Outcome {
        guard let f = view?.filter, values[f.name] != value else { return Outcome() }
        let before = values[f.name]
        values[f.name] = value
        var sent = [f.name: value]
        if view?.search != nil { sent["q"] = query }
        let o = await perform(f.action, with: sent)
        if o.error != nil { values[f.name] = before }
        return o
    }

    /// A section's `more` (scrolled to its end, or tapped): asked once until it answers; the extension answers with the
    /// whole new view.
    func more(_ m: ExtensionMore) async -> Outcome {
        if let copy = m.action.copy { return ExtensionLocalCopy.write(copy) }
        guard loadingMore == nil, running == nil else { return Outcome() }
        if stream?.supported == true {
            var sent: [String: String] = [:]
            if view?.search != nil { sent["q"] = query }
            if let filter = view?.filter { sent[filter.name] = values[filter.name] ?? filter.value }
            return await perform(m.action, with: sent)
        }
        generation += 1
        let requestGeneration = generation
        loadingMore = m.action.id
        defer { loadingMore = nil; completedOperations += 1 }
        do {
            var sent: [String: String] = [:]
            if view?.search != nil { sent["q"] = query }
            if let f = view?.filter { sent[f.name] = values[f.name] ?? f.value }
            let r = try await call(m.action.id, values: sent.isEmpty ? nil : sent)
            guard generation == requestGeneration, !Task.isCancelled else { return Outcome(cancelled: true) }
            return await take(r, generation: requestGeneration) { loadingMore = nil }
        } catch {
            guard generation == requestGeneration, !(error is CancellationError) else { return Outcome(cancelled: true) }
            return Outcome(error: error.localizedDescription)
        }
    }

    // MARK: Controls (UI version 6, docs/extensions/extensions.md "UI version 6", "Controls")

    /// What a control shows while the user's value is asked about or on its way, by the control's name; the
    /// extension's value (`ExtensionRowControl.wire`) when it has none here.
    private(set) var controlValues: [String: String] = [:]
    /// Controls whose change has been on its way for over a second: a spinner shows beside them.
    private(set) var slowControls: Set<String> = []
    /// The controls whose change is on its way, each with the latest value it was changed to meanwhile (sent next).
    @ObservationIgnored private var controlFlights: [String: ControlFlight] = [:]
    private struct ControlFlight { var queued: (control: ExtensionRowControl, value: String)? }
    var sendsControls: Bool { true }

    func preview(_ name: String, _ value: String?) {
        if let value { controlValues[name] = value } else if controlFlights[name] == nil { controlValues[name] = nil }
    }

    /// A control changed (after its confirm): the new value shows at once and goes with the control's action as
    /// `{name: value}`; one request a control at a time, a change made meanwhile goes after it (only the latest). The
    /// answer's view or `items` say what the control is now, an answer with neither draws the page again; a failure
    /// puts back the extension's last value and says why. A redraw meanwhile keeps the user's value.
    func change(_ control: ExtensionRowControl, to value: String) async -> Outcome {
        if let copy = control.action.copy { return ExtensionLocalCopy.write(copy) }
        let name = control.name
        guard !name.isEmpty, !control.action.id.isEmpty, control.disabled != true else { return Outcome() }
        controlValues[name] = value
        if controlFlights[name] != nil {
            controlFlights[name]?.queued = (control, value)
            return Outcome()
        }
        controlFlights[name] = ControlFlight()
        let slow = Task { [weak self] in
            try? await Task.sleep(for: .seconds(1))
            if !Task.isCancelled { self?.slowControls.insert(name) }
        }
        var next: (control: ExtensionRowControl, value: String)? = (control, value)
        var outcome = Outcome()
        var sent = value
        defer {
            slow.cancel()
            slowControls.remove(name)
            controlFlights[name] = nil
            // The answer's value from now on, unless the user is already at another (a stepper's taps not yet sent).
            if controlValues[name] == sent || outcome.error != nil || outcome.cancelled { controlValues[name] = nil }
            completedOperations += 1
        }
        while let n = next {
            sent = n.value
            outcome = await sendControl(n.control, n.value)
            next = outcome.error == nil && !outcome.cancelled ? controlFlights[name]?.queued : nil
            controlFlights[name]?.queued = nil
        }
        return outcome
    }

    private func sendControl(_ control: ExtensionRowControl, _ value: String) async -> Outcome {
        // A native stream page sends it as its other actions (frozen against the tree on screen).
        if let stream, stream.supported != false { return await perform(control.action, with: [control.name: value]) }
        do {
            // The page's fields (submit), the action's own values, then the control's: the control's wins.
            let sent = (control.action.submit == true ? submitted : [:])
                .merging(control.action.values ?? [:]) { _, own in own }
                .merging([control.name: value]) { _, mine in mine }
            let r = try await call(control.action.id, values: sent)
            if let v = r.view {
                show(v, keeping: values)
            } else if let items = r.items, !items.isEmpty {
                replace(items)
            } else if r.conversation == nil, r.openUrl == nil, r.push == nil, r.pop != true, let v = try? await call(nil, values: nil).view {
                show(v, keeping: values)
            }
            if let p = r.push, depth < Self.maxDepth { pushed = p }
            if r.pop == true { popped = true }
            return linkOutcome(r.openUrl, toast: r.toast?.isEmpty == false ? r.toast : nil)
        } catch let e as APIError where Self.isUnsupported(e) {
            unsupported = true
            return Outcome()
        } catch {
            return Outcome(error: error.localizedDescription)
        }
    }

    /// An answer's `items` (UI version 5) in place of the components with the same key: the rest is not drawn again.
    private func replace(_ items: [ExtensionComponent]) {
        guard var v = view else { return }
        let byKey = Dictionary(items.compactMap { c in c.key.map { ($0, c) } }) { _, last in last }
        for i in v.sections.indices {
            v.sections[i].items = v.sections[i].items.map { c in c.key.flatMap { byKey[$0] } ?? c }
        }
        show(v, keeping: values)
    }

    // MARK: Pictures (UI version 6)

    /// A picture the hub serves for this page (`src.path`, signed for this extension): only the hub's own image route
    /// for it gets the device's credentials, never another address (docs/extensions/extensions.md "Pictures through
    /// the hub").
    func picture(_ path: String, pixels: Int) async throws -> Data {
        guard Self.isHubPicture(path, owner: plugin) else { throw APIError(status: 0, message: String(localized: "Couldn't Load This Picture")) }
        guard let api = deps.api() else { throw APIError(status: 0, message: String(localized: "Not connected to the hub yet")) }
        return try await api.request("GET", path, query: ["w": String(max(1, pixels))])
    }

    /// The hub's image route for extension `owner`: `/api/v1/extensions/<owner>/-/image/<token>`.
    nonisolated static func isHubPicture(_ path: String, owner: String) -> Bool {
        let prefix = "/api/v1/extensions/" + owner + "/-/image/"
        guard !owner.isEmpty, !owner.contains("/"), path.hasPrefix(prefix) else { return false }
        let token = path.dropFirst(prefix.count)
        return !token.isEmpty && token.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || "_.-".contains($0)) }
    }

    /// A hub picture did not load: its token may have run out, so the page is drawn again (signed anew), at most once a
    /// minute.
    func pictureFailed() {
        guard lastPictureRedraw.map({ Date.now.timeIntervalSince($0) > 60 }) ?? true else { return }
        lastPictureRedraw = .now
        Task { await refresh() }
    }

    @ObservationIgnored private var lastPictureRedraw: Date?

    /// The page drawn again, keeping the diffs loaded since (by `load`) that it gives without their lines again: the
    /// extension does not have to remember what was opened (UI version 5).
    private func keepingLoaded(_ next: ExtensionView) -> ExtensionView {
        var loaded: [String: ExtensionComponent] = [:]
        for c in components {
            if case .diff(let d) = c, let k = c.key, !(d.hunks ?? []).isEmpty { loaded[k] = c }
        }
        guard !loaded.isEmpty else { return next }
        var v = next
        for i in v.sections.indices {
            v.sections[i].items = v.sections[i].items.map { c in
                guard case .diff(let d) = c, (d.hunks ?? []).isEmpty, d.load != nil, let k = c.key, let kept = loaded[k] else { return c }
                return kept
            }
        }
        return v
    }

    /// Sends an action that does not hold the page (UI version 5's `mark_viewed`, a diff's `context`): nothing waits for
    /// it, its answer's `items` or view are drawn, an answer with neither draws nothing, its `lines` come back for the
    /// page, and only a failure is told (the page puts back what it showed at once).
    func quiet(_ action: ExtensionAction, with chosen: [String: String]) async -> Outcome {
        if action.copy != nil { return Outcome(cancelled: true) }
        let sent = chosen.merging(action.values ?? [:]) { _, own in own }
        if let stream, stream.supported != false {
            do {
                let frozen = try stream.freeze(action, values: sent)
                return await performFrozen(frozen)
            } catch { return Outcome(error: String(localized: "Couldn't Load This Page")) }
        }
        do {
            let r = try await call(action.id, values: sent)
            if let v = r.view { show(v, keeping: values) } else if let items = r.items, !items.isEmpty { replace(items) }
            // A diff's hidden lines (`context`): for the page to keep, nothing drawn again.
            return Outcome(lines: r.lines.map { ExtensionUIStreamFileLines(path: $0.path, side: $0.side, start: $0.start, lines: $0.lines, total: $0.total) })
        } catch {
            return Outcome(error: error.localizedDescription)
        }
    }

    /// The fields' values as the extension gets them: every field of the view, by name.
    var submitted: [String: String] {
        var out: [String: String] = [:]
        for item in components {
            if case .field(let f) = item, !f.name.isEmpty { out[f.name] = fieldValue(f) }
            if case .composer(let c) = item, !c.name.isEmpty { out[c.name] = values[c.name] ?? "" }
        }
        if let review = view?.review, !review.name.isEmpty { out[review.name] = values[review.name] ?? "" }
        return out
    }

    private var components: [ExtensionComponent] { (view?.sections ?? []).flatMap(\.items) }

    /// When the view asks to be drawn again (`refresh_after`), nil: it does not.
    var refreshDue: Date? {
        guard let s = view?.refreshAfter, stream?.supported != true, s > 0, let at = drawnAt else { return nil }
        return at.addingTimeInterval(TimeInterval(max(s, Self.refreshFloor)))
    }

    /// The hub keeps refresh_after at 30 s or more; so does the app, against a hub that does not.
    static let refreshFloor = 30

    /// Draws it again because its `refresh_after` is up, `ui.invalidate` came or the page on top of it closed: what the
    /// user is typing in its fields stays, a failure keeps the view that is there (the next one tries again).
    func refresh() async {
        if stream?.supported == true || stream?.tree != nil { stream?.refresh(); stale = false; return }
        guard !loading, running == nil, loadingMore == nil else { return }
        let version = invalidationVersion
        let requestGeneration = generation
        loading = true
        defer { loading = false; completedOperations += 1 }
        let result = try? await call(nil, values: nil)
        guard !Task.isCancelled, generation == requestGeneration else { return }
        // Invalidation marks are handled only after the request ends, so changing the SwiftUI task key does not cancel our own network request.
        if version == invalidationVersion { stale = false }
        guard let v = result?.view else {
            drawnAt = .now
            return
        }
        show(v, keeping: values)
    }

    private func redraw(_ next: ExtensionView) {
        ExtensionMotion.redraw(from: view, to: next) {
            if next.model == nil && !next.sections.contains(where: { section in
                section.items.contains { if case .field(let field) = $0 { return field.kind != "secret" && field.bind != nil }; return false }
            }) {
                v14Runtime = nil
            } else if let v14Runtime {
                v14Runtime.mergeStreamModel(from: view?.model, to: next.model)
                v14Runtime.reconcile(with: next, resetModel: false)
            } else {
                v14Runtime = ExtensionV14Runtime(view: next)
            }
            view = next
        }
    }

    private func show(_ v: ExtensionView?, keeping typed: [String: String] = [:], searched: Bool = false) {
        guard let v = v.map(keepingLoaded) else { return }
        keepsComponentState = v.keepsComponentState
        sectionFolds.reconcile(v.sections)
        var drafts = typed
        var previous: [String: ExtensionFieldComponent] = [:]
        for case .field(let field) in components {
            previous[field.name] = field
            drafts[field.name] = nil
        }
        var retained = Set<String>()
        var bindingEdits: [String: String] = [:]
        var boundFields: [ExtensionFieldComponent] = []
        redraw(v)
        fileLines = fileLines.filter { key, lines in v.sections.flatMap(\.items).contains { item in
            guard item.key == key else { return false }
            switch item { case .code(let code): return code.path == lines.path; case .diff(let diff): return diff.path == lines.path; default: return false }
        } }
        drawnAt = .now
        error = nil
        unsupported = false
        var next: [String: String] = [:]
        for item in v.sections.flatMap(\.items) {
            switch item {
            case .field(let f) where !f.name.isEmpty:
                if f.localBinding != nil { boundFields.append(f) }
                if let old = previous[f.name], old.kind == f.kind, old.key == f.key, old.bind == f.bind,
                   let draft = typed[f.name], editedFields.contains(f.name) || draft != old.initialValue {
                    next[f.name] = draft
                    retained.insert(f.name)
                    if let bind = f.localBinding { bindingEdits[bind] = draft }
                } else {
                    next[f.name] = f.initialValue
                }
            // What the extension says is picked (its answer to a pick, or its own state).
            case .segmented(let s) where !s.name.isEmpty: next[s.name] = s.value
            // A composer keeps what is being typed in it; what the extension puts there, otherwise.
            case .composer(let c) where !c.name.isEmpty: next[c.name] = drafts[c.name] ?? c.value ?? ""
            default: break
            }
        }
        if let review = v.review, !review.name.isEmpty { next[review.name] = drafts[review.name] ?? "" }
        if let f = v.filter, !f.name.isEmpty { next[f.name] = f.value }
        if let t = v.tabs, !t.name.isEmpty { next[t.name] = t.value }
        // Start binding keys from the new server snapshot, then overlay compatible local edits.
        v14Runtime?.resetFieldBindings(previous.values.compactMap(\.localBinding), to: v.model)
        for field in boundFields {
            guard let bind = field.localBinding else { continue }
            if let draft = bindingEdits[bind] {
                next[field.name] = draft
                retained.insert(field.name)
                updateBinding(field, draft)
            } else if v14Runtime?.model[bind] == nil {
                updateBinding(field, field.initialValue)
            }
        }
        editedFields = retained
        values = next
        // The search field says what the View was drawn for (none: nothing), unless something else is being typed in it
        // or this is the search's own answer.
        if !searched, query == searchedQuery {
            query = v.search?.value ?? ""
            searchedQuery = query
        }
    }

    private func call(_ action: String?, values: [String: String]?) async throws -> ExtensionActionResult {
        if let stream, stream.hasMountedNative || (action != nil && stream.supported != false) { throw ExtensionStreamJSON.Failure.version }
        guard let api = deps.api() else { throw APIError(status: 0, message: String(localized: "Not connected to the hub yet")) }
        let version = stream?.tree?.version
        let manager = selectedManager
        let access = conversationAccess
        let previous = conversation
        let requestGeneration = generation
        let result: ExtensionActionResult
        do {
            result = try await api.manager(manager ?? api.managerID)
                .pluginUI(plugin, ui, context: context.offeringConversation(access?.presentation),
                          state: view?.state ?? initialState, action: action, values: values,
                          manager: manager, assistant: plugin == SubscriptionsUI.id ? deps.assistant() : nil)
        } catch let error as APIError {
            if [401, 403, 404].contains(error.status), access != nil, access == conversationAccess,
               requestGeneration == generation { revokeConversationAccess() }
            throw error
        }
        guard stream?.supported != true, version == stream?.tree?.version else { throw ExtensionStreamJSON.Failure.version }
        if let intent = result.conversation {
            guard !Task.isCancelled, requestGeneration == generation, conversation === previous,
                  api.sameSettingsScope(as: deps.api()), access == conversationAccess else { throw CancellationError() }
            guard action != nil, presentConversation(intent, access: access) else { throw ExtensionStreamJSON.Failure.unsupported }
        }
        return result
    }

    static func isUnsupported(_ e: APIError) -> Bool { e.status == 404 && e.code == "unsupported" }

    /// What a control's `open_url` may open: an https page; this device's connector settings; the extension's own settings (`owner`,
    /// `ExtensionSettingsLink`), never another's; on an inbox item's page (`item`), also that item's own source
    /// (`InboxSourceLink`), never another item's.
    static func opens(_ url: URL, item: String?, owner: String? = nil, raw: String? = nil) -> Bool {
        if PhoneConnectorSettingsLink.matches(raw ?? url.absoluteString) { return true }
        if url.scheme?.lowercased() == "https" { return url.host()?.isEmpty == false && url.user == nil && url.password == nil }
        // The hub has already matched both fields to this extension's enabled quick prompt.
        if owner?.isEmpty == false, url.host()?.lowercased() == "compose",
           ExtensionComposeLink.text(raw ?? url.absoluteString, acceptsScheme: HubNaming.accepts) != nil { return true }
        if owner == "space-conversations" && ExtensionConversationLink.session(url) != nil { return true }
        // the subscription pages' Set Up with … (#5278): their text to the assistant, never an extension's
        if SubscriptionsUI.askText(url) != nil || SubscriptionsUI.isGraph(url) { return owner == SubscriptionsUI.id }
        if let settings = ExtensionSettingsLink.extensionID(url) { return owner != nil && settings == owner }
        guard let item, let source = InboxSourceLink.item(url) else { return false }
        return source == item
    }
}

/// The sections a launcher's page shows from plugins (placement launcher_section).
@Observable final class ExtensionLauncherModel {
    let launcher: String
    private(set) var places: [ExtensionUIPlace] = []
    private(set) var models: [String: ExtensionViewModel] = [:]
    @ObservationIgnored private let deps: ExtensionViewModel.Deps

    init(launcher: String, deps: ExtensionViewModel.Deps = .live(group: AppModel.shared.hub?.group ?? "")) {
        self.launcher = launcher
        self.deps = deps
    }

    func load() async {
        guard let api = deps.api(), let list = try? await api.pluginUI(placement: "launcher_section", launcher: launcher) else { return }
        places = list
        for p in list where models[key(p)] == nil {
            models[key(p)] = ExtensionViewModel(plugin: p.owner, ui: p.id, context: .here(launcher: launcher), deps: deps)
        }
        // Each draws on its own: a slow plugin does not hold the others' sections.
        let pending = list.compactMap { models[key($0)] }
        await withTaskGroup(of: Void.self) { group in
            for m in pending { group.addTask { await m.load() } }
        }
    }

    struct Entry: Identifiable {
        var place: ExtensionUIPlace
        var model: ExtensionViewModel
        var id: String { place.scopedID }
    }

    /// The sections to draw: a plugin that said 404 unsupported is left out.
    var shown: [Entry] {
        places.compactMap { p in models[key(p)].flatMap { $0.unsupported ? nil : Entry(place: p, model: $0) } }
    }

    private func key(_ p: ExtensionUIPlace) -> String { p.scopedID }
}
