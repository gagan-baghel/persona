import Foundation
import Observation
import PersonaWire
import SwiftUI

/// Positional address of a component inside an `ExtensionView` for binding lookups when a component has no `key`.
nonisolated struct ExtensionV14ItemLocation: Equatable, Hashable, Sendable {
    var page: String
    var sectionIndex: Int
    var itemIndex: Int
}

/// Client-local reactive `View.model` store and `$expr` evaluator for UI v14 cards and pages.
/// Mutations via `control_bar` and `Action.set` run strictly locally in `< 1 ms` with zero Hub roundtrip.
@MainActor @Observable
final class ExtensionV14Runtime {
    let sectionFolds = ExtensionSectionFolds()
    private(set) var model: [String: JSONValue]
    private(set) var bindings: ExtensionV14BindingMap
    var readOnly: Bool

    init(
        model: [String: JSONValue] = [:],
        bindings: ExtensionV14BindingMap = .empty,
        readOnly: Bool = false
    ) {
        self.model = model
        self.bindings = bindings
        self.readOnly = readOnly
    }

    convenience init(view: ExtensionView, bindings: ExtensionV14BindingMap? = nil, readOnly: Bool = false) {
        let resolvedBindings = bindings ?? ExtensionV14BindingCache.shared.bindings(for: view)
        self.init(
            model: view.model?.additionalProperties ?? [:],
            bindings: resolvedBindings,
            readOnly: readOnly
        )
    }

    /// Snapshot of the current live reactive model suitable for `ShareCardParts` static image export.
    var dataModelSnapshot: ExtensionDataModel? {
        model.isEmpty ? nil : ExtensionDataModel(additionalProperties: model)
    }

    /// Reconciles model and bindings on a live view update; preserves user's local edits unless `resetModel` is true.
    func reconcile(with view: ExtensionView, bindings nextBindings: ExtensionV14BindingMap? = nil, resetModel: Bool) {
        let resolved = nextBindings ?? ExtensionV14BindingCache.shared.bindings(for: view)
        bindings = resolved
        guard let incoming = view.model?.additionalProperties else {
            if resetModel { model = [:] }
            return
        }
        if resetModel || model.isEmpty {
            model = incoming
        } else {
            // Fill any newly introduced keys without clobbering local interactive edits.
            for (k, v) in incoming where model[k] == nil {
                model[k] = v
            }
        }
    }

    /// Applies changes to the streamed model while retaining local edits to keys the hub did not change.
    func mergeStreamModel(from previous: ExtensionDataModel?, to next: ExtensionDataModel?) {
        let before = previous?.additionalProperties ?? [:]
        let after = next?.additionalProperties ?? [:]
        for key in before.keys where after[key] == nil { model.removeValue(forKey: key) }
        for (key, value) in after where before[key] != value { model[key] = value }
    }

    func resetFieldBindings(_ keys: [String], to snapshot: ExtensionDataModel?) {
        for key in keys where model[key] != snapshot?.additionalProperties[key] {
            model[key] = snapshot?.additionalProperties[key]
        }
    }

    /// Updates a single key in `View.model` locally (used by `control_bar`). Rejects prototype keys and budget overflows.
    @discardableResult
    func setValue(_ value: JSONValue, forKey key: String) -> Bool {
        guard !readOnly, !key.isEmpty, key.count <= 64, !ExtensionV14Expr.isForbiddenProtoKey(key) else {
            return false
        }
        var candidate = model
        candidate[key] = value
        guard (try? ExtensionV14Expr.validateDataModel(candidate)) != nil else { return false }
        if model[key] != value {
            model = candidate
        }
        return true
    }

    /// Executes an `Action.set` mutation atomically in `< 1 ms` with zero Hub roundtrip.
    @discardableResult
    func applySet(_ target: ExtensionSetActionTarget) -> Bool {
        guard !readOnly, (try? ExtensionV14Expr.validateSetAction(target)) != nil else { return false }
        var candidate = model
        for (key, exprNode) in target.additionalProperties {
            guard let evaluated = try? ExtensionV14Expr.evaluate(exprNode, model: model) else { return false }
            candidate[key] = evaluated
        }
        guard (try? ExtensionV14Expr.validateDataModel(candidate)) != nil else { return false }
        model = candidate
        return true
    }

