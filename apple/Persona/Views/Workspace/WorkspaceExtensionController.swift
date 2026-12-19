import Foundation
import Observation
import PersonaWire

/// Unified block response decoded by WorkspaceStore: prefers the shared `ExtensionView`
/// (`sdk/go/wire` `view.schema.json`) rendered by `ExtensionViewRenderer`, and falls back
/// to legacy `WorkspaceBlockView` (`primitives[]`) for older v1 peer components.
nonisolated enum WorkspaceBlockPayload: Sendable {
    case extensionView(ExtensionView)
    case legacy(WorkspaceBlockView)

    private struct Envelope: Decodable {
        let format: String?
        let view: ExtensionView?
        let extensionView: ExtensionView?

        enum CodingKeys: String, CodingKey {
            case format, view
            case extensionView = "extension_view"
        }
    }

    static func decode(from data: Data) throws -> WorkspaceBlockPayload {
        let decoder = JSONDecoder()
        if let raw = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if raw["format"] as? String == "extension_view" {
                let envelope = try decoder.decode(Envelope.self, from: data)
                if let view = envelope.extensionView ?? envelope.view {
                    return .extensionView(view)
                }
            }
            if raw["version"] == nil, raw["sections"] != nil {
                return .extensionView(try decoder.decode(ExtensionView.self, from: data))
            }
        }
        let legacy = try decoder.decode(WorkspaceBlockView.self, from: data)
        guard legacy.version == 1 else { throw WorkspaceStore.Failure.unsupported }
        return .legacy(legacy)
    }
}

nonisolated struct WorkspaceExtensionActionRequest: Encodable, Sendable {
    let source: String
    let action: String
    let values: [String: String]?
    let state: String?
}

/// Bridges `ExtensionViewRenderer` controls inside a Workspace block to the peer component's
/// `/api/v1/<prefix>/ui-action` endpoint and WorkspaceStore navigation/refresh lifecycle.
@MainActor @Observable final class WorkspaceExtensionBlockController: ExtensionViewControlling {
    let baseSource: String
    var activeSource: String
    @ObservationIgnored private weak var store: WorkspaceStore?

    var values: [String: String] = [:]
    var query: String = ""
    private(set) var running: String?
    private(set) var loadingMore: String?
    private(set) var controlValues: [String: String] = [:]
    private(set) var slowControls: Set<String> = []
    var sendsControls: Bool { true }

    init(baseSource: String, activeSource: String, store: WorkspaceStore?) {
        self.baseSource = baseSource
        self.activeSource = activeSource
        self.store = store
    }

    nonisolated static func componentPrefix(of source: String) -> String? {
        let path = String(source.prefix { $0 != "?" && $0 != "#" })
        guard path.hasPrefix("/api/v1/") else { return nil }
        let rest = path.dropFirst("/api/v1/".count)
        guard let slash = rest.firstIndex(of: "/") else { return nil }
        let prefix = String(rest[..<slash])
        return WorkspaceEndpoint.isValidComponentPrefix(prefix) ? prefix : nil
    }

    nonisolated static func actionPath(for source: String) -> String? {
        componentPrefix(of: source).map { "/api/v1/\($0)/ui-action" }
    }

    func preview(_ name: String, _ value: String?) {
        if let value { controlValues[name] = value } else { controlValues.removeValue(forKey: name) }
    }

