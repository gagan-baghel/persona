import Foundation

/// What a machine is (docs/server/machines.md): OS, hardware, since when it runs. From the node's last connection.
public nonisolated struct MachineSystem: Codable, Hashable, Sendable {
    public var os: String
    public var distro: String
    public var like: String?
    public var name: String
    public var version: String?
    public var build: String?
    public var kernel: String?
    public var arch: String?
    public var model: String?
    public var cpu: String?
    public var cores: Int
    public var memory: Int64
    public var bootTime: Int64?

    public enum CodingKeys: String, CodingKey {
        case os, distro, like, name, version, build, kernel, arch, model, cpu, cores, memory
        case bootTime = "boot_time"
    }

    /// The mark to draw for this OS (OSBadge).
    public var family: OSFamily { OSFamily(distro: distro, like: like, os: os) }

    public var bootDate: Date? { bootTime.map { Date(timeIntervalSince1970: TimeInterval($0)) } }

    public init(os: String, distro: String, like: String? = nil, name: String, version: String? = nil, build: String? = nil, kernel: String? = nil, arch: String? = nil, model: String? = nil, cpu: String? = nil, cores: Int, memory: Int64, bootTime: Int64? = nil) {
        self.os = os
        self.distro = distro
        self.like = like
        self.name = name
        self.version = version
        self.build = build
        self.kernel = kernel
        self.arch = arch
        self.model = model
        self.cpu = cpu
        self.cores = cores
        self.memory = memory
        self.bootTime = bootTime
    }
}

public nonisolated enum OSFamily: String, Sendable {
    case macos, ubuntu, debian, fedora, redhat, centos, rocky, alma, arch, alpine, opensuse, nixos, linux, other

    public init(distro: String, like: String?, os: String) {
        let ids = [distro.lowercased()] + (like ?? "").lowercased().split(separator: " ").map(String.init)
        for id in ids {
            switch id {
            case "macos": self = .macos; return
            case "ubuntu", "pop", "linuxmint", "elementary", "zorin": self = .ubuntu; return
            case "debian", "raspbian", "kali": self = .debian; return
            case "fedora": self = .fedora; return
            case "rhel", "redhat": self = .redhat; return
            case "centos": self = .centos; return
            case "rocky": self = .rocky; return
            case "almalinux": self = .alma; return
            case "arch", "manjaro", "endeavouros": self = .arch; return
            case "alpine": self = .alpine; return
            case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "suse", "sles": self = .opensuse; return
            case "nixos": self = .nixos; return
            default: continue
            }
        }
        self = os == "darwin" ? .macos : os == "linux" ? .linux : .other
    }
}

