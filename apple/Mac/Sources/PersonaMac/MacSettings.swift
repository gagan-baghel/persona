import Foundation
import LoomCore
import PersonaMacKit
import ServiceManagement

/// Preferences stored locally on this Mac.
final class MacSettings {
    private let defaults = UserDefaults.standard
    var onChange: ((String) -> Void)?

    static let conversationTreeSetting = "conversationTree"
    private static let conversationTreeKey = "sidebar.conversationTree"
    static let switches = ["launchAtLogin", "island", "notifications", "closeToMenuBar", "dictation", "dictationPaste", conversationTreeSetting]
    static let choices: [String: [String]] = [
        "dictationKey": DictationKey.allCases.map(\.rawValue),
        "dictationLanguage": DictationLanguage.allCases.map(\.rawValue),
    ]

    var island: Bool { defaults.object(forKey: "island") as? Bool ?? true }
    var notifications: Bool { defaults.object(forKey: "notifications") as? Bool ?? true }
    var closeToMenuBar: Bool { defaults.object(forKey: "closeToMenuBar") as? Bool ?? true }
    private(set) lazy var conversationTree = defaults.bool(forKey: Self.conversationTreeKey)
    var launchAtLogin: Bool { SMAppService.mainApp.status == .enabled }
    /// Off until turned on: it needs the microphone and speech recognition, and Accessibility to paste.
    var dictation: Bool { defaults.object(forKey: "dictation") as? Bool ?? false }
    var dictationPaste: Bool { defaults.object(forKey: "dictationPaste") as? Bool ?? true }
    var dictationKey: DictationKey { defaults.string(forKey: "dictationKey").flatMap(DictationKey.init(rawValue:)) ?? .default }
    var dictationLanguage: DictationLanguage {
        defaults.string(forKey: "dictationLanguage").flatMap(DictationLanguage.init(rawValue:)) ?? .auto
    }

    func set(_ name: String, _ value: Value) throws {
        if let options = Self.choices[name] {
            guard let choice = value.asString, options.contains(choice) else { throw SettingError.unknown }
            defaults.set(choice, forKey: name)
        } else if Self.switches.contains(name) {
            let on = value.isTruthy
            if name == "launchAtLogin" {
                if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
            } else if name == Self.conversationTreeSetting {
                guard conversationTree != on else { return }
                conversationTree = on
                defaults.set(on, forKey: Self.conversationTreeKey)
            } else {
                defaults.set(on, forKey: name)
            }
        } else {
            throw SettingError.unknown
        }
        onChange?(name)
    }

    func value(hub: String, device: String) -> Value {
        .record([
            "launchAtLogin": .bool(launchAtLogin),
            "island": .bool(island),
            "notifications": .bool(notifications),
            "closeToMenuBar": .bool(closeToMenuBar),
            Self.conversationTreeSetting: .bool(conversationTree),
            "dictation": .bool(dictation),
            "dictationPaste": .bool(dictationPaste),
            "dictationKey": .string(dictationKey.rawValue),
            "dictationLanguage": .string(dictationLanguage.rawValue),
            "hub": .string(hub),
            "device": .string(device),
        ])
    }

    enum SettingError: Error { case unknown }
}
