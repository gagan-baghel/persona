import Foundation

// System-wide dictation (#23942 follow-up): hold a key anywhere, speak, release, and the words land in the app in
// front. Everything here is AppKit-free so the rules are tested without a window, a microphone or a permission
// prompt; PersonaMac/Dictation wires them to NSEvent monitors, Apple's on-device speech recognizer, the
// pasteboard and Accessibility.

/// The key held to talk. Each is a modifier on its own, so holding it alone never types a character.
public enum DictationKey: String, CaseIterable, Sendable {
    case rightOption, rightCommand, function

    /// The virtual key code macOS reports in `flagsChanged` (kVK_RightOption, kVK_RightCommand, kVK_Function).
    public var keyCode: UInt16 {
        switch self {
        case .rightOption: return 61
        case .rightCommand: return 54
        case .function: return 63
        }
    }

    /// The `NSEvent.ModifierFlags` bit this key sets (option, command, function).
    public var flag: UInt {
        switch self {
        case .rightOption: return 1 << 19
        case .rightCommand: return 1 << 20
        case .function: return 1 << 23
        }
    }

    public static let `default`: DictationKey = .rightOption
}

/// Turns raw key events into start / stop decisions for hold-to-talk.
///
/// A press of the key alone starts listening. Releasing it after `minimumHold` stops and inserts; a shorter tap
/// cancels, so a stray tap of the key does nothing. Any other key or modifier while it is held cancels too: the
/// person is using it as a modifier (⌥-letter, ⌘-Tab), not talking.
public struct DictationTrigger: Sendable {
    public enum Decision: Equatable, Sendable { case start, stop, cancel }

    /// The modifier bits that count (shift, control, option, command, function), without device-dependent bits.
    public static let modifierMask: UInt = (1 << 17) | (1 << 18) | (1 << 19) | (1 << 20) | (1 << 23)

    public var key: DictationKey
    public var minimumHold: TimeInterval
    public private(set) var holdingSince: Date?

    public init(key: DictationKey = .default, minimumHold: TimeInterval = 0.25) {
        self.key = key
        self.minimumHold = minimumHold
    }

    public var isHolding: Bool { holdingSince != nil }

    /// A `flagsChanged` event: which key changed and every modifier bit now down.
    public mutating func flagsChanged(keyCode: UInt16, flags: UInt, at now: Date) -> Decision? {
        let down = flags & Self.modifierMask
        if keyCode == key.keyCode {
            if down & key.flag != 0 {
                guard holdingSince == nil, down == key.flag else { return nil }
                holdingSince = now
                return .start
            }
            guard let since = holdingSince else { return nil }
            holdingSince = nil
            return now.timeIntervalSince(since) >= minimumHold ? .stop : .cancel
        }
        return interrupt()
    }

    /// A `keyDown` while the key is held means it is being used as a modifier.
    public mutating func keyDown() -> Decision? { interrupt() }

    /// The app lost track of the key (the setting changed, the monitors were removed).
    public mutating func reset() -> Decision? { interrupt() }

    private mutating func interrupt() -> Decision? {
        guard holdingSince != nil else { return nil }
        holdingSince = nil
        return .cancel
    }
}

/// What the focused element is, as far as Accessibility can tell.
public enum DictationFocus: Equatable, Sendable {
    /// A password field, or any app while secure keyboard entry is on.
    case secure
    case text
    case unknown
}

/// Where a finished transcript goes.
public enum DictationInsertion: Equatable, Sendable {
    /// Put it on the pasteboard, press ⌘V in the front app, then put the previous pasteboard back.
    case paste
    /// Leave it on the pasteboard for the person to paste (no Accessibility permission, or pasting is off).
    case copy
    /// The focus is a password field: insert nothing and leave the pasteboard alone.
    case skipSecure
    /// Nothing was heard.
    case nothing

    public static func plan(text: String, focus: DictationFocus, accessibilityTrusted: Bool, pasteEnabled: Bool) -> DictationInsertion {
        if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return .nothing }
        if focus == .secure { return .skipSecure }
        return accessibilityTrusted && pasteEnabled ? .paste : .copy
    }
}