/// What keeps a computer from running Agents now (#20496, docs/server/machines.md "Health problems"), in its latest
/// sample: a disk nearly full (`used` and `limit` in bytes, like df), the user's processes or the node's open files near
/// their limit (counts). A critical one refuses Agent starts there. Older nodes and hubs send none. Decoding never fails
/// on one: a field of the wrong type reads as missing, a kind or severity this app does not know reads as `.unknown`,
/// and `MetricAlert.of` skips those.
public nonisolated struct MachineProblem: Codable, Hashable, Sendable {
    /// What it is about, as the server's `proto.MachineProblemKind`; a kind a newer node names reads as `.unknown`.
    public enum Kind: String, Codable, Sendable {
        /// A disk Persona or the Agents write to is nearly full.
        case disk
        /// The user's processes near their limit.
        case processes
        /// The node's open files near its limit.
        case openFiles = "open_files"
        case unknown

        public init(from decoder: Decoder) throws {
            self = Kind(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
        }
    }

    /// How bad it is: a warning says so; a critical one also refuses Agent starts. A newer one reads as `.unknown`.
    public enum Severity: String, Codable, Sendable {
        case warning, critical, unknown

        public init(from decoder: Decoder) throws {
            self = Severity(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
        }
    }

    public var kind: Kind
    public var severity: Severity
    public var used: Int64
    public var limit: Int64
    /// A disk's mount point.
    public var mount: String?
    /// What of the computer's a disk holds, most important first: persona, workspace, home, temp, system.
    public var holds: [String]?
    /// processes: the program holding the most ended processes it never reaped, and how many (50 or more).
    public var culprit: String?
    public var culpritCount: Int?

    public enum CodingKeys: String, CodingKey {
        case kind, severity, used, limit, mount, holds, culprit
        case culpritCount = "culprit_count"
    }

    public init(kind: Kind, severity: Severity, used: Int64, limit: Int64, mount: String? = nil, holds: [String]? = nil,
                culprit: String? = nil, culpritCount: Int? = nil) {
        self.kind = kind
        self.severity = severity
        self.used = used
        self.limit = limit
        self.mount = mount
        self.holds = holds
        self.culprit = culprit
        self.culpritCount = culpritCount
    }

    public init(from decoder: Decoder) throws {
        // Not an object at all: a problem of no kind, which nothing shows; its siblings and the sample still decode.
        let c = try? decoder.container(keyedBy: CodingKeys.self)
        func count(_ key: CodingKeys) -> Int64? {
            if let v = try? c?.decodeIfPresent(Int64.self, forKey: key) { return v }
            // A count written as a float ("2666.0") still counts; anything else does not.
            if let v = try? c?.decodeIfPresent(Double.self, forKey: key), v.isFinite, abs(v) < 9.2e18 { return Int64(v) }
            return nil
        }
        kind = (try? c?.decodeIfPresent(Kind.self, forKey: .kind)) ?? .unknown
        severity = (try? c?.decodeIfPresent(Severity.self, forKey: .severity)) ?? .unknown
        used = count(.used) ?? 0
        limit = count(.limit) ?? 0
        mount = try? c?.decodeIfPresent(String.self, forKey: .mount)
        holds = try? c?.decodeIfPresent([String].self, forKey: .holds)
        culprit = try? c?.decodeIfPresent(String.self, forKey: .culprit)
        culpritCount = count(.culpritCount).map { Int(clamping: $0) }
    }

    /// The node's own word on how bad it is; nil for a severity this app does not know.
    public var level: MetricLevel? {
        switch severity {
        case .critical: .critical
        case .warning: .warning
        case .unknown: nil
        }
    }

    /// A disk's free bytes (its size less what is used, as df counts them).
    public var free: Int64 { max(0, limit - used) }

    /// How much of the limit is used, 0…1.
    public var share: Double { limit > 0 ? min(1, max(0, Double(used) / Double(limit))) : 0 }
}

/// One reading (every 10 s). Nil: not measured.
public nonisolated struct MetricSample: Codable, Hashable, Sendable {
    public var t: Int64
    public var cpu: Double?
    public var cores: [Double]?
    public var load: Double?
    public var memUsed: Int64
    public var memTotal: Int64
    public var swapUsed: Int64
    public var swapTotal: Int64
    public var netRx: Double?
    public var netTx: Double?
    public var diskUsed: Int64
    public var diskTotal: Int64
    public var batteryPercent: Double?
    public var batteryCharging: Bool?
    public var tempC: Double?
    /// What keeps the computer from running Agents now (#20496); nil from older nodes and hubs and when nothing does.
    public var problems: [MachineProblem]?

    public enum CodingKeys: String, CodingKey {
        case t, cpu, cores, load
        case memUsed = "mem_used", memTotal = "mem_total", swapUsed = "swap_used", swapTotal = "swap_total"
        case netRx = "net_rx", netTx = "net_tx", diskUsed = "disk_used", diskTotal = "disk_total"
        case batteryPercent = "battery_percent", batteryCharging = "battery_charging", tempC = "temp_c"
        case problems
    }

    public var date: Date { Date(timeIntervalSince1970: TimeInterval(t)) }
    public var memPercent: Double? { memTotal > 0 ? 100 * Double(memUsed) / Double(memTotal) : nil }
    public var diskPercent: Double? { diskTotal > 0 ? 100 * Double(diskUsed) / Double(diskTotal) : nil }
    public var swapPercent: Double? { swapTotal > 0 ? 100 * Double(swapUsed) / Double(swapTotal) : nil }

    public init(t: Int64, cpu: Double? = nil, cores: [Double]? = nil, load: Double? = nil, memUsed: Int64, memTotal: Int64, swapUsed: Int64, swapTotal: Int64, netRx: Double? = nil, netTx: Double? = nil, diskUsed: Int64, diskTotal: Int64, batteryPercent: Double? = nil, batteryCharging: Bool? = nil, tempC: Double? = nil, problems: [MachineProblem]? = nil) {
        self.t = t
        self.cpu = cpu
        self.cores = cores
        self.load = load
        self.memUsed = memUsed
        self.memTotal = memTotal
        self.swapUsed = swapUsed
        self.swapTotal = swapTotal
        self.netRx = netRx
        self.netTx = netTx
        self.diskUsed = diskUsed
        self.diskTotal = diskTotal
        self.batteryPercent = batteryPercent
        self.batteryCharging = batteryCharging
        self.tempC = tempC
        self.problems = problems
    }
}

/// One step of history: averages, or a break (gap) where the machine sent nothing. Memory / swap / disk in bytes.
public nonisolated struct MetricPoint: Codable, Hashable, Sendable {
    public var t: Int64
    public var gap: Bool?
    public var cpu: Double?
    public var load: Double?
    public var mem: Double?
    public var swap: Double?
    public var rx: Double?
    public var tx: Double?
    public var disk: Double?
    public var batteryPercent: Double?
    public var tempC: Double?

    public enum CodingKeys: String, CodingKey {
        case t, gap, cpu, load, mem, swap, rx, tx, disk
        case batteryPercent = "battery_percent", tempC = "temp_c"
    }

    public var date: Date { Date(timeIntervalSince1970: TimeInterval(t)) }

    public init(t: Int64, gap: Bool? = nil, cpu: Double? = nil, load: Double? = nil, mem: Double? = nil, swap: Double? = nil, rx: Double? = nil, tx: Double? = nil, disk: Double? = nil, batteryPercent: Double? = nil, tempC: Double? = nil) {
        self.t = t
        self.gap = gap
        self.cpu = cpu
        self.load = load
        self.mem = mem
        self.swap = swap
        self.rx = rx
        self.tx = tx
        self.disk = disk
        self.batteryPercent = batteryPercent
        self.tempC = tempC
    }
    public var isGap: Bool { gap == true }
}

/// A machine's dashboard card or detail page.
public nonisolated struct MachineMetrics: Codable, Hashable, Sendable, Identifiable {
    public var machineID: String
    public var online: Bool
    public var system: MachineSystem?
    public var latest: MetricSample?
    public var points: [MetricPoint]
    /// Its tokens, on the dashboard only; nil from an older hub or a node that never reported usage.
    public var usage: UsageCard?

    public var id: String { machineID }

    public init(machineID: String, online: Bool, system: MachineSystem? = nil, latest: MetricSample? = nil, points: [MetricPoint], usage: UsageCard? = nil) {
        self.machineID = machineID
        self.online = online
        self.system = system
        self.latest = latest
        self.points = points
        self.usage = usage
    }

    public enum CodingKeys: String, CodingKey {
        case machineID = "machine_id", online, system, latest, points, usage
    }
}

public nonisolated enum MetricRange: String, CaseIterable, Identifiable, Sendable {
    case hour = "1h", sixHours = "6h", day = "24h"
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .hour: String(localized: "1 Hour")
        case .sixHours: String(localized: "6 Hours")
        case .day: String(localized: "24 Hours")
        }
    }
    public var seconds: TimeInterval {
        switch self {
        case .hour: 3600
        case .sixHours: 6 * 3600
        case .day: 24 * 3600
        }
    }
}

