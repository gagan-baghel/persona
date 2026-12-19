import Foundation

/// Lifecycle state of a UI v14 `stream protocol 2` assistant surface.
public nonisolated enum ExtensionSurfaceState: String, Equatable, Hashable, Sendable {
    case idle
    case streaming
    case committed
    case aborted
}

/// Validation / sequencing errors returned when applying a `stream protocol 2` frame.
public nonisolated enum ExtensionSurfaceStreamError: Error, Equatable, Sendable, CustomStringConvertible {
    case invalidProtocol(Int)
    case missingSurfaceID
    case surfaceIDMismatch(expected: String, got: String)
    case nonMonotonicSeq(last: Int64, got: Int64)
    case invalidState(op: String, state: ExtensionSurfaceState)
    case unsupportedUIVersion(Int)
    case missingFallback
    case invalidDisplayMode(String)
    case missingKey(String)
    case missingItem
    case itemKeyMismatch(expected: String, got: String)
    case unknownOp(String)
    case v14ValidationFailed([ExtensionV14Error])
    case registrationFailed(String)

    public var description: String {
        switch self {
        case .invalidProtocol(let p): "surface stream: protocol must be 2, got \(p)"
        case .missingSurfaceID: "surface stream: surface_id is required"
        case .surfaceIDMismatch(let e, let g): "surface stream: surface_id '\(g)' does not match '\(e)'"
        case .nonMonotonicSeq(let l, let g): "surface stream: seq \(g) must be greater than \(l)"
        case .invalidState(let op, let st): "surface stream: \(op) not allowed in state '\(st.rawValue)'"
        case .unsupportedUIVersion(let v): "surface stream: ui_version must be 14 or 15, got \(v)"
        case .missingFallback: "surface stream: fallback is required"
        case .invalidDisplayMode(let m): "surface stream: unknown display_mode '\(m)'"
        case .missingKey(let k): "surface stream: \(k) is required"
        case .missingItem: "surface stream: patch_item requires item unless remove is true"
        case .itemKeyMismatch(let e, let g): "surface stream: item.key '\(g)' does not match item_key '\(e)'"
        case .unknownOp(let op): "surface stream: unknown op '\(op)'"
        case .v14ValidationFailed(let errs): "surface stream: v14 validation failed: \(errs.map(\.description).joined(separator: "; "))"
        case .registrationFailed(let msg): "surface stream: \(msg)"
        }
    }
}

