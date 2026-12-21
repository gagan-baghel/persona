import PersonaKit
import Testing

struct QueuedRelayTests {
    @Test func parsesQuietDeferredAndOrdinaryHubPrefixesAndKeepsBody() throws {
        let body = "来自「早报」（不唤醒）：第一行\n第二行"
        let quiet = try #require(QueuedRelay("来自「  日报  」（不唤醒）：\(body)"))
        #expect(quiet.source == "日报")
        #expect(quiet.text == body)
        #expect(quiet.delivery == .quiet)
        #expect(quiet.noWake)
        #expect(!quiet.deferred)

        let deferredBody = "来自「早报」（稍后唤醒）：第一行\n第二行"
        let deferred = try #require(QueuedRelay("来自「  日报  」（稍后唤醒）：\(deferredBody)"))
        #expect(deferred.source == "日报")
        #expect(deferred.text == deferredBody)
        #expect(deferred.delivery == .deferred)
        #expect(deferred.noWake)
        #expect(deferred.deferred)

        let ordinaryWithQuietBody = try #require(QueuedRelay("来自「日报」：\(body)"))
        #expect(ordinaryWithQuietBody.source == "日报")
        #expect(ordinaryWithQuietBody.text == body)
        #expect(ordinaryWithQuietBody.delivery == .normal)
        #expect(!ordinaryWithQuietBody.noWake)
        #expect(!ordinaryWithQuietBody.deferred)

        let ordinaryWithDeferredBody = try #require(QueuedRelay("来自「日报」：\(deferredBody)"))
        #expect(ordinaryWithDeferredBody.source == "日报")
        #expect(ordinaryWithDeferredBody.text == deferredBody)
        #expect(ordinaryWithDeferredBody.delivery == .normal)
        #expect(!ordinaryWithDeferredBody.noWake)
        #expect(!ordinaryWithDeferredBody.deferred)
    }

    @Test func endsTitleAtFirstClosingDelimiterSoQuotedBodyStaysWhole() throws {
        let quoted = try #require(QueuedRelay("来自「主对话」：「用户追加：『看下日程』」：请处理"))
        #expect(quoted.source == "主对话")
        #expect(quoted.text == "「用户追加：『看下日程』」：请处理")
        #expect(quoted.delivery == .normal)
        #expect(!quoted.noWake)

        let multiline = try #require(QueuedRelay("来自「主对话」（稍后唤醒）：第一行\n第二行\n"))
        #expect(multiline.source == "主对话")
        #expect(multiline.text == "第一行\n第二行\n")
        #expect(multiline.delivery == .deferred)
    }

    @Test func keepsNoticesEmptyTitlesAndMalformedLabelsUnparsed() {
        #expect(QueuedRelay("督办消息") == nil)
        #expect(QueuedRelay("日报的通知") == nil)
        #expect(QueuedRelay("请看 来自「主对话」：不在开头") == nil)
        #expect(QueuedRelay("请看 来自「主对话」（稍后唤醒）：不在开头") == nil)
        #expect(QueuedRelay("来自「」：内容") == nil)
        #expect(QueuedRelay("来自「  」：内容") == nil)
        #expect(QueuedRelay("来自「」（不唤醒）：来自「日报」：内容") == nil)
        #expect(QueuedRelay("来自「  」（稍后唤醒）：内容") == nil)
        #expect(QueuedRelay("来自「日报」（未知标记）：内容") == nil)
        #expect(QueuedRelay("来自「第一行\n第二行」（不唤醒）：内容") == nil)
        #expect(QueuedRelay("来自「日报」没有冒号") == nil)
    }
}
