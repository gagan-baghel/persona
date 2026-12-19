import Foundation

/// Validation and evaluation errors for UI v14 `$expr` expressions and bounded `DataModel` values.
public nonisolated enum ExtensionV14Error: Error, Equatable, Sendable, CustomStringConvertible {
    case modelTooLarge(bytes: Int)
    case modelTooManyKeys(count: Int)
    case modelTooDeep(depth: Int)
    case modelArrayTooLong(count: Int)
    case modelStringTooLong(count: Int)
    case modelInvalidKey(String)
    case forbiddenProtoKey(String)
    case nonFiniteNumber
    case exprInvalidShape(String)
    case exprUnknownOp(String)
    case exprDepthExceeded(max: Int)
    case exprNodesExceeded(max: Int)
    case exprArgsExceeded(max: Int)
    case exprNestedMap
    case exprEvalBudgetExceeded
    case exprTimeoutExceeded
    case setActionInvalid(String)

    public var description: String {
        switch self {
        case .modelTooLarge(let bytes): "model exceeds 32 KB (\(bytes) bytes)"
        case .modelTooManyKeys(let count): "model exceeds 128 keys (\(count))"
        case .modelTooDeep(let depth): "model exceeds nesting depth 4 (\(depth))"
        case .modelArrayTooLong(let count): "model array exceeds 256 items (\(count))"
        case .modelStringTooLong(let count): "string exceeds 2000 characters (\(count))"
        case .modelInvalidKey(let k): "invalid model key '\(k)'"
        case .forbiddenProtoKey(let k): "forbidden prototype-chain key '\(k)'"
        case .nonFiniteNumber: "non-finite number is not allowed"
        case .exprInvalidShape(let msg): "invalid $expr: \(msg)"
        case .exprUnknownOp(let op): "operator '\(op)' is not in the allowlist"
        case .exprDepthExceeded(let max): "$expr AST depth exceeds \(max)"
        case .exprNodesExceeded(let max): "$expr AST node count exceeds \(max)"
        case .exprArgsExceeded(let max): "$expr call array length must be 1..\(max)"
        case .exprNestedMap: "nested map is not allowed"
        case .exprEvalBudgetExceeded: "$expr evaluation step budget exceeded"
        case .exprTimeoutExceeded: "$expr evaluation exceeded 1 ms budget"
        case .setActionInvalid(let msg): "invalid Action.set: \(msg)"
        }
    }
}