/// The HUD's state, as the `dictation` screen reads it.
public enum DictationPhase: Equatable, Sendable {
    case idle
    case listening(partial: String)
    case finishing
    case done(DictationInsertion)
    case failed(code: String)

    /// The `phase` string the screen switches on.
    public var name: String {
        switch self {
        case .idle: return "idle"
        case .listening: return "listening"
        case .finishing: return "finishing"
        case let .done(insertion):
            switch insertion {
            case .paste: return "pasted"
            case .copy: return "copied"
            case .skipSecure: return "secure"
            case .nothing: return "empty"
            }
        case .failed: return "failed"
        }
    }

    /// Whether the HUD shows; a finished phase shows briefly, then hides.
    public var isVisible: Bool { self != .idle }
}

/// Error codes the HUD shows as `Dictation.Error.<code>`.
public enum DictationError: String, Error, CaseIterable, Sendable {
    case microphoneDenied = "microphone_denied"
    case speechDenied = "speech_denied"
    case onDeviceUnavailable = "on_device_unavailable"
    case recognizerUnavailable = "recognizer_unavailable"
    case audio
    case recognition
}

/// The languages offered in Settings; `auto` follows the system language.
public enum DictationLanguage: String, CaseIterable, Sendable {
    case auto
    case english = "en-US"
    case chinese = "zh-CN"
    case japanese = "ja-JP"

    /// The recognizer locale for a setting and the system's preferred languages.
    public func localeIdentifier(preferred: [String]) -> String {
        guard self == .auto else { return rawValue }
        let first = preferred.first ?? "en-US"
        if first.hasPrefix("zh") { return first.contains("Hant") || first.hasSuffix("TW") || first.hasSuffix("HK") ? "zh-TW" : "zh-CN" }
        if first.hasPrefix("ja") { return "ja-JP" }
        if first.contains("-") { return first }
        return first == "en" ? "en-US" : first
    }
}

/// A pasteboard as dictation uses it, so the swap-and-restore rules are tested with a fake.
public protocol DictationPasteboard: AnyObject {
    /// Bumps on every write by anyone.
    var changeCount: Int { get }
    /// Every item, as its types and data.
    func items() -> [[String: Data]]
    /// Replaces the contents with text; `transient` marks it so clipboard managers skip it.
    func write(text: String, transient: Bool)
    /// Replaces the contents with saved items.
    func restore(_ items: [[String: Data]])
}

/// Puts a transcript on the pasteboard for one ⌘V and then puts back what was there, unless someone (the person
/// or another app) wrote to the pasteboard in between: then their copy wins and nothing is restored.
public final class DictationClipboard {
    /// Bigger pasteboards (an image, a file's contents) are not copied aside; the transcript is pasted from the
    /// pasteboard as usual and the old contents are not restored.
    public static let maximumSavedBytes = 16 << 20

    /// Pasteboard types that mark a write as not worth keeping (nspasteboard.org).
    public static let transientTypes = ["org.nspasteboard.TransientType", "org.nspasteboard.AutoGeneratedType"]

    private let board: DictationPasteboard
    private var saved: [[String: Data]]?
    private var ourChange: Int?

    public init(board: DictationPasteboard) {
        self.board = board
    }

    /// Saves the current contents (when small enough) and writes the transcript, marked transient.
    public func put(_ text: String) {
        let items = board.items()
        let size = items.reduce(0) { total, item in total + item.values.reduce(0) { $0 + $1.count } }
        saved = size <= Self.maximumSavedBytes ? items : nil
        board.write(text: text, transient: true)
        ourChange = board.changeCount
    }

    /// Puts the saved contents back if the pasteboard still holds the transcript. Returns whether it did.
    @discardableResult
    public func restore() -> Bool {
        defer { saved = nil; ourChange = nil }
        guard let saved, let ourChange, board.changeCount == ourChange else { return false }
        board.restore(saved)
        return true
    }
}
