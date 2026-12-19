import Foundation
import LoomCore

/// Hub JSON ↔ Loom values, so screens read the hub's own payloads without per-feature Swift types.
public enum ValueJSON {
    public static func value(_ object: Any?) -> Value {
        switch object {
        case nil, is NSNull: return .null
        case let s as String: return .string(s)
        case let n as NSNumber:
            if CFGetTypeID(n) == CFBooleanGetTypeID() { return .bool(n.boolValue) }
            let d = n.doubleValue
            if d.rounded() == d, abs(d) < 9.0e15, !CFNumberIsFloatType(n) { return .int(n.intValue) }
            return .double(d)
        case let list as [Any]: return .list(list.map { value($0) })
        case let dict as [String: Any]: return .record(dict.mapValues { value($0) })
        default: return .null
        }
    }

    public static func value(data: Data) throws -> Value {
        if data.isEmpty { return .null }
        return value(try JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed]))
    }

    public static func object(_ value: Value) -> Any {
        switch value {
        case .null: return NSNull()
        case let .bool(b): return b
        case let .int(i): return i
        case let .double(d): return d.isFinite ? d : NSNull()
        case let .string(s): return s
        case let .list(l): return l.map { object($0) }
        case let .record(r):
            var out: [String: Any] = [:]
            for key in r.keys { out[key] = object(r[key] ?? .null) }
            return out
        default: return NSNull()
        }
    }
}
