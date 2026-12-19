import Testing
@testable import PersonaKit

/// Where a streaming reply may stop while it is revealed (`StreamWords`, #26224): never inside a word; Chinese and
/// Japanese a character at a time; punctuation and emoji on their own.
struct StreamWordsTests {
    /// Every place `text` may stop, as what would be shown.
    static func stops(_ text: String) -> [String] {
        text.indices.dropFirst().filter { StreamWords.isBoundary(text, at: $0) }.map { String(text[..<$0]) } + [text]
    }

    @Test func wordsStayWhole() {
        #expect(Self.stops("Hello, world") == ["Hello", "Hello,", "Hello, ", "Hello, world"])
    }

    @Test func apostrophesDotsCommasAndUnderscoresInsideAWordKeepItWhole() {
        #expect(Self.stops("don't") == ["don't"])
        #expect(Self.stops("it\u{2019}s") == ["it\u{2019}s"])
        #expect(Self.stops("e.g") == ["e.g"])
        #expect(Self.stops("3.14") == ["3.14"])
        #expect(Self.stops("1,000") == ["1,000"])
        #expect(Self.stops("snake_case") == ["snake_case"])
        // between words, or at the end, they stand alone
        #expect(Self.stops("a,b") == ["a", "a,", "a,b"])
        #expect(Self.stops("end.") == ["end", "end."])
    }

    @Test func chineseAndJapaneseGoACharacterAtATime() {
        #expect(Self.stops("你好，世界") == ["你", "你好", "你好，", "你好，世", "你好，世界"])
        #expect(Self.stops("カタカナ") == ["カ", "カタ", "カタカ", "カタカナ"])
        #expect(Self.stops("用Swift写") == ["用", "用Swift", "用Swift写"])
    }

    @Test func emojiStandAlone() {
        #expect(Self.stops("ok👍🏽!") == ["ok", "ok👍🏽", "ok👍🏽!"])
    }

    @Test func endGoesOnToTheWordsEndAndTheSpaceAfterIt() {
        let t = "Hello brave world"
        let inBrave = t.index(t.startIndex, offsetBy: 8)
        #expect(t[..<StreamWords.end(of: t, from: inBrave, limit: t.endIndex)] == "Hello brave ")
        // never past the limit
        let brave = t.index(t.startIndex, offsetBy: 6)
        let inHello = t.index(t.startIndex, offsetBy: 2)
        #expect(t[..<StreamWords.end(of: t, from: inHello, limit: brave)] == "Hello ")
        // already between words: only the space after is added
        let afterHello = t.index(t.startIndex, offsetBy: 5)
        #expect(t[..<StreamWords.end(of: t, from: afterHello, limit: t.endIndex)] == "Hello ")
    }

    @Test func aWordLongerThanTheLongestMayBeCut() {
        let hash = String(repeating: "a1", count: 30) // 60 characters, one word
        let i = hash.index(hash.startIndex, offsetBy: 5)
        #expect(StreamWords.end(of: hash, from: i, limit: hash.endIndex) == i)
    }

    @Test func theWordTheTextEndsIn() {
        func trailing(_ s: String) -> String? { StreamWords.trailingWord(of: s).map { String(s[$0...]) } }
        #expect(trailing("Hello wor") == "wor")
        #expect(trailing("version 3.1") == "3.1")
        #expect(trailing("word") == "word")
        #expect(trailing("Hello world.") == nil) // ends outside a word
        #expect(trailing("Hello ") == nil)
        #expect(trailing("你好") == nil) // a character is a whole word
        #expect(trailing(String(repeating: "x", count: 40)) == nil) // too long to wait for
    }
}
