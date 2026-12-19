import Foundation
import XCTest
@testable import PersonaMacKit

final class DictationTriggerTests: XCTestCase {
    private let t0 = Date(timeIntervalSince1970: 1_000)
    private let option = DictationKey.rightOption.flag

    func testHoldThenReleaseStartsAndStops() {
        var trigger = DictationTrigger()
        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: option, at: t0), .start)
        XCTAssertTrue(trigger.isHolding)
        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: 0, at: t0.addingTimeInterval(1.2)), .stop)
        XCTAssertFalse(trigger.isHolding)
    }

    func testAShortTapCancels() {
        var trigger = DictationTrigger()
        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: option, at: t0), .start)
        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: 0, at: t0.addingTimeInterval(0.1)), .cancel)
    }

    func testUsingTheKeyAsAModifierCancels() {
        var trigger = DictationTrigger()
        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: option, at: t0), .start)
        XCTAssertEqual(trigger.keyDown(), .cancel)
        XCTAssertNil(trigger.flagsChanged(keyCode: 61, flags: 0, at: t0.addingTimeInterval(2)), "the release after a cancel does nothing")

        XCTAssertEqual(trigger.flagsChanged(keyCode: 61, flags: option, at: t0), .start)
        let shift: UInt = 1 << 17
        XCTAssertEqual(trigger.flagsChanged(keyCode: 56, flags: option | shift, at: t0.addingTimeInterval(0.5)), .cancel)
    }

    func testOtherModifiersAlreadyDownDoNotStart() {
        var trigger = DictationTrigger()
        let command = DictationKey.rightCommand.flag
        XCTAssertNil(trigger.flagsChanged(keyCode: 61, flags: option | command, at: t0))
        XCTAssertNil(trigger.flagsChanged(keyCode: 58, flags: option, at: t0), "the left Option key is not the trigger")
        XCTAssertNil(trigger.keyDown())
        XCTAssertNil(trigger.reset())
    }

    func testDeviceBitsAreIgnored() {
        var trigger = DictationTrigger(key: .function)
        XCTAssertEqual(trigger.flagsChanged(keyCode: 63, flags: DictationKey.function.flag | 0x100, at: t0), .start)
        XCTAssertEqual(trigger.flagsChanged(keyCode: 63, flags: 0x100, at: t0.addingTimeInterval(1)), .stop)
    }

    func testKeysAreDistinct() {
        XCTAssertEqual(Set(DictationKey.allCases.map(\.keyCode)).count, DictationKey.allCases.count)
        XCTAssertEqual(Set(DictationKey.allCases.map(\.flag)).count, DictationKey.allCases.count)
        for key in DictationKey.allCases { XCTAssertNotEqual(key.flag & DictationTrigger.modifierMask, 0) }
    }
}

final class DictationInsertionTests: XCTestCase {
    func testPlan() {
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .text, accessibilityTrusted: true, pasteEnabled: true), .paste)
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .unknown, accessibilityTrusted: true, pasteEnabled: true), .paste)
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .text, accessibilityTrusted: false, pasteEnabled: true), .copy)
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .text, accessibilityTrusted: true, pasteEnabled: false), .copy)
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .secure, accessibilityTrusted: true, pasteEnabled: true), .skipSecure)
        XCTAssertEqual(DictationInsertion.plan(text: "hi", focus: .secure, accessibilityTrusted: false, pasteEnabled: false), .skipSecure)
        XCTAssertEqual(DictationInsertion.plan(text: " \n", focus: .text, accessibilityTrusted: true, pasteEnabled: true), .nothing)
    }

    func testPhaseNames() {
        XCTAssertEqual(DictationPhase.idle.name, "idle")
        XCTAssertFalse(DictationPhase.idle.isVisible)
        XCTAssertEqual(DictationPhase.listening(partial: "a").name, "listening")
        XCTAssertEqual(DictationPhase.done(.paste).name, "pasted")
        XCTAssertEqual(DictationPhase.done(.copy).name, "copied")
        XCTAssertEqual(DictationPhase.done(.skipSecure).name, "secure")
        XCTAssertEqual(DictationPhase.done(.nothing).name, "empty")
        XCTAssertEqual(DictationPhase.failed(code: "audio").name, "failed")
    }

    func testLanguages() {
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: ["zh-Hans-CN"]), "zh-CN")
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: ["zh-Hant-TW"]), "zh-TW")
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: ["ja"]), "ja-JP")
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: ["en"]), "en-US")
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: ["en-GB"]), "en-GB")
        XCTAssertEqual(DictationLanguage.auto.localeIdentifier(preferred: []), "en-US")
        XCTAssertEqual(DictationLanguage.japanese.localeIdentifier(preferred: ["en"]), "ja-JP")
    }
}

private final class FakePasteboard: DictationPasteboard {
    var changeCount = 0
    var contents: [[String: Data]]
    var transient = false

    init(_ contents: [[String: Data]]) { self.contents = contents }

    func items() -> [[String: Data]] { contents }

    func write(text: String, transient: Bool) {
        contents = [["public.utf8-plain-text": Data(text.utf8)]]
        self.transient = transient
        changeCount += 1
    }

    func restore(_ items: [[String: Data]]) {
        contents = items
        transient = false
        changeCount += 1
    }

    func userCopies(_ text: String) {
        contents = [["public.utf8-plain-text": Data(text.utf8)]]
        changeCount += 1
    }
}

final class DictationClipboardTests: XCTestCase {
    private let old: [[String: Data]] = [["public.utf8-plain-text": Data("old".utf8), "public.html": Data("<b>old</b>".utf8)],
                                         ["public.png": Data([1, 2, 3])]]

    func testPutsTheTranscriptAndRestoresEveryItem() {
        let board = FakePasteboard(old)
        let clipboard = DictationClipboard(board: board)
        clipboard.put("hello")
        XCTAssertEqual(board.contents, [["public.utf8-plain-text": Data("hello".utf8)]])
        XCTAssertTrue(board.transient)
        XCTAssertTrue(clipboard.restore())
        XCTAssertEqual(board.contents, old)
        XCTAssertFalse(clipboard.restore(), "restores once")
    }

    func testANewerCopyWins() {
        let board = FakePasteboard(old)
        let clipboard = DictationClipboard(board: board)
        clipboard.put("hello")
        board.userCopies("mine")
        XCTAssertFalse(clipboard.restore())
        XCTAssertEqual(board.contents, [["public.utf8-plain-text": Data("mine".utf8)]])
    }

    func testAnEmptyPasteboardIsRestoredEmpty() {
        let board = FakePasteboard([])
        let clipboard = DictationClipboard(board: board)
        clipboard.put("hello")
        XCTAssertTrue(clipboard.restore())
        XCTAssertEqual(board.contents, [])
    }

    func testAHugePasteboardIsNotCopiedAside() {
        let board = FakePasteboard([["public.tiff": Data(count: DictationClipboard.maximumSavedBytes + 1)]])
        let clipboard = DictationClipboard(board: board)
        clipboard.put("hello")
        XCTAssertFalse(clipboard.restore())
        XCTAssertEqual(board.contents, [["public.utf8-plain-text": Data("hello".utf8)]])
    }

    func testErrorCodesHaveStrings() {
        XCTAssertEqual(DictationError.onDeviceUnavailable.rawValue, "on_device_unavailable")
        XCTAssertEqual(Set(DictationError.allCases.map(\.rawValue)).count, DictationError.allCases.count)
    }
}
