import Foundation

/// GET /api/v1/kb/stats (assistantwire.KBStats). An absent field leaves the corresponding reading unavailable.
public nonisolated struct KBStats: Decodable, Hashable, Sendable {
    public static let path = "/api/v1/kb/stats"
    public static let feature = "kb_stats"

    public let entries: Entries?
    public let disk: Disk?
    public let searchIndex: SearchIndex?

    private enum CodingKeys: String, CodingKey {
        case entries, disk
        case searchIndex = "search_index"
    }

    /// A paired Hub without the stats route can still serve the individual knowledge lists.
    public static func isUnsupported(statusCode: Int) -> Bool { statusCode == 404 }

    public enum EntryKind: String, CaseIterable, Hashable, Sendable {
        case projects, topics, chats, people, docs, meetings, events, recordings
    }

    public enum SegmentKind: Hashable, Sendable {
        case known(EntryKind)
        case unknown(String)

        public init(wireValue: String) {
            if let known = EntryKind(rawValue: wireValue) {
                self = .known(known)
            } else {
                self = .unknown(wireValue)
            }
        }

        public var rawValue: String {
            switch self {
            case .known(let kind): kind.rawValue
            case .unknown(let value): value
            }
        }
    }

    public struct Entries: Decodable, Hashable, Sendable {
        public let total: Int?
        /// Numeric counts keyed by typed entry kind, including unknown kinds added by newer hubs.
        public let countsByKind: [SegmentKind: Int]

        private struct Key: CodingKey {
            let stringValue: String
            var intValue: Int? { nil }

            init(stringValue: String) { self.stringValue = stringValue }
            init?(intValue: Int) { return nil }
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: Key.self)
            let totalKey = Key(stringValue: "total")
            total = try fields.decodeIfPresent(Int.self, forKey: totalKey)
            var counts: [SegmentKind: Int] = [:]
            for key in fields.allKeys where key.stringValue != totalKey.stringValue {
                if let count = try? fields.decode(Int.self, forKey: key), count >= 0 {
                    counts[SegmentKind(wireValue: key.stringValue)] = count
                }
            }
            countsByKind = counts
        }

        /// Positive counts in Hub kind order, followed by future kinds and any unclassified part of the total.
        public var segments: [Segment] {
            let known = EntryKind.allCases.map(SegmentKind.known)
            let unknown = countsByKind.keys
                .compactMap { kind -> String? in
                    if case .unknown(let value) = kind { return value }
                    return nil
                }
                .sorted()
                .map(SegmentKind.unknown)
            let keys = known + unknown
            let unclassified = countsByKind.values.reduce(max(0, total ?? 0)) { max(0, $0 - $1) }
            let denominator = countsByKind.values.reduce(Double(unclassified)) { $0 + Double($1) }
            guard denominator > 0 else { return [] }
            var result = keys.compactMap { kind -> Segment? in
                guard let count = countsByKind[kind], count > 0 else { return nil }
                return Segment(kind: kind, count: count, fraction: Double(count) / denominator)
            }
            if unclassified > 0 {
                result.append(Segment(kind: nil, count: unclassified, fraction: Double(unclassified) / denominator))
            }
            return result
        }
    }

    public struct Segment: Hashable, Sendable {
        /// A typed Hub kind (known or future unknown), or nil for the unclassified remainder of the Hub total.
        public let kind: SegmentKind?
        public let count: Int
        /// Share of the bar in 0...1.
        public let fraction: Double
    }

    public struct Disk: Decodable, Hashable, Sendable {
        public let bytes: Int64?
        public let indexBytes: Int64?
        public let measuredAt: Date?

        private enum CodingKeys: String, CodingKey {
            case bytes
            case indexBytes = "index_bytes"
            case measuredAt = "measured_at"
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            bytes = try fields.decodeIfPresent(Int64.self, forKey: .bytes)
            indexBytes = try fields.decodeIfPresent(Int64.self, forKey: .indexBytes)
            measuredAt = try fields.decodeIfPresent(String.self, forKey: .measuredAt).flatMap(JSON.parseDate)
        }
    }

    public struct SearchIndex: Decodable, Hashable, Sendable {
        public let ready: Bool?
        public let updatedAt: Date?

        private enum CodingKeys: String, CodingKey {
            case ready
            case updatedAt = "updated_at"
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            ready = try fields.decodeIfPresent(Bool.self, forKey: .ready)
            updatedAt = try fields.decodeIfPresent(String.self, forKey: .updatedAt).flatMap(JSON.parseDate)
        }
    }

    /// The timestamps from GET /api/v1/kb/{kind}. These lists provide activity independently of the stats route.
    public struct ActivityList: Decodable, Sendable {
        public let items: [EntryActivity]?
    }

    public struct EntryActivity: Decodable, Hashable, Sendable {
        public let createdAt: Date?
        public let changedAt: Date?

        public init(createdAt: Date? = nil, changedAt: Date?) {
            self.createdAt = createdAt
            self.changedAt = changedAt
        }

        private enum CodingKeys: String, CodingKey {
            case updated
            case modifiedAt = "modified_at"
        }

        public init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            let modified = try fields.decodeIfPresent(String.self, forKey: .modifiedAt).flatMap(JSON.parseDate)
            let updated = try fields.decodeIfPresent(String.self, forKey: .updated).flatMap(JSON.parseDate)
            // `updated` can be activity or occurrence time. An explicit modification takes precedence.
            self.init(changedAt: modified ?? updated)
        }
    }

    public struct RecentActivity: Hashable, Sendable {
        /// Unique entries added or changed in the inclusive elapsed 24-hour window ending at now.
        public let newOrChanged: Int
        /// The added subset when every input entry has a known creation timestamp.
        public let added: Int?

        /// Supply one activity record per entry in the unfiltered lists.
        public static func compute(_ entries: [EntryActivity], now: Date) -> Self {
            let window = now.addingTimeInterval(-86_400)...now
            var newOrChanged = 0
            var added = 0
            var allCreationKnown = true
            for entry in entries {
                let isNew = entry.createdAt.map { window.contains($0) } ?? false
                if entry.createdAt == nil { allCreationKnown = false }
                if isNew { added += 1 }
                if isNew || entry.changedAt.map({ window.contains($0) }) == true { newOrChanged += 1 }
            }
            return Self(newOrChanged: newOrChanged, added: allCreationKnown ? added : nil)
        }
    }
}
