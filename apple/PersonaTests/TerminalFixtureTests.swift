import Foundation
import Testing
@testable import Persona

@MainActor
struct TerminalFixtureTests {
    private static let counts = [
        "batching": 6, "grid": 22, "key_names": 10, "keys": 72, "modifiers": 9, "paste": 7,
        "recorded": 1, "scroll_detection": 14, "scrollback": 5, "styles": 4, "typed": 10, "widths": 13, "wrap": 20,
    ]

    @Test func sharedLegacyContract() throws {
        let source = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "spec/fixtures/terminal")
        let bundled = Bundle(for: TerminalFixtureBundle.self).resourceURL?.appending(path: "terminal")
        let folder = [bundled, source].compactMap { $0 }.first { FileManager.default.fileExists(atPath: $0.path) }
        let resolved = try #require(folder)
        let files = try FileManager.default.contentsOfDirectory(at: resolved, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "json" }.sorted { $0.lastPathComponent < $1.lastPathComponent }
        #expect(Set(files.map { $0.deletingPathExtension().lastPathComponent }) == Set(Self.counts.keys))
        var names = Set<String>()
        var exact = 0
        var differences = 0
        for file in files {
            let document = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? JSON)
            #expect(document["schema_version"] as? Int == 1)
            let kind = try #require(Kind(rawValue: try document.value("kind")))
            let cases: [JSON] = try document.value("cases")
            #expect(cases.count == Self.counts[file.deletingPathExtension().lastPathComponent])
            var fileExact = 0
            for fixture in cases {
                let name: String = try fixture.value("name")
                #expect(names.insert(name).inserted)
                let actual = try replay(kind, input: fixture.value("input"))
                let expected: JSON = try fixture.value("expected")
                let fields = try mismatches(actual, expected)
                #expect(fields.isEmpty, "\(file.lastPathComponent)/\(name) differs in \(fields)")
                if fields.isEmpty { fileExact += 1 }
            }
            exact += fileExact
            differences += cases.count - fileExact
            print("Legacy terminal fixtures \(file.lastPathComponent): \(fileExact) exact, \(cases.count - fileExact) delta")
        }
        #expect(names.count == 193)
        #expect(exact == 193 && differences == 0)
        print("Legacy terminal fixtures: \(exact) exact, \(differences) delta across \(files.count) files")
    }

    @Test func publishedLegacyQuirksRemainExplicit() {
        let edge = TerminalGrid(cols: 4, rows: 2)
        edge.feed("abcd中X") // i18n-ignore
        #expect(edge.lines.map(TerminalGrid.plain) == ["abcd", ""])
        #expect(edge.cursorCol == 4 && edge.cursorRow == 0)

        let alternate = TerminalGrid(cols: 8, rows: 1)
        alternate.feed("ab\u{1B}[?1049hX\u{1B}[?1049lY")
        #expect(TerminalGrid.plain(alternate.lines[0]) == "abXY")

        let erase = TerminalGrid(cols: 6, rows: 1)
        erase.feed("中文\u{1B}[1;2H\u{1B}[X") // i18n-ignore
        #expect(erase.lines[0].map(\.width) == [2, 1, 2, 0])
        #expect(erase.lines[0][1] == .blank)

        let splitUTF8 = TerminalGrid(cols: 8, rows: 1)
        splitUTF8.feed(Data([0xE4]))
        #expect(splitUTF8.lines[0].map(\.text) == ["\u{FFFD}"])
        splitUTF8.feed(Data([0xB8, 0xAD]))
        #expect(splitUTF8.lines[0].map(\.text) == Array(repeating: "\u{FFFD}", count: 3))
    }

    private enum Kind: String {
        case grid, ansiRows = "ansi_rows", width, wrap, key, encode, paste, typed, modifiers, batch
    }

    private func replay(_ kind: Kind, input: JSON) throws -> JSON {
        switch kind {
        case .grid:
            let grid = TerminalGrid(cols: try input.value("cols"), rows: try input.value("rows"))
            let frames: [JSON] = try input.value("frames")
            let steps = try frames.map { frame -> JSON in
                if let size = frame["reset"] as? JSON {
                    grid.reset(cols: try size.value("cols"), rows: try size.value("rows"))
                }
                let old = grid.lines
                if let vt = frame["vt"] as? String {
                    grid.feed(vt)
                } else {
                    let base64: String = try frame.value("base64")
                    grid.feed(try #require(Data(base64Encoded: base64)))
                }
                var step = Self.serialize(grid.lines, cols: grid.cols)
                step["cols"] = grid.cols
                step["rows"] = grid.rows
                step["cursor"] = ["row": grid.cursorRow, "col": grid.cursorCol, "visible": grid.cursorVisible]
                step["scrolled"] = TerminalGrid.scrolled(from: old, to: grid.lines)
                return step
            }
            return ["steps": steps]
        case .ansiRows:
            return Self.serialize(TerminalGrid.rows(fromANSI: try input.value("text")))
        case .width:
            return ["width": TerminalGrid.width(try character(in: input))]
        case .wrap:
            let rows = TerminalGrid.rows(fromANSI: try input.value("ansi"))
            let cursor = try (input["cursor"] as? JSON).map { (row: try $0.value("row") as Int, col: try $0.value("col") as Int) }
            let perLine: Int = try input.value("per_line")
            let wrap: Bool = try input.value("wrap")
            let lines = TerminalWrap.lines(rows, cursor: cursor, perLine: perLine, wrap: wrap)
            var layout = TerminalLineLayout()
            #expect(layout.lines(rows, cursor: cursor, perLine: perLine, wrap: wrap) == lines)
            return ["lines": lines.map { ["row": $0.row, "from": $0.from, "to": $0.to, "indent": $0.indent] }]
        case .key:
            let name = try armedModifiers(input).apply(input.value("key"))
            var output = Self.bytes(TerminalKeyBytes.encode(name))
            output["name"] = name
            return output
        case .encode:
            return Self.bytes(TerminalKeyBytes.encode(try input.value("name")))
        case .paste:
            return Self.bytes(TerminalKeyBytes.text(try input.value("text")))
        case .typed:
            let typed = try armedModifiers(input).typed(character(in: input))
            return ["key": typed.key as Any? ?? NSNull(), "text": typed.text as Any? ?? NSNull()]
        case .modifiers:
            return try modifierActions(input)
        case .batch:
            return try batch(input)
        }
    }

    private func character(in input: JSON) throws -> Character {
        let text: String = try input.value("character")
        #expect(text.count == 1)
        return try #require(text.first)
    }

    private func armedModifiers(_ input: JSON) throws -> TerminalModifiers {
        var modifiers = TerminalModifiers()
        let names: [String] = try input.value("modifiers")
        for name in names { modifiers[try modifier(name)] = .once }
        return modifiers
    }

    private func modifier(_ name: String) throws -> TerminalModifiers.Key {
        try #require(TerminalModifiers.Key.allCases.first { String(describing: $0) == name })
    }

    private func modifierActions(_ input: JSON) throws -> JSON {
        var modifiers = TerminalModifiers()
        let probe: String = try input.value("probe_key")
        let actions: [JSON] = try input.value("actions")
        return ["steps": try actions.map { action -> JSON in
            let operation: String = try action.value("op")
            switch operation {
            case "tap": modifiers.tap(try modifier(action.value("modifier")), quick: try action.value("quick"))
            case "hold": modifiers.hold(try modifier(action.value("modifier")))
            case "release": modifiers.release(try modifier(action.value("modifier")))
            case "pressed": modifiers.pressed()
            default: throw FixtureError.invalidField("op")
            }
            return [
                "ctrl": String(describing: modifiers.ctrl), "alt": String(describing: modifiers.alt),
                "shift": String(describing: modifiers.shift), "active": modifiers.active, "applied": modifiers.apply(probe),
            ]
        }]
    }

    private func batch(_ input: JSON) throws -> JSON {
        var batcher = KeyBatcher()
        let events: [JSON] = try input.value("events")
        for event in events {
            if let text = event["text"] as? String { batcher.push(.text(text)) }
            else { batcher.push(.key(try event.value("key"))) }
        }
        var requests: [JSON] = []
        while let request = batcher.take() {
            requests.append(["keys": request.keys, "text": request.text])
        }
        return ["requests": requests, "empty": batcher.isEmpty]
    }

    private static func bytes(_ text: String?) -> JSON {
        guard let text else { return ["bytes": NSNull(), "utf8": NSNull()] }
        return ["bytes": text, "utf8": text.utf8.map(Int.init)]
    }

    private static func serialize(_ rows: [TermRow], cols: Int? = nil) -> JSON {
        var widths: [[Int]] = []
        var styleRuns: [JSON] = []
        var text: [String] = []
        for (rowIndex, row) in rows.enumerated() {
            for (col, cell) in row.enumerated() where cell.width != 1 {
                widths.append([rowIndex, col, Int(cell.width)])
            }
            var start = 0
            while start < row.count {
                let style = row[start].style
                var end = start + 1
                while end < row.count, row[end].style == style { end += 1 }
                if style != .plain {
                    styleRuns.append(["row": rowIndex, "from": start, "to": end, "style": serialize(style)])
                }
                start = end
            }
            let padding = String(repeating: " ", count: max(0, (cols ?? row.count) - row.count))
            text.append(row.map { $0.width == 0 ? "\u{FFF0}" : $0.text }.joined() + padding)
        }
        return ["text": text, "row_lengths": rows.map(\.count), "wide_cells": widths, "style_runs": styleRuns]
    }

    private static func serialize(_ style: TermStyle) -> JSON {
        func color(_ value: TermColor) -> JSON? {
            switch value {
            case .standard: nil
            case .indexed(let index): ["indexed": Int(index)]
            case .rgb(let r, let g, let b): ["rgb": [Int(r), Int(g), Int(b)]]
            }
        }
        var result: JSON = [:]
        result["fg"] = color(style.fg)
        result["bg"] = color(style.bg)
        result["link"] = style.link
        let flags = ["bold": style.bold, "dim": style.dim, "italic": style.italic, "underline": style.underline,
                     "inverse": style.inverse, "strike": style.strike, "hidden": style.hidden]
        for (name, enabled) in flags where enabled { result[name] = true }
        return result
    }

    private func mismatches(_ actual: JSON, _ expected: JSON) throws -> [String] {
        let keys = Set(actual.keys).union(expected.keys).sorted()
        return try keys.filter { key in
            guard let left = actual[key], let right = expected[key] else { return true }
            let options: JSONSerialization.WritingOptions = [.sortedKeys, .fragmentsAllowed]
            return try JSONSerialization.data(withJSONObject: left, options: options)
                != JSONSerialization.data(withJSONObject: right, options: options)
        }
    }
}

private final class TerminalFixtureBundle {}
private typealias JSON = [String: Any]

private enum FixtureError: Error {
    case invalidField(String)
}

private extension Dictionary where Key == String, Value == Any {
    func value<T>(_ key: String) throws -> T {
        guard let value = self[key] as? T else { throw FixtureError.invalidField(key) }
        return value
    }

}