/// How worrying a value is: the dashboard highlights a card (with an icon and words, never color alone).
public nonisolated enum MetricLevel: Int, Comparable, Sendable {
    case normal, warning, critical
    public static func < (a: Self, b: Self) -> Bool { a.rawValue < b.rawValue }

    /// CPU / memory / disk in percent; warning from `warn`, critical from `crit`.
    public static func of(_ v: Double?, warn: Double, crit: Double) -> MetricLevel {
        guard let v else { return .normal }
        return v >= crit ? .critical : v >= warn ? .warning : .normal
    }
}

/// What the dashboard calls out on a machine, worst first: CPU ≥ 75 / 90 %, memory ≥ 80 / 90 %, disk ≥ 80 / 90 %,
/// load ≥ 1 / 2 per core (docs/server/machines.md「Alerts」), and the node's machine problems with the node's severity
/// ("Health problems", #20496): too many processes, too many open files, and a disk nearly full in place of the disk
/// percentage.
public nonisolated struct MetricAlert: Hashable, Sendable {
    /// Which value is high: a disk alert opens the usage map (#14576); processes and open files open their limit sheet.
    public enum Kind: Sendable { case processes, openFiles, cpu, memory, disk, load, other }

    public var label: String
    public var level: MetricLevel
    public var kind: Kind
    /// The node's machine problem behind it (#20496): its count or bytes against the limit, the program holding ended
    /// processes, a disk's mount point. Nil for an alert read from the percentages.
    public var problem: MachineProblem?

    public init(label: String, level: MetricLevel, kind: Kind = .other, problem: MachineProblem? = nil) {
        self.label = label
        self.level = level
        self.kind = kind
        self.problem = problem
    }

    /// The alert for a machine problem the node reported; nil for a kind or severity this app does not know, or a
    /// problem without a limit.
    public init?(problem p: MachineProblem) {
        guard let level = p.level, p.limit > 0 else { return nil }
        switch p.kind {
        case .processes:
            self.init(label: Self.title(.processes) + " · " + MetricFormat.ofLimit(p.used, p.limit), level: level, kind: .processes, problem: p)
        case .openFiles:
            self.init(label: Self.title(.openFiles) + " · " + MetricFormat.ofLimit(p.used, p.limit), level: level, kind: .openFiles, problem: p)
        case .disk:
            self.init(label: String(localized: "Disk almost full · \(MetricFormat.bytes(p.free)) free"), level: level, kind: .disk, problem: p)
        case .unknown:
            return nil
        }
    }

    /// The alert's name alone: "Too many processes".
    public static func title(_ kind: Kind) -> String {
        switch kind {
        case .processes: String(localized: "Too many processes")
        case .openFiles: String(localized: "Too many open files")
        case .cpu: String(localized: "High CPU")
        case .memory: String(localized: "Low memory")
        case .disk: String(localized: "Disk almost full")
        case .load: String(localized: "High load")
        case .other: ""
        }
    }

    public static func of(_ s: MetricSample, cores: Int?) -> [MetricAlert] {
        // The node's problems, the worst of each kind (higher severity, then less room left).
        var problems: [Kind: MetricAlert] = [:]
        for p in s.problems ?? [] {
            guard let a = MetricAlert(problem: p) else { continue }
            if let had = problems[a.kind], !Self.worse(a, than: had) { continue }
            problems[a.kind] = a
        }
        var out: [MetricAlert] = [problems[.processes], problems[.openFiles]].compactMap { $0 }
        let cpu = MetricLevel.of(s.cpu, warn: 75, crit: 90)
        if cpu > .normal { out.append(.init(label: title(.cpu), level: cpu, kind: .cpu)) }
        let mem = MetricLevel.of(s.memPercent, warn: 80, crit: 90)
        if mem > .normal { out.append(.init(label: title(.memory), level: mem, kind: .memory)) }
        if let disk = problems[.disk] {
            // The node's own floor, per disk: the percentage of every disk added together hides one full disk among
            // large empty ones.
            out.append(disk)
        } else {
            let disk = MetricLevel.of(s.diskPercent, warn: 80, crit: 90)
            if disk > .normal { out.append(.init(label: title(.disk), level: disk, kind: .disk)) }
        }
        if let perCore = MetricFormat.loadPerCore(s.load, cores: cores) {
            let l = MetricLevel.of(perCore, warn: 1, crit: 2)
            if l > .normal { out.append(.init(label: title(.load), level: l, kind: .load)) }
        }
        // Worst first; the same level keeps the order above (processes and open files first: they stop Agents starting).
        return out.indices.sorted { a, b in out[a].level != out[b].level ? out[a].level > out[b].level : a < b }.map { out[$0] }
    }

    /// Whether `a` is worse than `b`, two alerts of one kind: the higher level, then the less room left.
    private static func worse(_ a: MetricAlert, than b: MetricAlert) -> Bool {
        if a.level != b.level { return a.level > b.level }
        guard let pa = a.problem, let pb = b.problem else { return false }
        return pa.limit - pa.used < pb.limit - pb.used
    }
}