/// Client-side `stream protocol 2` (`assistant_surface_stream`) incremental Surface Patch reducer.
/// Mirrors `sdk/go/wire/surfacestream.go` 1-for-1:
/// - Enforces protocol == 2, ui_version 14 or 15, surface_id match, and strictly monotonic seq.
/// - Applies `surface_begin`, `patch_model` (RFC 7396 Merge Patch), `patch_section`, `patch_item` (atomic),
///   `surface_commit`, and `surface_abort`.
/// - Keeps persistent `reply` and `open` actions strictly read-only locked until `surface_commit` succeeds
///   with `registered == true`. Local `Action.set` stays usable during streaming and after commit.
public nonisolated struct ExtensionSurfaceStreamReducer: Equatable, Sendable {
    public static let protocolVersion = 2
    public static let uiVersion = 15
    public static let validDisplayModes: Set<String> = ["inline", "side_panel", "fullscreen"]

    public struct SectionSlot: Equatable, Sendable {
        public var key: String
        public var title: String?
        public var footer: String?
        public var items: [(key: String, component: ExtensionComponent)]

        public static func == (lhs: SectionSlot, rhs: SectionSlot) -> Bool {
            lhs.key == rhs.key && lhs.title == rhs.title && lhs.footer == rhs.footer
                && lhs.items.count == rhs.items.count
                && zip(lhs.items, rhs.items).allSatisfy { $0.key == $1.key && $0.component == $1.component }
        }
    }

    private struct ItemSlotKey: Equatable, Hashable, Sendable {
        let sectionKey: String
        let itemKey: String
    }

    public private(set) var surfaceID: String
    public private(set) var state: ExtensionSurfaceState = .idle
    public private(set) var lastSeq: Int64 = 0
    public private(set) var registered = false
    public private(set) var viewKey: String = ""
    public private(set) var version: Int64 = 0
    public private(set) var abortReason: String?

    public private(set) var title: String?
    public private(set) var fallback: String = ""
    public private(set) var displayMode: String?
    public private(set) var model: [String: JSONValue] = [:]
    public private(set) var sections: [SectionSlot] = []
    public private(set) var bindings = ExtensionV14BindingMap()
    private var itemBindingMaps: [ItemSlotKey: ExtensionV14BindingMap] = [:]
    public private(set) var committedView: ExtensionView?

    public init(surfaceID: String = "") {
        self.surfaceID = surfaceID
    }

    /// True while idle, streaming, aborted, or committed-but-unregistered.
    public var isReadOnly: Bool {
        state != .committed || !registered
    }

    /// Reports whether `action` may execute right now on this surface.
    /// Local `Action.set` is allowed during streaming and after commit; persistent `reply`/`open` require `!isReadOnly`.
    public func canExecuteAction(_ action: ExtensionAction) -> Bool {
        guard state != .aborted, state != .idle else { return false }
        if let setTarget = action.set, !setTarget.additionalProperties.isEmpty {
            return true
        }
        if action.reply != nil || action.open != nil {
            return !isReadOnly
        }
        return state == .committed
    }

    /// Materializes the current progressive or committed surface into an `ExtensionView` snapshot for rendering.
    public func buildView() -> ExtensionView {
        let builtSections = sections.map { slot in
            ExtensionSection(
                key: slot.key,
                title: slot.title,
                footer: slot.footer,
                items: slot.items.map(\.component)
            )
        }
        let view = ExtensionView(
            title: title,
            sections: builtSections,
            fallback: fallback.isEmpty ? nil : fallback,
            model: model.isEmpty ? nil : ExtensionDataModel(additionalProperties: model),
            displayMode: displayMode
        )
        if bindings.isEmpty {
            ExtensionV14BindingCache.shared.remove(for: view)
        } else {
            ExtensionV14BindingCache.shared.store(bindings, for: view)
        }
        return view
    }

    /// Decodes a raw JSONL `SurfaceStreamFrame` line and applies it (preserving any `$expr` bindings on `patch_item`).
    public mutating func applyJSON(_ raw: Data) throws(ExtensionSurfaceStreamError) {
        guard let frame = try? JSON.decoder.decode(ExtensionSurfaceStreamFrame.self, from: raw) else {
            throw .unknownOp("invalid_json")
        }
        var itemBindings: ExtensionV14BindingMap?
        if case .patchItem(let p) = frame,
           let root = try? JSON.decoder.decode(JSONValue.self, from: raw),
           case .object(let dict) = root,
           let rawItem = dict["item"] {
            itemBindings = ExtensionV14Bindings.extractComponentBindings(from: rawItem, itemKey: p.itemKey)
        }
        try apply(frame, itemBindings: itemBindings)
    }

    /// Applies a Hub-relayed `ExtensionSurfaceStreamEnvelope`, respecting its authoritative `readonly` flag.
    public mutating func applyEnvelope(
        _ envelope: ExtensionSurfaceStreamEnvelope,
        rawFrameData: Data? = nil
    ) throws(ExtensionSurfaceStreamError) {
        guard let frame = envelope.frame else {
            throw .unknownOp("missing_frame")
        }
        var itemBindings: ExtensionV14BindingMap?
        if let rawFrameData, case .patchItem(let p) = frame,
           let root = try? JSON.decoder.decode(JSONValue.self, from: rawFrameData),
           case .object(let dict) = root,
           let rawItem = dict["item"] {
            itemBindings = ExtensionV14Bindings.extractComponentBindings(from: rawItem, itemKey: p.itemKey)
        }
        try apply(frame, itemBindings: itemBindings)
        if envelope.readonly {
            registered = false
        }
    }

    /// Validates sequencing, identity, and semantics of one `stream protocol 2` frame and updates state.
    public mutating func apply(
        _ frame: ExtensionSurfaceStreamFrame,
        itemBindings: ExtensionV14BindingMap? = nil
    ) throws(ExtensionSurfaceStreamError) {
        switch frame {
        case .surfaceBegin(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state == .idle else { throw .invalidState(op: "surface_begin", state: state) }
            guard (14...Self.uiVersion).contains(f.uiVersion) else { throw .unsupportedUIVersion(f.uiVersion) }
            let trimmedFallback = f.fallback.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedFallback.isEmpty else { throw .missingFallback }
            if let dm = f.displayMode, !dm.isEmpty, !Self.validDisplayModes.contains(dm) {
                throw .invalidDisplayMode(dm)
            }
            if let initModel = f.model {
                do { try ExtensionV14Expr.validateDataModel(initModel) }
                catch { throw .v14ValidationFailed([error]) }
            }
            title = f.title
            fallback = f.fallback
            displayMode = f.displayMode
            model = f.model?.additionalProperties ?? [:]
            sections = []
            itemBindingMaps = [:]
            bindings = ExtensionV14BindingMap()
            committedView = nil
            registered = false
            state = .streaming
            lastSeq = f.seq

        case .patchModel(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state == .streaming else { throw .invalidState(op: "patch_model", state: state) }
            do { try ExtensionV14Expr.validateDataModel(f.patch) }
            catch { throw .v14ValidationFailed([error]) }
            let merged = Self.applyMergePatch(base: model, patch: f.patch.additionalProperties)
            do { try ExtensionV14Expr.validateDataModel(merged) }
            catch { throw .v14ValidationFailed([error]) }
            model = merged
            lastSeq = f.seq

        case .patchSection(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state == .streaming else { throw .invalidState(op: "patch_section", state: state) }
            guard !f.sectionKey.isEmpty else { throw .missingKey("section_key") }
            let idx = sections.firstIndex { $0.key == f.sectionKey }
            if f.remove == true {
                if let idx {
                    for entry in sections[idx].items {
                        itemBindingMaps.removeValue(forKey: ItemSlotKey(sectionKey: f.sectionKey, itemKey: entry.key))
                    }
                    sections.remove(at: idx)
                    rebuildBindings()
                }
                lastSeq = f.seq
                return
            }
            if let idx {
                var slot = sections[idx]
                if let title = f.title, !title.isEmpty {
                    slot.title = title
                }
                if let footer = f.footer, !footer.isEmpty {
                    slot.footer = footer
                }
                if let before = f.beforeSection, !before.isEmpty, before != f.sectionKey,
                   sections.contains(where: { $0.key == before }) {
                    sections.remove(at: idx)
                    if let pos = sections.firstIndex(where: { $0.key == before }) {
                        sections.insert(slot, at: pos)
                    } else {
                        sections.append(slot)
                    }
                    rebuildBindings()
                } else {
                    sections[idx] = slot
                }
            } else {
                let slot = SectionSlot(key: f.sectionKey, title: f.title, footer: f.footer, items: [])
                if let before = f.beforeSection, !before.isEmpty,
                   let pos = sections.firstIndex(where: { $0.key == before }) {
                    sections.insert(slot, at: pos)
                } else {
                    sections.append(slot)
                }
            }
            lastSeq = f.seq

        case .patchItem(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state == .streaming else { throw .invalidState(op: "patch_item", state: state) }
            guard !f.sectionKey.isEmpty else { throw .missingKey("section_key") }
            guard !f.itemKey.isEmpty else { throw .missingKey("item_key") }

            let slotKey = ItemSlotKey(sectionKey: f.sectionKey, itemKey: f.itemKey)
            if f.remove == true {
                if let sIdx = sections.firstIndex(where: { $0.key == f.sectionKey }),
                   let itemIdx = sections[sIdx].items.firstIndex(where: { $0.key == f.itemKey }) {
                    sections[sIdx].items.remove(at: itemIdx)
                }
                itemBindingMaps.removeValue(forKey: slotKey)
                rebuildBindings()
                lastSeq = f.seq
                return
            }
            guard let rawItem = f.item else { throw .missingItem }
            let item = try Self.normalizeComponentKey(rawItem, expectedKey: f.itemKey)

            var secIdx = sections.firstIndex { $0.key == f.sectionKey }
            if secIdx == nil {
                sections.append(SectionSlot(key: f.sectionKey, title: nil, footer: nil, items: []))
                secIdx = sections.count - 1
            }
            guard let sIdx = secIdx else { return }
            let itemIdx = sections[sIdx].items.firstIndex { $0.key == f.itemKey }
            let entry = (key: f.itemKey, component: item)
            if let itemIdx {
                if let before = f.beforeItem, !before.isEmpty, before != f.itemKey,
                   sections[sIdx].items.contains(where: { $0.key == before }) {
                    sections[sIdx].items.remove(at: itemIdx)
                    if let pos = sections[sIdx].items.firstIndex(where: { $0.key == before }) {
                        sections[sIdx].items.insert(entry, at: pos)
                    } else {
                        sections[sIdx].items.append(entry)
                    }
                } else {
                    sections[sIdx].items[itemIdx] = entry
                }
            } else if let before = f.beforeItem, !before.isEmpty,
                      let pos = sections[sIdx].items.firstIndex(where: { $0.key == before }) {
                sections[sIdx].items.insert(entry, at: pos)
            } else {
                sections[sIdx].items.append(entry)
            }
            // Store per-slot bindings and rebuild from surviving items so replaced/removed items never
            // leave stale `$expr` entries in keyedBindings, keyedSubItemBindings, or actionValues.
            if var itemBindings, !itemBindings.isEmpty {
                // Stream protocol 2 items are addressed by stable `itemKey`; drop synthetic `(0, 0)`
                // positional paths so replaced or reordered items never leak stale positional bindings.
                itemBindings.itemBindings.removeAll()
                itemBindings.subItemBindings.removeAll()
                if !itemBindings.isEmpty {
                    itemBindingMaps[slotKey] = itemBindings
                } else {
                    itemBindingMaps.removeValue(forKey: slotKey)
                }
            } else {
                itemBindingMaps.removeValue(forKey: slotKey)
            }
            rebuildBindings()
            lastSeq = f.seq

        case .surfaceCommit(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state == .streaming else { throw .invalidState(op: "surface_commit", state: state) }
            let candidate = buildView()
            let errors = ExtensionV14Bindings.validate(view: candidate, bindings: bindings)
            if !errors.isEmpty {
                abortInternal(seq: f.seq, reason: errors.map(\.description).joined(separator: "; "))
                throw .v14ValidationFailed(errors)
            }
            committedView = candidate
            state = .committed
            lastSeq = f.seq
            if f.registered == true {
                registered = true
                viewKey = f.viewKey ?? ""
                version = f.version ?? 1
            }

        case .surfaceAbort(let f):
            try checkHeader(protocol: f.protocol, surfaceID: f.surfaceId, seq: f.seq)
            guard state != .committed, state != .aborted else {
                throw .invalidState(op: "surface_abort", state: state)
            }
            if let override = f.fallback, !override.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                fallback = override
            }
            abortInternal(seq: f.seq, reason: f.reason)

        case .unknown(let op):
            throw .unknownOp(op)
        }
    }

    /// Marks the committed surface as durably registered by the Hub, lifting the read-only lock.
    public mutating func markRegistered(viewKey: String, version: Int64) throws(ExtensionSurfaceStreamError) {
        guard state == .committed, committedView != nil else {
            throw .registrationFailed("cannot mark registered before surface_commit passes")
        }
        guard !viewKey.isEmpty, version >= 1 else {
            throw .registrationFailed("viewKey and positive version are required")
        }
        self.registered = true
        self.viewKey = viewKey
        self.version = version
    }

    // MARK: - Private helpers

    private mutating func rebuildBindings() {
        var rebuilt = ExtensionV14BindingMap()
        for section in sections {
            for entry in section.items {
                let slotKey = ItemSlotKey(sectionKey: section.key, itemKey: entry.key)
                if let itemMap = itemBindingMaps[slotKey], !itemMap.isEmpty {
                    rebuilt.merge(itemMap)
                }
            }
        }
        bindings = rebuilt
    }

    private mutating func checkHeader(protocol proto: Int, surfaceID sid: ExtensionSurfaceID, seq: Int64) throws(ExtensionSurfaceStreamError) {
        let rawID = sid.rawValue
        guard proto == Self.protocolVersion else { throw .invalidProtocol(proto) }
        guard !rawID.isEmpty else { throw .missingSurfaceID }
        if surfaceID.isEmpty {
            surfaceID = rawID
        } else if rawID != surfaceID {
            throw .surfaceIDMismatch(expected: surfaceID, got: rawID)
        }
        guard seq > 0, seq > lastSeq else {
            throw .nonMonotonicSeq(last: lastSeq, got: seq)
        }
    }

    private mutating func abortInternal(seq: Int64, reason: String?) {
        state = .aborted
        registered = false
        committedView = nil
        abortReason = reason
        if seq > lastSeq { lastSeq = seq }
    }

    /// Validates that any embedded component `key` matches `expectedKey` and normalizes missing/empty keys
    /// to `expectedKey` (mirroring Go `sdk/go/wire/surfacestream.go`), keeping keyed `$expr` bindings consistent.
    private static func normalizeComponentKey(
        _ component: ExtensionComponent,
        expectedKey: String
    ) throws(ExtensionSurfaceStreamError) -> ExtensionComponent {
        func checked(_ existing: String?) throws(ExtensionSurfaceStreamError) -> String {
            if let existing, !existing.isEmpty, existing != expectedKey {
                throw .itemKeyMismatch(expected: expectedKey, got: existing)
            }
            return expectedKey
        }
        switch component {
        case .text(var c): c.key = try checked(c.key); return .text(c)
        case .metric(var c): c.key = try checked(c.key); return .metric(c)
        case .progress(var c): c.key = try checked(c.key); return .progress(c)
        case .row(var c): c.key = try checked(c.key); return .row(c)
        case .button(var c): c.key = try checked(c.key); return .button(c)
        case .link(var c): c.key = try checked(c.key); return .link(c)
        case .field(var c): c.key = try checked(c.key); return .field(c)
        case .divider(var c): c.key = try checked(c.key); return .divider(c)
        case .chart(var c): c.key = try checked(c.key); return .chart(c)
        case .statGrid(var c): c.key = try checked(c.key); return .statGrid(c)
        case .segmented(var c): c.key = try checked(c.key); return .segmented(c)
        case .markdown(var c): c.key = try checked(c.key); return .markdown(c)
        case .table(var c): c.key = try checked(c.key); return .table(c)
        case .empty(var c): c.key = try checked(c.key); return .empty(c)
        case .loading(var c): c.key = try checked(c.key); return .loading(c)
        case .html(var c): c.key = try checked(c.key); return .html(c)
        case .header(var c): c.key = try checked(c.key); return .header(c)
        case .breadcrumb(var c): c.key = try checked(c.key); return .breadcrumb(c)
        case .fileTree(var c): c.key = try checked(c.key); return .fileTree(c)
        case .code(var c): c.key = try checked(c.key); return .code(c)
        case .diff(var c): c.key = try checked(c.key); return .diff(c)
        case .commentThread(var c): c.key = try checked(c.key); return .commentThread(c)
        case .composer(var c): c.key = try checked(c.key); return .composer(c)
        case .image(var c): c.key = try checked(c.key); return .image(c)
        case .grid(var c): c.key = try checked(c.key); return .grid(c)
        case .carousel(var c): c.key = try checked(c.key); return .carousel(c)
        case .graph(var c): c.key = try checked(c.key); return .graph(c)
        case .scene(var c): c.key = try checked(c.key); return .scene(c)
        case .map(var c): c.key = try checked(c.key); return .map(c)
        case .cellStrip(var c): c.key = try checked(c.key); return .cellStrip(c)
        case .matrixGrid(var c): c.key = try checked(c.key); return .matrixGrid(c)
        case .diagram(var c): c.key = try checked(c.key); return .diagram(c)
        case .formula(var c): c.key = try checked(c.key); return .formula(c)
        case .controlBar(var c): c.key = try checked(c.key); return .controlBar(c)
        case .unknown(let type):
            throw .unknownOp(type)
        }
    }

    /// RFC 7396 Merge Patch subset: `.null` removes keys, nested objects merge recursively, arrays/scalars replace.
    public static func applyMergePatch(base: [String: JSONValue], patch: [String: JSONValue]) -> [String: JSONValue] {
        var out = base
        for (k, pv) in patch {
            switch pv {
            case .null:
                out.removeValue(forKey: k)
            case .object(let pMap):
                if case .object(let bMap)? = out[k] {
                    out[k] = .object(applyMergePatch(base: bMap, patch: pMap))
                } else {
                    out[k] = .object(applyMergePatch(base: [:], patch: pMap))
                }
            default:
                out[k] = pv
            }
        }
        return out
    }
}
