import Foundation
import Testing
import PersonaWire
@testable import Persona

/// A message Claude Code held on the computer (#25971): the dialog's `held` as the hub sends it (`dialogwire.Held`), the
/// card's words as the web's `HeldMessageCard` says them, and the receipt. Tests run in zh-Hans.
struct HeldMessageTests {
    private func interaction(_ dialog: [String: Any], kind: String = "screen") throws -> Interaction {
        let payload: [String: Any] = ["id": "scr_1", "machine_id": "m", "session_id": "s", "kind": kind, "dialog": dialog]
        return try JSON.decoder.decode(Interaction.self, from: JSONSerialization.data(withJSONObject: payload))
    }

    private let dialog: [String: Any] = [
        "header": "等你过目", "question": "发布指挥 发来一条消息，电脑上的 Claude 先扣下了", "detail": "终端里的那几行",
        "options": [["key": "1", "label": "不送"], ["key": "2", "label": "送达"]], "rev": "r1",
        "held": ["cause": "no_mode", "deliver": "2", "deny": "1", "from": " 发布指挥 ", "from_runtime": "Antigravity",
                 "from_session": "agy-lead", "text": "把 1.4 的说明发一下\n然后等我"],
    ]

    @Test func everyFieldIsRead() throws {
        let held = try #require(try interaction(dialog).heldMessage)
        #expect(held.held == ScreenDialog.Held(cause: "no_mode", deliver: "2", deny: "1", from: " 发布指挥 ", fromRuntime: "Antigravity",
                                               fromSession: "agy-lead", text: "把 1.4 的说明发一下\n然后等我"))
        #expect(held.sender == "发布指挥")
        #expect(held.runtime == "Antigravity")
        #expect(held.text == "把 1.4 的说明发一下\n然后等我")
        #expect(held.pressable)
        #expect(held.title == "发布指挥 发来一条消息，电脑上的 Claude 先扣下了")
        #expect(held.why == "这个会话跳过权限确认，发布指挥 没说明自己的权限，所以要你看过再放行。")
        #expect(HeldMessage.kicker == "等你过目")
    }

    /// A field in a shape this build does not know is left out, never the dialog (or the card) with it.
    @Test func anUnknownShapeKeepsTheRest() throws {
        var odd = dialog
        odd["held"] = ["cause": 3, "deliver": "2", "deny": ["1"], "text": "原文"]
        let ix = try interaction(odd)
        #expect(ix.dialog?.question == "发布指挥 发来一条消息，电脑上的 Claude 先扣下了")
        let held = try #require(ix.heldMessage)
        #expect(held.held == ScreenDialog.Held(deliver: "2", text: "原文"))
        #expect(!held.pressable, "no deny key: neither is offered")
        #expect(held.why == nil)
    }

    @Test func onlyAHeldTerminalDialogIsOne() throws {
        var plain = dialog
        plain["held"] = nil
        #expect(try interaction(plain).heldMessage == nil)
        #expect(try interaction(dialog, kind: "question").heldMessage == nil)
    }

    /// No sender: the title and the grey line without a name, and the message is the dialog's words.
    @Test func anUnknownSender() {
        func held(_ cause: String?, text: String? = nil) -> HeldMessage {
            HeldMessage(held: ScreenDialog.Held(cause: cause, deliver: "2", deny: "1", from: "  ", text: text), detail: " 终端里的那几行 ")
        }
        #expect(held("no_mode").sender == nil)
        #expect(held("no_mode").title == "电脑上的 Claude 扣下了一条消息")
        #expect(held("no_mode").text == "终端里的那几行")
        #expect(held("no_mode", text: "整条消息").text == "整条消息")
        #expect(held("no_mode").why == "这个会话跳过权限确认，发件方没说明自己的权限，所以要你看过再放行。")
        #expect(held("mismatch").why == "发件方的权限模式和这个会话不同，所以要你看过再放行。")
        #expect(held("setting").why == "这个会话的设置要求别的会话发来的消息先经你过目。")
        #expect(held("something_new").why == nil)
        #expect(held(nil).why == nil)
        let named = HeldMessage(held: ScreenDialog.Held(cause: "mismatch", from: "发布指挥"), detail: nil)
        #expect(named.why == "发布指挥 的权限模式和这个会话不同，所以要你看过再放行。")
    }

    /// Either key unknown (the hub could not see the cursor): nothing to press here.
    @Test func bothKeysAreNeeded() {
        #expect(!HeldMessage(held: ScreenDialog.Held(deliver: "", deny: "1"), detail: nil).pressable)
        #expect(!HeldMessage(held: ScreenDialog.Held(deliver: "2"), detail: nil).pressable)
        #expect(HeldMessage(held: ScreenDialog.Held(deliver: "2", deny: "1"), detail: nil).pressable)
    }

    /// The receipt says whether it went in, not the option's words; any other answer reads as before.
    @Test func theReceipt() throws {
        let ix = try interaction(dialog)
        #expect(Answered.answerLines(ix, Resolution(option: "2")) == [AnswerLine(label: "", answer: "已送达")])
        #expect(Answered.answerLines(ix, Resolution(option: "1")) == [AnswerLine(label: "", answer: "没有送达")])
        #expect(Answered.answerLines(ix, Resolution(dismiss: true)) == [AnswerLine(label: "", answer: "交回电脑处理")])
        #expect(InboxHistoryAnswered.answer(ix, Resolution(option: "2")) == "已送达")
        #expect(InboxHistoryAnswered.answer(ix, Resolution(option: "1")) == "没有送达")
        var nokeys = dialog
        nokeys["held"] = ["cause": "no_mode", "deliver": "", "deny": ""]
        let unknown = try interaction(nokeys)
        #expect(Answered.answerLines(unknown, Resolution(option: "2")) == [AnswerLine(label: "", answer: "送达")])
    }
}
