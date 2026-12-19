import SwiftUI

/// Assistant-only execution context. Extension pages never receive this environment and do not run HTML.
struct AssistantHTMLRenderingContext {
    var version: Int64
    var fallback: String?
    var answered: Bool
    var enabled: Bool
    var bridgeAvailable: Bool
    var displayMode: String? = nil
    var density: VisualAnswersDensity = .auto
    var intelligentUIV1: Bool = false
    var isStreaming: Bool = false
    var onRequest: (HTMLCardRequest, String, Int64) async -> Bool
}

extension EnvironmentValues {
    @Entry var assistantHTMLRendering: AssistantHTMLRenderingContext? = nil
}
