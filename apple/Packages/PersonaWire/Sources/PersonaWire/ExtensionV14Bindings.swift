import Foundation
import os

/// Extracted UI v14 `$expr` bindings on `x-legacy-type` fields (`text`, `metric`, `progress`, `row`, `badge`,
/// `stat_grid`, `cell_strip`, `matrix_grid`, `formula`, `action.values`) whose Swift generated properties remain
/// primitive `String`/`Double` for rolling-upgrade compatibility.
public nonisolated struct ExtensionV14BindingMap: Equatable, Hashable, Sendable {
    public struct ComponentPath: Equatable, Hashable, Sendable {
        public var page: String
        public var sectionIndex: Int
        public var itemIndex: Int
        public var field: String

        public init(page: String = "", sectionIndex: Int, itemIndex: Int, field: String) {
            self.page = page
            self.sectionIndex = sectionIndex
            self.itemIndex = itemIndex
            self.field = field
        }
    }

    public struct SubItemPath: Equatable, Hashable, Sendable {
        public var page: String
        public var sectionIndex: Int
        public var itemIndex: Int
        public var subIndex: Int
        public var field: String

        public init(page: String = "", sectionIndex: Int, itemIndex: Int, subIndex: Int, field: String) {
            self.page = page
            self.sectionIndex = sectionIndex
            self.itemIndex = itemIndex
            self.subIndex = subIndex
            self.field = field
        }
    }

    /// Bindings indexed by positional path `(page, sectionIndex, itemIndex, field)`.
    public var itemBindings: [ComponentPath: JSONValue] = [:]
    /// Bindings indexed by stable component `key` -> `field -> JSONValue` (survives reordering / stream patching).
    public var keyedBindings: [String: [String: JSONValue]] = [:]
    /// Bindings on indexed sub-items such as `stat_grid.stats[i].{label,value,detail,tone}`.
    public var subItemBindings: [SubItemPath: JSONValue] = [:]
    /// Bindings on indexed sub-items keyed by component `key` -> `subIndex -> field -> JSONValue`.
    public var keyedSubItemBindings: [String: [Int: [String: JSONValue]]] = [:]
    /// All entries of `action.values` (both literal strings and `$expr` bindings) indexed by `actionID -> valueKey`.
    public var actionValues: [String: [String: JSONValue]] = [:]

    public static let empty = ExtensionV14BindingMap()

    public var isEmpty: Bool {
        itemBindings.isEmpty && keyedBindings.isEmpty && subItemBindings.isEmpty
            && keyedSubItemBindings.isEmpty && actionValues.isEmpty
    }

    public init() {}

    /// Looks up a field binding on a component (preferring stable `componentKey`, then positional path).
    public func binding(
        componentKey: String? = nil,
        page: String = "",
        sectionIndex: Int? = nil,
        itemIndex: Int? = nil,
        field: String
    ) -> JSONValue? {
        if page.isEmpty, let key = componentKey, !key.isEmpty, let hit = keyedBindings[key]?[field] {
            return hit
        }
        if let sectionIndex, let itemIndex {
            return itemBindings[ComponentPath(page: page, sectionIndex: sectionIndex, itemIndex: itemIndex, field: field)]
        }
        return nil
    }

    /// Looks up a field binding on a sub-item (such as `stat_grid.stats[subIndex].value`).
    public func subBinding(
        componentKey: String? = nil,
        page: String = "",
        sectionIndex: Int? = nil,
        itemIndex: Int? = nil,
        subIndex: Int,
        field: String
    ) -> JSONValue? {
        if page.isEmpty, let key = componentKey, !key.isEmpty, let hit = keyedSubItemBindings[key]?[subIndex]?[field] {
            return hit
        }
        if let sectionIndex, let itemIndex {
            return subItemBindings[SubItemPath(page: page, sectionIndex: sectionIndex, itemIndex: itemIndex, subIndex: subIndex, field: field)]
        }
        return nil
    }

    /// Merges another binding map into `self`, with `other` winning on key collisions.
    public mutating func merge(_ other: ExtensionV14BindingMap) {
        itemBindings.merge(other.itemBindings) { _, new in new }
        for (k, fields) in other.keyedBindings {
            keyedBindings[k, default: [:]].merge(fields) { _, new in new }
        }
        subItemBindings.merge(other.subItemBindings) { _, new in new }
        for (k, subs) in other.keyedSubItemBindings {
            for (idx, fields) in subs {
                keyedSubItemBindings[k, default: [:]][idx, default: [:]].merge(fields) { _, new in new }
            }
        }
        for (actionID, vals) in other.actionValues {
            actionValues[actionID, default: [:]].merge(vals) { _, new in new }
        }
    }
}

