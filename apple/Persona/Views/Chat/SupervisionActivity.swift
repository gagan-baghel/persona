import Foundation
import PersonaWire

/// Display data for the supervision prompt envelope shared with the Web client in Phase 1.
nonisolated final class SupervisionActivity: Sendable {
    enum Status: Equatable, Sendable {
        case processing, handled, stopped
    }

    struct Task: Equatable, Sendable {
        var title: String
        var id: String?
        var url: URL?
        var signal: String
        var estimatedMinutes: Int?
        var machine: String?
        var session: String?
        var originID: String?
        var originTitle: String?
        var originURL: URL?
        var sections: [Section]

        var trigger: String {
            if let estimatedMinutes {
                return String(localized: "Estimated check-in reached (\(estimatedMinutes) min)")
            }
            return Self.signals[signal] ?? String(localized: "Task update [Supervision Activity]")
        }

        // The signal strings belong to the hub prompt envelope. Localize their display labels independently.
        private static let signals: [String: String] = [
            "all_stopped": String(localized: "All agents stopped [Supervision Trigger]"),
            "ask": String(localized: "Agent asked a question [Supervision Trigger]"),
            "check": String(localized: "Scheduled check [Supervision Trigger]"),
            "decision_reply": String(localized: "You replied to the Agent [Supervision Trigger]"),
            "estimate_due": String(localized: "Estimated check-in reached [Supervision Trigger]"),
            "failed": String(localized: "Agent couldn’t start [Supervision Trigger]"),
            "idle": String(localized: "Agent stopped before finishing [Supervision Trigger]"),
            "inbox": String(localized: "New message about this task [Supervision Trigger]"),
            "interrupted": String(localized: "Agent was interrupted [Supervision Trigger]"),
            "needs_you": String(localized: "Waiting for an answer [Supervision Trigger]"),
            "no_progress": String(localized: "No progress [Supervision Trigger]"),
            "orphaned": String(localized: "No Agent is working on this [Supervision Trigger]"),
            "overdue": String(localized: "Past the agreed time [Supervision Trigger]"),
            "park_decided": String(localized: "Decision received while on hold [Supervision Trigger]"),
            "parked_due": String(localized: "Time to check a task on hold [Supervision Trigger]"),
            "parked_summary": String(localized: "Tasks still on hold [Supervision Trigger]"),
            "pr_conflict": String(localized: "Pull request has a merge conflict [Supervision Trigger]"),
            "pr_event": String(localized: "Pull request updated [Supervision Trigger]"),
            "pr_merged": String(localized: "Pull request merged [Supervision Trigger]"),
            "report": String(localized: "Agent sent an update [Supervision Trigger]"),
            "review": String(localized: "Ready for review [Supervision Trigger]"),
            "review_nudge": String(localized: "Still waiting for review [Supervision Trigger]"),
            "stalled": String(localized: "No recent progress [Supervision Trigger]"),
            "started": String(localized: "Agent started after a retry [Supervision Trigger]"),
            "stuck": String(localized: "Agent needs help [Supervision Trigger]"),
            "timed_out": String(localized: "Agent stopped after a timeout [Supervision Trigger]"),
            "todo_ready": String(localized: "Ready to start [Supervision Trigger]"),
            "unjudged": String(localized: "Agent stopped, result unconfirmed [Supervision Trigger]"),
        ]
    }

    struct Section: Equatable, Sendable {
        enum Kind: Equatable, Sendable {
            case report, latest, question, evidence

            var title: LocalizedStringResource {
                switch self {
                case .report: "Agent report [Supervision Activity]"
                case .latest: "Last message from the Agent [Supervision Activity]"
                case .question: "Waiting for an answer [Supervision Activity]"
                case .evidence: "Evidence [Supervision Activity]"
                }
            }
        }

        var kind: Kind
        var text: String
    }

    /// A digest as tasks. A stored one was too long to deliver whole: the hub kept it, and the conversation holds its
    /// header and a summary whose excerpt is the digest's start (server/internal/assistant/event_payload_relay.go).
    struct Prompt: Equatable, Sendable {
        /// How many tasks the digest's title counts.
        var count: Int
        /// Every task, or for a stored digest the ones its kept start holds: fewer than `count` when the rest were cut.
        var tasks: [Task]
        var stored: Bool
    }

    /// A digest no reader understands, as words: its title, the text after the envelope written for the model with
    /// no context blocks or markers, and a stored summary's excerpt in place of its JSON line (`stored` then).
    struct Words: Equatable, Sendable {
        var title: String?
        var text: String
        var stored: Bool
    }

    let item: Item
    let status: Status
    let prompt: Prompt?
    var tasks: [Task]? { prompt?.tasks }
    let modelName: String?
    let title: String
    let sourceConversation: String?
    let rawText: String
    let contexts: [ContextRef]

    init(item: Item, status: Status, modelName: String?, sourceConversation: String?) {
        self.item = item
        self.status = status
        self.sourceConversation = sourceConversation
        self.modelName = modelName
        let injected = Injected.of(item)
        let raw = injected?.detail.flatMap { $0.isEmpty ? nil : $0 } ?? item.text ?? injected?.line ?? ""
        prompt = Self.read(raw)
        let context = ContextRef.parse(raw)
        rawText = context.rest
        contexts = context.refs
        // A stored digest may list only its first tasks: the title counts them all.
        if let prompt, prompt.count > 1 {
            title = String(localized: "Check \(prompt.count) tasks")
        } else if let task = prompt?.tasks.first {
            title = task.signal == "review"
                ? String(localized: "Review “\(task.title)” [Supervision Activity]")
                : "\(task.title) · \(task.trigger)"
        } else {
            title = String(localized: "Check progress [Supervision Activity]")
        }
    }

    init(round input: SupervisionActivity, status: Status, modelName: String?, summary: String?) {
        item = input.item
        self.status = status
        prompt = input.prompt
        self.modelName = modelName ?? input.modelName
        title = summary ?? input.title
        sourceConversation = input.sourceConversation
        rawText = input.rawText
        contexts = input.contexts
    }

    private static let memo = TextMemo<Prompt?>(limit: 128)

    /// The tasks of a supervision digest (a stored one's may be only its first), or nil when it is not one.
    static func parse(_ raw: String) -> [Task]? {
        read(raw)?.tasks
    }

    /// An incomplete or unfamiliar frame is not read: the caller shows its words (`words(_:)`).
    static func read(_ raw: String) -> Prompt? {
        memo(raw) { readFrame($0) }
    }

    // Older hubs persist the same Chinese frame. These literals are provenance/field markers from the wire.
    private static let header = try! NSRegularExpression(pattern: #"^📋 督办：你派出去的任务有 (\d+) 个要你处理$"#) // i18n-ignore
    private static let intro = "（这是 Persona 的督办消息，不是用户发的。" // i18n-ignore
    private static let marker = try! NSRegularExpression(pattern: #"^<persona-supervision level="(?:info|triage|user)"\s*/>$"#)
    // A task with several signals in one digest (prompt_context_dedup, #24136) has no signal in its line: each comes on a
    // "   - signal=…：" line under it, with that signal's reason.
    private static let entry = try! NSRegularExpression(pattern: #"^(?<index>\d+)\. (?:任务)?「(?<title>.+?)」（(?:(?<id>[\w:-]+)(?:，(?=signal=)|(?=[，）])))?(?:signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?)?(?:，audience=[a-z_]+)?(?:，链接 (?<url>[^\s，]+?))?(?:，来源对话：(?:「(?<originTitle>.*?)」（(?<namedOrigin>[\w.:-]+)）|(?<origin>[\w.:-]+))(?:，链接 (?<originURL>[^\s，]+?))?)?）：(?<reason>.*)$"#) // i18n-ignore
    private static let agent = try! NSRegularExpression(pattern: #"(?:；在 (?<machine>[^；\n]+?))?(?: session_id=(?<session>[\w.:-]+))?(?:；已返工 \d+ 轮)?$"#) // i18n-ignore
    private static let estimate = try! NSRegularExpression(pattern: #"预估 (\d+) 分钟|\bexpected (\d+) minutes?\b|見積もりは (\d+) 分"#) // i18n-ignore
    private static let groupedSignal = try! NSRegularExpression(pattern: #"^   - signal=(?<signal>[a-z][a-z0-9_]*)(?:\+report)?：(?<reason>.*)$"#) // i18n-ignore
    private static let roundMarker = try! NSRegularExpression(pattern: #"^<persona-supervision-round\s*/>$"#)
    private static let markupLine = try! NSRegularExpression(pattern: #"^<persona-supervision(?:-round)?(?:\s[^>\n]*)?\s*/>$"#)
    private static let eventID = try! NSRegularExpression(pattern: #"^event_[A-Za-z0-9_-]{6,64}$"#)
    private static let promptMarkers = try! NSRegularExpression(pattern: #"(?m)^<persona-supervision(?:-round)?(?: [^>\n]+)?\s*/>$"#)
    private static let prURL = try! NSRegularExpression(pattern: #"https?://[^\s、，（）()<>]+/pull/\d+\b"#, options: .caseInsensitive) // i18n-ignore

    /// Hidden context lines also delimit the visible fields so their payload doesn't leak into a report.
    private static let sections: [(NSRegularExpression, Section.Kind?, Int)] = [
        (try! NSRegularExpression(pattern: #"^最初的要求（[^）]* 用户原话）："#), nil, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^它说："#), .report, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^- signal=[a-z][a-z0-9_]*(?:\+report)?："#), nil, 3), // i18n-ignore: a grouped task's next signal
        (try! NSRegularExpression(pattern: #"^Agent 最后说的："#), .latest, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^它在问："#), .question, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^- 卡片 interaction_id=[^\s（]+（.*）："#), .question, 5), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^它给的证据："#), .evidence, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^它交回的文件（.*）："#), nil, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^它自己填的收尾记录（.*?）："#), .report, 3), // i18n-ignore
        (try! NSRegularExpression(pattern: #"^(?:验收标准用 todo_get|验收标准：|所属需求：|已满足前置：|待办备注|这件事的由来|范围调整时已去掉的标准|上次结论|收件箱事件|后台督办对话推荐|leader 推荐|当时发给用户的决定|这个任务已经定下的事|启动标签最后几行|还能重试|独立评审|只读漂移检查参考)"#), nil, 3), // i18n-ignore
    ]

    private static func readFrame(_ raw: String) -> Prompt? {
        guard MessageSource.permitsSupervisionFrame(raw) else { return nil }
        let lines = HubNaming.stripLeadingContextBlocks(raw).trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        guard lines.count > 2, lines[1].hasPrefix(intro), let head = match(header, lines[0]),
              let number = capture(head.range(at: 1), in: lines[0]), let count = Int(number), count > 0,
              let marker = lines.indices.dropFirst(2).first(where: { match(Self.marker, lines[$0]) != nil }) else { return nil }
        let rest = Array(lines[(marker + 1)...])
        if let tasks = readTasks(rest, stored: false), tasks.count == count {
            return Prompt(count: count, tasks: tasks, stored: false)
        }
        // Stored: the header, then the hub's summary of the kept text, whose excerpt is the digest's start.
        let summary = rest.filter { match(roundMarker, $0) == nil }.joined(separator: "\n")
        guard let event = storedEvent(summary), event.source == "supervision",
              let tasks = readTasks(event.excerpt.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n"), stored: true),
              !tasks.isEmpty, tasks.count <= count else { return nil }
        return Prompt(count: count, tasks: tasks, stored: true)
    }

    private static func readTasks(_ input: [String], stored: Bool) -> [Task]? {
        // A stored digest's kept start ends wherever its byte budget did, usually inside a line (the whole text is at
        // least four times the budget). A cut line is kept only for a task's title and signal; any other is dropped, so
        // a half link or a half report never shows. A task whose cut line misses even its signal is left out.
        var lines = input
        var cut = -1
        if stored, let tail = lines.last {
            if match(entry, tail) != nil || match(groupedSignal, tail) != nil { cut = lines.count - 1 } else { lines.removeLast() }
        }
        let entries = lines.indices.compactMap { index in match(entry, lines[index]).map { (index, $0) } }
        var tasks: [Task] = []
        for (offset, entry) in entries.enumerated() {
            let (index, fields) = entry
            func value(_ name: String) -> String? { capture(fields.range(withName: name), in: lines[index]) }
            guard value("index").flatMap(Int.init) == offset + 1, let title = value("title") else { return nil }
            let end = offset + 1 < entries.count ? entries[offset + 1].0 : lines.count
            let body = lines[(index + 1)..<end]
            let grouped = value("signal") == nil ? body.first.flatMap { line in match(groupedSignal, line).map { (line, $0) } } : nil
            guard let signal = value("signal") ?? grouped.flatMap({ capture($0.1.range(withName: "signal"), in: $0.0) }) else {
                if index == cut { break }
                return nil
            }
            let marks = body.indices.compactMap { sectionStart(body[$0], index: $0) }
            let summary: String
            if let grouped {
                summary = capture(grouped.1.range(withName: "reason"), in: grouped.0) ?? ""
            } else {
                let reasonLines = [value("reason") ?? ""] + (stored ? [] : Array(body.prefix(upTo: marks.first?.index ?? body.endIndex)))
                summary = reasonLines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            }
            // A cut reason can end inside a computer's name, a session id or a pull request's number: none of them is read.
            let whole = (grouped == nil ? index : index + 1) != cut
            let location = whole ? match(agent, summary) : nil
            let minutes = (signal == "estimate_due" ? match(estimate, summary) : nil).flatMap { match in
                (1...3).lazy.compactMap { capture(match.range(at: $0), in: summary).flatMap(Int.init) }.first
            }
            var details = readSections(body, marks: marks)
            if whole, signal == "pr_merged" {
                let urls = prURL.matches(in: summary, range: NSRange(summary.startIndex..., in: summary))
                    .compactMap { webURL(capture($0.range, in: summary)) }
                var seen: Set<URL> = []
                let links = urls.filter { seen.insert($0).inserted }.map { "- " + $0.absoluteString }
                if !links.isEmpty { details.append(Section(kind: .evidence, text: links.joined(separator: "\n"))) }
            }
            tasks.append(Task(title: title, id: value("id"), url: webURL(value("url")), signal: signal, estimatedMinutes: minutes,
                              machine: location.flatMap { capture($0.range(withName: "machine"), in: summary) },
                              session: location.flatMap { capture($0.range(withName: "session"), in: summary) },
                              originID: value("namedOrigin") ?? value("origin"), originTitle: value("originTitle"),
                              originURL: webURL(value("originURL")), sections: details))
        }
        return tasks
    }

    private struct StoredEvent {
        var title: String
        var source: String
        var excerpt: String
    }

    /// One complete system-event summary the hub writes for a payload it kept (event_payload.go summarizeSystemEvent),
    /// read as strictly as the Web reads it (system-event-summary.ts): nothing else passes for one.
    private static func storedEvent(_ text: String) -> StoredEvent? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("{"), trimmed.hasSuffix("}"), trimmed.contains("\"event_id\""), trimmed.contains("\"expand_event\""),
              let object = try? JSONSerialization.jsonObject(with: Data(trimmed.utf8)) as? [String: Any],
              Set(object.keys).isSubset(of: ["title", "source", "status", "excerpt", "url", "event_id", "expand_event"]),
              let title = object["title"] as? String, let source = object["source"] as? String, object["status"] is String,
              let excerpt = object["excerpt"] as? String, object["url"] == nil || object["url"] is String,
              let id = object["event_id"] as? String, match(eventID, id) != nil,
              let expand = object["expand_event"] as? [String: Any], Set(expand.keys).isSubset(of: ["id", "offset"]),
              expand["id"] as? String == id else { return nil }
        let event = StoredEvent(title: title.trimmingCharacters(in: .whitespacesAndNewlines),
                                source: source.trimmingCharacters(in: .whitespacesAndNewlines),
                                excerpt: excerpt.trimmingCharacters(in: .whitespacesAndNewlines))
        return event.title.isEmpty && event.excerpt.isEmpty && event.source.isEmpty ? nil : event
    }

    private static let wordsMemo = TextMemo<Words>(limit: 128)

    /// A digest no reader understands (or any other text) as words for a person; see `Words`.
    static func words(_ raw: String) -> Words {
        wordsMemo(raw) { raw in
            var lines = HubNaming.stripContextBlocks(raw).trimmingCharacters(in: .whitespacesAndNewlines)
                .replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
            var title: String?
            if let first = lines.first, match(header, first) != nil {
                title = first
                let envelope = lines.indices.prefix(7).dropFirst().last(where: { match(markupLine, lines[$0].trimmingCharacters(in: .whitespaces)) != nil })
                lines = Array(lines.dropFirst(envelope.map { $0 + 1 } ?? (lines.count > 1 && lines[1].hasPrefix(intro) ? 2 : 1)))
            }
            var stored = false
            let kept = lines.compactMap { line -> String? in
                if match(markupLine, line.trimmingCharacters(in: .whitespaces)) != nil { return nil }
                guard let event = storedEvent(line) else { return line }
                stored = true
                if title == nil, !event.title.isEmpty { title = event.title }
                return event.excerpt
            }
            let text = kept.joined(separator: "\n").replacingOccurrences(of: #"\n{3,}"#, with: "\n\n", options: .regularExpression)
                .trimmingCharacters(in: .whitespacesAndNewlines)
            return Words(title: title, text: text, stored: stored)
        }
    }

    private static let bareLink = try! NSRegularExpression(pattern: #"(^|[^\x21-\x7e]|[\s(])(https?://[\x21-\x7e]+)"#)
    private static let lastSegment = 24

    /// A long web address as a short label: its host and last path segment ("example.com/…/report").
    static func shortLinkLabel(_ url: URL) -> String {
        let host = (url.host ?? "").replacingOccurrences(of: #"^www\."#, with: "", options: .regularExpression)
        let parts = url.path.split(separator: "/").map(String.init)
        guard var last = parts.last, !last.isEmpty else { return host }
        if last.count > lastSegment { last = String(last.prefix(lastSegment - 1)) + "…" }
        return parts.count == 1 && url.query == nil ? host + "/" + last : host + "/…/" + last
    }

    private static let linksMemo = TextMemo<String>(limit: 128)

    /// Bare web addresses written as Markdown links with short labels; lines of code and written links stay as they are.
    /// Memoized: a row's `body` asks for it on every redraw.
    static func shortLinks(_ md: String) -> String {
        guard md.contains("://") else { return md }
        return linksMemo(md) { md in md.components(separatedBy: "\n").map { line in
            if line.hasPrefix("    ") || line.hasPrefix("\t") || line.contains("`") { return line }
            var out = ""
            var cursor = line.startIndex
            for found in bareLink.matches(in: line, range: NSRange(line.startIndex..., in: line)) {
                guard let range = Range(found.range(at: 2), in: line), range.lowerBound >= cursor else { continue }
                if let pre = Range(found.range(at: 1), in: line), line[pre] == "(", pre.lowerBound > line.startIndex,
                   line[line.index(before: pre.lowerBound)] == "]" { continue } // [words](url)
                var href = String(line[range])
                while let tail = href.last, ".,;:!?'\"*_~".contains(tail) { href.removeLast() }
                while href.hasSuffix(")"), href.filter({ $0 == "(" }).count < href.filter({ $0 == ")" }).count { href.removeLast() }
                guard !href.contains("<"), !href.contains(">"), let url = webURL(href) else { continue }
                let label = shortLinkLabel(url).replacingOccurrences(of: "[", with: "\\[").replacingOccurrences(of: "]", with: "\\]")
                out += line[cursor..<range.lowerBound] + "[\(label)](<\(href)>)"
                cursor = line.index(range.lowerBound, offsetBy: href.count)
            }
            return out + line[cursor...]
        }.joined(separator: "\n") }
    }

    private struct SectionStart {
        var index: Int
        var kind: Section.Kind?
        var indent: Int
        var firstLine: String
    }

    private static func sectionStart(_ line: String, index: Int) -> SectionStart? {
        guard line.hasPrefix("   ") else { return nil }
        let content = String(line.dropFirst(3))
        for (pattern, kind, indent) in sections {
            if let result = match(pattern, content), let prefix = Range(result.range, in: content) {
                return SectionStart(index: index, kind: kind, indent: indent, firstLine: String(content[prefix.upperBound...]))
            }
        }
        return nil
    }

    private static func readSections(_ body: ArraySlice<String>, marks: [SectionStart]) -> [Section] {
        marks.enumerated().compactMap { offset, mark in
            guard let kind = mark.kind else { return nil }
            let end = offset + 1 < marks.count ? marks[offset + 1].index : body.endIndex
            let pad = String(repeating: " ", count: mark.indent)
            let rest = body[(mark.index + 1)..<end].map { $0.hasPrefix(pad) ? String($0.dropFirst(mark.indent)) : $0 }
            let raw = HubNaming.stripContextBlocks(([mark.firstLine] + rest).joined(separator: "\n"))
            let text = promptMarkers.stringByReplacingMatches(in: raw, range: NSRange(raw.startIndex..., in: raw), withTemplate: "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty ? nil : Section(kind: kind, text: text)
        }
    }

    private static func match(_ regex: NSRegularExpression, _ text: String) -> NSTextCheckingResult? {
        regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text))
    }

    private static func capture(_ range: NSRange, in text: String) -> String? {
        Range(range, in: text).map { String(text[$0]) }
    }

    private static func webURL(_ text: String?) -> URL? {
        guard let text, let url = URL(string: text), url.host?.isEmpty == false,
              url.scheme == "https" || url.scheme == "http" else { return nil }
        return url
    }
}
