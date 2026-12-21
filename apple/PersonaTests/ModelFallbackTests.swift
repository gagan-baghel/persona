import Foundation
import Testing
@testable import Persona
import PersonaWire

/// An upstream refusal and its fallback model (#2528, #4489): what is read (never an older hub's record line), where the
/// refusal's line goes, what the card above the composer says and offers, and a refused going back in words. The
/// tests run in zh-Hans.
@MainActor
struct ModelFallbackTests {
    private let refusal = #"{"subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","fallback_model":"claude-sonnet-5-5","category":"cyber","scope":"session","explanation":"The upstream provider declined this request.","text":"Claude Code is unable to respond to this request with claude-opus-5-5.","raw":"{\"type\":\"system\",\"secret\":\"x\"}"}"#

    private func session(_ extra: String) throws -> Session {
        let json = #"{"machine_id":"m","session_id":"s","title":"t","cwd":"/w","status":"done","state":"idle","agent":"claude"\#(extra)}"#
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    @Test func agyLimitUsesExecutionComputerAndOnlyAssistantGetsAHandoff() throws {
        var source = try session(#","turn_error_kind":"usage_limit","launcher":"agy@work","execution_machine_id":"other""#)
        let account = try #require(AgyQuotaNotice.exhaustedAccount(source))
        #expect(account.machine.id == "other" && account.launcher == "agy@work")
        #expect(!AgyQuotaNotice.usesHandoff(source, main: nil))
        #expect(AgyQuotaNotice.usesHandoff(source, main: source.key))
        source.assistant = true
        #expect(AgyQuotaNotice.usesHandoff(source, main: nil))
        source.launcher = "agy"
        #expect(AgyQuotaNotice.applies(to: source))
        source.turnErrorKind = "timeout"
        #expect(!AgyQuotaNotice.applies(to: source))
    }

    private func item(_ seq: Int, _ kind: ItemKind, role: String, text: String?) -> Item {
        Item(id: "\(seq)#0", seq: seq, ts: nil, role: role, kind: kind, text: text, toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
    }

    @Test func aRefusalIsReadWithoutTheRecordLine() throws {
        let json = #"{"id":"n","seq":2,"role":"system","kind":"notice","text":"{\"type\":\"system\",\"secret\":\"x\"}","model_refusal":\#(refusal)}"#
        let it = try JSON.decoder.decode(Item.self, from: Data(json.utf8)).publicRefusal()
        let r = try #require(it.modelRefusal)
        #expect(r.isFallback && r.originalModel == "claude-opus-5-5" && r.scope == "session")
        #expect(it.text == "Claude Code is unable to respond to this request with claude-opus-5-5.")
        // What the cache keeps has no `raw`.
        let kept = String(decoding: try JSON.encoder.encode(it), as: UTF8.self)
        #expect(!kept.contains("secret") && !kept.contains("raw"))
        // A malformed refusal doesn't drop the item; with no words the text is the explanation, else the subtype.
        let odd = try JSON.decoder.decode(Item.self, from: Data(#"{"id":"o","seq":3,"role":"system","kind":"notice","text":"x","model_refusal":"nope"}"#.utf8))
        #expect(odd.modelRefusal?.isFallback == false)
        #expect(ModelRefusal(subtype: "model_refusal", explanation: "说明").publicText == "说明")
        #expect(ModelRefusal(subtype: "model_refusal", text: "  ").publicText == "model_refusal")
    }

    @Test func theRefusalIsALineAfterTheExchangeNotAWorkStep() {
        var notice = item(2, .notice, role: "system", text: "Claude Code is unable…")
        notice.modelRefusal = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: "claude-opus-5-5", fallbackModel: "claude-sonnet-5-5")
        let blocks = ChatStore.rebuild([item(1, .text, role: "user", text: "做一下"), notice,
                                        item(3, .text, role: "assistant", text: "API Error: 404 model not available")], settled: nil).blocks
        guard case .turn(let t)? = blocks.first else { Issue.record("no turn: \(blocks)"); return }
        #expect(t.trailing.map(\.id) == [ChatRow.notice(notice).id])
        #expect(!t.process.contains { $0.id == ChatRow.notice(notice).id })
    }

    @Test func theRefusalsReasonIsAFewPlainWords() {
        let r = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: "claude-opus-5-5", fallbackModel: "claude-sonnet-5-5",
                             category: "cyber", scope: "session", explanation: "上游拒绝了")
        #expect(ModelFallbackText.reason(r) == "被拒绝")
        #expect(ModelFallbackText.refusedLine == "这条请求被拒绝了")
        #expect(ModelFallbackText.words(r) == nil)
    }

    /// #24333: a terminal session's card is the Persona conversation's quiet card with the /model step in words, no
    /// button, and nothing of the record (no model id, category or English) before Details › Original.
    @Test func aTerminalSessionsCardSaysTheStepAndKeepsTheRecordUnderOriginal() throws {
        let s = try session(#","model_fallback":\#(refusal),"turn_error":"API Error: 404","turn_error_code":"model_fallback_unavailable""#)
        #expect(s.turnErrorCode == ModelFallbackText.unavailableCode)
        let card = try #require(ModelFallbackText.card(s, headless: false))
        #expect(card.title == "这段对话暂时由 Sonnet 5.5 回复")
        #expect(card.reason == "Opus 5.5 拒绝了上一条请求，已自动换用 Sonnet 5.5。")
        #expect(card.step == "要换回 Opus 5.5，请在 Claude Code 里输入 /model 选择它。这可能同时改掉新会话的默认模型。")
        #expect(!card.offersRestore && !card.returning)
        let first = [card.title, card.reason ?? "", card.step ?? ""].joined(separator: "\n")
        for hidden in ["claude-", "cyber", "upstream", "Claude Code is unable", "API Error"] { #expect(!first.contains(hidden), "\(hidden)") }
        #expect(card.facts == [ModelFallbackText.Fact(label: "原来的模型", value: "Opus 5.5"),
                               ModelFallbackText.Fact(label: "现在回复的", value: "Sonnet 5.5"),
                               ModelFallbackText.Fact(label: "会怎样", value: "换回之前，回复会继续由 Sonnet 5.5 来写；换回后，同样的请求仍可能再次被拒绝。")])
        #expect(card.original == "类别：cyber\nThe upstream provider declined this request.\nClaude Code is unable to respond to this request with claude-opus-5-5.\n之后的错误：API Error: 404")
        // A record that names no original model: the step without a model.
        let unknown = try #require(ModelFallbackText.card(try session(#","model_fallback":{"subtype":"model_refusal_fallback","fallback_model":"claude-sonnet-5-5"}"#), headless: false))
        #expect(unknown.reason == "上一条请求被拒绝了，已自动换用 Sonnet 5.5。")
        #expect(unknown.step == "要换回原来的模型，请在 Claude Code 里输入 /model 选择它。这可能同时改掉新会话的默认模型。")
        #expect(unknown.original.isEmpty && unknown.facts.count == 2)
    }

    @Test func aPersonaConversationGoesBackAndThenOnlyWaits() throws {
        // One plain sentence, why, Switch Back to <model>; the facts and the record under Details (#24333).
        let s = try session(#","assistant":true,"model_fallback":\#(refusal),"turn_error":"API Error: 404""#)
        let card = try #require(ModelFallbackText.card(s, headless: true))
        #expect(card.title == "这段对话暂时由 Sonnet 5.5 回复" && card.offersRestore && card.step == nil)
        #expect(card.restoreTitle == "换回 Opus 5.5")
        #expect(card.facts.last == ModelFallbackText.Fact(label: "会怎样", value: "不会重发任何消息；同样的请求可能再次被拒绝。"))
        #expect(card.original.hasSuffix("之后的错误：API Error: 404"))
        let pending = try session(#","assistant":true,"model_fallback":\#(refusal),"model_restore":{"state":"next_start","to":"claude-opus-5-5","at":"2026-11-12T00:00:00Z"}"#)
        let waiting = try #require(ModelFallbackText.card(pending, headless: true))
        #expect(waiting.title == "下一条消息会换回 Opus 5.5" && waiting.reason == nil && !waiting.offersRestore)
        #expect(waiting.facts.last?.value == "要等这个会话的下一次回复，才知道实际用的是哪个模型。")
        #expect(waiting.state != card.state) // news: ✕ on the first does not hide it
        // No fallback model named, or none at all: no card.
        #expect(ModelFallbackText.card(try session(#","model_fallback":{"subtype":"model_refusal_fallback"}"#), headless: true) == nil)
        #expect(ModelFallbackText.card(try session(""), headless: true) == nil)
    }

    @Test func aRefusedGoingBackIsSaidInWords() {
        func refused(_ code: String) -> String {
            ModelFallbackText.restoreError(APIError(status: 409, message: "hub words", fields: ["code": code]))
        }
        #expect(refused("restore_busy") == "这个对话正在工作，没有关闭任何东西。等它停下再试。")
        #expect(refused("restore_nothing") == "这个会话已经没有在用回退模型了。")
        #expect(refused("node_outdated") == "这台电脑上的 Persona 太旧，还不会回到配置的模型，需要更新。")
        #expect(refused("restore_gone") == "hub words")
    }

    // MARK: The node's own visible recovery (#7824)

    @Test func recoveryFieldsAreReadAndOddTypesAreTolerated() throws {
        let json = #","model_fallback":{"subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","fallback_model":"claude-sonnet-5-5","category":"quota_exhausted","scope":"session","recovery_reset":"2026-11-12T00:00:00Z","recovery_exhausted":true,"recovery_returning":true,"recovery_tried":"claude-opus-5-5 → claude-sonnet-5-5"}"#
        let s = try session(json)
        let r = try #require(s.modelFallback)
        let reset = try Date("2026-11-12T00:00:00Z", strategy: .iso8601)
        #expect(r.recoveryExhausted && r.recoveryReturning)
        #expect(r.recoveryReset == reset)
        #expect(r.recoveryTried == "claude-opus-5-5 → claude-sonnet-5-5")
        #expect(r.recoveryCategory == .quota)
        // A runtime-written record carries none of the fields: they read as their zero values and render as before.
        let old = try session(#","model_fallback":\#(refusal)"#)
        let runtime = try #require(old.modelFallback)
        #expect(!runtime.recoveryExhausted && !runtime.recoveryReturning)
        #expect(runtime.recoveryReset == nil && runtime.recoveryTried == nil && runtime.recoveryCategory == nil)
        // Values of an unexpected type never drop the session; the fields stay absent.
        let odd = try session(#","model_fallback":{"subtype":"model_refusal_fallback","recovery_exhausted":"yes","recovery_returning":1,"recovery_reset":123}"#)
        let broken = try #require(odd.modelFallback)
        #expect(!broken.recoveryExhausted && !broken.recoveryReturning && broken.recoveryReset == nil)
    }

    @Test func anExhaustedChainExplainsTheFailureAndKeepsRetry() throws {
        let json = #","model_fallback":{"subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","category":"quota_exhausted","scope":"session","recovery_exhausted":true,"recovery_reset":"2026-11-12T00:00:00Z","recovery_tried":"claude-opus-5-5 → claude-sonnet-5-5"}"#
        let s = try session(json)
        // No fallback model on an exhausted record: no fallback card, but a failure-card explanation.
        #expect(ModelFallbackText.card(s, headless: true) == nil)
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let now = try #require(s.modelFallback?.recoveryReset)
        let recovery = try #require(ModelFallbackText.exhaustedRecovery(s, now: now, calendar: calendar))
        #expect(recovery.causeLine == "试过的模型都失败了：额度耗尽。")
        let time = Session.usageLimitClock(now, now: now, calendar: calendar)
        #expect(recovery.resetLine == String(localized: "Available again: \(time)"))
        #expect(recovery.triedLine == "试过的模型：claude-opus-5-5 → claude-sonnet-5-5")
        // Without a reset time only the cause line is shown; without tried models nothing folded is added.
        let noReset = try session(#","model_fallback":{"subtype":"model_refusal_fallback","category":"safeguards_refusal","recovery_exhausted":true}"#)
        let plain = try #require(ModelFallbackText.exhaustedRecovery(noReset))
        #expect(plain.resetLine == nil && plain.triedLine == nil)
        #expect(plain.causeLine == "试过的模型都失败了：模型拒绝了。")
        // Retry is offered even though the parsed error itself is non-transient (a refusal), while the session can send.
        #expect(ModelFallbackText.offersRetry(transient: false, session: s))
        #expect(ModelFallbackText.offersRetry(transient: false, session: noReset))
        let readOnly = try session(#","capabilities":{"read":true,"send":false},"model_fallback":{"subtype":"model_refusal_fallback","category":"quota_exhausted","recovery_exhausted":true}"#)
        #expect(!ModelFallbackText.offersRetry(transient: false, session: readOnly))
        // A runtime-written record changes nothing on the failure card: the transient rule alone decides Retry.
        let runtime = try session(#","model_fallback":\#(refusal)"#)
        #expect(ModelFallbackText.exhaustedRecovery(runtime) == nil)
        #expect(ModelFallbackText.exhaustedRecovery(try session("")) == nil)
        #expect(!ModelFallbackText.offersRetry(transient: false, session: runtime))
        #expect(ModelFallbackText.offersRetry(transient: true, session: runtime))
        #expect(ModelFallbackText.offersRetry(transient: nil, session: nil))
    }

    @Test func everyRecoveryCategoryHasPlainWords() throws {
        let cases: [(String, String)] = [
            ("quota_exhausted", "额度耗尽"), ("safeguards_refusal", "模型拒绝了"), ("rate_limited", "被限流了"),
            ("server_error", "服务出错"), ("model_unavailable", "模型不可用")
        ]
        for (category, words) in cases {
            let r = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: "claude-opus-5-5",
                                 fallbackModel: "claude-sonnet-5-5", category: category)
            #expect(ModelFallbackText.reason(r) == words)
        }
        // A runtime-written record, or a category this build does not know, says it was refused.
        let runtime = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: "claude-opus-5-5",
                                   fallbackModel: "claude-sonnet-5-5", category: "cyber")
        #expect(ModelFallbackText.reason(runtime) == "被拒绝")
        // The card's why names the node's cause.
        let s = try session(#","assistant":true,"model_fallback":{"subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","fallback_model":"claude-sonnet-5-5","category":"quota_exhausted","scope":"session","explanation":"the account's quota was exhausted"}"#)
        let card = try #require(ModelFallbackText.card(s, headless: true))
        #expect(card.reason == "已自动从 Opus 5.5 换用 Sonnet 5.5（额度耗尽）。" && card.offersRestore)
    }

    @Test func aReturningModelSaysTheNextMessageSwitchesBack() throws {
        // The configured model answered a probe (#7824): a check, the next message goes back by itself, nothing to do.
        for headless in [true, false] {
            let s = try session(#","assistant":true,"model_fallback":{"subtype":"model_refusal_fallback","original_model":"claude-opus-5-5","fallback_model":"claude-sonnet-5-5","recovery_returning":true}"#)
            let card = try #require(ModelFallbackText.card(s, headless: headless))
            #expect(card.title == "Opus 5.5 恢复可用了" && card.returning)
            #expect(card.reason == "下一条消息会自动换回 Opus 5.5。")
            #expect(!card.offersRestore && card.step == nil)
        }
        // No original model named: nothing to say is coming back.
        let unnamed = try session(#","model_fallback":{"subtype":"model_refusal_fallback","fallback_model":"claude-sonnet-5-5","recovery_returning":true}"#)
        #expect(ModelFallbackText.card(unnamed, headless: true)?.returning == false)
    }
}
