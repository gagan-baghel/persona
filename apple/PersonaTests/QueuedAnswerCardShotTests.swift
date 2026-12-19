import Foundation
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// The chat's pending card keeps the question and shows the hub's queue status in either appearance (#21586).
@MainActor @Suite(.serialized)
struct QueuedAnswerCardShotTests {
    @Test(arguments: [ColorScheme.light, .dark])
    func queuedAnswerShowsItsStatusWithoutSendFailure(scheme: ColorScheme) async throws {
        let payload = #"""
        {
            "id": "queued-answer-shot", "machine_id": "m", "session_id": "s1",
            "kind": "question", "agent": "codex", "can_queue_answer": true, "answer_delivery": "queued",
            "questions": [{
                "question": "Where should the report go?",
                "options": [{"label": "Project folder"}, {"label": "Downloads folder"}]
            }]
        }
        """#
        let fixture = try JSONDecoder().decode(Interaction.self, from: Data(payload.utf8))
        let folder = FileManager.default.temporaryDirectory.appending(path: "queued-answer-shot-\(UUID().uuidString)")
        let model = AppModel(stateFolder: folder, readHubRegistry: { .registry(HubRegistry()) })
        model.forgetRestoredForTests()
        model.replaceInteractions("", [fixture])
        let card = try #require(model.interactions(for: fixture.sessionKey).first)

        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 420)
        window.overrideUserInterfaceStyle = scheme == .dark ? .dark : .light

        let margin = Theme.Space.l
        let host = UIHostingController(rootView: InteractionPanel(interaction: card)
            .environment(model)
            .environment(\.cardArea, window.bounds.height - 2 * margin)
            .environment(\.colorScheme, scheme)
            .dynamicTypeSize(.large)
            .padding(margin)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Color(uiColor: .systemBackground)))
        host.safeAreaRegions = []
        window.rootViewController = host
        window.isHidden = false
        window.layoutIfNeeded()

        let page = window.frame.insetBy(dx: -0.5, dy: -0.5)
        let statusID = "answer-delivery"
        let options = try #require(card.questions?.first?.options).map(\.label)
        let elements = try await settledElements(in: window, statusID: statusID, options: options)
        let status = try #require(elements.first { $0.id == statusID && !$0.frame.isEmpty })
        #expect(page.contains(status.frame), "The queue status must fit inside the card's window")
        #expect(status.label == String(localized: "The answer is queued. It will be delivered when the Agent is idle."))
        for option in options {
            #expect(elements.contains { $0.label.contains(option) }, "The card must keep the option: \(option)")
        }

        let retry = String(localized: "Retry")
        let marker = "answer-failure-marker"
        let failurePrefix = String(localized: "Couldn't send: \(marker)")
            .replacingOccurrences(of: marker, with: "").trimmingCharacters(in: .whitespaces)
        #expect(!elements.contains { $0.traits.contains(.button) && $0.label.contains(retry) })
        #expect(!elements.contains { $0.label.contains(failurePrefix) || $0.label.contains("Couldn't send") })

        try shot(window, scheme == .dark ? "queued-dark" : "queued-light")
    }

    private func settledElements(in window: UIWindow, statusID: String, options: [String]) async throws -> [RuntimeCLI.Element] {
        // The hosting window needs a layout pass before SwiftUI exposes the card's accessibility elements.
        var elements: [RuntimeCLI.Element] = []
        for _ in 0..<30 {
            try await Task.sleep(for: .milliseconds(100))
            elements = RuntimeCLI.elements(matching: [:]).filter { RuntimeCLI.view(of: $0.object)?.window === window }
            if elements.contains(where: { $0.id == statusID && !$0.frame.isEmpty }),
               options.allSatisfy({ option in elements.contains { $0.label.contains(option) } }) {
                break
            }
        }
        return elements
    }

    private func shot(_ window: UIWindow, _ name: String) throws {
        guard let directory = ProcessInfo.processInfo.environment["PERSONA_SHOTS"], !directory.isEmpty else { return }
        let folder = URL(fileURLWithPath: directory, isDirectory: true)
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            #expect(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
        }
        let png = try #require(image.pngData())
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try png.write(to: folder.appending(path: name + ".png"))
    }

    private func automation(_ on: Bool) throws {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        defer { dlclose(handle) }
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(on ? 1 : 0)
    }
}
