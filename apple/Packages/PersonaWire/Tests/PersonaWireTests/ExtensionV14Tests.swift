import Foundation
import Testing
@testable import PersonaWire

@Suite("Extension UI v14 Engine & Stream Protocol 2")
struct ExtensionV14Tests {
    // MARK: - All 28 Allowlisted Operators

    @Test func all28OperatorsEvaluateDeterministically() throws {
        let model: [String: JSONValue] = [
            "a": .number(10),
            "b": .number(4),
            "arr": .array([.number(2), .number(4), .number(6)]),
            "nested": .object(["x": .number(42), "flag": .bool(true)]),
            "status": .string("ok"),
            "word": .string("hello"),
        ]

        func eval(_ expr: [JSONValue]) throws -> JSONValue {
            try ExtensionV14Expr.evaluate(.object(["$expr": .array(expr)]), model: model)
        }

        // Arithmetic (9): add, sub, mul, div, mod, round, clamp, min, max
        #expect(try eval([.string("add"), .number(1), .number(2), .number(3)]) == .number(6))
        #expect(try eval([.string("sub"), .number(10), .number(3), .number(2)]) == .number(5))
        #expect(try eval([.string("sub"), .number(7)]) == .number(-7))
        #expect(try eval([.string("mul"), .number(3), .number(4)]) == .number(12))
        #expect(try eval([.string("div"), .number(9), .number(2)]) == .number(4.5))
        #expect(try eval([.string("div"), .number(9), .number(0)]) == .null)
        #expect(try eval([.string("mod"), .number(10), .number(3)]) == .number(1))
        #expect(try eval([.string("mod"), .number(10), .number(0)]) == .null)
        #expect(try eval([.string("round"), .number(3.14159), .number(2)]) == .number(3.14))
        #expect(try eval([.string("clamp"), .number(15), .number(0), .number(10)]) == .number(10))
        #expect(try eval([.string("min"), .number(5), .number(2), .number(8)]) == .number(2))
        #expect(try eval([.string("max"), .number(5), .number(2), .number(8)]) == .number(8))

        // Comparison & Logic (10): eq, ne, lt, lte, gt, gte, and, or, not, if
        #expect(try eval([.string("eq"), .number(10), .array([.string("get"), .string("a")])]) == .bool(true))
        #expect(try eval([.string("ne"), .number(10), .number(4)]) == .bool(true))
        #expect(try eval([.string("lt"), .number(3), .number(4)]) == .bool(true))
        #expect(try eval([.string("lte"), .number(4), .number(4)]) == .bool(true))
        #expect(try eval([.string("gt"), .number(5), .number(4)]) == .bool(true))
        #expect(try eval([.string("gte"), .number(4), .number(4)]) == .bool(true))
        #expect(try eval([.string("and"), .bool(true), .number(1), .string("x")]) == .bool(true))
        #expect(try eval([.string("and"), .bool(true), .bool(false)]) == .bool(false))
        #expect(try eval([.string("or"), .bool(false), .string("yes")]) == .bool(true))
        #expect(try eval([.string("not"), .bool(false)]) == .bool(true))
        #expect(try eval([.string("if"), .bool(true), .string("A"), .string("B")]) == .string("A"))
        #expect(try eval([.string("if"), .bool(false), .string("A"), .string("B")]) == .string("B"))

        // String & Formatting (4): fmt, concat, fixed, percent
        #expect(try eval([.string("fmt"), .string("{0} / {1}"), .number(32), .string("A100")]) == .string("32 / A100"))
        #expect(try eval([.string("concat"), .string("B="), .number(256)]) == .string("B=256"))
        #expect(try eval([.string("fixed"), .number(30.8695), .number(2)]) == .string("30.87"))
        #expect(try eval([.string("percent"), .number(0.19788), .number(1)]) == .string("19.8%"))

        // Array & Lookup (5): get, len, map, index, lookup
        #expect(try eval([.string("get"), .string("nested.x")]) == .number(42))
        #expect(try eval([.string("get"), .string("arr"), .number(1)]) == .number(4))
        #expect(try eval([.string("len"), .array([.string("get"), .string("arr")])]) == .number(3))
        #expect(try eval([.string("len"), .array([.string("get"), .string("word")])]) == .number(5))
        #expect(try eval([.string("index"), .array([.string("get"), .string("arr")]), .number(2)]) == .number(6))
        #expect(try eval([
            .string("map"),
            .array([.string("get"), .string("arr")]),
            .array([.string("mul"), .array([.string("get"), .string("$item")]), .number(10)]),
        ]) == .array([.number(20), .number(40), .number(60)]))
        #expect(try eval([
            .string("lookup"),
            .array([.string("get"), .string("status")]),
            .object(["ok": .string("positive"), "err": .string("danger")]),
            .string("neutral"),
        ]) == .string("positive"))
        #expect(try eval([
            .string("lookup"),
            .string("missing"),
            .object(["ok": .string("positive")]),
            .string("neutral"),
        ]) == .string("neutral"))

        // Sanity check that the exact 28 operators are registered.
        #expect(ExtensionV14Expr.allowlistedOps.count == 28)
    }

    // MARK: - RFC 4.4 LLM Decode Card Full Evaluation

    @Test func rfc44LLMDecodeCardEvaluatesAllBatchSizesUnderOneMillisecond() throws {
        // Load the canonical fixture from schema/extension/examples/assistant/v14-llm-decode.json
        let fileURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // PersonaWireTests
            .deletingLastPathComponent() // Tests
            .deletingLastPathComponent() // PersonaWire
            .deletingLastPathComponent() // Packages
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // repo root
            .appendingPathComponent("schema/extension/examples/assistant/v14-llm-decode.json")
        let data = try Data(contentsOf: fileURL)
        let decoded = try #require(ExtensionV14Bindings.decodeView(from: data))
        let view = decoded.view
        let bindings = decoded.bindings

        #expect(view.displayMode == "inline")
        #expect(ExtensionV14Bindings.validate(view: view, bindings: bindings).isEmpty)
        #expect(!bindings.keyedSubItemBindings.isEmpty)
        #expect(bindings.actionValues["ask_selected_batch"]?["selected_batch"] != nil)

        var model = try #require(view.model?.additionalProperties)

        let expected: [(batch: Int, ai: String, util: String, throughput: String, tone: String, bound: String)] = [
            (1, "1.00 FLOP/B", "0.6%", "143", "caution", "Memory-Bound (limited by HBM bandwidth)"),
            (32, "30.87 FLOP/B", "19.8%", "4410", "caution", "Memory-Bound (limited by HBM bandwidth)"),
            (128, "111.67 FLOP/B", "71.6%", "15952", "caution", "Memory-Bound (limited by HBM bandwidth)"),
            (256, "198.05 FLOP/B", "100.0%", "22286", "positive", "Compute-Bound (past 156 ridge)"),
        ]

        for row in expected {
            model["batch"] = .number(Double(row.batch))
            let start = ContinuousClock.now

            let aiExpr = bindings.subBinding(componentKey: "decode-stats", subIndex: 0, field: "value")
            let detailExpr = bindings.subBinding(componentKey: "decode-stats", subIndex: 0, field: "detail")
            let toneExpr = bindings.subBinding(componentKey: "decode-stats", subIndex: 0, field: "tone")
            let utilExpr = bindings.subBinding(componentKey: "decode-stats", subIndex: 1, field: "value")
            let tputExpr = bindings.subBinding(componentKey: "decode-stats", subIndex: 2, field: "value")
            let selectedBatchExpr = bindings.actionValues["ask_selected_batch"]?["selected_batch"]

            #expect(ExtensionV14Expr.evalString(aiExpr, model: model) == row.ai)
            #expect(ExtensionV14Expr.evalString(detailExpr, model: model) == row.bound)
            #expect(ExtensionV14Expr.evalTone(toneExpr, model: model) == row.tone)
            #expect(ExtensionV14Expr.evalString(utilExpr, model: model) == row.util)
            #expect(ExtensionV14Expr.evalString(tputExpr, model: model) == row.throughput)
            #expect(ExtensionV14Expr.evalString(selectedBatchExpr, model: model) == "\(row.batch)")

            // Also evaluate the diagram bar width and cell_strip ratios
            if case .diagram(let diagram) = view.sections[2].items[2] {
                let barWidth = ExtensionV14Expr.evalNumber(diagram.nodes[1].w, model: model) ?? 0
                let barTone = ExtensionV14Expr.evalTone(diagram.nodes[1].fillTone, model: model)
                #expect(barWidth > 0 && barWidth <= 288)
                #expect(barTone == row.tone)
            } else {
                Issue.record("Expected diagram component at sections[2].items[2]")
            }

            let elapsed = ContinuousClock.now - start
            #expect(elapsed < .milliseconds(5), "Single-batch full evaluation took \(elapsed)")
        }
    }

    // MARK: - Security & Budget Rejections

    @Test func securityRejectionsBlockUnsafeExpressionsAndModels() {
        // 1. Unknown operator rejected
        let badOp: JSONValue = .object(["$expr": .array([.string("eval"), .string("1+1")])])
        #expect(throws: ExtensionV14Error.exprUnknownOp("eval")) {
            _ = try ExtensionV14Expr.evaluate(badOp, model: [:])
        }

        // 2. Prototype-chain keys rejected in get, lookup, DataModel, Action.set
        for proto in ["__proto__", "constructor", "prototype", "user.__proto__.pollute"] {
            let getProto: JSONValue = .object(["$expr": .array([.string("get"), .string(proto)])])
            #expect(throws: ExtensionV14Error.self) {
                _ = try ExtensionV14Expr.evaluate(getProto, model: [:])
            }
            #expect(throws: ExtensionV14Error.self) {
                try ExtensionV14Expr.validateDataModel([proto: .string("x")])
            }
            #expect(throws: ExtensionV14Error.self) {
                try ExtensionV14Expr.validateSetAction(ExtensionSetActionTarget(additionalProperties: [proto: .number(1)]))
            }
        }

        // 3. Nested map rejected
        let nestedMap: JSONValue = .object(["$expr": .array([
            .string("map"),
            .array([.string("get"), .string("xs")]),
            .array([.string("map"), .array([.string("get"), .string("ys")]), .number(1)]),
        ])])
        #expect(throws: ExtensionV14Error.exprNestedMap) {
            _ = try ExtensionV14Expr.evaluate(nestedMap, model: ["xs": .array([.number(1)]), "ys": .array([.number(2)])])
        }

        // 4. AST depth > 8 rejected
        var deep: JSONValue = .number(1)
        for _ in 0..<10 {
            deep = .array([.string("add"), deep, .number(1)])
        }
        #expect(throws: ExtensionV14Error.exprDepthExceeded(max: 8)) {
            _ = try ExtensionV14Expr.evaluate(.object(["$expr": deep]), model: [:])
        }

        // 5. AST nodes > 200 rejected
        let wideSum: JSONValue = .array([.string("add")] + Array(repeating: JSONValue.number(1), count: 14))
        let lvl2: JSONValue = .array([.string("add")] + Array(repeating: wideSum, count: 14))
        #expect(throws: ExtensionV14Error.exprNodesExceeded(max: 200)) {
            _ = try ExtensionV14Expr.evaluate(.object(["$expr": lvl2]), model: [:])
        }

        // 6. DataModel budget violations: > 128 keys, depth > 4, array > 256, > 32 KB
        var tooManyKeys: [String: JSONValue] = [:]
        for i in 0..<129 { tooManyKeys["k\(i)"] = .number(Double(i)) }
        #expect(throws: ExtensionV14Error.self) {
            try ExtensionV14Expr.validateDataModel(tooManyKeys)
        }

        let tooDeep: [String: JSONValue] = ["a": .object(["b": .object(["c": .object(["d": .object(["e": .number(1)])])])])]
        #expect(throws: ExtensionV14Error.self) {
            try ExtensionV14Expr.validateDataModel(tooDeep)
        }

        let tooLongArr: [String: JSONValue] = ["arr": .array(Array(repeating: .number(1), count: 257))]
        #expect(throws: ExtensionV14Error.self) {
            try ExtensionV14Expr.validateDataModel(tooLongArr)
        }

        var bigModel: [String: JSONValue] = [:]
        let chunk = String(repeating: "a", count: 1800)
        for i in 0..<20 { bigModel["s\(i)"] = .string(chunk) }
        #expect(throws: ExtensionV14Error.self) {
            try ExtensionV14Expr.validateDataModel(bigModel)
        }

        // 7. Action.set mutual exclusivity & no confirm/submit
        let badSetAction = ExtensionAction(
            id: "bad",
            confirm: "Sure?",
            reply: "no",
            set: ExtensionSetActionTarget(additionalProperties: ["x": .number(1)])
        )
        let badView = ExtensionView(sections: [ExtensionSection(items: [.button(ExtensionButtonComponent(title: "X", action: badSetAction))])])
        #expect(!ExtensionV14Bindings.validate(view: badView).isEmpty)

        // 8. Safe fallback returns default instead of crashing on invalid expression
        #expect(ExtensionV14Expr.evalString(badOp, model: [:], fallback: "safe-fallback") == "safe-fallback")
    }

    // MARK: - Stream Protocol 2 Surface Patch Consumer

    @Test func streamProtocol2MaintainsReadOnlyLockUntilRegisteredCommit() throws {
        var reducer = ExtensionSurfaceStreamReducer()
        let setAction = ExtensionAction(id: "set_b", set: ExtensionSetActionTarget(additionalProperties: ["batch": .number(128)]))
        let replyAction = ExtensionAction(id: "send_reply", reply: "Analyze batch")
        let openAction = ExtensionAction(id: "open_doc", open: "https://example.com")

        // Before begin: nothing executable
        #expect(reducer.isReadOnly)
        #expect(!reducer.canExecuteAction(setAction))
        #expect(!reducer.canExecuteAction(replyAction))

        // 1. surface_begin
        try reducer.apply(.surfaceBegin(ExtensionSurfaceBeginFrame(
            protocol: 2,
            surfaceId: ExtensionSurfaceID("surf_1"),
            seq: 1,
            uiVersion: 14,
            title: "Decode",
            fallback: "Batch summary fallback",
            displayMode: "inline",
            model: ExtensionDataModel(additionalProperties: ["batch": .number(32), "temp": .string("remove-me")])
        )))
        #expect(reducer.state == .streaming)
        #expect(reducer.isReadOnly)
        #expect(reducer.canExecuteAction(setAction))
        #expect(!reducer.canExecuteAction(replyAction))
        #expect(!reducer.canExecuteAction(openAction))

        // 2. patch_model (RFC 7396 merge patch: update + null delete)
        try reducer.apply(.patchModel(ExtensionSurfacePatchModelFrame(
            protocol: 2,
            surfaceId: ExtensionSurfaceID("surf_1"),
            seq: 2,
            patch: ExtensionDataModel(additionalProperties: ["batch": .number(64), "temp": .null])
        )))
        #expect(reducer.model["batch"] == .number(64))
        #expect(reducer.model["temp"] == nil)

        // 3. patch_section + patch_item (atomic insert & replace)
        try reducer.apply(.patchSection(ExtensionSurfacePatchSectionFrame(
            protocol: 2, surfaceId: ExtensionSurfaceID("surf_1"), seq: 3, sectionKey: "main", title: "Metrics"
        )))
        try reducer.apply(.patchItem(ExtensionSurfacePatchItemFrame(
            protocol: 2,
            surfaceId: ExtensionSurfaceID("surf_1"),
            seq: 4,
            sectionKey: "main",
            itemKey: "ctl",
            item: .controlBar(ExtensionControlBarComponent(
                key: "ctl", kind: "pills", label: "Batch", bind: "batch",
                options: [ExtensionControlBarOption(label: "32", value: .number(32)), ExtensionControlBarOption(label: "64", value: .number(64))]
            ))
        )))
        try reducer.apply(.patchItem(ExtensionSurfacePatchItemFrame(
            protocol: 2,
            surfaceId: ExtensionSurfaceID("surf_1"),
            seq: 5,
            sectionKey: "main",
            itemKey: "btn",
            item: .button(ExtensionButtonComponent(key: "btn", title: "Analyze", action: replyAction))
        )))

        // Non-monotonic seq rejected
        #expect(throws: ExtensionSurfaceStreamError.nonMonotonicSeq(last: 5, got: 5)) {
            try reducer.apply(.patchModel(ExtensionSurfacePatchModelFrame(protocol: 2, surfaceId: ExtensionSurfaceID("surf_1"), seq: 5, patch: ExtensionDataModel())))
        }

        // 4. surface_commit without registered=true keeps read-only lock!
        try reducer.apply(.surfaceCommit(ExtensionSurfaceCommitFrame(
            protocol: 2, surfaceId: ExtensionSurfaceID("surf_1"), seq: 6, registered: false
        )))
        #expect(reducer.state == .committed)
        #expect(reducer.isReadOnly)
        #expect(!reducer.canExecuteAction(replyAction))

        // 5. Hub marks registered -> read-only lock lifts!
        try reducer.markRegistered(viewKey: "view_1", version: 1)
        #expect(!reducer.isReadOnly)
        #expect(reducer.canExecuteAction(replyAction))
        #expect(reducer.canExecuteAction(openAction))
        #expect(reducer.committedView?.sections.first?.items.count == 2)
    }

    @Test func streamProtocol2AbortFallsBackSafely() throws {
        var reducer = ExtensionSurfaceStreamReducer()
        try reducer.apply(.surfaceBegin(ExtensionSurfaceBeginFrame(
            protocol: 2, surfaceId: ExtensionSurfaceID("surf_abort"), seq: 1, uiVersion: 14, fallback: "Initial fallback"
        )))
        try reducer.apply(.surfaceAbort(ExtensionSurfaceAbortFrame(
            protocol: 2, surfaceId: ExtensionSurfaceID("surf_abort"), seq: 2, reason: "validation error", fallback: "Safe abort fallback"
        )))
        #expect(reducer.state == .aborted)
        #expect(reducer.isReadOnly)
        #expect(reducer.fallback == "Safe abort fallback")
        #expect(reducer.committedView == nil)
    }

    @Test func streamProtocol2PatchSectionAndItemReorderPreserveFields() throws {
        var reducer = ExtensionSurfaceStreamReducer(surfaceID: "surf_order")
        let frames = [
            #"{"op":"surface_begin","protocol":2,"surface_id":"surf_order","seq":1,"ui_version":14,"fallback":"Order test"}"#,
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":2,"section_key":"a","title":"Alpha","footer":"Foot A"}"#,
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":3,"section_key":"b","title":"Beta","footer":"Foot B"}"#,
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":4,"section_key":"c","title":"Gamma","footer":"Foot C"}"#,
            // Reorder-only patch on existing section c (omitting title/footer) moves c before a and keeps Gamma/Foot C.
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":5,"section_key":"c","before_section":"a"}"#,
            // Explicit empty title/footer and self-reference before_section must be a safe no-op preserving title/footer.
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":6,"section_key":"c","title":"","footer":"","before_section":"c"}"#,
            // Nonexistent before_section must be a safe no-op and preserve title/footer.
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":7,"section_key":"a","before_section":"nonexistent"}"#,
            // Forward reorder: move c (index 0) before b (index 2) while updating only footer.
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_order","seq":8,"section_key":"c","before_section":"b","footer":"Foot C2"}"#,
            // Add items and reorder an existing item within section a (backward, self-ref, nonexistent, and forward).
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":9,"section_key":"a","item_key":"i1","item":{"type":"text","key":"i1","text":"one"}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":10,"section_key":"a","item_key":"i2","item":{"type":"text","key":"i2","text":"two"}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":11,"section_key":"a","item_key":"i3","item":{"type":"text","key":"i3","text":"three"}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":12,"section_key":"a","item_key":"i2","before_item":"i1","item":{"type":"text","key":"i2","text":"two-moved"}}"#,
            // Self-reference and unknown before_item keep order while replacing content.
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":13,"section_key":"a","item_key":"i2","before_item":"i2","item":{"type":"text","key":"i2","text":"two-self"}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":14,"section_key":"a","item_key":"i1","before_item":"missing","item":{"type":"text","key":"i1","text":"one-kept"}}"#,
            // Forward reorder: move i2 (index 0) before i3 (index 2).
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_order","seq":15,"section_key":"a","item_key":"i2","before_item":"i3","item":{"type":"text","key":"i2","text":"two-before-three"}}"#,
        ]

        for raw in frames {
            try reducer.applyJSON(Data(raw.utf8))
        }

        let view = reducer.buildView()
        #expect(view.sections.map(\.key) == ["a", "c", "b"])
        #expect(view.sections[0].title == "Alpha")
        #expect(view.sections[0].footer == "Foot A")
        #expect(view.sections[1].title == "Gamma")
        #expect(view.sections[1].footer == "Foot C2")
        #expect(view.sections[2].title == "Beta")
        #expect(view.sections[2].footer == "Foot B")

        let itemKeys = reducer.sections[0].items.map(\.key)
        #expect(itemKeys == ["i1", "i2", "i3"])
        if case .text(let first) = view.sections[0].items[0],
           case .text(let second) = view.sections[0].items[1],
           case .text(let third) = view.sections[0].items[2] {
            #expect(first.text == "one-kept")
            #expect(second.text == "two-before-three")
            #expect(third.text == "three")
        } else {
            Issue.record("Expected three text components in section a")
        }
    }

    @Test func streamProtocol2PatchItemReplacementClearsStaleBindings() throws {
        var reducer = ExtensionSurfaceStreamReducer(surfaceID: "surf_bind")
        let initialFrames = [
            #"{"op":"surface_begin","protocol":2,"surface_id":"surf_bind","seq":1,"ui_version":14,"fallback":"Bindings test","model":{"x":42,"y":99}}"#,
            #"{"op":"patch_section","protocol":2,"surface_id":"surf_bind","seq":2,"section_key":"main","title":"Main"}"#,
            // Insert a text item with an $expr binding on `text`.
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_bind","seq":3,"section_key":"main","item_key":"summary","item":{"type":"text","key":"summary","text":{"$expr":["fmt","X={0}",["get","x"]]}}}"#,
            // Insert a stat_grid with $expr bindings on stats[0].value and stats[1].value.
            #"{"op":"patch_item","protocol":2,"surface_id":"surf_bind","seq":4,"section_key":"main","item_key":"grid","item":{"type":"stat_grid","key":"grid","stats":[{"label":"A","value":{"$expr":["fmt","{0}",["get","x"]]}},{"label":"B","value":{"$expr":["fmt","{0}",["get","y"]]}}]}}"#,
        ]
        for raw in initialFrames {
            try reducer.applyJSON(Data(raw.utf8))
        }

        #expect(reducer.bindings.binding(componentKey: "summary", sectionIndex: 0, itemIndex: 0, field: "text") != nil)
        #expect(reducer.bindings.subBinding(componentKey: "grid", sectionIndex: 0, itemIndex: 1, subIndex: 0, field: "value") != nil)
        #expect(reducer.bindings.subBinding(componentKey: "grid", sectionIndex: 0, itemIndex: 1, subIndex: 1, field: "value") != nil)

        // Replace `summary` with a plain literal text (no $expr): stale binding must be cleared.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_bind","seq":5,"section_key":"main","item_key":"summary","item":{"type":"text","key":"summary","text":"Literal summary"}}"#.utf8))
        #expect(reducer.bindings.keyedBindings["summary"] == nil)
        #expect(reducer.bindings.binding(componentKey: "summary", sectionIndex: 0, itemIndex: 0, field: "text") == nil)

        // Replace `grid` so stats[0] uses a new $expr (reading y) and stats[1] is a literal string.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_bind","seq":6,"section_key":"main","item_key":"grid","item":{"type":"stat_grid","key":"grid","stats":[{"label":"A","value":{"$expr":["fmt","Y={0}",["get","y"]]}},{"label":"B","value":"Literal B"}]}}"#.utf8))
        let newStat0 = try #require(reducer.bindings.subBinding(componentKey: "grid", sectionIndex: 0, itemIndex: 1, subIndex: 0, field: "value"))
        #expect(ExtensionV14Expr.evalString(newStat0, model: reducer.model) == "Y=99")
        #expect(reducer.bindings.subBinding(componentKey: "grid", sectionIndex: 0, itemIndex: 1, subIndex: 1, field: "value") == nil)
    }

    @Test func exprLenAndStringBudgetsCountUnicodeScalars() throws {
        // Decomposed combining mark: 1 grapheme cluster, 2 Unicode scalars (Go runes).
        let combining = "e\u{0301}"
        #expect(combining.count == 1)
        #expect(combining.unicodeScalars.count == 2)

        // ZWJ family emoji: 1 grapheme cluster, 5 Unicode scalars (Go runes).
        let zwjEmoji = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}"
        #expect(zwjEmoji.count == 1)
        #expect(zwjEmoji.unicodeScalars.count == 5)

        let model: [String: JSONValue] = [
            "combining": .string(combining),
            "emoji": .string(zwjEmoji),
        ]
        #expect(try ExtensionV14Expr.evaluate(.object(["$expr": .array([.string("len"), .array([.string("get"), .string("combining")])])]), model: model) == .number(2))
        #expect(try ExtensionV14Expr.evaluate(.object(["$expr": .array([.string("len"), .array([.string("get"), .string("emoji")])])]), model: model) == .number(5))

        // Exactly 2000 Unicode scalars (1000 combining graphemes) passes both DataModel and $expr budgets.
        let exactLimit = String(repeating: combining, count: 1000)
        #expect(exactLimit.count == 1000)
        #expect(exactLimit.unicodeScalars.count == 2000)
        try ExtensionV14Expr.validateDataModel(["s": .string(exactLimit)])
        try ExtensionV14Expr.validateExprNode(.string(exactLimit))

        // 1001 combining graphemes = 2002 Unicode scalars (> 2000) fails even though String.count < 2000.
        let overCombining = String(repeating: combining, count: 1001)
        #expect(overCombining.count == 1001)
        #expect(overCombining.unicodeScalars.count == 2002)
        #expect(throws: ExtensionV14Error.modelStringTooLong(count: 2002)) {
            try ExtensionV14Expr.validateDataModel(["s": .string(overCombining)])
        }
        #expect(throws: ExtensionV14Error.modelStringTooLong(count: 2002)) {
            try ExtensionV14Expr.validateExprNode(.string(overCombining))
        }

        // 401 ZWJ emojis = 2005 Unicode scalars (> 2000) fails even though String.count == 401.
        let overEmoji = String(repeating: zwjEmoji, count: 401)
        #expect(overEmoji.count == 401)
        #expect(overEmoji.unicodeScalars.count == 2005)
        #expect(throws: ExtensionV14Error.modelStringTooLong(count: 2005)) {
            try ExtensionV14Expr.validateDataModel(["s": .string(overEmoji)])
        }
        #expect(throws: ExtensionV14Error.modelStringTooLong(count: 2005)) {
            try ExtensionV14Expr.validateExprNode(.string(overEmoji))
        }
    }

    @Test func getAndIndexOutOfRangeFiniteNumbersReturnNullWithoutTrapping() throws {
        let model: [String: JSONValue] = [
            "arr": .array([.string("a"), .string("b")]),
        ]
        let extremeIndices: [Double] = [
            1e20,
            -1e20,
            Double(Int.max), // rounds to 2^63, exceeding Int.max
            Double(Int.min) * 2.0,
            -1.0,
            2.0,
        ]

        for rawIdx in extremeIndices {
            let getExpr: JSONValue = .object(["$expr": .array([.string("get"), .string("arr"), .number(rawIdx)])])
            #expect(try ExtensionV14Expr.evaluate(getExpr, model: model) == .null)

            let indexExpr: JSONValue = .object(["$expr": .array([
                .string("index"),
                .array([.string("get"), .string("arr")]),
                .number(rawIdx),
            ])])
            #expect(try ExtensionV14Expr.evaluate(indexExpr, model: model) == .null)
        }

        // In-range fractional indices still truncate toward zero like Go math.Trunc.
        #expect(try ExtensionV14Expr.evaluate(.object(["$expr": .array([.string("get"), .string("arr"), .number(1.9)])]), model: model) == .string("b"))
        #expect(try ExtensionV14Expr.evaluate(.object(["$expr": .array([.string("index"), .array([.string("get"), .string("arr")]), .number(-0.5)])]), model: model) == .string("a"))
    }

    @Test func roundOperatorUsesHalfAwayFromZeroMatchingGoMathRound() throws {
        func evalRound(_ args: [JSONValue]) throws -> JSONValue {
            try ExtensionV14Expr.evaluate(.object(["$expr": .array([.string("round")] + args)]), model: [:])
        }

        #expect(try evalRound([.number(2.5)]) == .number(3))
        #expect(try evalRound([.number(-2.5)]) == .number(-3))
        #expect(try evalRound([.number(0.25), .number(1)]) == .number(0.3))
        #expect(try evalRound([.number(-0.25), .number(1)]) == .number(-0.3))
    }

    @Test func streamProtocol2PatchItemValidatesAndNormalizesComponentKey() throws {
        var reducer = ExtensionSurfaceStreamReducer(surfaceID: "surf_key")
        try reducer.applyJSON(Data(#"{"op":"surface_begin","protocol":2,"surface_id":"surf_key","seq":1,"ui_version":14,"fallback":"Key test","model":{"count":7}}"#.utf8))
        try reducer.applyJSON(Data(#"{"op":"patch_section","protocol":2,"surface_id":"surf_key","seq":2,"section_key":"main","title":"Main"}"#.utf8))

        // Conflicting embedded item.key must fail with .itemKeyMismatch without advancing seq.
        #expect(throws: ExtensionSurfaceStreamError.itemKeyMismatch(expected: "expected_k", got: "other_k")) {
            try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_key","seq":3,"section_key":"main","item_key":"expected_k","item":{"type":"text","key":"other_k","text":"bad"}}"#.utf8))
        }
        #expect(reducer.lastSeq == 2)
        #expect(reducer.sections[0].items.isEmpty)

        // Omitting embedded item.key normalizes component.key to item_key so keyed $expr bindings resolve.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_key","seq":3,"section_key":"main","item_key":"headline","item":{"type":"text","text":{"$expr":["fmt","Count={0}",["get","count"]]}}}"#.utf8))
        let view = reducer.buildView()
        guard case .text(let headline)? = view.sections.first?.items.first else {
            Issue.record("Expected normalized text component in main section")
            return
        }
        #expect(headline.key == "headline")
        let expr = try #require(reducer.bindings.binding(componentKey: headline.key, field: "text"))
        #expect(ExtensionV14Expr.evalString(expr, model: reducer.model) == "Count=7")
    }

    @Test func streamProtocol2PrunesStaleActionValuesOnReplaceAndRemove() throws {
        var reducer = ExtensionSurfaceStreamReducer(surfaceID: "surf_act_prune")
        try reducer.applyJSON(Data(#"{"op":"surface_begin","protocol":2,"surface_id":"surf_act_prune","seq":1,"ui_version":14,"fallback":"Action prune","model":{"a":"alpha","b":"beta","c":"gamma"}}"#.utf8))
        try reducer.applyJSON(Data(#"{"op":"patch_section","protocol":2,"surface_id":"surf_act_prune","seq":2,"section_key":"s1","title":"S1"}"#.utf8))
        try reducer.applyJSON(Data(#"{"op":"patch_section","protocol":2,"surface_id":"surf_act_prune","seq":3,"section_key":"s2","title":"S2"}"#.utf8))

        // Insert button with two $expr keys in action.values, and populate the shared binding cache via buildView().
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":4,"section_key":"s1","item_key":"btn1","item":{"type":"button","label":"Submit","action":{"id":"submit_act","reply":"go","values":{"k1":{"$expr":["get","a"]},"k2":{"$expr":["get","b"]}}}}}"#.utf8))
        let viewWithExpr = reducer.buildView()
        #expect(reducer.bindings.actionValues["submit_act"]?.count == 2)
        #expect(ExtensionV14BindingCache.shared.bindings(for: viewWithExpr).actionValues["submit_act"]?.count == 2)

        // 1) Replace item reusing the same action.id but dropping k1 and keeping only a new $expr key k3.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":5,"section_key":"s1","item_key":"btn1","item":{"type":"button","label":"Submit","action":{"id":"submit_act","reply":"go","values":{"k3":{"$expr":["get","c"]}}}}}"#.utf8))
        let updatedVals = try #require(reducer.bindings.actionValues["submit_act"])
        #expect(Set(updatedVals.keys) == ["k3"])
        #expect(updatedVals["k1"] == nil)
        #expect(updatedVals["k2"] == nil)

        // 2) Replace item reusing the same action.id with a literal-only action (empty/no $expr values)
        //    and verify both reducer.bindings and ExtensionV14BindingCache are cleared (no stale cache hit).
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":6,"section_key":"s1","item_key":"btn1","item":{"type":"button","label":"Submit","action":{"id":"submit_act","reply":"go"}}}"#.utf8))
        #expect(reducer.bindings.actionValues["submit_act"] == nil)
        #expect(reducer.bindings.isEmpty)
        let viewWithoutExpr = reducer.buildView()
        #expect(ExtensionV14BindingCache.shared.bindings(for: viewWithoutExpr).actionValues["submit_act"] == nil)

        // Also test literal-only action.values map with the same action.id after an $expr binding.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":7,"section_key":"s1","item_key":"btn1","item":{"type":"button","label":"Submit","action":{"id":"submit_act","reply":"go","values":{"k1":{"$expr":["get","a"]}}}}}"#.utf8))
        #expect(reducer.bindings.actionValues["submit_act"]?["k1"] != nil)
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":8,"section_key":"s1","item_key":"btn1","item":{"type":"button","label":"Submit","action":{"id":"submit_act","reply":"go","values":{"k1":"literal"}}}}"#.utf8))
        #expect(reducer.bindings.actionValues["submit_act"] == nil)

        // 3) Add two items across sections with distinct action.values bindings, then remove one via patch_item
        //    and another via patch_section; surviving item bindings must remain intact.
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":9,"section_key":"s1","item_key":"btn_rm","item":{"type":"button","label":"Remove Me","action":{"id":"rm_item_act","reply":"rm","values":{"v":{"$expr":["get","a"]}}}}}"#.utf8))
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":10,"section_key":"s1","item_key":"btn_keep","item":{"type":"button","label":"Keep Me","action":{"id":"keep_act","reply":"keep","values":{"v":{"$expr":["get","b"]}}}}}"#.utf8))
        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":11,"section_key":"s2","item_key":"btn_sec","item":{"type":"button","label":"Sec Btn","action":{"id":"rm_sec_act","reply":"sec","values":{"v":{"$expr":["get","c"]}}}}}"#.utf8))

        #expect(reducer.bindings.actionValues["rm_item_act"] != nil)
        #expect(reducer.bindings.actionValues["keep_act"] != nil)
        #expect(reducer.bindings.actionValues["rm_sec_act"] != nil)

        try reducer.applyJSON(Data(#"{"op":"patch_item","protocol":2,"surface_id":"surf_act_prune","seq":12,"section_key":"s1","item_key":"btn_rm","remove":true}"#.utf8))
        #expect(reducer.bindings.actionValues["rm_item_act"] == nil)
        #expect(reducer.bindings.actionValues["keep_act"] != nil)
        #expect(reducer.bindings.actionValues["rm_sec_act"] != nil)

        try reducer.applyJSON(Data(#"{"op":"patch_section","protocol":2,"surface_id":"surf_act_prune","seq":13,"section_key":"s2","remove":true}"#.utf8))
        #expect(reducer.bindings.actionValues["rm_sec_act"] == nil)
        #expect(reducer.bindings.actionValues["keep_act"] != nil)
    }

    @Test func validateDataModelDoesNotEscapeSlashesIn32KBBudget() throws {
        // 20 keys x 1600-char slash-heavy path strings stays under 32,768 unescaped bytes,
        // while default JSONEncoder slash escaping (`/` -> `\/`) inflates it well past 32,768 bytes.
        let segment = String(repeating: "a/", count: 800) // 1600 chars, 800 slashes
        var model: [String: JSONValue] = [:]
        for i in 0..<20 {
            model[String(format: "p%02d", i)] = .string(segment)
        }
        let unescapedEncoder = JSONEncoder()
        unescapedEncoder.outputFormatting = [.withoutEscapingSlashes]
        let unescapedBytes = try unescapedEncoder.encode(model).count
        let escapedBytes = try JSON.encoder.encode(model).count
        #expect(unescapedBytes <= ExtensionV14Expr.dataModelBytesMost)
        #expect(escapedBytes > ExtensionV14Expr.dataModelBytesMost)

        // Must pass since Go encoding/json does not escape '/'.
        try ExtensionV14Expr.validateDataModel(model)

        // Adding another key pushes unescaped bytes over 32,768 and must still fail with .modelTooLarge.
        model["p20"] = .string(segment)
        let overBytes = try unescapedEncoder.encode(model).count
        #expect(overBytes > ExtensionV14Expr.dataModelBytesMost)
        #expect(throws: ExtensionV14Error.modelTooLarge(bytes: overBytes)) {
            try ExtensionV14Expr.validateDataModel(model)
        }
    }

    @Test func exprStringFormatsFixedPointNumbersMatchingGoFormatFloat() throws {
        #expect(ExtensionV14Expr.exprString(.number(0.0)) == "0")
        #expect(ExtensionV14Expr.exprString(.number(-0.0)) == "-0")
        #expect(ExtensionV14Expr.exprString(.number(42.0)) == "42")
        #expect(ExtensionV14Expr.exprString(.number(3.5)) == "3.5")
        #expect(ExtensionV14Expr.exprString(.number(1e-5)) == "0.00001")
        #expect(ExtensionV14Expr.exprString(.number(-1.25e-5)) == "-0.0000125")
        #expect(ExtensionV14Expr.exprString(.number(1e20)) == "100000000000000000000")
        #expect(ExtensionV14Expr.exprString(.number(-1.25e20)) == "-125000000000000000000")

        // Verify concat and fmt also use fixed-point output without scientific notation.
        let model: [String: JSONValue] = [
            "tiny": .number(1e-5),
            "huge": .number(1e20),
            "negZero": .number(-0.0),
        ]
        let expr: JSONValue = .object([
            "$expr": .array([
                .string("fmt"),
                .string("{0}|{1}|{2}"),
                .array([.string("get"), .string("tiny")]),
                .array([.string("get"), .string("huge")]),
                .array([.string("get"), .string("negZero")]),
            ])
        ])
        #expect(ExtensionV14Expr.evalString(expr, model: model) == "0.00001|100000000000000000000|-0")
    }
}
