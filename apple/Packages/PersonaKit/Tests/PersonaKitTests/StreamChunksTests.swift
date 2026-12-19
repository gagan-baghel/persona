import Testing
@testable import PersonaKit

/// A streaming reply cut into finished blocks (`StreamChunks`): what is cut stays the same as the text grows, a code
/// fence or an indented continuation is never cut, and the gaps follow the theme's margins.
struct StreamChunksTests {
    @Test func cutsAfterABlankLineOnceTheNextBlockStarts() {
        let parts = StreamChunks.split("## 标题\n\n第一段。\n\n第二段还在写")
        #expect(parts.done == ["## 标题", "第一段。"])
        #expect(parts.tail == "第二段还在写")
    }

    @Test func aBlankLineAtTheEndIsNotACutYet() {
        // The next block has not started: the blank line may still be inside a list or a fence that comes next.
        let parts = StreamChunks.split("第一段。\n\n")
        #expect(parts.done.isEmpty)
        #expect(parts.tail == "第一段。\n\n")
    }

    @Test func neverCutsInsideACodeFence() {
        let text = "看这段：\n\n```swift\nlet a = 1\n\nlet b = 2\n```\n\n后面"
        let parts = StreamChunks.split(text)
        #expect(parts.done == ["看这段：", "```swift\nlet a = 1\n\nlet b = 2\n```"])
        #expect(parts.tail == "后面")
    }

    @Test func keepsAnIndentedContinuationWithItsBlock() {
        let parts = StreamChunks.split("1. 第一项\n\n   接着第一项\n\n后面一段")
        #expect(parts.done == ["1. 第一项\n\n   接着第一项"])
        #expect(parts.tail == "后面一段")
    }

    // The web's rules (`chunks.ts`, #26224).

    @Test func keepsALooseListAndAQuoteInOnePiece() {
        #expect(StreamChunks.split("1. 第一项\n\n   接着第一项\n\n2. 第二项").done.isEmpty)
        #expect(StreamChunks.split("- 一\n\n- 二\n\n+ 三\n\n* 四\n\n5) 五").done.isEmpty)
        let quote = StreamChunks.split("> 一\n\n> 二\n\n后")
        #expect(quote.done == ["> 一\n\n> 二"])
        #expect(quote.tail == "后")
    }

    @Test func aLastLineThatMayBecomeAListItemIsNotCutYet() {
        for last in ["2", "2.", "2)", "-", "*", "+"] {
            #expect(StreamChunks.split("1. 一\n\n" + last).done.isEmpty, "cut before \(last)")
        }
        // once it is more, it is cut as any line
        #expect(StreamChunks.split("一段\n\n2024 年").done == ["一段"])
        #expect(StreamChunks.split("一段\n\n2\n").done == ["一段"]) // no longer the last line
    }

    @Test func neverCutsInsideAFormulaBlock() {
        #expect(StreamChunks.split("前\n\n$$\na\n\nb\n$$\n\n后").done == ["前", "$$\na\n\nb\n$$"])
        #expect(StreamChunks.split("前\n\n\\[\na\n\nb\n\\]\n\n后").done == ["前", "\\[\na\n\nb\n\\]"])
    }

    @Test func referenceDefinitionsAndHTMLBlocksKeepTheWholeText() {
        #expect(StreamChunks.split("看[文档][1]。\n\n下一段\n\n[1]: https://example.com").done.isEmpty)
        #expect(StreamChunks.split("<details>\n\n内容\n\n</details>\n\n后").done.isEmpty)
        #expect(StreamChunks.split("<!-- 注释 -->\n\n后").done.isEmpty)
        // a "<" or "]:" elsewhere does not
        #expect(StreamChunks.split("a < b\n\nc").done == ["a < b"])
        #expect(StreamChunks.split("见 [a]: 不是定义\n\n下一段").done == ["见 [a]: 不是定义"])
        #expect(StreamChunks.split("    <div>\n\n后").done == ["    <div>"]) // indented code, not HTML
        // inside a code fence it is code (the web keeps such a reply whole; MarkdownFenceTests has the longer fence)
        #expect(StreamChunks.split("前\n\n```html\n<div>\n```\n\n后").done == ["前", "```html\n<div>\n```"])
    }

    @Test func crlfLineEnds() {
        let parts = StreamChunks.split("一\r\n\r\n二\r\n\r\n三")
        #expect(parts.done == ["一\r", "二\r"])
        #expect(parts.tail == "三")
    }

    @Test func whatIsCutStaysAsTheTextGrows() {
        let full = "## 看完了\n\n改动没问题。\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n要我留评论吗？"
        var last: [String] = []
        for n in stride(from: 1, through: full.count, by: 3) {
            let done = StreamChunks.split(String(full.prefix(n))).done
            #expect(Array(done.prefix(last.count)) == last, "earlier pieces changed at \(n)")
            last = done
        }
        let all = StreamChunks.split(full)
        #expect((all.done + [all.tail]).joined(separator: "\n\n") == full)
    }

    @Test func gapsAreTheLargerMargin() {
        #expect(StreamChunks.gap(after: "一段", before: "又一段") == 10)
        #expect(StreamChunks.gap(after: "一段", before: "## 标题") == 14)
        #expect(StreamChunks.gap(after: "## 标题", before: "一段") == 6)
        #expect(StreamChunks.gap(after: "| a |\n| 1 |", before: "一段") == 12)
        #expect(StreamChunks.gap(after: "```\ncode\n```", before: "一段") == 12)
    }
}
