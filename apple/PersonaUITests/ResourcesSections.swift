import XCTest

extension XCUIApplication {
    /// Resources opens on Token Usage from the sidebar (#23628); its Computers tile switches the page to the computer
    /// cards. Waits for the tile, so it waits for the page too.
    @MainActor func showComputers(timeout: TimeInterval = 15, file: StaticString = #filePath, line: UInt = #line) {
        let tile = buttons["resources.tile.computers"].firstMatch
        XCTAssertTrue(tile.waitForExistence(timeout: timeout), "no Computers tile on Resources:\n\(debugDescription)",
                      file: file, line: line)
        tile.tap()
    }
}