    /// Evaluates `action.values` (including UI v14 `$expr` bindings) against the live `model` for `Action.reply`.
    func resolveActionValues(for action: ExtensionAction) -> [String: String] {
        var out = action.values ?? [:]
        if let rawBindings = bindings.actionValues[action.id] {
            for (k, v) in rawBindings {
                out[k] = ExtensionV14Expr.evalString(v, model: model)
            }
        }
        return out
    }

    // MARK: - Bindable evaluation helpers

    func string(_ node: JSONValue?, fallback: String = "") -> String {
        ExtensionV14Expr.evalString(node, model: model, fallback: fallback)
    }

    func optionalString(_ node: JSONValue?, fallback: String? = nil) -> String? {
        ExtensionV14Expr.evalOptionalString(node, model: model, fallback: fallback)
    }

    func number(_ node: JSONValue?, fallback: Double? = nil) -> Double? {
        ExtensionV14Expr.evalNumber(node, model: model, fallback: fallback)
    }

    func bool(_ node: JSONValue?, fallback: Bool = false) -> Bool {
        ExtensionV14Expr.evalBool(node, model: model, fallback: fallback)
    }

    func tone(_ node: JSONValue?, fallback: String? = nil) -> String? {
        ExtensionV14Expr.evalTone(node, model: model, fallback: fallback)
    }

    func color(_ node: JSONValue?, fallback: String? = nil) -> String? {
        ExtensionV14Expr.evalColor(node, model: model, fallback: fallback)
    }

    // MARK: - Legacy-field binding helpers

    func boundString(
        literal: String,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        field: String
    ) -> String {
        guard let expr = bindings.binding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalString(expr, model: model, fallback: literal)
    }

    func boundOptionalString(
        literal: String?,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        field: String
    ) -> String? {
        guard let expr = bindings.binding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalOptionalString(expr, model: model, fallback: literal)
    }

    func boundNumber(
        literal: Double,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        field: String
    ) -> Double {
        guard let expr = bindings.binding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalNumber(expr, model: model, fallback: literal) ?? literal
    }

    func boundTone(
        literal: String?,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        field: String
    ) -> String? {
        guard let expr = bindings.binding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalTone(expr, model: model, fallback: literal)
    }

    func boundColor(
        literal: String?,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        field: String
    ) -> String? {
        guard let expr = bindings.binding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalColor(expr, model: model, fallback: literal)
    }

    func boundSubString(
        literal: String,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        subIndex: Int,
        field: String
    ) -> String {
        guard let expr = bindings.subBinding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            subIndex: subIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalString(expr, model: model, fallback: literal)
    }

    func boundSubOptionalString(
        literal: String?,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        subIndex: Int,
        field: String
    ) -> String? {
        guard let expr = bindings.subBinding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            subIndex: subIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalOptionalString(expr, model: model, fallback: literal)
    }

    func boundSubTone(
        literal: String?,
        componentKey: String?,
        location: ExtensionV14ItemLocation?,
        subIndex: Int,
        field: String
    ) -> String? {
        guard let expr = bindings.subBinding(
            componentKey: componentKey,
            page: location?.page ?? "",
            sectionIndex: location?.sectionIndex,
            itemIndex: location?.itemIndex,
            subIndex: subIndex,
            field: field
        ) else { return literal }
        return ExtensionV14Expr.evalTone(expr, model: model, fallback: literal)
    }
}

extension EnvironmentValues {
    @Entry var extensionV14Runtime: ExtensionV14Runtime? = nil
    @Entry var extensionVisibilityModel: [String: JSONValue] = [:]
    @Entry var extensionItemPage = ""
    @Entry var extensionItemLocation: ExtensionV14ItemLocation? = nil
}
