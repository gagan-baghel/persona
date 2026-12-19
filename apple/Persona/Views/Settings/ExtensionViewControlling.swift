import Foundation
import PersonaWire
#if os(iOS)
import UIKit
#endif

nonisolated extension ExtensionView {
    /// Only graph and scene controls keep camera or fold state between visits.
    var keepsComponentState: Bool {
        let hasState = sections.contains { section in
            section.items.contains { switch $0 { case .graph, .scene: true; default: false } }
        }
        return hasState && allowsPersistentCache
    }
}

nonisolated extension ExtensionFieldComponent {
    var localBinding: String? { kind == "secret" ? nil : bind }
    func boundValue(_ text: String, snapshot: JSONValue?) -> JSONValue {
        if case .string = snapshot { return .string(text) }
        switch kind {
        case "toggle": return .bool(text == "true")
        case "number":
            if text.isEmpty { return .null }
            if let number = Double(text), number.isFinite { return .number(number) }
        case "multichoice": return .array(ExtensionFieldValues.chosen(text).map(JSONValue.string))
        default: break
        }
        return .string(text)
    }

    func displayedValue(_ draft: String?, model: [String: JSONValue]) -> String {
        let value = draft ?? initialValue
        guard let bind = localBinding, let bound = model[bind],
              bound != boundValue(value, snapshot: bound) else { return value }
        if case .array = bound, let data = try? JSONEncoder().encode(bound) { return String(decoding: data, as: UTF8.self) }
        return bound.string ?? ""
    }

    var initialValue: String { kind == "secret" ? "" : value ?? (kind == "toggle" ? "false" : "") }
}

@MainActor enum ExtensionLocalCopy {
    #if os(iOS)
    static func options(for copy: ExtensionCopyAction, now: Date) -> [UIPasteboard.OptionsKey: Any] {
        var options: [UIPasteboard.OptionsKey: Any] = [:]
        if copy.sensitive == true { options[.localOnly] = true }
        if copy.sensitive == true || copy.clearAfterSeconds != nil {
            let ttl = min(300, max(5, copy.clearAfterSeconds ?? 30))
            options[.expirationDate] = now.addingTimeInterval(TimeInterval(ttl))
        }
        return options
    }
    #endif

    static func write(_ copy: ExtensionCopyAction) -> ExtensionViewModel.Outcome {
        #if os(iOS)
        UIPasteboard.general.setItems([["public.utf8-plain-text": copy.text]], options: options(for: copy, now: .now))
        return .init(toast: copy.toast ?? String(localized: "Copied to clipboard"))
        #else
        return .init(cancelled: true)
        #endif
    }
}

/// The same component renderer serves extension pages and assistant cards; only their control transport differs.
@MainActor
protocol ExtensionViewControlling: AnyObject {
    var values: [String: String] { get set }
    func fieldValue(_ field: ExtensionFieldComponent) -> String
    func edit(_ field: ExtensionFieldComponent, to value: String)
    var query: String { get set }
    var running: String? { get }
    var loadingMore: String? { get }
    var fieldsEnabled: Bool { get }
    var keepsComponentState: Bool { get }
    var managesConfirmation: Bool { get }
    func isEnabled(_ action: ExtensionAction) -> Bool
    func selected(_ action: String) -> Bool
    func prepared(_ action: ExtensionAction, with chosen: [String: String], displayed: ExtensionDisplayedRevision?) -> @MainActor () async -> ExtensionViewModel.Outcome
    func perform(_ action: ExtensionAction, with chosen: [String: String]) async -> ExtensionViewModel.Outcome
    func choose(_ name: String, _ value: String, action: ExtensionAction) async -> ExtensionViewModel.Outcome
    func filter(_ value: String) async -> ExtensionViewModel.Outcome
    func search() async -> ExtensionViewModel.Outcome
    func more(_ more: ExtensionMore) async -> ExtensionViewModel.Outcome

    // UI version 6's controls in rows (docs/extensions/extensions.md "UI version 6", "Controls").
    /// It sends what a control is changed to; false (an assistant card): controls are drawn as they are, not usable.
    var sendsControls: Bool { get }
    /// What a control shows, by its name, while the user's value is asked about or on its way (else the extension's).
    var controlValues: [String: String] { get }
    /// Controls whose change has been on its way for over a second (a spinner shows beside them).
    var slowControls: Set<String> { get }
    /// Shows `value` for the control `name` before it is sent (a slider dragged, a stepper tapped, a confirm asked);
    /// nil: the extension's value again, unless a change of it is on its way.
    func preview(_ name: String, _ value: String?)
    /// Sends a control's new value (after its confirm): shown at once, one request a control at a time.
    func change(_ control: ExtensionRowControl, to value: String) async -> ExtensionViewModel.Outcome
    /// A picture the hub serves for this page (UI version 6's `src.path`), loaded with the device's credentials; a card
    /// has none.
    func picture(_ path: String, pixels: Int) async throws -> Data
    /// A hub picture did not load (its token may have run out): the page is drawn again, signed anew.
    func pictureFailed()
}

extension ExtensionViewControlling {
    func fieldValue(_ field: ExtensionFieldComponent) -> String { values[field.name] ?? field.initialValue }
    func edit(_ field: ExtensionFieldComponent, to value: String) { values[field.name] = value }
    var fieldsEnabled: Bool { true }
    var keepsComponentState: Bool { false }
    var managesConfirmation: Bool { false }
    func isEnabled(_ action: ExtensionAction) -> Bool { running == nil }
    func selected(_ action: String) -> Bool { false }
    func prepared(_ action: ExtensionAction, with chosen: [String: String] = [:], displayed: ExtensionDisplayedRevision? = nil) -> @MainActor () async -> ExtensionViewModel.Outcome {
        { await self.perform(action, with: chosen) }
    }
    func perform(_ action: ExtensionAction) async -> ExtensionViewModel.Outcome { await perform(action, with: [:]) }
    var sendsControls: Bool { false }
    var controlValues: [String: String] { [:] }
    var slowControls: Set<String> { [] }
    func preview(_ name: String, _ value: String?) {}
    func change(_ control: ExtensionRowControl, to value: String) async -> ExtensionViewModel.Outcome { .init() }
    func picture(_ path: String, pixels: Int) async throws -> Data {
        throw APIError(status: 0, message: String(localized: "Couldn't Load This Picture"))
    }
    func pictureFailed() {}
}

extension ExtensionViewModel: ExtensionViewControlling {}