    func perform(_ action: ExtensionAction, with chosen: [String: String] = [:]) async -> ExtensionViewModel.Outcome {
        if let copy = action.copy { return ExtensionLocalCopy.write(copy) }
        if let target = action.open, !target.isEmpty {
            return openOutcome(target)
        }
        if let push = action.push {
            return handlePush(push)
        }
        if action.pop == true {
            store?.dismissDetail()
            return ExtensionViewModel.Outcome()
        }
        guard running == nil, let store else { return ExtensionViewModel.Outcome(cancelled: true) }
        running = action.id
        defer { running = nil }
        var merged: [String: String] = action.submit == true ? values : [:]
        for (k, v) in chosen { merged[k] = v }
        for (k, v) in action.values ?? [:] { merged[k] = v }
        let state = store.contents[activeSource]?.extensionView?.state
        let payload = WorkspaceExtensionActionRequest(
            source: activeSource,
            action: action.id,
            values: merged.isEmpty ? nil : merged,
            state: state
        )
        do {
            let result = try await store.performExtensionAction(payload, for: activeSource)
            if let nextView = result.view {
                store.applyExtensionView(nextView, for: activeSource)
            } else {
                store.load(activeSource, refresh: true)
            }
            if let push = result.push { _ = handlePush(push) }
            if result.pop == true { store.dismissDetail() }
            var outcome = ExtensionViewModel.Outcome(toast: result.toast)
            if let openURL = result.openUrl, let url = URL(string: openURL),
               let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http" {
                outcome.url = url
            }
            return outcome
        } catch {
            return ExtensionViewModel.Outcome(error: error.localizedDescription)
        }
    }

    func choose(_ name: String, _ value: String, action: ExtensionAction) async -> ExtensionViewModel.Outcome {
        await perform(action, with: [name: value])
    }

    func filter(_ value: String) async -> ExtensionViewModel.Outcome {
        store?.selectExtensionQuery(name: "filter", value: value, for: baseSource)
        return ExtensionViewModel.Outcome()
    }

    func search() async -> ExtensionViewModel.Outcome {
        store?.selectExtensionQuery(name: "q", value: query, for: baseSource)
        return ExtensionViewModel.Outcome()
    }

    func more(_ more: ExtensionMore) async -> ExtensionViewModel.Outcome {
        guard loadingMore == nil else { return ExtensionViewModel.Outcome(cancelled: true) }
        loadingMore = more.action.id
        defer { loadingMore = nil }
        return await perform(more.action, with: [:])
    }

    func change(_ control: ExtensionRowControl, to value: String) async -> ExtensionViewModel.Outcome {
        controlValues[control.name] = value
        let slowTask = Task {
            try? await Task.sleep(for: .seconds(1))
            if !Task.isCancelled { slowControls.insert(control.name) }
        }
        defer {
            slowTask.cancel()
            slowControls.remove(control.name)
            controlValues.removeValue(forKey: control.name)
        }
        return await perform(control.action, with: [control.name: value])
    }

    private func openOutcome(_ target: String) -> ExtensionViewModel.Outcome {
        if let parsed = ExtensionOpenTarget.parse(target) {
            return ExtensionViewModel.Outcome(openTarget: parsed, openGroup: store?.presentation?.group ?? "")
        }
        if let route = WorkspaceRoute(target), let group = store?.presentation?.group {
            store?.openRoute(route, group: group)
            return ExtensionViewModel.Outcome()
        }
        if let url = URL(string: target), let scheme = url.scheme?.lowercased(),
           scheme == "https" || scheme == "http" {
            return ExtensionViewModel.Outcome(url: url)
        }
        return ExtensionViewModel.Outcome(error: WorkspaceStore.Failure.invalidSource.localizedDescription)
    }

    nonisolated static func detailSource(for push: ExtensionPush, prefix: String) -> String? {
        guard let ui = push.ui, !ui.isEmpty else { return nil }
        let base = ui.hasPrefix("/api/v1/") ? ui : "/api/v1/\(prefix)/ui/\(ui.hasPrefix("/") ? String(ui.dropFirst()) : ui)"
        guard var components = URLComponents(string: base) else { return nil }
        if let state = push.state, !state.isEmpty {
            // Percent-encode RFC 3986 delimiters (&, =, +, #) and "." so opaque state containing ".."
            // passes WorkspaceEndpoint's path-traversal guard and round-trips losslessly via queryItems.
            let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_~"))
            guard let encoded = state.addingPercentEncoding(withAllowedCharacters: allowed) else { return nil }
            var items = components.percentEncodedQueryItems ?? []
            items.removeAll { $0.name == "state" }
            items.append(URLQueryItem(name: "state", value: encoded))
            components.percentEncodedQueryItems = items
        }
        return components.string
    }

    private func handlePush(_ push: ExtensionPush) -> ExtensionViewModel.Outcome {
        guard let ui = push.ui, !ui.isEmpty else { return ExtensionViewModel.Outcome() }
        if let route = WorkspaceRoute(ui), let group = store?.presentation?.group {
            store?.openRoute(route, group: group)
            return ExtensionViewModel.Outcome()
        }
        if let prefix = Self.componentPrefix(of: activeSource),
           let detailSource = Self.detailSource(for: push, prefix: prefix) {
            store?.showDetail(detailSource)
        } else if ui.hasPrefix("/api/v1/") {
            store?.showDetail(ui)
        }
        return ExtensionViewModel.Outcome()
    }
}