public nonisolated enum MetricFormat {
    /// "41.2 GB", "512 MB" (binary units, like Activity Monitor and free -h).
    public static func bytes(_ v: Double) -> String {
        let units = ["B", "KB", "MB", "GB", "TB"]
        var x = v, i = 0
        // Pick the unit and the decimals from the number as it will be shown, after rounding: 1023.6 KB is
        // "1.00 MB", not "1024 KB"; 99.97 GB is "100 GB", not "100.0 GB".
        while i < units.count - 1 && x >= (i == 0 ? 1024 : 1023.5) { x /= 1024; i += 1 }
        if i == 0 { return "\(Int(x)) B" }
        return x >= 99.95 ? String(format: "%.0f %@", x, units[i]) : x >= 9.995 ? String(format: "%.1f %@", x, units[i]) : String(format: "%.2f %@", x, units[i])
    }

    public static func bytes(_ v: Int64) -> String { bytes(Double(v)) }

    /// A rate: "1.2 MB/s".
    public static func rate(_ v: Double?) -> String { v.map { bytes($0) + "/s" } ?? "—" }

    /// A percent: "37%", "4.5%" under 10.
    public static func percent(_ v: Double?) -> String {
        guard let v else { return "—" }
        return v < 10 && v > 0 ? String(format: "%.1f%%", v) : String(format: "%.0f%%", v)
    }

    /// The raw 1-minute load average, not divided by the cores: "25.4", "3.10".
    public static func load(_ v: Double?) -> String { v.map { String(format: $0 >= 10 ? "%.1f" : "%.2f", $0) } ?? "—" }

    /// Load per core: the 1-minute load average over the core count, the one figure the card, the machine page, the
    /// alerts, the Live Activity and the web go by (docs/server/machines.md, "What load counts"); nil without a load or
    /// a core count.
    public static func loadPerCore(_ load: Double?, cores: Int?) -> Double? {
        guard let load, let cores, cores > 0 else { return nil }
        return load / Double(cores)
    }

    /// Load per core as every client writes it, one decimal: "1.4" (the web's `perCoreText`).
    public static func perCore(_ v: Double) -> String { String(format: "%.1f", v) }

    /// A count against its limit: "2,666 of 2,666" (the web's `ofLimitLabel`).
    public static func ofLimit(_ used: Int64, _ limit: Int64) -> String {
        String(localized: "\(used.formatted()) of \(limit.formatted()) [Machine Limits]")
    }

    /// "3 d 4 hr", "5 hr 12 min", "8 min".
    public static func uptime(since boot: Date, now: Date = .now) -> String {
        let s = max(0, Int(now.timeIntervalSince(boot)))
        let d = s / 86400, h = s % 86400 / 3600, m = s % 3600 / 60
        if d > 0 { return h > 0 ? String(localized: "\(d)d \(h)h") : String(localized: "\(d)d") }
        if h > 0 { return String(localized: "\(h)h \(m)m [Machine Metrics 204e89]") }
        return String(localized: "\(m) min [Task Views 135d12]")
    }
}
