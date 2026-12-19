import XCTest

/// Uses Fixtures/extension_charts_hub.py and opens the chart through the normal HTTP extension page.
final class ExtensionChartV17UITests: XCTestCase {
    @MainActor func testMixedChartTapAndDrag() throws {
        continueAfterFailure = false
        let env = ProcessInfo.processInfo.environment
        guard let url = env["PERSONA_CHART_HUB"] else { throw XCTSkip("Needs the loopback extension_charts_hub.py fixture") }
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", "persona://pair?url=\(url)&token=mock", "-openExtension", "showcase",
                               "-openExtensionPage", "chart", "-tab", "settings", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchPinned()
        let plot = app.descendants(matching: .any)["extension-chart-plot"].firstMatch
        XCTAssertTrue(plot.waitForExistence(timeout: 25), app.debugDescription)
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Reference line at")).firstMatch.exists)
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Reference range from")).firstMatch.exists)
        capture(app, "mixed")
        let middle = plot.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.97))
        middle.tap()
        let thursday = try XCTUnwrap(plot.value as? String)
        XCTAssertTrue(thursday.contains("Thu") && thursday.contains("Walking, No reading") && thursday.contains("8.2 h"), thursday)
        capture(app, "inspection")
        middle.press(forDuration: 0.15, thenDragTo: plot.coordinate(withNormalizedOffset: CGVector(dx: 0.93, dy: 0.5)))
        let sunday = try XCTUnwrap(plot.value as? String)
        XCTAssertTrue(sunday.contains("Sun") && sunday.contains("steps") && sunday.contains("7.6 h"), sunday)
    }

    @MainActor private func capture(_ app: XCUIApplication, _ name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