/// Pure, deterministic, zero-side-effect UI v14 `$expr` validator/evaluator and `DataModel` budget checker.
/// Matches `sdk/go/wire/expr.go` semantics 1-for-1 across all 28 allowlisted pure operators.
public nonisolated enum ExtensionV14Expr {
    public static let dataModelBytesMost = 32_768
    public static let dataModelKeysMost = 128
    public static let dataModelDepthMost = 4
    public static let dataModelArrayMost = 256
    public static let dataModelStringMost = 2_000

    public static let exprDepthMost = 8
    public static let exprNodesMost = 200
    public static let exprArgsMost = 16
    public static let setActionKeysMost = 16
    /// Maximum wall-clock evaluation time per expression call: 1 ms (1,000,000 ns).
    public static let defaultMaxDuration: Duration = .milliseconds(1)

    public static let allowlistedOps: Set<String> = Set(ExtensionExprOp.all)
    public static let forbiddenProtoKeys: Set<String> = ["__proto__", "constructor", "prototype"]

    public static let validTones: Set<String> = ["neutral", "positive", "caution", "danger"]
    public static let validColors: Set<String> = [
        "red", "orange", "amber", "yellow", "green", "teal", "blue", "indigo", "purple", "pink", "gray",
    ]

    /// Reports whether `key` or any dot-separated segment targets a JS prototype-chain property.
    public static func isForbiddenProtoKey(_ key: String) -> Bool {
        if forbiddenProtoKeys.contains(key) { return true }
        if key.contains(".") {
            for seg in key.split(separator: ".", omittingEmptySubsequences: false) {
                if forbiddenProtoKeys.contains(String(seg)) { return true }
            }
        }
        return false
    }

    /// Reports whether a `JSONValue` represents a `{"$expr": [...]}` call node.
    public static func isExprCall(_ value: JSONValue) -> Bool {
        guard case .object(let dict) = value, dict.count == 1, case .array? = dict["$expr"] else { return false }
        return true
    }

    // MARK: - DataModel validation

    private static func makeUnescapedSlashEncoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        return encoder
    }

    /// Validates a UI v14 `DataModel` dictionary against all size, key, depth, array, primitive and prototype-key limits.
    public static func validateDataModel(_ model: [String: JSONValue]) throws(ExtensionV14Error) {
        if let data = try? makeUnescapedSlashEncoder().encode(model), data.count > dataModelBytesMost {
            throw .modelTooLarge(bytes: data.count)
        }
        var totalKeys = 0
        try checkDataModelObject(model, depth: 1, totalKeys: &totalKeys)
    }

    public static func validateDataModel(_ model: ExtensionDataModel?) throws(ExtensionV14Error) {
        guard let model else { return }
        try validateDataModel(model.additionalProperties)
    }

    private static func checkDataModelObject(
        _ obj: [String: JSONValue],
        depth: Int,
        totalKeys: inout Int
    ) throws(ExtensionV14Error) {
        if depth > dataModelDepthMost {
            throw .modelTooDeep(depth: depth)
        }
        for (k, v) in obj {
            if k.isEmpty || k.unicodeScalars.count > 128 {
                throw .modelInvalidKey(k)
            }
            if isForbiddenProtoKey(k) {
                throw .forbiddenProtoKey(k)
            }
            totalKeys += 1
            if totalKeys > dataModelKeysMost {
                throw .modelTooManyKeys(count: totalKeys)
            }
            try checkDataModelValue(v, parentDepth: depth, totalKeys: &totalKeys)
        }
    }

    private static func checkDataModelValue(
        _ v: JSONValue,
        parentDepth: Int,
        totalKeys: inout Int
    ) throws(ExtensionV14Error) {
        switch v {
        case .null, .bool:
            return
        case .string(let s):
            let scalarCount = s.unicodeScalars.count
            if scalarCount > dataModelStringMost {
                throw .modelStringTooLong(count: scalarCount)
            }
        case .number(let d):
            guard d.isFinite else {
                throw .nonFiniteNumber
            }
        case .object(let map):
            try checkDataModelObject(map, depth: parentDepth + 1, totalKeys: &totalKeys)
        case .array(let arr):
            if parentDepth + 1 > dataModelDepthMost {
                throw .modelTooDeep(depth: parentDepth + 1)
            }
            if arr.count > dataModelArrayMost {
                throw .modelArrayTooLong(count: arr.count)
            }
            for elem in arr {
                try checkDataModelValue(elem, parentDepth: parentDepth + 1, totalKeys: &totalKeys)
            }
        }
    }

    // MARK: - AST Validation

    /// Validates a `{"$expr": [op, ...args]}` call object.
    public static func validateExprCall(_ node: JSONValue) throws(ExtensionV14Error) {
        guard case .object(let dict) = node, dict.count == 1, case .array(let arr)? = dict["$expr"] else {
            throw .exprInvalidShape("expected {$expr: [op, ...args]} object")
        }
        var nodes = 0
        try checkExprArray(arr, depth: 1, nodes: &nodes, inMap: false)
    }

    /// Validates an `ExprNode` (either `{"$expr": [op, ...args]}` or a finite JSON scalar).
    public static func validateExprNode(_ node: JSONValue) throws(ExtensionV14Error) {
        var nodes = 0
        try checkExprValue(node, depth: 0, nodes: &nodes, inMap: false, allowLookupObj: false)
    }

    private static func checkExprValue(
        _ v: JSONValue,
        depth: Int,
        nodes: inout Int,
        inMap: Bool,
        allowLookupObj: Bool
    ) throws(ExtensionV14Error) {
        if depth > exprDepthMost {
            throw .exprDepthExceeded(max: exprDepthMost)
        }
        nodes += 1
        if nodes > exprNodesMost {
            throw .exprNodesExceeded(max: exprNodesMost)
        }
        switch v {
        case .null, .bool:
            return
        case .string(let s):
            let scalarCount = s.unicodeScalars.count
            if scalarCount > dataModelStringMost {
                throw .modelStringTooLong(count: scalarCount)
            }
        case .number(let d):
            guard d.isFinite else {
                throw .nonFiniteNumber
            }
        case .array(let arr):
            try checkExprArray(arr, depth: depth + 1, nodes: &nodes, inMap: inMap)
        case .object(let dict):
            if dict.count == 1, case .array(let arr)? = dict["$expr"] {
                try checkExprArray(arr, depth: depth + 1, nodes: &nodes, inMap: inMap)
                return
            }
            if allowLookupObj {
                if dict.count > dataModelKeysMost {
                    throw .modelTooManyKeys(count: dict.count)
                }
                for (k, val) in dict {
                    if isForbiddenProtoKey(k) {
                        throw .forbiddenProtoKey(k)
                    }
                    try checkExprValue(val, depth: depth + 1, nodes: &nodes, inMap: inMap, allowLookupObj: false)
                }
                return
            }
            throw .exprInvalidShape("unexpected object in expression AST")
        }
    }

    private static func checkExprArray(
        _ arr: [JSONValue],
        depth: Int,
        nodes: inout Int,
        inMap: Bool
    ) throws(ExtensionV14Error) {
        if depth > exprDepthMost {
            throw .exprDepthExceeded(max: exprDepthMost)
        }
        if arr.isEmpty || arr.count > exprArgsMost {
            throw .exprArgsExceeded(max: exprArgsMost)
        }
        nodes += 1
        if nodes > exprNodesMost {
            throw .exprNodesExceeded(max: exprNodesMost)
        }
        guard case .string(let op) = arr[0] else {
            throw .exprUnknownOp("\(arr[0])")
        }
        guard allowlistedOps.contains(op) else {
            throw .exprUnknownOp(op)
        }
        var nextInMap = inMap
        if op == ExtensionExprOp.map {
            if inMap {
                throw .exprNestedMap
            }
            nextInMap = true
        }
        if op == ExtensionExprOp.get {
            if arr.count < 2 {
                throw .exprInvalidShape("get requires at least one path segment")
            }
            for seg in arr.dropFirst() {
                if case .string(let s) = seg, isForbiddenProtoKey(s) {
                    throw .forbiddenProtoKey(s)
                }
            }
        }
        for (idx, arg) in arr.dropFirst().enumerated() {
            let allowLookup = (op == ExtensionExprOp.lookup && idx == 1)
            if op == ExtensionExprOp.lookup && idx == 0, case .string(let s) = arg, isForbiddenProtoKey(s) {
                throw .forbiddenProtoKey(s)
            }
            try checkExprValue(arg, depth: depth, nodes: &nodes, inMap: nextInMap, allowLookupObj: allowLookup)
        }
    }

    /// Validates an `Action.set` target map (1..16 valid keys, no prototype keys, valid ExprNode values).
    public static func validateSetAction(_ target: ExtensionSetActionTarget) throws(ExtensionV14Error) {
        let map = target.additionalProperties
        if map.isEmpty || map.count > setActionKeysMost {
            throw .setActionInvalid("set must mutate 1..\(setActionKeysMost) keys")
        }
        for (k, v) in map {
            if k.isEmpty || k.unicodeScalars.count > 64 {
                throw .setActionInvalid("key '\(k)' must be 1..64 characters")
            }
            if isForbiddenProtoKey(k) {
                throw .forbiddenProtoKey(k)
            }
            try validateExprNode(v)
        }
    }

    // MARK: - Evaluation

    /// Evaluates a UI v14 `ExprNode` (`{"$expr": [...]}` or scalar) against `model` with strict AST, step, and 1 ms time guards.
    public static func evaluate(
        _ node: JSONValue,
        model: [String: JSONValue],
        maxDuration: Duration = defaultMaxDuration
    ) throws(ExtensionV14Error) -> JSONValue {
        try validateExprNode(node)
        let deadline = ContinuousClock.now + maxDuration
        var budget = exprNodesMost * 4
        return try evalAST(node, model: model, item: nil, depth: 0, budget: &budget, deadline: deadline)
    }

    /// Safe evaluation returning `fallback` on any validation, runtime, budget, or timeout failure.
    public static func evaluateSafe(
        _ node: JSONValue,
        model: [String: JSONValue],
        fallback: JSONValue = .null
    ) -> JSONValue {
        (try? evaluate(node, model: model)) ?? fallback
    }

    public static func evalString(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: String = ""
    ) -> String {
        guard let node else { return fallback }
        guard let result = try? evaluate(node, model: model) else { return fallback }
        if case .null = result { return fallback }
        return exprString(result)
    }

    public static func evalOptionalString(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: String? = nil
    ) -> String? {
        guard let node else { return fallback }
        guard let result = try? evaluate(node, model: model) else { return fallback }
        if case .null = result { return fallback }
        let s = exprString(result)
        return s.isEmpty ? fallback : s
    }

    public static func evalNumber(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: Double? = nil
    ) -> Double? {
        guard let node else { return fallback }
        guard let result = try? evaluate(node, model: model), let n = toNumber(result) else { return fallback }
        return n
    }

    public static func evalBool(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: Bool = false
    ) -> Bool {
        guard let node else { return fallback }
        guard let result = try? evaluate(node, model: model) else { return fallback }
        return truthy(result)
    }

    public static func evalTone(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: String? = nil
    ) -> String? {
        guard let raw = evalOptionalString(node, model: model, fallback: fallback) else { return fallback }
        return validTones.contains(raw) ? raw : fallback
    }

    public static func evalColor(
        _ node: JSONValue?,
        model: [String: JSONValue],
        fallback: String? = nil
    ) -> String? {
        guard let raw = evalOptionalString(node, model: model, fallback: fallback) else { return fallback }
        return validColors.contains(raw) ? raw : fallback
    }

    // MARK: - Core AST evaluator

    private static func evalAST(
        _ node: JSONValue,
        model: [String: JSONValue],
        item: JSONValue?,
        depth: Int,
        budget: inout Int,
        deadline: ContinuousClock.Instant
    ) throws(ExtensionV14Error) -> JSONValue {
        if depth > exprDepthMost + 2 {
            throw .exprDepthExceeded(max: exprDepthMost)
        }
        budget -= 1
        if budget < 0 {
            throw .exprEvalBudgetExceeded
        }
        if budget & 15 == 0, ContinuousClock.now > deadline {
            throw .exprTimeoutExceeded
        }
        switch node {
        case .null, .bool, .string:
            return node
        case .number(let d):
            guard d.isFinite else { return .null }
            return finiteJSON(d)
        case .object(let dict):
            if dict.count == 1, case .array(let arr)? = dict["$expr"] {
                return try evalCall(arr, model: model, item: item, depth: depth + 1, budget: &budget, deadline: deadline)
            }
            return node
        case .array(let arr):
            return try evalCall(arr, model: model, item: item, depth: depth + 1, budget: &budget, deadline: deadline)
        }
    }

    private static func evalCall(
        _ arr: [JSONValue],
        model: [String: JSONValue],
        item: JSONValue?,
        depth: Int,
        budget: inout Int,
        deadline: ContinuousClock.Instant
    ) throws(ExtensionV14Error) -> JSONValue {
        guard let first = arr.first, case .string(let op) = first else {
            throw .exprInvalidShape("empty or non-string operator")
        }
        let args = Array(arr.dropFirst())

        func evalArg(_ i: Int) throws(ExtensionV14Error) -> JSONValue {
            guard i < args.count else { return .null }
            return try evalAST(args[i], model: model, item: item, depth: depth, budget: &budget, deadline: deadline)
        }

        // Lazy control-flow and map operators
        switch op {
        case ExtensionExprOp.`if`:
            guard args.count >= 2 else { return .null }
            let cond = try evalArg(0)
            if truthy(cond) { return try evalArg(1) }
            if args.count >= 3 { return try evalArg(2) }
            return .null
        case ExtensionExprOp.and:
            for i in args.indices {
                if !truthy(try evalArg(i)) { return .bool(false) }
            }
            return .bool(true)
        case ExtensionExprOp.or:
            for i in args.indices {
                if truthy(try evalArg(i)) { return .bool(true) }
            }
            return .bool(false)
        case ExtensionExprOp.not:
            return .bool(!truthy(try evalArg(0)))
        case ExtensionExprOp.map:
            guard args.count >= 2 else { return .array([]) }
            let listVal = try evalArg(0)
            guard case .array(let list) = listVal else { return .array([]) }
            if list.count > dataModelArrayMost {
                throw .modelArrayTooLong(count: list.count)
            }
            var out: [JSONValue] = []
            out.reserveCapacity(list.count)
            for elem in list {
                let res = try evalAST(args[1], model: model, item: elem, depth: depth, budget: &budget, deadline: deadline)
                out.append(res)
            }
            return .array(out)
        default:
            break
        }

        // Eager operators
        var vals: [JSONValue] = []
        vals.reserveCapacity(args.count)
        for i in args.indices {
            vals.append(try evalArg(i))
        }

        switch op {
        case ExtensionExprOp.add:
            var sum = 0.0
            for v in vals {
                guard let n = toNumber(v) else { return .null }
                sum += n
            }
            return finiteJSON(sum)

        case ExtensionExprOp.sub:
            guard let firstVal = vals.first, var a = toNumber(firstVal) else { return .null }
            if vals.count == 1 { return finiteJSON(-a) }
            for v in vals.dropFirst() {
                guard let b = toNumber(v) else { return .null }
                a -= b
            }
            return finiteJSON(a)

        case ExtensionExprOp.mul:
            var prod = 1.0
            for v in vals {
                guard let n = toNumber(v) else { return .null }
                prod *= n
            }
            return finiteJSON(prod)

        case ExtensionExprOp.div:
            guard vals.count >= 2, let a = toNumber(vals[0]), let b = toNumber(vals[1]), b != 0 else { return .null }
            return finiteJSON(a / b)

        case ExtensionExprOp.mod:
            guard vals.count >= 2, let a = toNumber(vals[0]), let b = toNumber(vals[1]), b != 0 else { return .null }
            return finiteJSON(a.truncatingRemainder(dividingBy: b))

        case ExtensionExprOp.round:
            guard let firstVal = vals.first, let a = toNumber(firstVal) else { return .null }
            var digits = 0
            if vals.count >= 2, let d = toNumber(vals[1]) {
                digits = Int(max(0, min(10, d.rounded(.towardZero))))
            }
            let factor = pow(10.0, Double(digits))
            return finiteJSON((a * factor).rounded(.toNearestOrAwayFromZero) / factor)

        case ExtensionExprOp.clamp:
            guard vals.count >= 3, let v = toNumber(vals[0]), let lo = toNumber(vals[1]), let hi = toNumber(vals[2]) else {
                return .null
            }
            return finiteJSON(max(lo, min(hi, v)))

        case ExtensionExprOp.min:
            guard let firstVal = vals.first, var best = toNumber(firstVal) else { return .null }
            for v in vals.dropFirst() {
                guard let n = toNumber(v) else { return .null }
                if n < best { best = n }
            }
            return finiteJSON(best)

        case ExtensionExprOp.max:
            guard let firstVal = vals.first, var best = toNumber(firstVal) else { return .null }
            for v in vals.dropFirst() {
                guard let n = toNumber(v) else { return .null }
                if n > best { best = n }
            }
            return finiteJSON(best)

        case ExtensionExprOp.eq:
            guard vals.count >= 2 else { return .bool(false) }
            return .bool(exprEqual(vals[0], vals[1]))

        case ExtensionExprOp.ne:
            guard vals.count >= 2 else { return .bool(false) }
            return .bool(!exprEqual(vals[0], vals[1]))

        case ExtensionExprOp.lt, ExtensionExprOp.lte, ExtensionExprOp.gt, ExtensionExprOp.gte:
            guard vals.count >= 2, let a = toNumber(vals[0]), let b = toNumber(vals[1]) else { return .bool(false) }
            switch op {
            case ExtensionExprOp.lt: return .bool(a < b)
            case ExtensionExprOp.lte: return .bool(a <= b)
            case ExtensionExprOp.gt: return .bool(a > b)
            default: return .bool(a >= b)
            }

        case ExtensionExprOp.fmt:
            guard let firstVal = vals.first else { return .string("") }
            var tpl = exprString(firstVal)
            if vals.count > 1 {
                for i in 1..<vals.count {
                    tpl = tpl.replacingOccurrences(of: "{\(i - 1)}", with: exprString(vals[i]))
                }
            }
            return .string(tpl)

        case ExtensionExprOp.concat:
            return .string(vals.map(exprString).joined())

        case ExtensionExprOp.fixed:
            guard let firstVal = vals.first, let n = toNumber(firstVal) else { return .string("") }
            var digits = 0
            if vals.count >= 2, let d = toNumber(vals[1]) {
                digits = Int(max(0, min(10, d.rounded(.towardZero))))
            }
            return .string(formatFixed(n, digits: digits))

        case ExtensionExprOp.percent:
            guard let firstVal = vals.first, let n = toNumber(firstVal) else { return .string("") }
            var digits = 0
            if vals.count >= 2, let d = toNumber(vals[1]) {
                digits = Int(max(0, min(10, d.rounded(.towardZero))))
            }
            return .string(formatFixed(n * 100.0, digits: digits) + "%")

        case ExtensionExprOp.get:
            if vals.count == 1, case .string("$item") = vals[0] {
                return item ?? .null
            }
            var cur: JSONValue = .object(model)
            var start = 0
            if let first = vals.first, case .string("$item") = first {
                cur = item ?? .null
                start = 1
            }
            for seg in vals[start...] {
                switch seg {
                case .string(let s):
                    if isForbiddenProtoKey(s) { return .null }
                    for part in s.split(separator: ".", omittingEmptySubsequences: false) {
                        let key = String(part)
                        if isForbiddenProtoKey(key) { return .null }
                        guard case .object(let map) = cur, let next = map[key] else { return .null }
                        cur = next
                    }
                case .number(let d):
                    guard d.isFinite,
                          let idx = Int(exactly: d.rounded(.towardZero)),
                          case .array(let list) = cur,
                          idx >= 0, idx < list.count else { return .null }
                    cur = list[idx]
                default:
                    return .null
                }
            }
            return cur

        case ExtensionExprOp.len:
            guard let firstVal = vals.first else { return finiteJSON(0) }
            switch firstVal {
            case .string(let s): return finiteJSON(Double(s.unicodeScalars.count))
            case .array(let list): return finiteJSON(Double(list.count))
            case .object(let map): return finiteJSON(Double(map.count))
            default: return finiteJSON(0)
            }

        case ExtensionExprOp.index:
            guard vals.count >= 2,
                  let idxNum = toNumber(vals[1]),
                  let idx = Int(exactly: idxNum.rounded(.towardZero)),
                  case .array(let list) = vals[0],
                  idx >= 0, idx < list.count else { return .null }
            return list[idx]

        case ExtensionExprOp.lookup:
            guard vals.count >= 2 else { return .null }
            let key = exprString(vals[0])
            if isForbiddenProtoKey(key) { return .null }
            guard case .object(let tbl) = vals[1] else { return .null }
            if let found = tbl[key] { return found }
            if vals.count >= 3 { return vals[2] }
            return .null

        default:
            throw .exprUnknownOp(op)
        }
    }

    // MARK: - Helpers

    public static func truthy(_ v: JSONValue) -> Bool {
        switch v {
        case .null: return false
        case .bool(let b): return b
        case .number(let d):
            return d.isFinite && d != 0
        case .string(let s): return !s.isEmpty
        case .array(let list): return !list.isEmpty
        case .object(let map): return !map.isEmpty
        }
    }

    public static func toNumber(_ v: JSONValue) -> Double? {
        guard case .number(let d) = v, d.isFinite else { return nil }
        return d
    }

    public static func finiteJSON(_ d: Double) -> JSONValue {
        guard d.isFinite else { return .null }
        let clean = d == 0 ? 0.0 : d
        return .number(clean)
    }

    public static func exprEqual(_ a: JSONValue, _ b: JSONValue) -> Bool {
        if let na = toNumber(a), let nb = toNumber(b) { return na == nb }
        return a == b
    }

    public static func exprString(_ v: JSONValue) -> String {
        switch v {
        case .null: return ""
        case .string(let s): return s
        case .bool(let b): return b ? "true" : "false"
        case .number(let d):
            return formatShortestFixed(d)
        case .array, .object:
            return (try? String(data: JSON.encoder.encode(v), encoding: .utf8)) ?? ""
        }
    }

    /// Formats a finite `Double` in shortest fixed-point decimal form (no scientific notation, preserving `-0`),
    /// matching Go `strconv.FormatFloat(x, 'f', -1, 64)`.
    private static func formatShortestFixed(_ d: Double) -> String {
        guard d.isFinite else { return "" }
        if d == 0 {
            return d.sign == .minus ? "-0" : "0"
        }
        let prefix = d.sign == .minus ? "-" : ""
        let raw = String(abs(d))

        let mantissa: Substring
        let exponent: Int
        if let eIdx = raw.firstIndex(where: { $0 == "e" || $0 == "E" }) {
            mantissa = raw[..<eIdx]
            exponent = Int(raw[raw.index(after: eIdx)...]) ?? 0
        } else {
            mantissa = raw[...]
            exponent = 0
        }

        let intPart: Substring
        let fracPart: Substring
        if let dotIdx = mantissa.firstIndex(of: ".") {
            intPart = mantissa[..<dotIdx]
            fracPart = mantissa[mantissa.index(after: dotIdx)...]
        } else {
            intPart = mantissa
            fracPart = ""
        }

        var digits = String(intPart) + String(fracPart)
        var pointPos = intPart.count + exponent

        // Strip trailing fractional zeros strictly to the right of the decimal point (e.g. "42.0" -> "42").
        while digits.count > max(pointPos, 0), digits.last == "0" {
            digits.removeLast()
        }
        // Strip redundant leading integer zeros while keeping at least one integer digit.
        while pointPos > 1, digits.first == "0" {
            digits.removeFirst()
            pointPos -= 1
        }

        if pointPos <= 0 {
            return prefix + "0." + String(repeating: "0", count: -pointPos) + digits
        }
        if pointPos >= digits.count {
            return prefix + digits + String(repeating: "0", count: pointPos - digits.count)
        }
        let splitIdx = digits.index(digits.startIndex, offsetBy: pointPos)
        return prefix + digits[..<splitIdx] + "." + digits[splitIdx...]
    }

    /// Formats `value` with exact fixed decimal places in POSIX locale (matching Go `strconv.FormatFloat(n, 'f', digits, 64)`).
    public static func formatFixed(_ value: Double, digits: Int) -> String {
        guard value.isFinite else { return "" }
        let clampedDigits = max(0, min(10, digits))
        let clean = value == 0 ? 0.0 : value
        return String(format: "%.\(clampedDigits)f", locale: Locale(identifier: "en_US_POSIX"), clean)
    }
}