/// Decodes UI v14 views/components from raw JSON while preserving all `$expr` bindings on `x-legacy-type` fields.
public nonisolated enum ExtensionV14Bindings {
    /// Decodes an `ExtensionView` from JSON bytes, extracts all `$expr` bindings, and registers them in `ExtensionV14BindingCache`.
    public static func decodeView(from data: Data) -> (view: ExtensionView, bindings: ExtensionV14BindingMap)? {
        guard let view = try? JSON.decoder.decode(ExtensionView.self, from: data) else { return nil }
        let bindings = extractViewBindings(from: data)
        if bindings.isEmpty {
            ExtensionV14BindingCache.shared.remove(for: view)
        } else {
            ExtensionV14BindingCache.shared.store(bindings, for: view)
        }
        return (view, bindings)
    }

    /// Extracts all `$expr` bindings from raw `ExtensionView` JSON bytes.
    public static func extractViewBindings(from data: Data) -> ExtensionV14BindingMap {
        guard let root = try? JSON.decoder.decode(JSONValue.self, from: data),
              case .object(let obj) = root else { return .empty }
        var map = ExtensionV14BindingMap()
        extractPage(obj, pageKey: "", into: &map)
        if case .object(let pages)? = obj["pages"] {
            for (pageKey, pageVal) in pages {
                if case .object(let pageObj) = pageVal {
                    extractPage(pageObj, pageKey: pageKey, into: &map)
                }
            }
        }
        return map
    }

    /// Extracts `$expr` bindings for a single `ExtensionComponent` JSON object (used by `stream protocol 2` `patch_item`).
    public static func extractComponentBindings(
        from componentJSON: JSONValue,
        itemKey: String? = nil,
        pageKey: String = "",
        sectionIndex: Int = 0,
        itemIndex: Int = 0
    ) -> ExtensionV14BindingMap {
        guard case .object(let obj) = componentJSON else { return .empty }
        var map = ExtensionV14BindingMap()
        extractComponent(obj, explicitKey: itemKey, pageKey: pageKey, sectionIndex: sectionIndex, itemIndex: itemIndex, into: &map)
        return map
    }

    /// Validates all UI v14 invariants on `view` + `bindings`: DataModel budgets, `$expr` allowlist, and `Action.set` rules.
    public static func validate(view: ExtensionView, bindings: ExtensionV14BindingMap = .empty) -> [ExtensionV14Error] {
        var errors: [ExtensionV14Error] = []

        if let model = view.model {
            do { try ExtensionV14Expr.validateDataModel(model) } catch { errors.append(error) }
        }

        // Validate all extracted legacy-field bindings.
        for expr in bindings.itemBindings.values {
            do { try ExtensionV14Expr.validateExprCall(expr) } catch { errors.append(error) }
        }
        for fields in bindings.keyedBindings.values {
            for expr in fields.values {
                do { try ExtensionV14Expr.validateExprCall(expr) } catch { errors.append(error) }
            }
        }
        for expr in bindings.subItemBindings.values {
            do { try ExtensionV14Expr.validateExprCall(expr) } catch { errors.append(error) }
        }
        for subs in bindings.keyedSubItemBindings.values {
            for fields in subs.values {
                for expr in fields.values {
                    do { try ExtensionV14Expr.validateExprCall(expr) } catch { errors.append(error) }
                }
            }
        }
        for vals in bindings.actionValues.values {
            for v in vals.values where ExtensionV14Expr.isExprCall(v) {
                do { try ExtensionV14Expr.validateExprCall(v) } catch { errors.append(error) }
            }
        }

        let pages = [view] + Array((view.pages ?? [:]).values)
        for page in pages {
            if let search = page.search { validateAction(search.action, into: &errors) }
            if let filter = page.filter { validateAction(filter.action, into: &errors) }
            for section in page.sections {
                validateVisibility(section.visible, into: &errors)
                if let more = section.more { validateAction(more.action, into: &errors) }
                for item in section.items {
                    validateVisibility(item.visibility, into: &errors)
                    validateComponent(item, into: &errors)
                }
            }
        }
        return errors
    }

    private static func validateVisibility(_ visible: ExtensionBindableBoolean?, into errors: inout [ExtensionV14Error]) {
        guard let visible else { return }
        if case .bool = visible { return }
        do { try ExtensionV14Expr.validateExprCall(visible) } catch { errors.append(error) }
    }

    private static func validateAction(_ action: ExtensionAction, into errors: inout [ExtensionV14Error]) {
        guard let setTarget = action.set else { return }
        if action.confirm?.isEmpty == false {
            errors.append(.setActionInvalid("set cannot combine with confirm"))
        }
        if action.submit == true {
            errors.append(.setActionInvalid("set cannot combine with submit"))
        }
        let otherModes = [action.reply != nil, action.open != nil, action.push != nil, action.pop == true].filter { $0 }.count
        if otherModes > 0 {
            errors.append(.setActionInvalid("set is mutually exclusive with reply/open/push/pop"))
        }
        do { try ExtensionV14Expr.validateSetAction(setTarget) } catch { errors.append(error) }
    }

    private static func validateComponent(_ item: ExtensionComponent, into errors: inout [ExtensionV14Error]) {
        switch item {
        case .button(let b):
            validateAction(b.action, into: &errors)
        case .row(let r):
            if let a = r.action { validateAction(a, into: &errors) }
            for extra in r.actions ?? [] { validateAction(extra.action, into: &errors) }
        case .segmented(let s):
            validateAction(s.action, into: &errors)
        case .empty(let e):
            if let b = e.button { validateAction(b.action, into: &errors) }
        case .cellStrip(let cs):
            for cell in cs.cells { validateCell(cell, into: &errors) }
        case .matrixGrid(let mg):
            for lbl in mg.rowLabels ?? [] { validateBindable(lbl, into: &errors) }
            for lbl in mg.colLabels ?? [] { validateBindable(lbl, into: &errors) }
            for cell in mg.cells { validateCell(cell, into: &errors) }
        case .diagram(let d):
            for node in d.nodes { validateDiagramNode(node, depth: 1, into: &errors) }
        case .formula(let f):
            for term in f.terms { validateFormulaTerm(term, depth: 1, into: &errors) }
        case .controlBar(let cb):
            if ExtensionV14Expr.isForbiddenProtoKey(cb.bind) {
                errors.append(.forbiddenProtoKey(cb.bind))
            }
        default:
            break
        }
    }

    private static func validateCell(_ cell: ExtensionCellItem, into errors: inout [ExtensionV14Error]) {
        validateBindable(cell.label, into: &errors)
        validateBindable(cell.value, into: &errors)
        validateBindable(cell.tone, into: &errors)
        validateBindable(cell.color, into: &errors)
        validateBindable(cell.active, into: &errors)
        validateBindable(cell.widthRatio, into: &errors)
    }

    private static func validateDiagramNode(_ node: ExtensionDiagramNode, depth: Int, into errors: inout [ExtensionV14Error]) {
        if depth > 16 { return }
        validateBindable(node.x, into: &errors)
        validateBindable(node.y, into: &errors)
        validateBindable(node.x2, into: &errors)
        validateBindable(node.y2, into: &errors)
        validateBindable(node.w, into: &errors)
        validateBindable(node.h, into: &errors)
        validateBindable(node.r, into: &errors)
        validateBindable(node.rx, into: &errors)
        validateBindable(node.text, into: &errors)
        validateBindable(node.fillTone, into: &errors)
        validateBindable(node.fillColor, into: &errors)
        validateBindable(node.strokeTone, into: &errors)
        validateBindable(node.strokeColor, into: &errors)
        validateBindable(node.strokeWidth, into: &errors)
        validateBindable(node.opacity, into: &errors)
        for child in node.children ?? [] {
            validateDiagramNode(child, depth: depth + 1, into: &errors)
        }
    }

    private static func validateFormulaTerm(_ term: ExtensionFormulaTerm, depth: Int, into errors: inout [ExtensionV14Error]) {
        if depth > 8 { return }
        validateBindable(term.text, into: &errors)
        validateBindable(term.sub, into: &errors)
        validateBindable(term.sup, into: &errors)
        validateBindable(term.tone, into: &errors)
        validateBindable(term.color, into: &errors)
        for t in term.num ?? [] { validateFormulaTerm(t, depth: depth + 1, into: &errors) }
        for t in term.den ?? [] { validateFormulaTerm(t, depth: depth + 1, into: &errors) }
        for t in term.children ?? [] { validateFormulaTerm(t, depth: depth + 1, into: &errors) }
    }

    private static func validateBindable(_ value: JSONValue?, into errors: inout [ExtensionV14Error]) {
        guard let value, ExtensionV14Expr.isExprCall(value) else { return }
        do { try ExtensionV14Expr.validateExprCall(value) } catch { errors.append(error) }
    }

    // MARK: - JSON extraction helpers

    private static func extractPage(_ obj: [String: JSONValue], pageKey: String, into map: inout ExtensionV14BindingMap) {
        if case .object(let search)? = obj["search"], case .object(let action)? = search["action"] {
            extractAction(action, into: &map)
        }
        if case .object(let filter)? = obj["filter"], case .object(let action)? = filter["action"] {
            extractAction(action, into: &map)
        }
        guard case .array(let sections)? = obj["sections"] else { return }
        for (sIdx, secVal) in sections.enumerated() {
            guard case .object(let sec) = secVal else { continue }
            if case .object(let more)? = sec["more"], case .object(let action)? = more["action"] {
                extractAction(action, into: &map)
            }
            guard case .array(let items)? = sec["items"] else { continue }
            for (iIdx, itemVal) in items.enumerated() {
                guard case .object(let itemObj) = itemVal else { continue }
                extractComponent(itemObj, explicitKey: nil, pageKey: pageKey, sectionIndex: sIdx, itemIndex: iIdx, into: &map)
            }
        }
    }

    private static func extractComponent(
        _ itemObj: [String: JSONValue],
        explicitKey: String?,
        pageKey: String,
        sectionIndex: Int,
        itemIndex: Int,
        into map: inout ExtensionV14BindingMap
    ) {
        let compKey = explicitKey ?? itemObj["key"]?.string
        let legacyFields = ["text", "label", "value", "detail", "tone", "icon_color", "ratio", "title", "subtitle", "caption"]
        for field in legacyFields {
            if let raw = itemObj[field], ExtensionV14Expr.isExprCall(raw) {
                map.itemBindings[.init(page: pageKey, sectionIndex: sectionIndex, itemIndex: itemIndex, field: field)] = raw
                if pageKey.isEmpty, let compKey, !compKey.isEmpty {
                    map.keyedBindings[compKey, default: [:]][field] = raw
                }
            }
        }

        // Badge bindings on row
        if case .object(let badge)? = itemObj["badge"] {
            for field in ["text", "tone", "color"] {
                if let raw = badge[field], ExtensionV14Expr.isExprCall(raw) {
                    let f = "badge.\(field)"
                    map.itemBindings[.init(page: pageKey, sectionIndex: sectionIndex, itemIndex: itemIndex, field: f)] = raw
                    if pageKey.isEmpty, let compKey, !compKey.isEmpty {
                        map.keyedBindings[compKey, default: [:]][f] = raw
                    }
                }
            }
        }

        // StatGrid stats[*] bindings
        if case .array(let stats)? = itemObj["stats"] {
            for (subIdx, statVal) in stats.enumerated() {
                guard case .object(let stat) = statVal else { continue }
                for field in ["label", "value", "detail", "tone"] {
                    if let raw = stat[field], ExtensionV14Expr.isExprCall(raw) {
                        map.subItemBindings[.init(page: pageKey, sectionIndex: sectionIndex, itemIndex: itemIndex, subIndex: subIdx, field: field)] = raw
                        if pageKey.isEmpty, let compKey, !compKey.isEmpty {
                            map.keyedSubItemBindings[compKey, default: [:]][subIdx, default: [:]][field] = raw
                        }
                    }
                }
            }
        }

        // Actions (including button.action, row.action, row.actions[*].action, empty.button.action, segmented.action)
        if case .object(let action)? = itemObj["action"] {
            extractAction(action, into: &map)
        }
        if case .object(let button)? = itemObj["button"], case .object(let action)? = button["action"] {
            extractAction(action, into: &map)
        }
        if case .array(let actions)? = itemObj["actions"] {
            for rowAct in actions {
                if case .object(let rowActObj) = rowAct, case .object(let action)? = rowActObj["action"] {
                    extractAction(action, into: &map)
                }
            }
        }
    }

    private static func extractAction(_ actionObj: [String: JSONValue], into map: inout ExtensionV14BindingMap) {
        guard let actionID = actionObj["id"]?.string, !actionID.isEmpty,
              case .object(let vals)? = actionObj["values"], !vals.isEmpty else { return }
        let hasExpr = vals.values.contains(where: ExtensionV14Expr.isExprCall)
        guard hasExpr else { return }
        map.actionValues[actionID] = vals
    }
}

/// Bounded thread-safe cache associating JSON-decoded `ExtensionView` values with their extracted UI v14 `$expr` bindings.
public final class ExtensionV14BindingCache: Sendable {
    public static let shared = ExtensionV14BindingCache()
    private static let maxEntries = 256

    private struct Storage {
        var map: [ExtensionView: ExtensionV14BindingMap] = [:]
        var order: [ExtensionView] = []
    }

    private let state = OSAllocatedUnfairLock(initialState: Storage())

    public init() {}

    public func store(_ bindings: ExtensionV14BindingMap, for view: ExtensionView) {
        guard !bindings.isEmpty else { return }
        state.withLock { s in
            if s.map[view] == nil {
                s.order.append(view)
                if s.order.count > Self.maxEntries {
                    let evicted = s.order.removeFirst()
                    s.map.removeValue(forKey: evicted)
                }
            }
            s.map[view] = bindings
        }
    }

    public func remove(for view: ExtensionView) {
        state.withLock { s in
            guard s.map.removeValue(forKey: view) != nil else { return }
            s.order.removeAll { $0 == view }
        }
    }

    public func bindings(for view: ExtensionView) -> ExtensionV14BindingMap {
        state.withLock { $0.map[view] ?? .empty }
    }
}
